package inbox

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// maxBody bounds a POST body at twice the largest item, as the old route.
const maxBody = 2 * inboxdomain.MaxItemBytes

// queue queues the message as a next_call Turn under its submission id,
// busy branch or idle, as the old QueueMessage did (Wake): the branch's
// run, or a wake run, claims and delivers it. 201 with the item.
func (d *deps) queue(w http.ResponseWriter, r *http.Request) {
	p, b, ok := d.session(w, r)
	if !ok {
		return
	}
	var in inputMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
		badBody(w, err)
		return
	}
	c, err := in.parse(p.Owner)
	var m, sent *msg.Message
	if err == nil && c.HasBinary() {
		sent, err = c.Sent()
	}
	if err == nil {
		m, err = c.Message(r.Context(), d.images, p.Owner)
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	key, err := kit.AdmitKey(in.SubmissionID)
	if err != nil {
		d.fail(w, err)
		return
	}
	if key == "" {
		key = newKey()
	}
	_, err = d.send.Send(r.Context(), p, runapp.SendInput{Branch: b, Key: key, Message: m, Sent: sent, Queue: true})
	if errors.Is(err, rundomain.ErrRunCancelled) {
		// A stop under the submission id came first: nothing was queued.
		err = fmt.Errorf("%w: %w", errNotPending, err)
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	items, err := d.turns.Do(r.Context(), p, b, inboxdomain.IdempotencyKey(key))
	if err == nil && len(items) == 0 {
		err = fmt.Errorf("compat: queued turn %s not found", key)
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	kit.JSON(w, http.StatusCreated, d.viewOf(r.Context(), p.Owner, items[0]))
}

// list answers {items}: the pending and recent settled user messages the
// inbox queued, or the one queued under submission_id.
func (d *deps) list(w http.ResponseWriter, r *http.Request) {
	p, b, ok := d.session(w, r)
	if !ok {
		return
	}
	k, err := kit.AdmitKey(r.URL.Query().Get("submission_id"))
	if err != nil {
		d.fail(w, err)
		return
	}
	key := inboxdomain.IdempotencyKey(k)
	items, err := d.turns.Do(r.Context(), p, b, key)
	if err != nil {
		d.fail(w, err)
		return
	}
	out := make([]view, len(items))
	for i, it := range items {
		out[i] = d.viewOf(r.Context(), p.Owner, it)
	}
	kit.JSON(w, http.StatusOK, map[string]any{"items": out})
}

// withdrawItem withdraws a pending Turn; a withdrawn one is withdrawn
// again. A delivered one is no error: it answers the item as it is now,
// as old internal/service/inbox.go:207-227 WithdrawQueuedMessage did (its
// 409 was for a pending item a running run held, which the server has no state
// for: a claimed item is delivered).
func (d *deps) withdrawItem(w http.ResponseWriter, r *http.Request) {
	p, it, ok := d.item(w, r)
	if !ok {
		return
	}
	err := d.withdraw.Do(r.Context(), p, it.ID())
	if errors.Is(err, inboxdomain.ErrItemClaimed) {
		if it, err = d.itemAt.Do(r.Context(), p, it.Branch(), it.Seq()); err == nil {
			kit.JSON(w, http.StatusOK, d.viewOf(r.Context(), p.Owner, it))
			return
		}
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	v := d.viewOf(r.Context(), p.Owner, it)
	v.Status = statusWithdrawn
	kit.JSON(w, http.StatusOK, v)
}

// setDelivery takes {deliver: now|next_call|run_end}; now on a busy branch
// also takes over its run, so the turn reaches the model at the next call.
func (d *deps) setDelivery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Deliver inboxdomain.Delivery `json:"deliver"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		badBody(w, err)
		return
	}
	if _, err := inboxdomain.ModeOf(body.Deliver); err != nil {
		kit.Error(w, d.log, kit.CodeInvalidInboxItem, errors.New("deliver must be now, next_call or run_end"))
		return
	}
	p, it, ok := d.item(w, r)
	if !ok {
		return
	}
	got, err := d.deliver.Do(r.Context(), p, it.ID(), body.Deliver)
	if err == nil && body.Deliver == inboxdomain.DeliverNow {
		err = d.takeOver.TakeOver(r.Context(), p, it.Branch())
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	kit.JSON(w, http.StatusOK, d.viewOf(r.Context(), p.Owner, got))
}

// item resolves the path's session and item seq to a Turn of the caller.
// A seq that is not a number matches no route (404); one past int64 is 400.
func (d *deps) item(w http.ResponseWriter, r *http.Request) (kernel.Principal, inboxdomain.Item, bool) {
	seq, err := strconv.ParseInt(r.PathValue("item"), 10, 64)
	if err != nil {
		code := kit.CodeNotFound
		if errors.Is(err, strconv.ErrRange) {
			code = kit.CodeInvalidInboxItem
		}
		kit.Error(w, d.log, code, fmt.Errorf("invalid inbox item id: %w", err))
		return kernel.Principal{}, inboxdomain.Item{}, false
	}
	p, b, ok := d.session(w, r)
	if !ok {
		return p, inboxdomain.Item{}, false
	}
	it, err := d.itemAt.Do(r.Context(), p, b, inboxdomain.Seq(seq))
	if err == nil && it.Kind() != inboxdomain.Turn {
		err = fmt.Errorf("%w: item %d", inboxapp.ErrNotFound, seq)
	}
	if err != nil {
		d.fail(w, err)
		return p, inboxdomain.Item{}, false
	}
	return p, it, true
}

// badBody is the old 400 of a body that is not JSON.
func badBody(w http.ResponseWriter, err error) {
	kit.JSON(w, http.StatusBadRequest, map[string]string{"code": codeInvalidBody, "error": "invalid request body: " + err.Error()})
}

// newKey is the admit key of a message the client gave no submission id.
func newKey() rundomain.AdmitKey {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return rundomain.AdmitKey(kit.GeneratedKey + hex.EncodeToString(b[:]))
}
