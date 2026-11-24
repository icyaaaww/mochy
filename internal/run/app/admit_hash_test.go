package app

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/run/domain"
)

// The request hash covers the inline spec and the system prompt.
func TestRequestHashCoversInlineSelection(t *testing.T) {
	t.Parallel()
	p1 := kernel.Principal{Owner: "o1"}
	hi := &msg.Message{Role: "user", Content: "hi"}
	sel := &AgentSelection{Inline: &InlineAgent{Tools: []string{}}, SystemPrompt: "be brief"}
	h1, _, _ := requestHashes(sendAdmission(p1, SendInput{Branch: "b1", Key: "k", Message: hi, Agent: sel}))
	other := &AgentSelection{Inline: &InlineAgent{Tools: []string{"web"}}, SystemPrompt: "be brief"}
	h2, _, _ := requestHashes(sendAdmission(p1, SendInput{Branch: "b1", Key: "k", Message: hi, Agent: other}))
	h3, _, _ := requestHashes(sendAdmission(p1, SendInput{Branch: "b1", Key: "k", Message: hi,
		Agent: &AgentSelection{Inline: &InlineAgent{Tools: []string{}}}}))
	if bytes.Equal(h1, h2) || bytes.Equal(h1, h3) {
		t.Fatal("request hash ignores the inline spec or the system prompt")
	}
}

// Ports TestRequestHashGolden: a run's request hash is stored with its key,
// so a retransmission after a release must hash to the same bytes; every
// field the hash covers is set here and the value is fixed.
func TestRequestHashGolden(t *testing.T) {
	level := kernel.ThinkingXhigh
	in := admission{owner: "o1", kind: domain.KindRegenerate, key: "k",
		target:   domain.AdmitTarget{Kind: domain.TargetFork, Branch: "b1", Tree: "t1", FromNode: "n1", AtNo: 4, FromRoot: true},
		message:  &msg.Message{Role: "user", Content: "hi", Name: "n", UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeText, Text: "hi"}}},
		clientID: "inst",
		agent: &AgentSelection{PresetID: "a", UseDraft: "t0", Model: "m", Thinking: &level,
			Inline: &InlineAgent{Instructions: "p", Tools: []string{"Bash"}, Skills: []string{"k"}}, SystemPrompt: "sys"}}
	got, sent, err := requestHashes(in)
	if err != nil {
		t.Fatal(err)
	}
	const want = "aa97c3fcf57ad94c989efaaa643090b6ea6db97d48835003dea9fe4b2bfa3db8"
	if hex.EncodeToString(got) != want || sent != nil {
		t.Fatalf("request hash %x (sent %x), want %s (nil)", got, sent, want)
	}
	// What is not asked for (owner, key, queueing) is not hashed.
	in.owner, in.key, in.queueIfBusy, in.wokenFor = "o2", "k2", true, 9
	if again, _, _ := requestHashes(in); hex.EncodeToString(again) != want {
		t.Fatalf("hash changed with fields outside the request: %x", again)
	}
}

// The stored request hash covers Message (preserving cross-release
// compatibility), while SentHash covers Sent when storing images rewrote it
// so retries match whether or not either attempt stored the image.
func TestRequestHashCoversStoredAndSentMessage(t *testing.T) {
	t.Parallel()
	image := func(c schema.MessagePartCommon) *msg.Message {
		return &msg.Message{Role: "user", UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageInputImage{MessagePartCommon: c}}}}
	}
	data, other, url, otherURL := "aGk=", "b3RoZXI=", msg.BlobURL("u/o1/images/x.png"), msg.BlobURL("u/o1/images/y.png")
	sent := image(schema.MessagePartCommon{Base64Data: &data, MIMEType: "image/png"})
	stored := image(schema.MessagePartCommon{URL: &url, MIMEType: "image/png"})
	otherSent := image(schema.MessagePartCommon{Base64Data: &other, MIMEType: "image/png"})
	otherStored := image(schema.MessagePartCommon{URL: &otherURL, MIMEType: "image/png"})
	hashes := func(m, s *msg.Message) ([]byte, []byte) {
		h, sh, err := requestHashes(sendAdmission(kernel.Principal{Owner: "o1"}, SendInput{Branch: "b1", Key: "k", Message: m, Sent: s}))
		if err != nil {
			t.Fatal(err)
		}
		return h, sh
	}
	storedH, storedSH := hashes(stored, sent)
	legacyBlobH, legacyBlobSH := hashes(stored, nil)
	inlineH, inlineSH := hashes(sent, sent)
	if !bytes.Equal(storedH, legacyBlobH) || legacyBlobSH != nil {
		t.Fatalf("stored hash must match single-message blob hash: got (%x, %x), legacy (%x, %x)", storedH, storedSH, legacyBlobH, legacyBlobSH)
	}
	if !bytes.Equal(storedSH, inlineH) || inlineSH != nil {
		t.Fatalf("sent hash must match inline message hash and stay nil when identical: storedSH=%x inline=(%x, %x)", storedSH, inlineH, inlineSH)
	}
	// Stored dual-hash matches retries when image storage fails or succeeds,
	// and matches a previous-release reader comparing only RequestHash.
	rec := &domain.Record{ID: "r1", RequestHash: storedH, SentHash: storedSH}
	if _, err := domain.MatchAdmitKey(rec, domain.AdmitRequest{RequestHash: inlineH, SentHash: inlineSH}); err != nil {
		t.Fatalf("succeed->fail retry conflicted: %v", err)
	}
	if _, err := domain.MatchAdmitKey(rec, domain.AdmitRequest{RequestHash: legacyBlobH}); err != nil {
		t.Fatalf("rollback single-hash retry conflicted: %v", err)
	}
	// Previous-release blob-only row matches a current dual-hash retry.
	legacyRec := &domain.Record{ID: "r0", RequestHash: legacyBlobH}
	if _, err := domain.MatchAdmitKey(legacyRec, domain.AdmitRequest{RequestHash: storedH, SentHash: storedSH}); err != nil {
		t.Fatalf("upgrade dual-hash retry conflicted: %v", err)
	}
	// A different image under the same key still conflicts.
	otherH, otherSH := hashes(otherStored, otherSent)
	if _, err := domain.MatchAdmitKey(rec, domain.AdmitRequest{RequestHash: otherH, SentHash: otherSH}); err == nil {
		t.Fatal("different image under same key did not conflict")
	}
}
