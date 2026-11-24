package inbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

const owner = kernel.OwnerID("o1")

// fake is every use case the routes call, over one item list.
type fake struct {
	items      []inboxdomain.Item
	sendErr    error
	setErr     error
	sent       []runapp.SendInput
	takeOver   []kernel.BranchID
	owners     map[kernel.BranchID]kernel.OwnerID
	unsignable map[string]bool
	puts       int
	// failPuts is how many image stores fail before the first succeeds.
	failPuts int
}

func newFake() *fake {
	return &fake{owners: map[kernel.BranchID]kernel.OwnerID{"b1": owner, "b2": "o2"}}
}

func item(t *testing.T, seq int, kind inboxdomain.ItemKind, key, text string) inboxdomain.Item {
	t.Helper()
	c := inboxdomain.Content{Text: text}
	if kind == inboxdomain.TaskNotice {
		c.Notice = inboxdomain.Notice{Source: "background_task:x", Status: "completed"}
	}
	it, err := inboxdomain.RestoreItem(inboxdomain.ItemSnapshot{ID: inboxdomain.ItemIDFor(owner, inboxdomain.IdempotencyKey(key)),
		Owner: owner, Branch: "b1", Kind: kind, Mode: inboxdomain.NextCall, Content: c,
		Key: inboxdomain.IdempotencyKey(key), Seq: inboxdomain.Seq(seq), State: inboxdomain.StatePending, QueuedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func (f *fake) Send(_ context.Context, _ kernel.Principal, in runapp.SendInput) (runapp.AdmitOutput, error) {
	f.sent = append(f.sent, in)
	if f.sendErr != nil {
		return runapp.AdmitOutput{}, f.sendErr
	}
	c := inboxdomain.Content{Text: in.Message.Content}
	var texts []string
	for _, p := range in.Message.UserInputMultiContent {
		switch {
		case p.Type == "text" && p.Text != "":
			texts = append(texts, p.Text)
		case p.Type == "image_url" && p.Image != nil && p.Image.URL != nil:
			if k, ok := msg.BlobKey(*p.Image.URL); ok {
				c.Files = append(c.Files, p.Image.MIMEType+";"+k)
			}
		}
	}
	if c.Text == "" {
		c.Text = rundomain.JoinText(texts)
	}
	it, _, err := inboxdomain.NewItem(inboxdomain.ItemIDFor(owner, inboxdomain.IdempotencyKey(in.Key)), in.Branch, owner,
		inboxdomain.Turn, inboxdomain.NextCall, c, inboxdomain.IdempotencyKey(in.Key), time.Now())
	if err != nil {
		return runapp.AdmitOutput{}, err
	}
	s := it.Snapshot()
	s.Seq = 42
	it, _ = inboxdomain.RestoreItem(s)
	f.items = append(f.items, it)
	return runapp.AdmitOutput{Branch: in.Branch, Queued: true}, nil
}

func (f *fake) TakeOver(_ context.Context, _ kernel.Principal, b kernel.BranchID) error {
	f.takeOver = append(f.takeOver, b)
	return nil
}

type turnsFn struct{ f *fake }

func (t turnsFn) Do(_ context.Context, _ kernel.Principal, _ kernel.BranchID, key inboxdomain.IdempotencyKey) ([]inboxdomain.Item, error) {
	var out []inboxdomain.Item
	for _, it := range t.f.items {
		if it.Kind() == inboxdomain.Turn && (key == "" || it.Key() == key) {
			out = append(out, it)
		}
	}
	return out, nil
}

type itemAtFn struct{ f *fake }

func (a itemAtFn) Do(_ context.Context, _ kernel.Principal, _ kernel.BranchID, seq inboxdomain.Seq) (inboxdomain.Item, error) {
	for _, it := range a.f.items {
		if it.Seq() == seq {
			return it, nil
		}
	}
	return inboxdomain.Item{}, inboxapp.ErrNotFound
}

type withdrawFn struct{ f *fake }

func (w withdrawFn) Do(_ context.Context, _ kernel.Principal, id inboxdomain.ItemID) error {
	for i := range w.f.items {
		if w.f.items[i].ID() == id {
			_, _, err := w.f.items[i].Withdraw()
			return err
		}
	}
	return inboxapp.ErrNotFound
}

type deliverFn struct{ f *fake }

func (s deliverFn) Do(_ context.Context, _ kernel.Principal, id inboxdomain.ItemID, d inboxdomain.Delivery) (inboxdomain.Item, error) {
	if s.f.setErr != nil {
		return inboxdomain.Item{}, s.f.setErr
	}
	for i := range s.f.items {
		if s.f.items[i].ID() == id {
			_, err := s.f.items[i].SetDelivery(d)
			return s.f.items[i], err
		}
	}
	return inboxdomain.Item{}, inboxapp.ErrNotFound
}

// PutImage stores by size, once failPuts stores have failed.
func (f *fake) PutImage(_ context.Context, o kernel.OwnerID, _ string, r io.Reader) (string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	if f.puts++; f.puts <= f.failPuts {
		return "", errors.New("store unavailable")
	}
	return fmt.Sprintf("u/%s/images/uploaded/%d.png", o, len(data)), nil
}

func (f *fake) Sign(_ context.Context, o kernel.OwnerID, key string) (filesapp.Signed, error) {
	if f.unsignable[key] {
		return filesapp.Signed{}, filesdomain.ErrForbiddenKey
	}
	return filesapp.Signed{URL: "https://signed/" + string(o) + "/" + key}, nil
}

func (f *fake) BranchOwner(_ context.Context, b kernel.BranchID) (kernel.OwnerID, error) {
	o, ok := f.owners[b]
	if !ok {
		return "", kit.ErrNoBranch
	}
	return o, nil
}

func (f *fake) serve(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	d := &deps{send: f, takeOver: f, turns: turnsFn{f}, itemAt: itemAtFn{f}, withdraw: withdrawFn{f},
		deliver: deliverFn{f}, owners: f, images: f, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mux := http.NewServeMux()
	d.register(mux)
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	mux.ServeHTTP(rec, r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: owner})))
	return rec
}
