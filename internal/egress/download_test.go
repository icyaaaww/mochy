package egress_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/egress"
	egressapp "github.com/mochyai/mochy/internal/egress/app"
	egressdata "github.com/mochyai/mochy/internal/egress/data"
	"github.com/mochyai/mochy/internal/egress/domain"
)

var (
	tinyPNG  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	tinyWEBP = []byte{'R', 'I', 'F', 'F', 0x10, 0, 0, 0, 'W', 'E', 'B', 'P', 'V', 'P', '8', ' '}
)

type scriptDownloadSender struct {
	fn   func(ctx context.Context, t egress.Target, r egress.Request) (*egress.Response, error)
	reqs []egress.Request
	tgts []egress.Target
}

func (s *scriptDownloadSender) Ready(context.Context, egress.Target) egress.Readiness {
	return egress.Readiness{OK: true}
}

func (s *scriptDownloadSender) Send(ctx context.Context, t egress.Target, r egress.Request) (*egress.Response, error) {
	s.tgts = append(s.tgts, t)
	s.reqs = append(s.reqs, r)
	return s.fn(ctx, t, r)
}

func seqOf(chunks ...[]byte) func(func([]byte, error) bool) {
	return func(yield func([]byte, error) bool) {
		for _, c := range chunks {
			if !yield(c, nil) {
				return
			}
		}
	}
}

func TestDownloadPublicImageFixedServerAndEmptyAuth(t *testing.T) {
	s := &scriptDownloadSender{
		fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
			return &egress.Response{Status: 200, Header: http.Header{}, Body: seqOf(tinyWEBP)}, nil
		},
	}
	data, mime, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn.example.com/gen/1.webp")
	if err != nil {
		t.Fatalf("DownloadPublicImage: %v", err)
	}
	if !bytes.Equal(data, tinyWEBP) || mime != "image/webp" {
		t.Fatalf("got %d bytes mime=%q", len(data), mime)
	}
	if len(s.reqs) != 1 || s.tgts[0].Location != egress.LocationServer {
		t.Fatalf("targets = %+v, want single LocationServer", s.tgts)
	}
	req := s.reqs[0]
	if !req.BlockPrivateNetworks || req.Auth != (egress.Auth{}) || req.Method != http.MethodGet {
		t.Fatalf("req = %+v, want GET BlockPrivateNetworks=true empty Auth", req)
	}
	if req.Header.Get("Authorization") != "" || req.Header.Get("X-Goog-Api-Key") != "" {
		t.Fatalf("unexpected auth headers: %v", req.Header)
	}
}

func TestDownloadPublicImageBlocksPrivateAndInvalidURLs(t *testing.T) {
	s := &scriptDownloadSender{
		fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
			t.Fatal("sender must not be called for blocked URL")
			return nil, nil
		},
	}
	for _, raw := range []string{
		"http://127.0.0.1/a.png",
		"https://[::1]/a.png",
		"http://localhost/a.png",
		"https://sub.localhost/a.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/a.png",
		"http://192.168.1.1/a.png",
		"http://100.64.0.1/a.png",
		"file:///etc/passwd",
		"ftp://cdn.example.com/a.png",
		"https://user:pass@cdn.example.com/a.png",
		"https://cdn.example.com/a.png#frag",
		"/relative.png",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, _, err := egress.DownloadPublicImage(t.Context(), s, raw); err == nil {
				t.Fatalf("expected error for %q", raw)
			}
		})
	}
}

func TestDownloadPublicImageBlocksLoopbackEvenWithOpenDirectSender(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(tinyPNG) // test handler write
	}))
	defer srv.Close()

	// Desktop/single-server DirectSender has BlockPrivateNetworks=false,
	// yet DownloadPublicImage must unconditionally block loopback.
	direct := egressapp.NewDirectSender(egressdata.New(), domain.NetPolicy{BlockPrivateNetworks: false})
	_, _, err := egress.DownloadPublicImage(t.Context(), direct, srv.URL+"/img.png")
	if err == nil {
		t.Fatal("expected private-network refusal against loopback test server")
	}
	var e *egress.Error
	if !errors.As(err, &e) || e.Reason != egress.ReasonPrivateNetwork {
		t.Fatalf("err = %v, want ReasonPrivateNetwork", err)
	}
}

func TestDownloadPublicImageRedirectsUpToFiveHops(t *testing.T) {
	for _, hops := range []int{1, 5, 6} {
		t.Run(fmt.Sprintf("hops=%d", hops), func(t *testing.T) {
			step := 0
			s := &scriptDownloadSender{
				fn: func(_ context.Context, _ egress.Target, r egress.Request) (*egress.Response, error) {
					if !r.BlockPrivateNetworks || r.Auth != (egress.Auth{}) {
						t.Fatalf("hop %d violated invariants: %+v", step, r)
					}
					if step < hops {
						step++
						loc := fmt.Sprintf("https://cdn%d.example.com/img.png", step)
						if step == 2 {
							loc = "/relative-hop.png"
						}
						return &egress.Response{
							Status: http.StatusFound,
							Header: http.Header{"Location": {loc}},
							Body:   seqOf([]byte("redirect")),
						}, nil
					}
					return &egress.Response{Status: 200, Header: http.Header{}, Body: seqOf(tinyPNG)}, nil
				},
			}
			data, mime, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn0.example.com/start.png")
			if hops <= egress.MaxPublicImageHops {
				if err != nil || !bytes.Equal(data, tinyPNG) || mime != "image/png" {
					t.Fatalf("hops=%d: got (%d, %q, %v)", hops, len(data), mime, err)
				}
				if len(s.reqs) != hops+1 {
					t.Fatalf("requests = %d, want %d", len(s.reqs), hops+1)
				}
				return
			}
			if !errors.Is(err, egress.ErrPublicImageTooManyRedirects) {
				t.Fatalf("hops=%d: err = %v, want ErrPublicImageTooManyRedirects", hops, err)
			}
		})
	}
}

func TestDownloadPublicImageBlocksRedirectToPrivateHost(t *testing.T) {
	s := &scriptDownloadSender{
		fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
			return &egress.Response{
				Status: http.StatusFound,
				Header: http.Header{"Location": {"http://169.254.169.254/latest/meta-data/"}},
			}, nil
		},
	}
	_, _, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn.example.com/start.png")
	var e *egress.Error
	if !errors.As(err, &e) || e.Reason != egress.ReasonPrivateNetwork {
		t.Fatalf("err = %v, want ReasonPrivateNetwork", err)
	}
	if len(s.reqs) != 1 {
		t.Fatalf("made %d requests, want 1", len(s.reqs))
	}
}

func TestDownloadPublicImageEnforcesStreamingSizeLimit(t *testing.T) {
	t.Run("content length header over limit", func(t *testing.T) {
		chunksPulled := 0
		s := &scriptDownloadSender{
			fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
				return &egress.Response{
					Status: 200,
					Header: http.Header{"Content-Length": {fmt.Sprintf("%d", egress.MaxPublicImageBytes+1)}},
					Body: func(yield func([]byte, error) bool) {
						for range 10 {
							chunksPulled++
							if !yield(tinyPNG, nil) {
								return
							}
						}
					},
				}, nil
			},
		}
		_, _, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn.example.com/huge.png")
		if !errors.Is(err, egress.ErrPublicImageTooLarge) || chunksPulled > 1 {
			t.Fatalf("err=%v chunksPulled=%d, want ErrPublicImageTooLarge without draining body", err, chunksPulled)
		}
	})

	t.Run("streaming chunks over limit stops early", func(t *testing.T) {
		chunksPulled := 0
		chunk := bytes.Repeat([]byte("A"), 1<<20) // 1 MiB
		s := &scriptDownloadSender{
			fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
				return &egress.Response{
					Status: 200,
					Header: http.Header{},
					Body: func(yield func([]byte, error) bool) {
						for range 32 {
							chunksPulled++
							c := chunk
							if chunksPulled == 1 {
								c = append(append([]byte(nil), tinyPNG...), chunk[len(tinyPNG):]...)
							}
							if !yield(c, nil) {
								return
							}
						}
					},
				}, nil
			},
		}
		_, _, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn.example.com/stream.png")
		if !errors.Is(err, egress.ErrPublicImageTooLarge) {
			t.Fatalf("err = %v, want ErrPublicImageTooLarge", err)
		}
		if chunksPulled != 17 {
			t.Fatalf("chunksPulled = %d, want 17 (stop immediately when crossing 16 MiB)", chunksPulled)
		}
	})
}

func TestDownloadPublicImageRejectsNonImageContent(t *testing.T) {
	s := &scriptDownloadSender{
		fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
			return &egress.Response{
				Status: 200,
				Header: http.Header{"Content-Type": {"image/png"}},
				Body:   seqOf([]byte("<html><body>403 Forbidden</body></html>")),
			}, nil
		},
	}
	_, _, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn.example.com/fake.png")
	if !errors.Is(err, egress.ErrPublicImageInvalidType) {
		t.Fatalf("err = %v, want ErrPublicImageInvalidType", err)
	}
}

func TestDownloadPublicImageAcceptsOnlyServerImageFormats(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
		mime string
	}{
		{"png", tinyPNG, "image/png"},
		{"jpeg", []byte("\xFF\xD8\xFF\xE0\x00\x10JFIF\x00"), "image/jpeg"},
		{"gif", []byte("GIF89a\x01\x00\x01\x00\x80\x00"), "image/gif"},
		{"webp", tinyWEBP, "image/webp"},
		{"avif", []byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00mif1"), ""},
		{"bmp", []byte("BM\x46\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &scriptDownloadSender{
				fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
					return &egress.Response{Status: 200, Header: http.Header{}, Body: seqOf(tc.body)}, nil
				},
			}
			data, mime, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn.example.com/gen/"+tc.name)
			if tc.mime == "" {
				if !errors.Is(err, egress.ErrPublicImageInvalidType) || data != nil {
					t.Fatalf("got (%d bytes, %q, %v), want ErrPublicImageInvalidType and no bytes", len(data), mime, err)
				}
				return
			}
			if err != nil || mime != tc.mime || !bytes.Equal(data, tc.body) {
				t.Fatalf("got (%d bytes, %q, %v), want the body as %s", len(data), mime, err, tc.mime)
			}
		})
	}
}

func TestDownloadPublicImageNon2xxStatus(t *testing.T) {
	s := &scriptDownloadSender{
		fn: func(_ context.Context, _ egress.Target, _ egress.Request) (*egress.Response, error) {
			return &egress.Response{Status: 502, Header: http.Header{}, Body: seqOf([]byte("bad gateway"))}, nil
		},
	}
	_, _, err := egress.DownloadPublicImage(t.Context(), s, "https://cdn.example.com/gone.png")
	var se *egress.PublicDownloadStatusError
	if !errors.As(err, &se) || se.Status != 502 {
		t.Fatalf("err = %v, want PublicDownloadStatusError(502)", err)
	}
}
