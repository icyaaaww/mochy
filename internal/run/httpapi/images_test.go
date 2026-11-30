package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// flakyBlobs is a blob store whose writes fail while failPut is set, as a
// store that is briefly unavailable; puts counts the writes tried.
type flakyBlobs struct {
	blob.Store
	failPut atomic.Bool
	puts    atomic.Int64
}

func (b *flakyBlobs) Put(ctx context.Context, key string, r io.Reader, o blob.PutOpts) (blob.Info, error) {
	b.puts.Add(1)
	if b.failPut.Load() {
		return blob.Info{}, errors.New("blob store unavailable")
	}
	return b.Store.Put(ctx, key, r, o)
}

// A retried image message is the same request whether or not either
// attempt could store its image: the retry replays what the first attempt
// admitted. Another image under the same key is still another request.
func TestImageRetryIsSameRequestWhetherOrNotStored(t *testing.T) {
	image := func(s string) string { return base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n" + s)) }
	body := func(key, extra, data string) string {
		return fmt.Sprintf(`{"key":%q,%s"message":{"parts":[{"t":"text","text":"look"},`+
			`{"t":"image","data":%q,"mime":"image/png"}]}}`, key, extra, data)
	}
	matrix.Run(t, richMigrations(), func(t *testing.T, db store.DB) {
		s := newRichServer(t, db, true)
		for i, c := range []struct {
			name, path, extra string
			firstStored       bool
		}{
			{"send, first attempt not stored", "/branches/b1/messages", "", false},
			// b1 now runs the message above.
			{"send queued behind a run, first attempt not stored", "/branches/b1/messages", "", false},
			{"send, retry not stored", "/branches/b2/messages", "", true},
			{"new tree, first attempt not stored", "/trees", "", false},
			{"fork, first attempt not stored", "/trees/t1/fork", `"from":"n1",`, false},
			// b2 runs the message sent to it above.
			{"send now, first attempt not stored", "/branches/b2/send-now", "", false},
		} {
			key := fmt.Sprintf("img-%d", i)
			s.blobs.failPut.Store(!c.firstStored)
			first := s.do(t, "POST", c.path, "o1", body(key, c.extra, image("a")))
			s.blobs.failPut.Store(c.firstStored)
			retry := s.do(t, "POST", c.path, "o1", body(key, c.extra, image("a")))
			s.blobs.failPut.Store(false)
			if first.Code != http.StatusAccepted {
				t.Fatalf("%s: first = %d %v", c.name, first.Code, first.Body)
			}
			if retry.Code != http.StatusAccepted || retry.Body["run"] != first.Body["run"] ||
				retry.Body["branch"] != first.Body["branch"] || retry.Body["item"] != first.Body["item"] {
				t.Fatalf("%s: retry = %d %v, want a replay of %v", c.name, retry.Code, retry.Body, first.Body)
			}
			if other := s.do(t, "POST", c.path, "o1", body(key, c.extra, image("b"))); other.Code != http.StatusConflict ||
				other.Body["code"] != "idempotency_conflict" {
				t.Fatalf("%s: other image under the key = %d %v, want 409 idempotency_conflict", c.name, other.Code, other.Body)
			}
		}
	})
}

// Inline-image requests replay across release boundaries in both directions
// for admitted runs and queued receipts: rows written by the previous release
// carry only the hash of the request with its image stored (a blob URL), and
// rows written by this release keep that same hash in request_hash while
// recording the pre-store hash in sent_request_hash for flaky image-store
// retries.
func TestImageRetryAcrossReleaseBoundaries(t *testing.T) {
	pngA := []byte("\x89PNG\r\n\x1a\na")
	pngB := []byte("\x89PNG\r\n\x1a\nb")
	b64A := base64.StdEncoding.EncodeToString(pngA)
	b64B := base64.StdEncoding.EncodeToString(pngB)
	body := func(key, data string) string {
		return fmt.Sprintf(`{"key":%q,"message":{"parts":[{"t":"text","text":"look"},`+
			`{"t":"image","data":%q,"mime":"image/png"}]}}`, key, data)
	}
	// The previous release took the web client's text and image as
	// user_input_multi_content beside an empty content: the message the
	// parts above make.
	look := schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: "look"}
	storedMsg := func(u string) *msg.Message {
		return &msg.Message{Role: "user", UserInputMultiContent: []schema.MessageInputPart{look,
			{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageInputImage{
				MessagePartCommon: schema.MessagePartCommon{URL: &u, MIMEType: "image/png"},
			}},
		}}
	}
	inlineMsg := func(data string) *msg.Message {
		return &msg.Message{Role: "user", UserInputMultiContent: []schema.MessageInputPart{look,
			{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageInputImage{
				MessagePartCommon: schema.MessagePartCommon{Base64Data: &data, MIMEType: "image/png"},
			}},
		}}
	}

	matrix.Run(t, richMigrations(), func(t *testing.T, db store.DB) {
		ctx := t.Context()
		s := newRichServer(t, db, true)
		p := kernel.Principal{Owner: "o1"}
		admission := app.NewAdmission(s.w.runs, s.w.Stores.Conversation, s.cfg, s.w.Stores, s.files, imgModels{accept: true})

		// 1. Admit a run on b1 and queue a receipt behind it with inline image A.
		runFirst := s.do(t, "POST", "/branches/b1/messages", "o1", body("run-k", b64A))
		if runFirst.Code != http.StatusAccepted || runFirst.Body["queued"] == true {
			t.Fatalf("admit run = %d %v", runFirst.Code, runFirst.Body)
		}
		queueFirst := s.do(t, "POST", "/branches/b1/messages", "o1", body("queue-k", b64A))
		if queueFirst.Code != http.StatusAccepted || queueFirst.Body["queued"] != true {
			t.Fatalf("queue receipt = %d %v", queueFirst.Code, queueFirst.Body)
		}
		sendNowFirst := s.do(t, "POST", "/branches/b1/send-now", "o1", body("sendnow-k", b64A))
		if sendNowFirst.Code != http.StatusAccepted || sendNowFirst.Body["queued"] != true {
			t.Fatalf("send-now receipt = %d %v", sendNowFirst.Code, sendNowFirst.Body)
		}

		// 2. Rollback direction: verify persisted rows carry the previous
		// release's blob:// request_hash alongside non-empty sent_request_hash,
		// and a previous-release single-hash replay (Sent == nil) matches while
		// a different image conflicts.
		keyA, err := s.files.PutImage(ctx, "o1", "image/png", bytes.NewReader(pngA))
		if err != nil {
			t.Fatal(err)
		}
		keyB, err := s.files.PutImage(ctx, "o1", "image/png", bytes.NewReader(pngB))
		if err != nil {
			t.Fatal(err)
		}
		blobA, blobB := msg.BlobURL(keyA), msg.BlobURL(keyB)

		rec, err := s.w.runs.ByAdmitKey(ctx, "o1", "run-k")
		if err != nil || rec == nil || len(rec.RequestHash) == 0 || len(rec.SentHash) == 0 || bytes.Equal(rec.RequestHash, rec.SentHash) {
			t.Fatalf("stored run hashes = (%x, %x), err=%v", rec.RequestHash, rec.SentHash, err)
		}
		rollbackRun, err := admission.Send(ctx, p, app.SendInput{Branch: "b1", Key: "run-k", Message: storedMsg(blobA)})
		if err != nil || !rollbackRun.Replayed || string(rollbackRun.Run) != runFirst.Body["run"] {
			t.Fatalf("rollback run replay = %+v, %v", rollbackRun, err)
		}
		if _, err := admission.Send(ctx, p, app.SendInput{Branch: "b1", Key: "run-k", Message: storedMsg(blobB)}); !errors.Is(err, domain.ErrIdempotencyConflict) {
			t.Fatalf("rollback run different image err = %v, want ErrIdempotencyConflict", err)
		}
		rollbackQueue, err := admission.Send(ctx, p, app.SendInput{Branch: "b1", Key: "queue-k", Message: storedMsg(blobA)})
		if err != nil || !rollbackQueue.Queued || !rollbackQueue.Replayed || rollbackQueue.Item != queueFirst.Body["item"] {
			t.Fatalf("rollback queue replay = %+v, %v", rollbackQueue, err)
		}
		if _, err := admission.Send(ctx, p, app.SendInput{Branch: "b1", Key: "queue-k", Message: storedMsg(blobB)}); !errors.Is(err, domain.ErrIdempotencyConflict) {
			t.Fatalf("rollback queue different image err = %v, want ErrIdempotencyConflict", err)
		}
		// True succeed -> fail retry (image stays inline on retry): SentHash matches.
		flakyRun, err := admission.Send(ctx, p, app.SendInput{Branch: "b1", Key: "run-k", Message: inlineMsg(b64A), Sent: inlineMsg(b64A)})
		if err != nil || !flakyRun.Replayed || string(flakyRun.Run) != runFirst.Body["run"] {
			t.Fatalf("succeed->fail run retry = %+v, %v", flakyRun, err)
		}
		flakyQueue, err := admission.Send(ctx, p, app.SendInput{Branch: "b1", Key: "queue-k", Message: inlineMsg(b64A), Sent: inlineMsg(b64A)})
		if err != nil || !flakyQueue.Queued || !flakyQueue.Replayed || flakyQueue.Item != queueFirst.Body["item"] {
			t.Fatalf("succeed->fail queue retry = %+v, %v", flakyQueue, err)
		}

		// 3. Upgrade direction: clear sent_request_hash to simulate rows written
		// by the previous release (blob:// RequestHash only), then replay via HTTP.
		if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			if _, err := query.Of(tx).Exec(`UPDATE execution_runs SET sent_request_hash = ?`, []byte{}); err != nil {
				return err
			}
			_, err := query.Of(tx).Exec(`UPDATE inbox_items SET sent_request_hash = ?`, []byte{})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name, path, key string
			first           reply
		}{
			{"upgrade run replay", "/branches/b1/messages", "run-k", runFirst},
			{"upgrade queue replay", "/branches/b1/messages", "queue-k", queueFirst},
			{"upgrade send-now replay", "/branches/b1/send-now", "sendnow-k", sendNowFirst},
		} {
			retry := s.do(t, "POST", tc.path, "o1", body(tc.key, b64A))
			if retry.Code != http.StatusAccepted || retry.Body["run"] != tc.first.Body["run"] ||
				retry.Body["branch"] != tc.first.Body["branch"] || retry.Body["item"] != tc.first.Body["item"] {
				t.Fatalf("%s: retry = %d %v, want replay of %v", tc.name, retry.Code, retry.Body, tc.first.Body)
			}
			if other := s.do(t, "POST", tc.path, "o1", body(tc.key, b64B)); other.Code != http.StatusConflict ||
				other.Body["code"] != "idempotency_conflict" {
				t.Fatalf("%s: different image = %d %v, want 409 idempotency_conflict", tc.name, other.Code, other.Body)
			}
		}
	})
}
