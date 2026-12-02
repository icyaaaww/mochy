package inbox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

var (
	errForbidden   = errors.New("forbidden")
	errInvalidItem = errors.New("invalid inbox item")
	errNotPending  = errors.New("inbox item is no longer pending")
)

// codeInvalidBody is the old code of a body that is not JSON.
const codeInvalidBody = "invalid_request_body"

// Old item statuses.
const (
	statusPending   = "pending"
	statusDelivered = "delivered"
	statusWithdrawn = "withdrawn"
)

// view is the old QueuedMessage: id is the item's seq; a delivered item
// carries the message_id its history message has.
type view struct {
	ID           int64               `json:"id"`
	Message      *msg.Message        `json:"message"`
	Deliver      string              `json:"deliver,omitempty"`
	SubmissionID string              `json:"submission_id,omitempty"`
	Status       string              `json:"status,omitempty"`
	MessageID    string              `json:"message_id,omitempty"`
	Model        string              `json:"model,omitempty"`
	ImageParams  *kernel.ImageParams `json:"image_params,omitempty"`
}

var statuses = map[inboxdomain.ItemState]string{
	inboxdomain.StatePending: statusPending, inboxdomain.StateClaimed: statusDelivered, inboxdomain.StateWithdrawn: statusWithdrawn,
}

// kindUserMessage is the old kind of a queued Turn.
const kindUserMessage = "user_message"

// viewOf is it as the old QueuedMessage: a delivered item names the
// history message the old delivery wrote (kit.QueuedMessage), and any
// stored image attachments are signed for the owner.
func (d *deps) viewOf(ctx context.Context, owner kernel.OwnerID, it inboxdomain.Item) view {
	claimed := it.State() == inboxdomain.StateClaimed
	c := it.Content()
	var sign func(string) (string, error)
	if d.images != nil {
		sign = func(key string) (string, error) {
			s, err := d.images.Sign(ctx, owner, key)
			if err != nil {
				d.log.WarnContext(ctx, "compat/inbox: sign image", "key", key, "err", err)
				return "", err
			}
			return s.URL, nil
		}
	}
	v := view{ID: int64(it.Seq()), Deliver: string(it.Delivery()), SubmissionID: kit.SubmissionOf(string(it.Key())),
		Status:      statuses[it.State()],
		Message:     kit.QueuedMessageWithFiles(int64(it.Seq()), kindUserMessage, string(it.Key()), c.Text, c.Files, claimed, sign),
		Model:       c.Model,
		ImageParams: c.ImageParams}
	if claimed {
		v.MessageID = inboxapp.StreamMessageID(it)
	}
	return v
}

// inputMessage is the AG-UI user message the old POST takes, with the
// client's submission id beside it.
type inputMessage struct {
	SubmissionID string `json:"submission_id,omitempty"`
	kit.InputMessage
}

// maxSubmissionID is the old bound on a submission id (biz/inbox.go:157).
const maxSubmissionID = 200

// errNotUser is the old 400 of a message that is not the user's.
var errNotUser = errors.New("only user messages can be queued")

// parse reads m as the chat route does (old queueMessage called
// parseRunAgentMessage): a refused part or a role other than the user's
// is the old 400 without a code. The old Validate then refuses a long
// submission id and a message with neither text nor image.
func (m inputMessage) parse(owner kernel.OwnerID) (*kit.Content, error) {
	c, err := kit.ParseMessage(m.InputMessage, owner)
	if err == nil && c.Role != "user" {
		err = &kit.InputError{Msg: errNotUser.Error()}
	}
	switch {
	case err != nil:
		return nil, err
	case len(m.SubmissionID) > maxSubmissionID:
		return nil, fmt.Errorf("%w: submission_id is too long", errInvalidItem)
	case strings.TrimSpace(c.Text) == "" && !c.HasImage():
		return nil, fmt.Errorf("%w: user_message needs content", errInvalidItem)
	}
	return c, nil
}

// fail answers err with the old inbox error table.
func (d *deps) fail(w http.ResponseWriter, err error) {
	code := kit.CodeInternal
	switch {
	case errors.Is(err, errInvalidItem), errors.Is(err, inboxdomain.ErrItemTooLarge),
		errors.Is(err, inboxdomain.ErrInvalidDelivery), errors.Is(err, inboxdomain.ErrNotPromotable),
		errors.Is(err, runapp.ErrUnsupportedContent), errors.Is(err, inboxdomain.ErrEmptyContent):
		code = kit.CodeInvalidInboxItem
	case errors.Is(err, inboxdomain.ErrInboxFull):
		code = kit.CodeInboxCapacity
	case errors.Is(err, kit.ErrNoBranch), errors.Is(err, inboxapp.ErrNotFound),
		errors.Is(err, wire.ErrBranchDeleted), errors.Is(err, rundomain.ErrRunNotFound):
		code = kit.CodeNotFound
	case errors.Is(err, inboxdomain.ErrNotPending), errors.Is(err, inboxdomain.ErrItemClaimed),
		errors.Is(err, errNotPending):
		code = kit.CodeInboxNotPending
	case errors.Is(err, rundomain.ErrIdempotencyConflict), errors.Is(err, runapp.ErrAdmitKeyTaken):
		code = kit.CodeRunConflict
	}
	if ie, ok := kit.ImageInput(err); ok && code == kit.CodeInternal {
		// An image admission refuses was the old parser's 400.
		err = &kit.InputError{Msg: ie.Msg}
	}
	if ie, ok := kit.AsInput(err); ok {
		kit.JSON(w, http.StatusBadRequest, map[string]string{"error": ie.Msg})
		return
	}
	kit.Error(w, d.log, code, err)
}
