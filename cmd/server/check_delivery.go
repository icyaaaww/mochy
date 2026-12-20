package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/blob/s3"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/msg/redact"
)

const deliveryProbeTimeout = 10 * time.Second

func runCheckDelivery(ctx context.Context, cfg config, stdout, stderr io.Writer) int {
	client := &http.Client{
		Transport:     http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if err := checkDelivery(ctx, cfg, client, stdout); err != nil {
		fmt.Fprintln(stderr, "check-delivery:", redact.URLTokens(err.Error()))
		if errors.Is(err, domain.ErrInvalidConfig) || errors.Is(err, domain.ErrMissingConfig) {
			return 2
		}
		return 1
	}
	return 0
}

func checkDelivery(ctx context.Context, cfg config, client *http.Client, stdout io.Writer) error {
	probeCtx, cancel := context.WithTimeout(ctx, deliveryProbeTimeout)
	defer cancel()

	// Delivery check never starts sandboxes or touches the database.
	cfg.Raw.Sandbox = ""
	plan, err := domain.Plan(domain.BinaryServer, cfg.Raw)
	if err != nil {
		return err
	}
	if plan.Blob != domain.BlobS3 {
		return fmt.Errorf("%w: --check-delivery requires an s3:// blob store", domain.ErrInvalidConfig)
	}
	bstore, err := s3.New(probeCtx, s3.Config{URL: plan.Cfg.BlobURL, PresignEndpoint: plan.Cfg.PresignEndpoint, PresignPublicOrigin: plan.Cfg.PresignPublicOrigin})
	if err != nil {
		return fmt.Errorf("open blob store: %w", err)
	}
	edge := cfg.ModelEdge
	if edge.Mode != filesapp.ModelEdgeOff {
		if edge.Bucket == "" {
			edge.Bucket = bstore.Bucket()
		}
		if edge.KeyPrefix == "" {
			edge.KeyPrefix = bstore.Prefix()
		}
	}
	fcfg, err := filesapp.DeploymentConfig(plan.Cfg.MaxFileSize, plan.Cfg.PresignExpiry)
	if err == nil {
		fcfg, err = fcfg.WithModelURLs(cfg.BaseURL, cfg.ModelAttachmentKey)
	}
	if err == nil {
		fcfg, err = fcfg.WithModelEdge(edge)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", domain.ErrInvalidConfig, err)
	}
	if !bstore.Capabilities().PublicURLReachable && edge.Mode == filesapp.ModelEdgeOff {
		return fmt.Errorf("%w: neither public presigned URLs nor model edge delivery are enabled", domain.ErrInvalidConfig)
	}

	pngBytes, err := makeProbePNG()
	if err != nil {
		return fmt.Errorf("encode probe png: %w", err)
	}
	probeKey := filesdomain.ObjectKey("_delivery_probe", filesdomain.NewObjectID())
	cleaned := false
	defer func() {
		if !cleaned {
			cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer ccancel()
			if err := bstore.Delete(cctx, probeKey); err != nil {
				slog.Error("check-delivery: defer blob cleanup failed", "err", err)
			}
		}
	}()

	putSigned, err := bstore.SignedURL(probeCtx, probeKey, blob.SignOpts{
		Method: http.MethodPut, TTL: min(plan.Cfg.PresignExpiry, blob.MaxPutTTL),
		ContentType: "image/png", Size: int64(len(pngBytes)), SHA256: blob.SHA256(filesdomain.HashOf(pngBytes)),
	})
	if err != nil {
		return fmt.Errorf("presign probe PUT: %w", err)
	}
	p := deliveryProbe{ctx: probeCtx, client: client, origin: probeOrigin(cfg.SiteURL, cfg.BaseURL)}
	if err := p.checkCORSAndPut(putSigned, pngBytes); err != nil {
		return err
	}
	getSigned, err := bstore.SignedURL(probeCtx, probeKey, blob.SignOpts{
		Method: http.MethodGet, TTL: plan.Cfg.PresignExpiry, Filename: "delivery-probe.png",
	})
	if err != nil {
		return fmt.Errorf("step 3 (presign browser GET): %w", err)
	}
	if err := p.checkBrowserGet(getSigned.URL, pngBytes); err != nil {
		return fmt.Errorf("step 3 (browser GET/Range): %w", err)
	}

	var modelURL string
	step4Name, mode := "model_edge_skipped", "public_presign"
	if edge.Mode != filesapp.ModelEdgeOff {
		if modelURL, err = fcfg.SignModelEdgeProbe(probeKey, "image/png", "delivery-probe.png", time.Now()); err != nil {
			return fmt.Errorf("step 4 (SignModelEdgeProbe): %w", err)
		}
		if err := p.checkModelEdge(modelURL, pngBytes); err != nil {
			return fmt.Errorf("step 4 (model edge HEAD/GET): %w", err)
		}
		step4Name, mode = "model_edge_head_get", string(edge.Mode)
	}
	if err := bstore.Delete(probeCtx, probeKey); err != nil {
		return fmt.Errorf("step 5 (delete probe blob): %w", err)
	}
	cleaned = true
	if err := p.checkDeleted404(getSigned.URL, modelURL); err != nil {
		return fmt.Errorf("step 5 (post-delete 404): %w", err)
	}
	return json.NewEncoder(stdout).Encode(struct {
		OK    bool     `json:"ok"`
		Mode  string   `json:"mode"`
		Steps []string `json:"steps"`
	}{OK: true, Mode: mode, Steps: []string{"options_cors", "presigned_put", "browser_get_range", step4Name, "delete_and_404"}})
}

type deliveryProbe struct {
	ctx    context.Context
	client *http.Client
	origin string
}

func (p deliveryProbe) do(method, target string, hdr http.Header, payload []byte) (int, []byte, http.Header, error) {
	var bodyReader io.Reader
	if payload != nil {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(p.ctx, method, target, bodyReader)
	if err != nil {
		return 0, nil, nil, err
	}
	if payload != nil {
		req.ContentLength = int64(len(payload))
	}
	for k, vs := range hdr {
		req.Header[k] = append([]string(nil), vs...)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, resp.Header, err
}

func (p deliveryProbe) checkCORSAndPut(signed blob.Signed, body []byte) error {
	needed := nonSimpleHeaders(signed.Headers)
	optHdr := http.Header{"Origin": {p.origin}, "Access-Control-Request-Method": {http.MethodPut}}
	if len(needed) > 0 {
		optHdr.Set("Access-Control-Request-Headers", strings.Join(needed, ", "))
	}
	status, _, hdr, err := p.do(http.MethodOptions, signed.URL, optHdr, nil)
	if err != nil || (status != http.StatusOK && status != http.StatusNoContent) {
		return fmt.Errorf("step 1 (OPTIONS CORS): status=%d err=%v, want 200 or 204", status, err)
	}
	if err := checkAllowOrigin(hdr, p.origin); err != nil {
		return fmt.Errorf("step 1 (OPTIONS CORS): %w", err)
	}
	if acam := strings.ToUpper(hdr.Get("Access-Control-Allow-Methods")); !strings.Contains(acam, "PUT") && !strings.Contains(acam, "*") {
		return fmt.Errorf("step 1 (OPTIONS CORS): Access-Control-Allow-Methods = %q, missing PUT", hdr.Get("Access-Control-Allow-Methods"))
	}
	if err := checkAllowHeaders(hdr, needed); err != nil {
		return fmt.Errorf("step 1 (OPTIONS CORS): %w", err)
	}
	putHdr := signed.Headers.Clone()
	if putHdr == nil {
		putHdr = http.Header{}
	}
	putHdr.Set("Origin", p.origin)
	if status, _, hdr, err = p.do(http.MethodPut, signed.URL, putHdr, body); err != nil || status != http.StatusOK {
		return fmt.Errorf("step 2 (presigned PUT): status=%d err=%v, want 200", status, err)
	}
	if err := checkAllowOrigin(hdr, p.origin); err != nil {
		return fmt.Errorf("step 2 (presigned PUT): %w", err)
	}
	return nil
}

func (p deliveryProbe) checkBrowserGet(target string, want []byte) error {
	status, got, hdr, err := p.do(http.MethodGet, target, http.Header{"Origin": {p.origin}}, nil)
	if err != nil || status != http.StatusOK || !bytes.Equal(got, want) {
		return fmt.Errorf("full GET status=%d len=%d err=%v, want 200 len=%d", status, len(got), err, len(want))
	}
	if err := checkAllowOrigin(hdr, p.origin); err != nil {
		return fmt.Errorf("full GET: %w", err)
	}
	status, partial, _, err := p.do(http.MethodGet, target, http.Header{"Origin": {p.origin}, "Range": {"bytes=0-15"}}, nil)
	if err != nil || status != http.StatusPartialContent || !bytes.Equal(partial, want[:16]) {
		return fmt.Errorf("range 0-15 status=%d len=%d err=%v, want 206 len=16", status, len(partial), err)
	}
	oob := fmt.Sprintf("bytes=%d-", len(want))
	if status, _, _, err = p.do(http.MethodGet, target, http.Header{"Origin": {p.origin}, "Range": {oob}}, nil); err != nil || status != http.StatusRequestedRangeNotSatisfiable {
		return fmt.Errorf("range %s status=%d err=%v, want 416", oob, status, err)
	}
	return nil
}

func (p deliveryProbe) checkModelEdge(target string, want []byte) error {
	status, body, hdr, err := p.do(http.MethodHead, target, nil, nil)
	if err != nil || (status >= 300 && status < 400) || status != http.StatusOK || len(body) != 0 {
		if status >= 300 && status < 400 {
			return fmt.Errorf("HEAD returned redirect status %d (redirects refused)", status)
		}
		return fmt.Errorf("HEAD status=%d body=%d err=%v, want 200 len=0", status, len(body), err)
	}
	if mt, _, err := mime.ParseMediaType(hdr.Get("Content-Type")); err != nil || mt != "image/png" {
		return fmt.Errorf("HEAD Content-Type=%q, want image/png", hdr.Get("Content-Type"))
	}
	if gotLen, wantLen := hdr.Get("Content-Length"), strconv.Itoa(len(want)); gotLen != wantLen {
		return fmt.Errorf("HEAD Content-Length=%q, want %s", gotLen, wantLen)
	}
	if csp := hdr.Get("Content-Security-Policy"); !strings.Contains(strings.ToLower(csp), "sandbox") {
		return fmt.Errorf("HEAD Content-Security-Policy=%q, must contain sandbox", csp)
	}
	status, got, _, err := p.do(http.MethodGet, target, nil, nil)
	if status >= 300 && status < 400 {
		return fmt.Errorf("GET returned redirect status %d (redirects refused)", status)
	}
	if err != nil || status != http.StatusOK || !bytes.Equal(got, want) {
		return fmt.Errorf("GET status=%d len=%d err=%v, want 200 len=%d", status, len(got), err, len(want))
	}
	return nil
}

func (p deliveryProbe) checkDeleted404(browserGetURL, modelURL string) error {
	if status, _, _, err := p.do(http.MethodGet, browserGetURL, nil, nil); err != nil || status != http.StatusNotFound {
		return fmt.Errorf("browser GET after delete status=%d err=%v, want 404", status, err)
	}
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		if modelURL == "" {
			break
		}
		if status, _, _, err := p.do(method, modelURL, nil, nil); err != nil || status != http.StatusNotFound {
			return fmt.Errorf("edge %s after delete status=%d err=%v, want 404", method, status, err)
		}
	}
	return nil
}

func makeProbePNG() ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.SetRGBA(0, 0, color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff})
	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	return buf.Bytes(), err
}

func probeOrigin(siteURL, baseURL string) string {
	for _, raw := range []string{siteURL, baseURL} {
		if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
			return u.Scheme + "://" + u.Host
		}
	}
	return "https://example.com"
}

func checkAllowOrigin(hdr http.Header, origin string) error {
	if acao := strings.TrimSpace(hdr.Get("Access-Control-Allow-Origin")); acao != "*" && !strings.EqualFold(acao, origin) {
		return fmt.Errorf("Access-Control-Allow-Origin = %q, want %q or *", acao, origin)
	}
	return nil
}

func checkAllowHeaders(hdr http.Header, needed []string) error {
	allowed := map[string]bool{}
	for _, raw := range hdr.Values("Access-Control-Allow-Headers") {
		for _, tok := range strings.Split(raw, ",") {
			if t := strings.ToLower(strings.TrimSpace(tok)); t != "" {
				allowed[t] = true
			}
		}
	}
	for _, h := range needed {
		if !allowed["*"] && !allowed[h] {
			return fmt.Errorf("Access-Control-Allow-Headers = %q, missing %q", hdr.Get("Access-Control-Allow-Headers"), h)
		}
	}
	return nil
}

func nonSimpleHeaders(h http.Header) []string {
	var out []string
	for k, vs := range h {
		lk := strings.ToLower(k)
		if lk == "accept" || lk == "accept-language" || lk == "content-language" {
			continue
		}
		if lk == "content-type" && len(vs) > 0 {
			if mt, _, err := mime.ParseMediaType(vs[0]); err == nil && (mt == "application/x-www-form-urlencoded" || mt == "multipart/form-data" || mt == "text/plain") {
				continue
			}
		}
		out = append(out, lk)
	}
	slices.Sort(out)
	return out
}
