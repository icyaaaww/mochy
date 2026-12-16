package app

import (
	"bytes"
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
	return k.modelURL(ctx, owner, key, false)
}

// ModelImageURL signs a permanent deterministic URL for conversational model
// image delivery. Committed attachments within MaxFitSourceBytes receive a
// fitted ("\x00fit") grant served through readForInlineMeta (capped at
// MaxInlineSide / MaxInlineFitBytes); oversized (>32 MiB) attachments stream
// raw so large images on link-capable routes never blow RAM.
func (k *Keys) ModelImageURL(ctx context.Context, owner kernel.OwnerID, key string) (string, error) {
	return k.modelURL(ctx, owner, key, true)
}

func (k *Keys) modelURL(ctx context.Context, owner kernel.OwnerID, key string, fitImage bool) (string, error) {
	if fitImage || k.StableModelURLs() || !k.public {
		m, err := k.access(ctx, owner, key)
		if err != nil {
			return "", forbidden(err)
		}
		if k.canGrant(m) {
			return k.signModelGrant(owner, m.ID, fitImage && m.Size <= domain.MaxFitSourceBytes), nil
		}
		if fitImage || !k.public {
			return "", errors.New("files: no public model URL for this attachment")
		}
	}
	s, err := k.Sign(ctx, owner, key)
	return s.URL, err
}

func (k *Keys) signModelGrant(owner kernel.OwnerID, id domain.ObjectID, fit bool) string {
	payload := string(owner) + "\x00" + string(id)
	if fit {
		payload += "\x00fit"
	}
	body := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return k.cfg.model.base + ModelAttachmentPath + "?token=" + body + "." + k.cfg.model.signature(body)
}

func (m modelURLs) signature(body string) string {
	h := hmac.New(sha256.New, []byte(m.key.Reveal()))
	h.Write([]byte("model-attachment\x00" + body))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// parseModelGrant verifies the grant signature and committed attachment row
// before accessing storage. A grant never accepts a caller-supplied blob key
// and cannot commit a pending upload.
func (k *Keys) parseModelGrant(ctx context.Context, grant string) (ObjectMeta, bool, error) {
	body, sig, ok := strings.Cut(grant, ".")
	if !k.StableModelURLs() || !ok || !hmac.Equal([]byte(sig), []byte(k.cfg.model.signature(body))) {
		return ObjectMeta{}, false, domain.ErrNotFound
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return ObjectMeta{}, false, domain.ErrNotFound
	}
	parts := strings.Split(string(raw), "\x00")
	var owner, id string
	var fit bool
	switch len(parts) {
	case 2:
		owner, id = parts[0], parts[1]
	case 3:
		if parts[2] != "fit" {
			return ObjectMeta{}, false, domain.ErrNotFound
		}
		owner, id, fit = parts[0], parts[1], true
	default:
		return ObjectMeta{}, false, domain.ErrNotFound
	}
	ms, err := NewCheckAttachments(k.tx, k.bind).Do(ctx, kernel.OwnerID(owner), []domain.ObjectID{domain.ObjectID(id)})
	if refused(err) {
		return ObjectMeta{}, false, domain.ErrNotFound
	}
	if err != nil {
		return ObjectMeta{}, false, err
	}
	return ms[0], fit, nil
}

// OpenModelAttachment validates grant once and opens the attachment (or its
// fitted 2000px representation for "\x00fit" grants). It returns metadata even
// on an unsatisfiable range. HEAD and empty files check existence without
// opening a response stream.
func (k *Keys) OpenModelAttachment(ctx context.Context, grant, span string, head bool) (ObjectMeta, domain.ByteRange, io.ReadCloser, error) {
	m, fit, err := k.parseModelGrant(ctx, grant)
	if err != nil {
		return ObjectMeta{}, domain.ByteRange{}, nil, err
	}
	if fit {
		fitted, ferr := k.readForInlineMeta(ctx, m, domain.MaxInlineFitBytes, false)
		switch {
		case ferr == nil:
			m.MediaType = fitted.MIME
			m.Size = int64(len(fitted.Data))
			rg, rerr := domain.ParseRange(span, m.Size)
			if rerr != nil || head || rg.Length == 0 {
				return m, rg, nil, rerr
			}
			return m, rg, io.NopCloser(bytes.NewReader(fitted.Data[rg.Offset : rg.Offset+rg.Length])), nil
		case errors.Is(ferr, blob.ErrNotFound), errors.Is(ferr, domain.ErrForbiddenKey):
			return ObjectMeta{}, domain.ByteRange{}, nil, domain.ErrNotFound
		default:
			return ObjectMeta{}, domain.ByteRange{}, nil, ferr
		}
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
