package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg"
)

// An image that cannot be resolved fails with *ImageUndeliverable instead of
// being silently dropped, never leaking its blob key. When a channel merely
// prefers InlineImages on a link-capable route and has not refused links, an
// inline size-cap failure still falls back to a signed URL and clears the
// internal blob key, whereas a definitive local error (missing/corrupt) fails
// fast without signing a broken URL. Once a channel has refused links
// (refusedBy), a failed inline read never re-signs a URL.
func TestUnresolvedImageErrorsOrFallsBackToLink(t *testing.T) {
	tooLarge := &filesdomain.ImageTooLargeError{Size: 40 << 20, Limit: filesdomain.MaxFitSourceBytes}
	for _, c := range []struct {
		name       string
		publicURL  bool
		inline     bool
		refused    bool
		missing    bool
		readErr    error
		signErr    error
		wantLink   bool
		wantSigns  int
		wantReason ImageUndeliverableReason
	}{
		{"inline only, read fails", false, false, false, true, nil, nil, false, 0, ImageReasonNotFound},
		{"inline asked, missing object, fails fast without signing", true, true, false, true, nil, nil, false, 0, ImageReasonNotFound},
		{"inline asked, oversized, link kept", true, true, false, false, tooLarge, nil, true, 1, ""},
		{"sign and read fail", true, false, false, true, nil, errFake, false, 1, ImageReasonNotFound},
		{"refusedBy, oversized, no re-sign", true, false, true, false, tooLarge, nil, false, 0, ImageReasonTooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			img := &fakeImages{readErr: c.readErr, signErr: c.signErr}
			if c.missing {
				img.missing = map[string]bool{"img1": true}
			}
			cl := &call{r: &Router{images: img, publicURL: c.publicURL}, spec: CallSpec{Owner: owner}}
			cand := domain.Candidate{Channel: "ch-1", Format: domain.FormatOpenAI, InlineImages: c.inline}
			if c.refused {
				cl.media.refuse(cand.Channel)
			}
			out, linked, err := cl.prepare(context.Background(), cand, blobMessages())
			if img.signs != c.wantSigns {
				t.Fatalf("signs = %d, want %d", img.signs, c.wantSigns)
			}
			if !c.wantLink {
				var imgErr *ImageUndeliverable
				if !errors.As(err, &imgErr) || imgErr.Index != 1 || imgErr.Reason != c.wantReason {
					t.Fatalf("prepare err = %v, want *ImageUndeliverable(Index=1, Reason=%q)", err, c.wantReason)
				}
				if strings.Contains(err.Error(), "img1") {
					t.Fatalf("error leaked blob key: %q", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("prepare = %v, want link fallback", err)
			}
			if !linked {
				t.Fatal("linked = false, want true")
			}
			if _, leaked := msg.InputBlobKey(out[0].UserInputMultiContent[1]); leaked {
				t.Fatalf("blob key leaked on fallback link: %+v", out[0].UserInputMultiContent[1].Extra)
			}
			p := out[0].UserInputMultiContent[1].Image
			if p.Base64Data != nil || p.URL == nil || !strings.HasPrefix(*p.URL, "https://files.example/") {
				t.Fatalf("part = %+v, want signed URL only", p.MessagePartCommon)
			}
			if q := out[1]; q.Role != schema.User {
				t.Fatal("the rest of the input changed")
			}
		})
	}
}
