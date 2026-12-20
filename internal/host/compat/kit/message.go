package kit

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// Old 400 codes of a message body.
const (
	CodeInvalidBody     = "invalid_request_body"
	CodeInvalidContent  = "invalid_content_format"
	CodeUnsupportedPart = "unsupported_content_part_type"
)

// InputError is a 400 of a message before admission; Code is empty for
// the old messages that carried none.
type InputError struct {
	Code, Msg string
}

func (e *InputError) Error() string { return e.Msg }

// BadInput is an InputError with a formatted text.
func BadInput(code, format string, args ...any) error {
	return &InputError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// AsInput reports whether err is a 400 of the body.
func AsInput(err error) (*InputError, bool) {
	var ie *InputError
	return ie, errors.As(err, &ie)
}

// InputMessage is one AG-UI message of the old chat and inbox bodies.
type InputMessage struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// Content is a parsed message before its images are stored. Text is the
// text parts joined as run joins them (rundomain.JoinText); Parts are
// every part in order.
type Content struct {
	Role  msg.RoleType
	Text  string
	Parts []Part
}

// Part is a text, a stored image (Key), a binary image (Data), or a stored file.
type Part struct {
	Text, Key, Data, MIME string
	Name, FileID          string
	Size                  int64
	Image, File, Binary   bool
}

// HasImage reports whether c has an image part.
func (c *Content) HasImage() bool {
	for _, p := range c.Parts {
		if p.Image {
			return true
		}
	}
	return false
}

// HasFile reports whether c has a non-image file attachment part.
func (c *Content) HasFile() bool {
	for _, p := range c.Parts {
		if p.File {
			return true
		}
	}
	return false
}

// HasBinary reports whether c has an inline binary image part that Message
// decodes and stores.
func (c *Content) HasBinary() bool {
	for _, p := range c.Parts {
		if p.Binary {
			return true
		}
	}
	return false
}

// ParseMessage is old parseRunAgentMessage, shared by the chat and inbox
// routes: the content is a part array (empty or null is no text), every
// image part is checked in the old order whatever the role, and the role
// is the old lenient rule. owner is the caller, whose prefix an s3_key
// must be under.
func ParseMessage(m InputMessage, owner kernel.OwnerID) (*Content, error) {
	text, parts, err := parseContent(m.Content, owner)
	if err != nil {
		return nil, err
	}
	return &Content{Role: ParseRole(m.Role), Text: text, Parts: parts}, nil
}

// ParseRole is the old role rule: system, assistant and tool by name,
// case-insensitively; anything else is the user.
func ParseRole(role string) msg.RoleType {
	switch r := msg.RoleType(strings.ToLower(strings.TrimSpace(role))); r {
	case "system", "assistant", "tool":
		return r
	}
	return "user"
}

// contentPart is one AG-UI part: text, binary {mimeType, data}, s3_key
// {s3Key, mimeType}, or file {s3Key/key, name, mimeType, size, fileId}.
type contentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
	S3Key    string `json:"s3Key"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	FileID   string `json:"fileId"`
}

func parseContent(raw json.RawMessage, owner kernel.OwnerID) (string, []Part, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", nil, nil
	}
	var parts []contentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", nil, BadInput(CodeInvalidContent, "unsupported message content format")
	}
	var texts []string
	var lim imageLimits
	out := make([]Part, 0, len(parts))
	for _, p := range parts {
		var part Part
		var err error
		switch t := strings.ToLower(strings.TrimSpace(p.Type)); t {
		case "text":
			texts = append(texts, p.Text)
			part = Part{Text: p.Text}
		case "binary":
			part = Part{Image: true, Binary: true, Data: p.Data, MIME: p.MimeType}
			err = lim.binary(part)
		case "s3_key":
			part = Part{Image: true, Key: strings.TrimSpace(p.S3Key), MIME: strings.ToLower(strings.TrimSpace(p.MimeType)), FileID: strings.TrimSpace(p.FileID), Size: p.Size}
			err = lim.key(&part, owner)
		case "file":
			key := strings.TrimSpace(p.S3Key)
			if key == "" {
				key = strings.TrimSpace(p.Key)
			}
			part = Part{
				File:   true,
				Key:    key,
				Name:   strings.TrimSpace(p.Name),
				MIME:   strings.ToLower(strings.TrimSpace(p.MimeType)),
				Size:   p.Size,
				FileID: strings.TrimSpace(p.FileID),
			}
			err = checkFileKey(&part, owner)
		default:
			err = BadInput(CodeUnsupportedPart, "unsupported content part type: %s", p.Type)
		}
		if err != nil {
			return "", nil, err
		}
		out = append(out, part)
	}
	return rundomain.JoinText(texts), out, nil
}
