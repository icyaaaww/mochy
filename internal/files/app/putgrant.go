package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ErrBadGrant: a put grant is malformed, forged or expired, or the upload
// breaks what it binds. Its text never says which.
var ErrBadGrant = errors.New("files: invalid upload grant")

// PutGrants mint and honour put grants: signed, expiring permissions to
// write one entry path of one owner with one media type, for a client
// that sends its bytes through the server with no credentials and no
// SHA-256 (the old frontend's upload plan, whose PUT carries only
// Content-Type). The key is the deployment's, so any process honours a
// grant another minted.
type PutGrants struct {
	key   []byte
	ttl   time.Duration
	tx    txRepos
	clock Clock
	cfg   Config
	put   *PutEntry
}

func NewPutGrants(key []byte, ttl time.Duration, t Transactor, bind Binder, b Blobs, c Clock, cfg Config) *PutGrants {
	return &PutGrants{key: key, ttl: ttl, tx: txRepos{t, bind}, clock: c, cfg: cfg, put: NewPutEntry(t, bind, b, c, cfg)}
}

// grant is a put grant's signed body.
type grant struct {
	Owner     kernel.OwnerID `json:"o"`
	Path      string         `json:"p,omitempty"`
	MediaType string         `json:"m"`
	Expires   int64          `json:"e"`
}

// TTL is how long a minted grant lives.
func (g *PutGrants) TTL() time.Duration { return g.ttl }

// Mint signs a grant to write p as owner with mediaType.
func (g *PutGrants) Mint(owner kernel.OwnerID, p domain.Path, mediaType string) (string, error) {
	return g.sign(grant{Owner: owner, Path: p.String(), MediaType: mediaType,
		Expires: g.clock.Now().Add(g.ttl).Unix()})
}

func (g *PutGrants) sign(gr grant) (string, error) {
	body, err := json.Marshal(gr)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(body) + "." + enc.EncodeToString(g.mac(body)), nil
}

func (g *PutGrants) mac(body []byte) []byte {
	h := hmac.New(sha256.New, g.key)
	h.Write(body)
	return h.Sum(nil)
}

// openGrant checks token's signature and expiry.
func (g *PutGrants) openGrant(token string) (grant, error) {
	b64, sig64, ok := strings.Cut(token, ".")
	enc := base64.RawURLEncoding
	body, err1 := enc.DecodeString(b64)
	sig, err2 := enc.DecodeString(sig64)
	if !ok || err1 != nil || err2 != nil || !hmac.Equal(sig, g.mac(body)) {
		return grant{}, ErrBadGrant
	}
	var gr grant
	if err := json.Unmarshal(body, &gr); err != nil || !g.clock.Now().Before(time.Unix(gr.Expires, 0)) {
		return grant{}, ErrBadGrant
	}
	return gr, nil
}

// Put writes the body token grants, sent with mediaType, over whatever the
// path holds.
// More bytes than the limit allows is domain.ErrTooLarge.
func (g *PutGrants) Put(ctx context.Context, token, mediaType string, body io.Reader) (domain.EntryView, error) {
	gr, err := g.openGrant(token)
	if err != nil {
		return domain.EntryView{}, err
	}
	p, err := domain.ParsePath(gr.Path)
	if err != nil {
		return domain.EntryView{}, ErrBadGrant
	}
	if mediaType != gr.MediaType {
		return domain.EntryView{}, ErrBadGrant
	}
	limit := g.cfg.limits.MaxSize(domain.UseEntry)
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return domain.EntryView{}, err
	}
	if int64(len(data)) > limit {
		return domain.EntryView{}, fmt.Errorf("%w: more than %d bytes", domain.ErrTooLarge, limit)
	}
	return g.put.Do(ctx, WriteRequest{Actor: domain.Actor{Owner: gr.Owner}, Path: p, Data: data, MediaType: gr.MediaType})
}

// ServerPlan is the decision for one item of a server upload plan; Grant
// is set when the verdict is domain.Upload.
type ServerPlan struct {
	Item  domain.PlanItem
	Grant string
}

// ErrPlanSize: a plan holds no items or more than domain.MaxPlanItems.
var ErrPlanSize = fmt.Errorf("files: a plan holds 1 to %d items", domain.MaxPlanItems)

// PlanServerUpload decides an MD5 manifest against the present entries
// (domain.PlanServerUpload) and mints a put grant for every item to
// upload. A manifest with no valid path reads nothing.
func (g *PutGrants) PlanServerUpload(ctx context.Context, a domain.Actor, items []domain.ManifestItem) ([]ServerPlan, error) {
	if len(items) == 0 || len(items) > domain.MaxPlanItems {
		return nil, ErrPlanSize
	}
	var paths []domain.Path
	for _, it := range items {
		if p, err := domain.ParsePath(it.Path); err == nil {
			paths = append(paths, p)
		}
	}
	current := map[domain.Path]domain.EntryView{}
	if len(paths) > 0 {
		err := g.tx.do(ctx, func(s Store) (err error) {
			current, err = s.Entries(a.Owner, paths)
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	out := make([]ServerPlan, len(items))
	for i, pi := range domain.PlanServerUpload(a, items, current, g.cfg.grants, g.cfg.limits) {
		out[i].Item = pi
		if pi.Verdict != domain.Upload {
			continue
		}
		tok, err := g.Mint(a.Owner, pi.Target, pi.Declared.MediaType)
		if err != nil {
			return nil, err
		}
		out[i].Grant = tok
	}
	return out, nil
}
