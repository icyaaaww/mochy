package kit

import (
	"strings"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// GeneratedKey prefixes the admit key of a message queued without a
// submission id; AdmitKey refuses every client id with ':', so none maps
// to it.
const GeneratedKey = "inbox:"

// SubmissionOf is the old submission id of a message queued under key, ""
// for a generated key. Every old view of a queued message reads it here.
func SubmissionOf(key string) string {
	if strings.HasPrefix(key, GeneratedKey) {
		return ""
	}
	return key
}

// Old message.extra keys of a queued turn.
const (
	extraInboxID    = "_inbox_id"
	extraInboxKind  = "_inbox_kind"
	extraSubmission = "_inbox_submission_id"
	extraMessageUID = "_message_uid"
)

// QueuedMessage is the old user message of an inbox item of kind seq
// queued under key: pending or withdrawn it carries only the submission
// id the client gave; delivered, the tags the old delivery wrote, with
// its uid the delivered node's ClientID.
func QueuedMessage(seq int64, kind, key, content string, delivered bool) *msg.Message {
	m := &msg.Message{Role: "user", Content: content}
	sub := SubmissionOf(key)
	switch {
	case delivered:
		m.Extra = map[string]any{extraInboxID: seq, extraInboxKind: kind,
			extraSubmission: sub, extraMessageUID: wire.InboxClientID(seq)}
	case sub != "":
		m.Extra = map[string]any{extraSubmission: sub}
	}
	return m
}

// extraS3Key is the old image Extra key naming the stored object.
const extraS3Key = "s3_key"

// QueuedMessageWithFiles is QueuedMessage carrying its image entries
// (inboxdomain.ParseFile) as user_input_multi_content: a stored one signed
// with sign when non-nil, keeping its s3_key without url when that fails;
// an inline one as its base64.
func QueuedMessageWithFiles(seq int64, kind, key, content string, files []string, delivered bool, sign func(string) (string, error)) *msg.Message {
	m := QueuedMessage(seq, kind, key, content, delivered)
	if len(files) == 0 {
		return m
	}
	parts := make([]msg.MessageInputPart, 0, len(files)+1)
	if content != "" {
		parts = append(parts, msg.MessageInputPart{Type: "text", Text: content})
	}
	for _, f := range files {
		mime, objKey, data, ok := inboxdomain.ParseFile(f)
		if !ok {
			mime, objKey, data = "", f, ""
		}
		if data != "" {
			// An image whose store failed shows its bytes, as the old
			// history kept them.
			img := &msg.MessageInputImage{MessagePartCommon: msg.MessagePartCommon{MIMEType: mime, Base64Data: &data}}
			parts = append(parts, msg.MessageInputPart{Type: "image_url", Image: img})
			continue
		}
		parts = append(parts, msg.MessageInputPart{Type: "image_url", Image: StoredImage(mime, objKey, sign)})
	}
	m.UserInputMultiContent = parts
	return m
}

// StoredImage is a stored image in the old wire shape: its key in
// extra.s3_key, and a signed GET as its url when sign is non-nil and signs
// it. The old client never reads the server's internal blob reference.
func StoredImage(mime, key string, sign func(string) (string, error)) *msg.MessageInputImage {
	img := &msg.MessageInputImage{MessagePartCommon: msg.MessagePartCommon{MIMEType: mime}}
	//lint:ignore SA1019 the old wire shape carries s3_key in image.extra
	img.Extra = map[string]any{extraS3Key: key}
	if sign != nil {
		if u, err := sign(key); err == nil && u != "" {
			img.URL = &u
		}
	}
	return img
}
