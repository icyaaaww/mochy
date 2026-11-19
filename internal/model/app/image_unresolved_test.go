package app

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/domain"
)

// An image the call cannot resolve does not fail the call: it is logged,
// left unresolved (neither link nor data) and the model is called anyway
// (old TestSignMessages_DownloadMode_DownloadFails; chat_usecase's
// "image sign failed, falling back to inline"). A failed read where a link
// is possible keeps the link (old
// TestInlineImages_KeepsTheLinkWhenTheDownloadFails).
func TestUnresolvedImageStillCallsTheModel(t *testing.T) {
	for _, c := range []struct {
		name      string
		publicURL bool // a link can be signed
		inline    bool // the channel asks for inline images
		signErr   error
		wantLink  bool
	}{
		{"inline only, read fails", false, false, nil, false},
		{"inline asked, read fails, link kept", true, true, nil, true},
		{"sign and read fail", true, false, errFake, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			buf := captureLog(t)
			img := &fakeImages{missing: map[string]bool{"img1": true}, signErr: c.signErr}
			cl := &call{r: &Router{images: img, publicURL: c.publicURL}, spec: CallSpec{Owner: owner}}
			cand := domain.Candidate{Format: domain.FormatOpenAI, InlineImages: c.inline}
			out, _, err := cl.prepare(context.Background(), cand, blobMessages())
			if err != nil {
				t.Fatalf("prepare = %v, want the call to go on", err)
			}
			p := out[0].UserInputMultiContent[1].Image
			if p.Base64Data != nil {
				t.Fatalf("part = %+v, the image was never read", p.MessagePartCommon)
			}
			if gotLink := p.URL != nil && strings.HasPrefix(*p.URL, "https://files.example/"); gotLink != c.wantLink {
				t.Fatalf("part = %+v, want link %v", p.MessagePartCommon, c.wantLink)
			}
			if !c.wantLink && p.URL != nil {
				t.Fatalf("part = %+v, want it unresolved", p.MessagePartCommon)
			}
			if !c.wantLink && !strings.Contains(buf.String(), "img1") {
				t.Fatalf("log = %q, want the unresolved image named", buf.String())
			}
			if q := out[1]; q.Role != schema.User {
				t.Fatal("the rest of the input changed")
			}
		})
	}
}
