package blob

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestValidKey(t *testing.T) {
	key512 := strings.Repeat(strings.Repeat("k", 72)+"/", 6) + strings.Repeat("k", 74)
	tests := []struct {
		name string
		key  string
		ok   bool
	}{
		{"single segment", "a", true},
		{"nested", "u/owner/o/01J", true},
		{"upper case", "A", true},
		{"reserved windows name", "con", true},
		{"colon", "a:b", true},
		{"trailing dot", "a.", true},
		{"trailing space", "a ", true},
		{"dot inside", "a.b/..c/.d", true},
		{"utf8", "文件/é", true},
		{"segment 80 bytes", strings.Repeat("s", 80), true},
		{"key 512 bytes", key512, true},
		{"empty", "", false},
		{"leading slash", "/a", false},
		{"trailing slash", "a/", false},
		{"double slash", "a//b", false},
		{"dot segment", "a/./b", false},
		{"dotdot segment", "a/../b", false},
		{"only dot", ".", false},
		{"invalid utf8", "a\xff", false},
		{"segment 81 bytes", strings.Repeat("s", 81), false},
		{"key 513 bytes", key512 + "x", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "key 512 bytes" && len(tt.key) != MaxKeyLen {
				t.Fatalf("fixture length %d, want %d", len(tt.key), MaxKeyLen)
			}
			err := ValidKey(tt.key)
			if tt.ok && err != nil {
				t.Fatalf("ValidKey(%q) = %v, want nil", tt.key, err)
			}
			if !tt.ok && !errors.Is(err, ErrInvalidKey) {
				t.Fatalf("ValidKey(%q) = %v, want ErrInvalidKey", tt.key, err)
			}
		})
	}
}

func TestInlineSafe(t *testing.T) {
	tests := []struct {
		ct   string
		want bool
	}{
		{"image/png", true},
		{"image/jpeg", true},
		{"image/gif", true},
		{"image/webp", true},
		{"text/plain", true},
		{"text/plain; charset=utf-8", true},
		{"IMAGE/PNG", true},
		{"text/html", false},
		{"image/svg+xml", false},
		{"application/pdf", false},
		{"application/octet-stream", false},
		{"", false},
		{"not a type;;", false},
	}
	for _, tt := range tests {
		if got := InlineSafe(tt.ct); got != tt.want {
			t.Errorf("InlineSafe(%q) = %v, want %v", tt.ct, got, tt.want)
		}
	}
}

func TestSpan(t *testing.T) {
	tests := []struct {
		name         string
		size         int64
		opts         GetOpts
		wantOff, wan int64
		err          bool
	}{
		{"whole", 10, Whole, 0, 10, false},
		{"zero value reads nothing", 10, GetOpts{}, 0, 0, false},
		{"middle", 10, GetOpts{Offset: 3, Length: 4}, 3, 4, false},
		{"to end", 10, GetOpts{Offset: 7, Length: -1}, 7, 3, false},
		{"exact end", 10, GetOpts{Offset: 6, Length: 4}, 6, 4, false},
		{"offset at size", 10, GetOpts{Offset: 10, Length: -1}, 10, 0, false},
		{"empty object", 0, Whole, 0, 0, false},
		{"offset past size", 10, GetOpts{Offset: 11, Length: -1}, 0, 0, true},
		{"negative offset", 10, GetOpts{Offset: -1, Length: 1}, 0, 0, true},
		{"length past end", 10, GetOpts{Offset: 8, Length: 3}, 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			off, n, err := Span(tt.size, tt.opts)
			if tt.err {
				if !errors.Is(err, ErrInvalidRange) {
					t.Fatalf("Span = %v, want ErrInvalidRange", err)
				}
				return
			}
			if err != nil || off != tt.wantOff || n != tt.wan {
				t.Fatalf("Span = (%d, %d, %v), want (%d, %d, nil)", off, n, err, tt.wantOff, tt.wan)
			}
		})
	}
}

func TestCheckSignOpts(t *testing.T) {
	put := SignOpts{Method: http.MethodPut, TTL: MaxPutTTL, ContentType: "image/png", Size: MaxPutSize}
	tests := []struct {
		name string
		opts SignOpts
		ok   bool
	}{
		{"get max ttl", SignOpts{Method: http.MethodGet, TTL: MaxGetTTL}, true},
		{"put at limits", put, true},
		{"put empty object", SignOpts{Method: http.MethodPut, TTL: time.Minute, ContentType: "text/plain"}, true},
		{"get ttl over 7 days", SignOpts{Method: http.MethodGet, TTL: MaxGetTTL + time.Second}, false},
		{"get zero ttl", SignOpts{Method: http.MethodGet}, false},
		{"put ttl over 15 minutes", with(put, func(o *SignOpts) { o.TTL += time.Second }), false},
		{"put size over 5GiB", with(put, func(o *SignOpts) { o.Size++ }), false},
		{"put negative size", with(put, func(o *SignOpts) { o.Size = -1 }), false},
		{"put no content type", with(put, func(o *SignOpts) { o.ContentType = "" }), false},
		{"delete", SignOpts{Method: http.MethodDelete, TTL: time.Minute}, false},
		{"lower-case get", SignOpts{Method: "get", TTL: time.Minute}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckSignOpts(tt.opts)
			if (err == nil) != tt.ok {
				t.Fatalf("CheckSignOpts = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func with(o SignOpts, f func(*SignOpts)) SignOpts {
	f(&o)
	return o
}

func TestDownload(t *testing.T) {
	tests := []struct {
		name, ct, filename string
		attachment         bool
		wantCT, wantDisp   string
	}{
		{"inline type keeps its type", "image/png", "", false, "image/png", "inline"},
		{"inline type with a name", "text/plain; charset=utf-8", "a.txt", false, "text/plain; charset=utf-8", `inline; filename=a.txt`},
		{"inline type forced attachment", "image/png", "pic.png", true, "image/png", `attachment; filename=pic.png`},
		{"unsafe type downloads", "text/html", "report.html", false, "application/octet-stream", `attachment; filename=report.html`},
		{"unsafe type without a name", "image/svg+xml", "", false, "application/octet-stream", "attachment"},
		{"empty type downloads", "", "", false, "application/octet-stream", "attachment"},
		{"utf-8 name", "application/pdf", "报告.pdf", false, "application/octet-stream", `attachment; filename*=utf-8''%E6%8A%A5%E5%91%8A.pdf`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ct, disp := Download(tt.ct, tt.filename, tt.attachment)
			if ct != tt.wantCT || disp != tt.wantDisp {
				t.Fatalf("Download(%q, %q, %v) = %q, %q; want %q, %q", tt.ct, tt.filename, tt.attachment, ct, disp, tt.wantCT, tt.wantDisp)
			}
		})
	}
}
