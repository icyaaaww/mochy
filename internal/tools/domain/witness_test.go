package domain

import (
	"errors"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/tool"
)

func TestWitness(t *testing.T) {
	full := tool.FileState{World: "w", Path: "/f", Version: "v1"}
	newer := tool.FileState{World: "w", Path: "/f", Version: "v2"}
	other := tool.FileState{World: "w2", Path: "/f", Version: "vx"}
	truncated := tool.FileState{World: "w", Path: "/f", Version: "v3", Truncated: true}
	invalid := tool.FileState{World: "w", Path: "/f", Invalid: true}
	notice := tool.FileNotice{World: "w", Path: "/f", Baseline: "v0", Version: "v1", Text: "changed"}
	tests := []struct {
		name    string
		files   *tool.FileContext
		path    string
		want    string
		wantErr error
	}{
		{"no context", nil, "/f", "", ErrNotRead},
		{"no state", &tool.FileContext{}, "/f", "", ErrNotRead},
		// Port of the decision in TestFileSemanticsNotificationsReachModelWithoutAuthorizingWrite.
		{"notice only", &tool.FileContext{Notices: []tool.FileNotice{notice}}, "/f", "", ErrNotRead},
		{"other world", &tool.FileContext{States: []tool.FileState{other}}, "/f", "", ErrNotRead},
		{"full read", &tool.FileContext{States: []tool.FileState{full}}, "/f", "v1", nil},
		{"path normalised", &tool.FileContext{States: []tool.FileState{full}}, "/x/../f", "v1", nil},
		{"newest wins", &tool.FileContext{States: []tool.FileState{full, newer}}, "/f", "v2", nil},
		{"truncated read", &tool.FileContext{States: []tool.FileState{truncated}}, "/f", "", ErrTruncatedRead},
		{"truncated after full", &tool.FileContext{States: []tool.FileState{full, truncated}}, "/f", "", ErrTruncatedRead},
		{"invalid blocks older read", &tool.FileContext{States: []tool.FileState{full, invalid}}, "/f", "", ErrNotRead},
		{"read after invalid", &tool.FileContext{States: []tool.FileState{invalid, newer}}, "/f", "v2", nil},
		{"drive path case", &tool.FileContext{States: []tool.FileState{{World: "w", Path: "C:/a/b", Version: "d"}}}, `c:\a\b`, "d", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Witness(tt.files, "w", tt.path)
			if !errors.Is(err, tt.wantErr) || (err == nil) != (tt.wantErr == nil) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if got.Version != tt.want {
				t.Fatalf("version = %q, want %q", got.Version, tt.want)
			}
		})
	}
}

// Pure form of TestFileReadWitnessCombinesParallelReads and
// TestFileReadWitnessRestoresParallelCompletionOrder: two parallel range
// reads of the same file both authorise edits, whatever order they
// completed in, because results are collected in call order.
func TestWitnessParallelReads(t *testing.T) {
	r1 := &tool.FileState{World: "w", Path: "/f", Version: "v", ReadLimit: 1}
	r2 := &tool.FileState{World: "w", Path: "/f", Version: "v", ReadOffset: 3, ReadLimit: 1}
	files := tool.Collect([]tool.FileResult{{CallID: "read-1", State: r1}, {CallID: "read-2", State: r2}})
	got, err := Witness(files, "w", "/f")
	if err != nil || got.Version != "v" || got.Source != "read-2" {
		t.Fatalf("witness = %+v, %v", got, err)
	}
	if !files.Visible["read-1"] || !files.Visible["read-2"] {
		t.Fatalf("visible = %v", files.Visible)
	}
}

func TestWitnessText(t *testing.T) {
	const notRead = "Not executed: file has not been read yet. Read it first before writing to it"
	if !strings.HasPrefix(ErrNotRead.Error(), notRead) || !strings.Contains(ErrNotRead.Error(), "context compaction") {
		t.Fatalf("ErrNotRead = %q", ErrNotRead)
	}
	if s := ErrTruncatedRead.Error(); !strings.HasPrefix(s, "Not executed:") || len(s) > 160 || strings.Contains(s, "compaction") {
		t.Fatalf("ErrTruncatedRead = %q", s)
	}
	nc := &NotConfirmedError{Path: "/f", Err: errors.New("eof")}
	if got := nc.Error(); !strings.HasPrefix(got, "Write not confirmed for /f; use Read to verify before retrying") ||
		!errors.Is(nc, ErrNotConfirmed) {
		t.Fatalf("not confirmed = %q", got)
	}
	if got := (&NotConfirmedError{Create: true, Path: "/f"}).Error(); got != "Create not confirmed for /f; use Read to verify before retrying" {
		t.Fatalf("create not confirmed = %q", got)
	}
	if !strings.HasPrefix(ErrModifiedSinceRead.Error(), "Not executed: File has been modified since read") {
		t.Fatalf("ErrModifiedSinceRead = %q", ErrModifiedSinceRead)
	}
	if got := NoChangesText("/f"); got != "No changes: /f already has the requested content." {
		t.Fatalf("no changes = %q", got)
	}
}

func TestRepeatRead(t *testing.T) {
	read := tool.FileState{World: "w", Path: "/f", Version: "v"}
	if !RepeatRead(read, 0, 0, "v") || RepeatRead(read, 0, 0, "v2") || RepeatRead(read, 1, 0, "v") {
		t.Fatal("repeat read rule")
	}
	read.Truncated = true
	if RepeatRead(read, 0, 0, "v") {
		t.Fatal("a truncated read is never repeated")
	}
}

func TestWriteWitnessAndEditWitness(t *testing.T) {
	full := tool.FileState{World: "w", Path: "/f", Version: "v1"}
	newer := tool.FileState{World: "w", Path: "/f", Version: "v2"}
	other := tool.FileState{World: "w2", Path: "/f", Version: "vx"}
	truncated := tool.FileState{World: "w", Path: "/f", Version: "v3", Truncated: true}
	invalid := tool.FileState{World: "w", Path: "/f", Invalid: true}
	notice := tool.FileNotice{World: "w", Path: "/f", Baseline: "v0", Version: "v1", Text: "changed"}

	tests := []struct {
		name     string
		files    *tool.FileContext
		path     string
		writeOK  bool
		writeVer string
		writeErr error
		editOK   bool
		editVer  string
		editErr  error
	}{
		{"no context", nil, "/f", false, "", nil, false, "", nil},
		{"no state", &tool.FileContext{}, "/f", false, "", nil, false, "", nil},
		{"notice only", &tool.FileContext{Notices: []tool.FileNotice{notice}}, "/f", false, "", nil, false, "", nil},
		{"other world", &tool.FileContext{States: []tool.FileState{other}}, "/f", false, "", nil, false, "", nil},
		{"full read", &tool.FileContext{States: []tool.FileState{full}}, "/f", true, "v1", nil, true, "v1", nil},
		{"path normalised", &tool.FileContext{States: []tool.FileState{full}}, "/x/../f", true, "v1", nil, true, "v1", nil},
		{"newest wins", &tool.FileContext{States: []tool.FileState{full, newer}}, "/f", true, "v2", nil, true, "v2", nil},
		{"truncated read", &tool.FileContext{States: []tool.FileState{truncated}}, "/f", false, "", ErrTruncatedRead, true, "v3", nil},
		{"truncated after full", &tool.FileContext{States: []tool.FileState{full, truncated}}, "/f", false, "", ErrTruncatedRead, true, "v3", nil},
		{"invalid blocks older read", &tool.FileContext{States: []tool.FileState{full, invalid}}, "/f", false, "", ErrNotRead, false, "", ErrNotRead},
		{"read after invalid", &tool.FileContext{States: []tool.FileState{invalid, newer}}, "/f", true, "v2", nil, true, "v2", nil},
		{"drive path case", &tool.FileContext{States: []tool.FileState{{World: "w", Path: "C:/a/b", Version: "d"}}}, `c:\a\b`, true, "d", nil, true, "d", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ws, wok, werr := WriteWitness(tt.files, "w", tt.path)
			if !errors.Is(werr, tt.writeErr) || (werr == nil) != (tt.writeErr == nil) || wok != tt.writeOK || ws.Version != tt.writeVer {
				t.Fatalf("WriteWitness = (%+v, %v, %v), want (ver=%q, ok=%v, err=%v)", ws, wok, werr, tt.writeVer, tt.writeOK, tt.writeErr)
			}
			es, eok, eerr := EditWitness(tt.files, "w", tt.path)
			if !errors.Is(eerr, tt.editErr) || (eerr == nil) != (tt.editErr == nil) || eok != tt.editOK || es.Version != tt.editVer {
				t.Fatalf("EditWitness = (%+v, %v, %v), want (ver=%q, ok=%v, err=%v)", es, eok, eerr, tt.editVer, tt.editOK, tt.editErr)
			}
		})
	}
}
