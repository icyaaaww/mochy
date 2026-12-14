package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/netip"
	"net/url"
	"strings"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ModelAttachmentPath keeps the bearer grant out of the request path.
const ModelAttachmentPath = "/api/signed/model-attachment"

type modelURLs struct {
	base string
	key  kernel.Secret
}

// WithModelURLs opts into stable grants with a dedicated deployment key.
// Operators supply the public HTTPS address. No request Host or DNS lookup
// participates in signing, so all instances produce exactly the same URL.
func (c Config) WithModelURLs(base string, key kernel.Secret) (Config, error) {
	if key.Reveal() == "" {
		c.model = modelURLs{}
		return c, nil
	}
	if len(strings.TrimSpace(key.Reveal())) < sha256.Size {
		return Config{}, errors.New("files: model attachment key must be at least 32 bytes")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ContainsAny(base, "?#") || !publicHost(u.Hostname()) {
		return Config{}, errors.New("files: model attachments require a public HTTPS server base URL without credentials, query or fragment")
	}
	c.model = modelURLs{base: strings.TrimRight(base, "/"), key: key}
	return c, nil
}

func publicHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	// Reject abbreviated numeric hosts such as 127.1 as well as local names.
	i := strings.LastIndexByte(host, '.')
	return i > 0 && i+1 < len(host) && host[i+1] >= 'a' && host[i+1] <= 'z' &&
		!strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local")
}

// ModelURLReachable applies only to model delivery. Browser history still
// follows the blob store's own reachability.
func (k *Keys) ModelURLReachable() bool { return k.public || k.StableModelURLs() }

func (k *Keys) StableModelURLs() bool { return k.cfg.model.base != "" }

// Stat and ModelURL must agree even for legacy keys and non-attachment IDs.
func (k *Keys) canGrant(m ObjectMeta) bool {
	return k.StableModelURLs() && m.ID != "" && m.Use == domain.UseAttachment
}

// ModelURL signs only committed attachments for permanent reads. Old keys
// without an immutable object ID keep using a public presign or inline data.
func (k *Keys) ModelURL(ctx context.Context, owner kernel.OwnerID, key string) (string, error) {
	if k.StableModelURLs() || !k.public {
		m, err := k.access(ctx, owner, key)
		if err != nil {
			return "", forbidden(err)
		}
		if k.canGrant(m) {
			body := base64.RawURLEncoding.EncodeToString([]byte(string(owner) + "\x00" + string(m.ID)))
			return k.cfg.model.base + ModelAttachmentPath + "?token=" + body + "." + k.cfg.model.signature(body), nil
		}
		if !k.public {
			return "", errors.New("files: no public model URL for this attachment")
		}
	}
	s, err := k.Sign(ctx, owner, key)
	return s.URL, err
}

func (m modelURLs) signature(body string) string {
	h := hmac.New(sha256.New, []byte(m.key.Reveal()))
	h.Write([]byte("model-attachment\x00" + body))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// modelMeta checks the grant before accessing storage. A grant never accepts
// a caller-supplied blob key and cannot commit a pending upload.
func (k *Keys) modelMeta(ctx context.Context, grant string) (ObjectMeta, error) {
	body, sig, ok := strings.Cut(grant, ".")
	if !k.StableModelURLs() || !ok || !hmac.Equal([]byte(sig), []byte(k.cfg.model.signature(body))) {
		return ObjectMeta{}, domain.ErrNotFound
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	owner, id, ok := strings.Cut(string(raw), "\x00")
	if err != nil || !ok {
		return ObjectMeta{}, domain.ErrNotFound
	}
	ms, err := NewCheckAttachments(k.tx, k.bind).Do(ctx, kernel.OwnerID(owner), []domain.ObjectID{domain.ObjectID(id)})
	if refused(err) {
		return ObjectMeta{}, domain.ErrNotFound
	}
	if err != nil {
		return ObjectMeta{}, err
	}
	return ms[0], nil
}

// OpenModelAttachment returns metadata even on an unsatisfiable range. HEAD
// and empty files check the blob exists without opening a response stream.
func (k *Keys) OpenModelAttachment(ctx context.Context, grant, span string, head bool) (ObjectMeta, domain.ByteRange, io.ReadCloser, error) {
	m, err := k.modelMeta(ctx, grant)
	if err != nil {
		return ObjectMeta{}, domain.ByteRange{}, nil, err
	}
	rg, err := domain.ParseRange(span, m.Size)
	if err != nil {
		return m, rg, nil, err
	}
	if head || rg.Length == 0 {
		_, err := k.blobs.Stat(ctx, m.Key)
		if errors.Is(err, blob.ErrNotFound) {
			err = domain.ErrNotFound
		}
		return m, rg, nil, err
	}
	// Whole allows the blob store to skip a preliminary size request.
	length := rg.Length
	if span == "" {
		length = blob.Whole.Length
	}
	rc, err := open(ctx, k.blobs, m.Key, rg.Offset, length, k.cfg.policy.ReadDeadline)
	return m, rg, rc, err
}
