package app

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ModelEdgeMode selects how direct edge model attachment URLs are signed.
type ModelEdgeMode string

const (
	ModelEdgeOff           ModelEdgeMode = ""
	ModelEdgeHMAC          ModelEdgeMode = "hmac"
	ModelEdgeCloudFrontRSA ModelEdgeMode = "cloudfront_rsa"
)

const (
	defaultEdgeTimeBucket = 7 * 24 * time.Hour
	minEdgeTimeBucket     = 2 * time.Hour
	edgeRSABits           = 2048
)

var (
	validEdgeKeyID   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	safeMediaSubtype = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]{0,63}$`)
	cfBase64Replacer = strings.NewReplacer("+", "-", "=", "_", "/", "~")
)

// ModelEdgeConfig configures stateless direct edge delivery of immutable
// attachment objects.
type ModelEdgeConfig struct {
	Mode       ModelEdgeMode
	Origin     string
	Bucket     string
	KeyPrefix  string
	KeyID      string
	Secret     kernel.Secret
	TimeBucket time.Duration
}

type modelEdge struct {
	mode       ModelEdgeMode
	originBase string
	originHost string
	bucket     string
	keyPrefix  string
	keyID      string
	hmacSecret kernel.Secret
	rsaKey     *rsa.PrivateKey
	timeBucket time.Duration
}

// ModelContentType restricts model-facing attachment responses to passive
// media types so uploader-controlled active documents never execute as
// same-origin content, even as subresources.
func ModelContentType(raw string) string {
	mt, _, err := mime.ParseMediaType(raw)
	if err == nil {
		if _, image := domain.ImageMediaType(mt); image || mt == "application/pdf" || mt == "text/plain" {
			return mt
		}
		if sub, ok := strings.CutPrefix(mt, "audio/"); ok && safeMediaSubtype.MatchString(sub) {
			return mt
		}
		if sub, ok := strings.CutPrefix(mt, "video/"); ok && safeMediaSubtype.MatchString(sub) {
			return mt
		}
	}
	return "application/octet-stream"
}

// ModelContentDisposition builds a safe attachment Content-Disposition header
// value using domain.CleanName, falling back to bare "attachment".
func ModelContentDisposition(name string) string {
	if clean := domain.CleanName(name); clean != "" {
		return `attachment; filename="` + clean + `"`
	}
	return "attachment"
}

// WithModelEdge validates and attaches direct edge signing configuration to c.
// An empty Mode disables edge delivery.
func (c Config) WithModelEdge(edge ModelEdgeConfig) (Config, error) {
	if edge.Mode == ModelEdgeOff {
		c.edge = modelEdge{}
		return c, nil
	}
	if edge.Mode != ModelEdgeHMAC && edge.Mode != ModelEdgeCloudFrontRSA {
		return Config{}, fmt.Errorf("files: unsupported model edge mode %q", edge.Mode)
	}
	u, err := url.Parse(edge.Origin)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ContainsAny(edge.Origin, "?#") ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || !publicHost(u.Hostname()) {
		return Config{}, errors.New("files: model edge requires a public HTTPS origin URL without credentials, path, query or fragment")
	}
	if !validEdgeKeyID.MatchString(edge.KeyID) {
		return Config{}, errors.New("files: model edge key ID must match ^[A-Za-z0-9._-]{1,64}$")
	}
	if edge.KeyPrefix != "" {
		if strings.HasPrefix(edge.KeyPrefix, "/") || !strings.HasSuffix(edge.KeyPrefix, "/") ||
			!domain.SafeKey(strings.TrimSuffix(edge.KeyPrefix, "/")) {
			return Config{}, errors.New("files: model edge key prefix must be a relative safe prefix ending with '/'")
		}
	}
	parsed := modelEdge{
		mode:       edge.Mode,
		originBase: strings.TrimRight(edge.Origin, "/"),
		originHost: strings.ToLower(u.Host),
		keyPrefix:  edge.KeyPrefix,
		keyID:      edge.KeyID,
	}
	switch edge.Mode {
	case ModelEdgeHMAC:
		if edge.Bucket == "" || strings.ContainsAny(edge.Bucket, "/\x00") {
			return Config{}, errors.New("files: model edge HMAC mode requires a non-empty bucket without '/' or NUL")
		}
		if len(strings.TrimSpace(edge.Secret.Reveal())) < sha256.Size {
			return Config{}, errors.New("files: model edge HMAC secret must be at least 32 bytes")
		}
		parsed.bucket = edge.Bucket
		parsed.hmacSecret = edge.Secret
	case ModelEdgeCloudFrontRSA:
		priv, err := parseEdgeRSAPrivateKey(edge.Secret.Reveal())
		if err != nil {
			return Config{}, err
		}
		tb := edge.TimeBucket
		if tb == 0 {
			tb = defaultEdgeTimeBucket
		}
		if tb < minEdgeTimeBucket {
			return Config{}, fmt.Errorf("files: model edge time bucket %v must be at least %v", tb, minEdgeTimeBucket)
		}
		parsed.rsaKey = priv
		parsed.timeBucket = tb
	}
	c.edge = parsed
	return c, nil
}

// SignModelEdgeProbe signs a synthetic probe object key using c's validated
// edge configuration and safe header rules, without requiring a database row.
func (c Config) SignModelEdgeProbe(key, contentType, name string, now time.Time) (string, error) {
	return c.edge.sign(key, ModelContentType(contentType), ModelContentDisposition(name), now)
}

func parseEdgeRSAPrivateKey(raw string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(raw)))
	if block == nil {
		return nil, errors.New("files: model edge RSA private key must be PEM-encoded")
	}
	var priv *rsa.PrivateKey
	switch block.Type {
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("files: parse PKCS#1 RSA private key: %w", err)
		}
		priv = k
	case "PRIVATE KEY":
		anyKey, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("files: parse PKCS#8 private key: %w", err)
		}
		k, ok := anyKey.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("files: model edge PKCS#8 private key must be RSA")
		}
		priv = k
	default:
		return nil, fmt.Errorf("files: unsupported PEM block type %q for edge RSA private key", block.Type)
	}
	if priv.N.BitLen() != edgeRSABits {
		return nil, fmt.Errorf("files: model edge RSA private key is %d bits, want %d", priv.N.BitLen(), edgeRSABits)
	}
	return priv, nil
}

func (e modelEdge) fullKey(key string) string {
	return e.keyPrefix + key
}

func (e modelEdge) sign(key, contentType, disposition string, now time.Time) (string, error) {
	switch e.mode {
	case ModelEdgeHMAC:
		return e.signHMAC(key, contentType, disposition)
	case ModelEdgeCloudFrontRSA:
		return e.signRSA(key, contentType, disposition, now)
	default:
		return "", errors.New("files: model edge signing is not configured")
	}
}

func (e modelEdge) signHMAC(key, contentType, disposition string) (string, error) {
	fullKey := e.fullKey(key)
	parts := []string{"v1", e.keyID, e.originHost, e.bucket, fullKey, contentType, disposition}
	for _, p := range parts {
		if strings.ContainsRune(p, 0) {
			return "", errors.New("files: model edge HMAC payload contains NUL byte")
		}
	}
	payload := strings.Join(parts, "\x00")
	body := base64.RawURLEncoding.EncodeToString([]byte(payload))
	h := hmac.New(sha256.New, []byte(e.hmacSecret.Reveal()))
	h.Write([]byte("mochy-edge-model-v1\x00" + body))
	sig := base64.RawURLEncoding.EncodeToString(h.Sum(nil))
	return e.originBase + "/model?token=" + body + "." + sig, nil
}

type cannedPolicy struct {
	Statement []cannedStatement `json:"Statement"`
}

type cannedStatement struct {
	Resource  string          `json:"Resource"`
	Condition cannedCondition `json:"Condition"`
}

type cannedCondition struct {
	DateLessThan cannedEpoch `json:"DateLessThan"`
}

type cannedEpoch struct {
	EpochTime int64 `json:"AWS:EpochTime"`
}

func (e modelEdge) signRSA(key, contentType, disposition string, now time.Time) (string, error) {
	fullKey := e.fullKey(key)
	resourceURL := e.originBase + "/" + escapePathSegments(fullKey) +
		"?response-content-disposition=" + url.QueryEscape(disposition) +
		"&response-content-type=" + url.QueryEscape(contentType)
	win := int64(e.timeBucket / time.Second)
	grace := max(win/7, int64(3600))
	exp := ((now.Unix()+grace)/win + 1) * win

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(cannedPolicy{
		Statement: []cannedStatement{{
			Resource:  resourceURL,
			Condition: cannedCondition{DateLessThan: cannedEpoch{EpochTime: exp}},
		}},
	}); err != nil {
		return "", fmt.Errorf("files: encode edge policy: %w", err)
	}
	policy := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	digest := sha256.Sum256(policy)
	sigBytes, err := rsa.SignPKCS1v15(nil, e.rsaKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("files: sign edge policy: %w", err)
	}
	sig := cfBase64Replacer.Replace(base64.StdEncoding.EncodeToString(sigBytes))
	return resourceURL + "&Expires=" + strconv.FormatInt(exp, 10) + "&Signature=" + sig + "&Key-Pair-Id=" + e.keyID + "&Hash-Algorithm=SHA256", nil
}

func escapePathSegments(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}
