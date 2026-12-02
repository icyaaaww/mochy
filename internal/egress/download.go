package egress

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

const (
	// MaxPublicImageBytes bounds a single downloaded public image (16 MiB).
	MaxPublicImageBytes = 16 << 20
	// MaxPublicImageHops bounds HTTP redirect hops followed when downloading
	// a temporary public image URL.
	MaxPublicImageHops = 5

	publicImageDownloadTimeout = 60 * time.Second
)

var (
	ErrPublicImageTooLarge         = errors.New("egress: downloaded image exceeds 16 MiB limit")
	ErrPublicImageTooManyRedirects = errors.New("egress: too many redirects downloading image")
	ErrPublicImageInvalidType      = errors.New("egress: downloaded content is not a supported image")
)

// PublicDownloadStatusError reports a non-2xx HTTP status while downloading a
// temporary public image URL.
type PublicDownloadStatusError struct {
	Status int
}

func (e *PublicDownloadStatusError) Error() string {
	return fmt.Sprintf("egress: image download returned HTTP %d", e.Status)
}

// DownloadPublicImage fetches a temporary public image URL through s using
// fixed LocationServer, unconditional private-network blocking (never
// inheriting a relaxed deployment policy), empty Auth, up to
// MaxPublicImageHops re-validated redirects, and a streaming
// MaxPublicImageBytes limit. It returns the image bytes and the MIME type
// kernel.SniffImage names; content it does not accept is
// ErrPublicImageInvalidType.
func DownloadPublicImage(ctx context.Context, s Sender, rawURL string) ([]byte, string, error) {
	if s == nil {
		return nil, "", errors.New("egress: sender is required for public image download")
	}
	cur, err := parsePublicImageURL(rawURL)
	if err != nil {
		return nil, "", err
	}
	dctx, cancel := context.WithTimeout(ctx, publicImageDownloadTimeout)
	defer cancel()

	for hop := 0; ; hop++ {
		req := Request{
			Method:               http.MethodGet,
			URL:                  cur.String(),
			Header:               http.Header{"Accept": {"image/*"}},
			Auth:                 Auth{},
			BlockPrivateNetworks: true,
		}
		resp, err := s.Send(dctx, Target{Location: LocationServer}, req)
		if err != nil {
			return nil, "", err
		}
		if isRedirectStatus(resp.Status) {
			closeResponseBody(resp.Body)
			if hop >= MaxPublicImageHops {
				return nil, "", ErrPublicImageTooManyRedirects
			}
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			if loc == "" {
				return nil, "", domain.Refuse(domain.ReasonInvalidRequest, "redirect missing Location header")
			}
			next, err := cur.Parse(loc)
			if err != nil {
				return nil, "", domain.Refuse(domain.ReasonInvalidRequest, "redirect URL does not parse")
			}
			if err := validatePublicImageURL(next); err != nil {
				return nil, "", err
			}
			cur = next
			continue
		}
		if resp.Status < 200 || resp.Status > 299 {
			closeResponseBody(resp.Body)
			return nil, "", &PublicDownloadStatusError{Status: resp.Status}
		}
		if rawLen := resp.Header.Get("Content-Length"); rawLen != "" {
			if cl, perr := strconv.ParseInt(strings.TrimSpace(rawLen), 10, 64); perr == nil && cl > MaxPublicImageBytes {
				closeResponseBody(resp.Body)
				return nil, "", ErrPublicImageTooLarge
			}
		}
		data, err := readLimitedBody(resp.Body, MaxPublicImageBytes)
		if err != nil {
			return nil, "", err
		}
		if len(data) == 0 {
			return nil, "", errors.New("egress: empty image download response")
		}
		mime := kernel.SniffImage(data)
		if mime == "" {
			return nil, "", fmt.Errorf("%w: %s", ErrPublicImageInvalidType, http.DetectContentType(data))
		}
		return data, mime, nil
	}
}

func parsePublicImageURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, domain.Refuse(domain.ReasonInvalidRequest, "image url does not parse")
	}
	if err := validatePublicImageURL(u); err != nil {
		return nil, err
	}
	return u, nil
}

func validatePublicImageURL(u *url.URL) error {
	if u == nil || !u.IsAbs() || u.Host == "" {
		return domain.Refuse(domain.ReasonInvalidRequest, "image url must be absolute http or https")
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return domain.Refuse(domain.ReasonInvalidRequest, "image url scheme must be http or https")
	}
	if u.User != nil || u.Fragment != "" {
		return domain.Refuse(domain.ReasonInvalidRequest, "image url must not contain userinfo or fragment")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return domain.Refuse(domain.ReasonPrivateNetwork, host)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if err := domain.CheckDialAddr(domain.NetPolicy{BlockPrivateNetworks: true}, ip); err != nil {
			return err
		}
	}
	return nil
}

func isRedirectStatus(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

func closeResponseBody(body iter.Seq2[[]byte, error]) {
	if body == nil {
		return
	}
	for range body {
		break
	}
}

func readLimitedBody(body iter.Seq2[[]byte, error], limit int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	var out []byte
	for chunk, err := range body {
		if err != nil {
			return nil, err
		}
		if int64(len(out))+int64(len(chunk)) > limit {
			return nil, ErrPublicImageTooLarge
		}
		out = append(out, chunk...)
	}
	return out, nil
}
