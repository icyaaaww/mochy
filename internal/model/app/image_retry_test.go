package app

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/domain"
)

const refused = `{"error":{"message":"Cannot fetch content from the provided URL."}}`

func setInline(e *bindEnv, ch domain.ChannelID) {
	s := e.routes.chans[ch]
	s.InlineImages = true
	e.routes.chans[ch] = s
}

func imageHistory() []*schema.Message {
	return []*schema.Message{{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{
		textPart("color?"), blobImage("a.png")}}}
}

func sentImage(t *testing.T, in []*schema.Message) *schema.MessageInputImage {
	t.Helper()
	return in[0].UserInputMultiContent[1].Image
}

// Model rows 54 and 65 (old TestChatImageLinkRefusedRetriesInline): an
// upstream that cannot fetch the signed link is retried on the same
// channel with base64 alone, announced as a retry like any other; no
// channel switch. The channel keeps sending inline for the rest of the
// call.
func TestLinkRefusedRetriesInline(t *testing.T) {
	for _, stream := range []bool{false, true} {
		e := newBindEnv(t, "a", "b")
		e.sender.script["a"] = []reply{{status: 400, body: []string{refused}}}
		var log noticeLog
		e.spec.Notices = &log
		b, err := e.router.Bind(context.Background(), e.spec)
		if err != nil {
			t.Fatal(err)
		}
		switches := 0
		if _, err := agentRunWith(t, b, stream, &switches, imageHistory()); err != nil {
			t.Fatalf("stream=%v: %v", stream, err)
		}
		retries, fallbacks := log.snapshot()
		if got := e.sender.channels(); len(got) != 2 || got[0] != "a" || got[1] != "a" || len(fallbacks) != 0 {
			t.Fatalf("stream=%v: sent %v, fallbacks %+v", stream, got, fallbacks)
		}
		if first := sentImage(t, e.chats.inputs[0]); first.URL == nil || first.Base64Data != nil {
			t.Fatalf("first try = %+v", first.MessagePartCommon)
		}
		if again := sentImage(t, e.chats.inputs[1]); again.URL != nil || again.Base64Data == nil {
			t.Fatalf("retry = %+v", again.MessagePartCommon)
		}
		if len(retries) != 1 || retries[0].Reason != RetryRequestFailed || retries[0].Attempt != 1 ||
			retries[0].Channel.Key != "a" {
			t.Fatalf("retries = %+v", retries)
		}
		if !e.usage.paired() {
			t.Fatalf("usage = %v", e.usage.events)
		}
		if _, err := b.Model.Generate(context.Background(), imageHistory()); err != nil {
			t.Fatal(err)
		}
		if last := sentImage(t, e.chats.inputs[2]); last.URL != nil || last.Base64Data == nil {
			t.Fatalf("later round = %+v", last.MessagePartCommon)
		}
	}
}

// A failure that is no link refusal, or a refusal of a request that sent
// no link, is retried as any other: the images keep how they were sent.
func TestOnlyALinkRefusalInlines(t *testing.T) {
	cases := []struct {
		name   string
		inline bool
		rep    reply
	}{
		{"another failure", false, reply{status: 503, body: []string{"overloaded"}}},
		{"nothing linked", true, reply{status: 400, body: []string{refused}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newBindEnv(t, "a")
			if c.inline {
				setInline(e, "a")
			}
			e.sender.script["a"] = []reply{c.rep}
			b, err := e.router.Bind(context.Background(), e.spec)
			if err != nil {
				t.Fatal(err)
			}
			switches := 0
			if _, err := agentRunWith(t, b, true, &switches, imageHistory()); err != nil {
				t.Fatal(err)
			}
			first, again := sentImage(t, e.chats.inputs[0]), sentImage(t, e.chats.inputs[1])
			if (first.URL == nil) != (again.URL == nil) {
				t.Fatalf("first %+v, retry %+v", first.MessagePartCommon, again.MessagePartCommon)
			}
		})
	}
}
