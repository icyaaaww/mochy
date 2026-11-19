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
	h1, _ := requestHash(sendAdmission(p1, SendInput{Branch: "b1", Key: "k", Message: hi, Agent: sel}))
	other := &AgentSelection{Inline: &InlineAgent{Tools: []string{"web"}}, SystemPrompt: "be brief"}
	h2, _ := requestHash(sendAdmission(p1, SendInput{Branch: "b1", Key: "k", Message: hi, Agent: other}))
	h3, _ := requestHash(sendAdmission(p1, SendInput{Branch: "b1", Key: "k", Message: hi,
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
	got, err := requestHash(in)
	if err != nil {
		t.Fatal(err)
	}
	const want = "aa97c3fcf57ad94c989efaaa643090b6ea6db97d48835003dea9fe4b2bfa3db8"
	if hex.EncodeToString(got) != want {
		t.Fatalf("request hash %x, want %s", got, want)
	}
	// What is not asked for (owner, key, queueing) is not hashed.
	in.owner, in.key, in.queueIfBusy, in.wokenFor = "o2", "k2", true, 9
	if again, _ := requestHash(in); hex.EncodeToString(again) != want {
		t.Fatalf("hash changed with fields outside the request: %x", again)
	}
}
