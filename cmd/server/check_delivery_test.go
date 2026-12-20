package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/blob/blobtest/s3server"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

type fakeEdgeObject struct {
	data        []byte
	contentType string
	sha256Hex   string
}

type fakeDeliveryBackend struct {
	mu           sync.Mutex
	objects      map[string]fakeEdgeObject
	edgeSecret   string
	edgeKid      string
	edgeHost     string
	bucket       string
	redirectHead bool
	omitCSP      bool
	omitACAH     bool
	omitPutACAO  bool
	corsCalls    int
	putCalls     int
	s3HeadCalls  int
	modelHead    int
	modelGet     int
	deleteCalls  int
}

func (b *fakeDeliveryBackend) serveS3(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/")
	origin := r.Header.Get("Origin")
	b.mu.Lock()
	omitACAH := b.omitACAH
	omitPutACAO := b.omitPutACAO
	b.mu.Unlock()

	switch r.Method {
	case http.MethodOptions:
		b.mu.Lock()
		b.corsCalls++
		b.mu.Unlock()
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, HEAD, OPTIONS")
		if !omitACAH {
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Amz-Checksum-Sha256, X-Amz-Meta-Sha256")
		} else {
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodPut:
		data, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		sum := sha256.Sum256(data)
		b.mu.Lock()
		b.putCalls++
		b.objects[key] = fakeEdgeObject{
			data:        data,
			contentType: r.Header.Get("Content-Type"),
			sha256Hex:   hex.EncodeToString(sum[:]),
		}
		b.mu.Unlock()
		if origin != "" && !omitPutACAO {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodHead, http.MethodGet:
		if r.Method == http.MethodHead && r.URL.Query().Get("X-Amz-Signature") != "" {
			b.mu.Lock()
			b.s3HeadCalls++
			b.mu.Unlock()
		}
		b.mu.Lock()
		obj, ok := b.objects[key]
		b.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		ct := r.URL.Query().Get("response-content-type")
		if ct == "" {
			ct = obj.contentType
		}
		if disp := r.URL.Query().Get("response-content-disposition"); disp != "" {
			w.Header().Set("Content-Disposition", disp)
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("X-Amz-Meta-Sha256", obj.sha256Hex)
		w.Header().Set("Accept-Ranges", "bytes")
		if rng := r.Header.Get("Range"); rng != "" && r.Method == http.MethodGet {
			start, end, ok := parseSimpleByteRange(rng, len(obj.data))
			if !ok {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(obj.data)))
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			slice := obj.data[start : end+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(obj.data)))
			w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(slice) // test fake response
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(obj.data) // test fake response
		}
	case http.MethodDelete:
		b.mu.Lock()
		b.deleteCalls++
		delete(b.objects, key)
		b.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (b *fakeDeliveryBackend) serveEdge(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/model" {
		b.serveS3(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	b.mu.Lock()
	if r.Method == http.MethodHead {
		b.modelHead++
	} else {
		b.modelGet++
	}
	redirect := b.redirectHead
	omitCSP := b.omitCSP
	b.mu.Unlock()

	if redirect {
		w.Header().Set("Location", "https://other.example.com/nope")
		w.WriteHeader(http.StatusFound)
		return
	}
	body, sig, ok := strings.Cut(r.URL.Query().Get("token"), ".")
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	mac := hmac.New(sha256.New, []byte(b.edgeSecret))
	mac.Write([]byte("mochy-edge-model-v1\x00" + body))
	wantSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(wantSig)) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	parts := strings.Split(string(raw), "\x00")
	if len(parts) != 7 || parts[0] != "v1" || parts[1] != b.edgeKid || parts[2] != b.edgeHost || parts[3] != b.bucket {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	fullKey, ct, disp := parts[4], parts[5], parts[6]

	b.mu.Lock()
	obj, exists := b.objects[b.bucket+"/"+fullKey]
	b.mu.Unlock()
	if !exists {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", disp)
	w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if !omitCSP {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(obj.data) // test fake response
	}
}

func parseSimpleByteRange(hdr string, size int) (start, end int, ok bool) {
	spec, has := strings.CutPrefix(hdr, "bytes=")
	if !has {
		return 0, 0, false
	}
	lo, hi, hasDash := strings.Cut(spec, "-")
	if !hasDash || lo == "" {
		return 0, 0, false
	}
	s, err := strconv.Atoi(lo)
	if err != nil || s < 0 || s >= size {
		return 0, 0, false
	}
	if hi == "" {
		return s, size - 1, true
	}
	e, err := strconv.Atoi(hi)
	if err != nil || e < s {
		return 0, 0, false
	}
	if e >= size {
		e = size - 1
	}
	return s, e, true
}

func newEdgeRoutingClient(ts *httptest.Server, host string) *http.Client {
	tr := ts.Client().Transport.(*http.Transport).Clone()
	addr := ts.Listener.Addr().String()
	dialer := &net.Dialer{}
	tr.DialContext = func(ctx context.Context, network, target string) (net.Conn, error) {
		if target == host+":443" {
			return dialer.DialContext(ctx, network, addr)
		}
		return dialer.DialContext(ctx, network, target)
	}
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func TestCheckDeliveryEndToEnd(t *testing.T) {
	s3server.Isolate(t)

	const (
		edgeHost   = "oss.example.com"
		edgeOrigin = "https://" + edgeHost
		bucket     = "probe-bucket"
		prefix     = "env/prod/"
		kid        = "k1"
		secret     = "0123456789abcdef0123456789abcdef"
	)

	backend := &fakeDeliveryBackend{
		objects:    map[string]fakeEdgeObject{},
		edgeSecret: secret,
		edgeKid:    kid,
		edgeHost:   edgeHost,
		bucket:     bucket,
	}
	s3HTTP := httptest.NewServer(http.HandlerFunc(backend.serveS3))
	defer s3HTTP.Close()
	edgeTLS := httptest.NewTLSServer(http.HandlerFunc(backend.serveEdge))
	defer edgeTLS.Close()

	dir := t.TempDir()
	blobURL := "s3://" + bucket + "?use_path_style=true&prefix=" + url.QueryEscape(prefix) + "&endpoint=" + url.QueryEscape(s3HTTP.URL)
	cfg := config{
		StateDir: dir,
		SiteURL:  "https://app.example.com",
		BaseURL:  "https://app.example.com",
		ModelEdge: filesapp.ModelEdgeConfig{
			Mode:   filesapp.ModelEdgeHMAC,
			Origin: edgeOrigin,
			KeyID:  kid,
			Secret: kernel.NewSecret(secret),
		},
		Raw: domain.RawConfig{
			Form:                domain.FormSingle,
			DSN:                 "sqlite:" + filepath.Join(dir, "unused-db"),
			BlobURL:             blobURL,
			PresignPublicOrigin: edgeOrigin,
			Listen:              DefaultListen,
			Timings:             domain.DefaultTimings(),
		},
	}

	client := newEdgeRoutingClient(edgeTLS, edgeHost)
	var out bytes.Buffer
	if err := checkDelivery(t.Context(), cfg, client, &out); err != nil {
		t.Fatalf("checkDelivery L3-B failed: %v", err)
	}

	var rep struct {
		OK    bool     `json:"ok"`
		Mode  string   `json:"mode"`
		Steps []string `json:"steps"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("decode checkDelivery output %q: %v", out.String(), err)
	}
	if !rep.OK || rep.Mode != "hmac" || len(rep.Steps) != 5 || rep.Steps[3] != "model_edge_head_get" {
		t.Fatalf("unexpected L3-B report: %+v", rep)
	}

	backend.mu.Lock()
	remaining := len(backend.objects)
	corsCalls := backend.corsCalls
	putCalls := backend.putCalls
	modelHead := backend.modelHead
	modelGet := backend.modelGet
	deleteCalls := backend.deleteCalls
	backend.mu.Unlock()
	if remaining != 0 || corsCalls != 1 || putCalls != 1 || modelHead != 2 || modelGet != 2 || deleteCalls != 1 {
		t.Fatalf("L3-B counters = remaining:%d cors:%d put:%d head:%d get:%d del:%d",
			remaining, corsCalls, putCalls, modelHead, modelGet, deleteCalls)
	}

	// L2 mode (edge off): skips Step 4 (never sends HEAD to GET-signed S3 URL) and records model_edge_skipped.
	l2Cfg := cfg
	l2Cfg.ModelEdge = filesapp.ModelEdgeConfig{}
	var l2Out bytes.Buffer
	if err := checkDelivery(t.Context(), l2Cfg, client, &l2Out); err != nil {
		t.Fatalf("checkDelivery L2 failed: %v", err)
	}
	var l2Rep struct {
		OK    bool     `json:"ok"`
		Mode  string   `json:"mode"`
		Steps []string `json:"steps"`
	}
	if err := json.Unmarshal(l2Out.Bytes(), &l2Rep); err != nil {
		t.Fatal(err)
	}
	if !l2Rep.OK || l2Rep.Mode != "public_presign" || len(l2Rep.Steps) != 5 || l2Rep.Steps[3] != "model_edge_skipped" {
		t.Fatalf("unexpected L2 report: %+v", l2Rep)
	}
	backend.mu.Lock()
	s3HeadCalls := backend.s3HeadCalls
	backend.mu.Unlock()
	if s3HeadCalls != 0 {
		t.Fatalf("L2 mode sent %d HEAD requests to GET-signed S3 URL, want 0", s3HeadCalls)
	}

	// Missing required Access-Control-Allow-Headers fails Step 1.
	backend.mu.Lock()
	backend.omitACAH = true
	backend.mu.Unlock()
	if err := checkDelivery(t.Context(), cfg, client, io.Discard); err == nil || !strings.Contains(err.Error(), "Access-Control-Allow-Headers") {
		t.Fatalf("missing ACAH: err = %v, want Access-Control-Allow-Headers error", err)
	}
	backend.mu.Lock()
	backend.omitACAH = false
	backend.omitPutACAO = true
	backend.mu.Unlock()

	// Missing ACAO on PUT fails Step 2 AND defer cleanup still removes the uploaded blob.
	if err := checkDelivery(t.Context(), cfg, client, io.Discard); err == nil || !strings.Contains(err.Error(), "Access-Control-Allow-Origin") {
		t.Fatalf("missing PUT ACAO: err = %v, want Access-Control-Allow-Origin error", err)
	}
	backend.mu.Lock()
	remAfterPut := len(backend.objects)
	backend.omitPutACAO = false
	backend.redirectHead = true
	backend.mu.Unlock()
	if remAfterPut != 0 {
		t.Fatalf("defer cleanup left %d objects after PUT ACAO failure", remAfterPut)
	}

	// Redirect on model URL is refused AND defer cleanup removes the probe blob.
	if err := checkDelivery(t.Context(), cfg, client, io.Discard); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect on model URL: err = %v, want redirect failure", err)
	}
	backend.mu.Lock()
	remAfterRedirect := len(backend.objects)
	backend.redirectHead = false
	backend.omitCSP = true
	backend.mu.Unlock()
	if remAfterRedirect != 0 {
		t.Fatalf("defer cleanup left %d probe objects after redirect failure", remAfterRedirect)
	}

	// Missing sandbox CSP is refused AND defer cleanup runs.
	if err := checkDelivery(t.Context(), cfg, client, io.Discard); err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Fatalf("missing sandbox CSP: err = %v, want sandbox failure", err)
	}
	backend.mu.Lock()
	remAfterCSP := len(backend.objects)
	backend.mu.Unlock()
	if remAfterCSP != 0 {
		t.Fatalf("defer cleanup left %d probe objects after CSP failure", remAfterCSP)
	}

	// Non-S3 blob store is rejected with ErrInvalidConfig.
	localCfg := cfg
	localCfg.Raw.BlobURL = ""
	localCfg.Raw.PresignPublicOrigin = ""
	localCfg.Raw.BlobDir = filepath.Join(dir, "blob")
	if err := checkDelivery(t.Context(), localCfg, client, io.Discard); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Fatalf("localfs checkDelivery = %v, want ErrInvalidConfig", err)
	}
}
