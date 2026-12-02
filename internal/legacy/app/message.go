package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	ldomain "github.com/mochyai/mochy/internal/legacy/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// Images stores an image by content for an owner and returns its key;
// files' Keys.PutImage is one.
type Images interface {
	PutImage(ctx context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error)
}

// The old message_data extra keys history reads.
const (
	extraHidden     = "hidden"
	extraDisplay    = "_display"
	extraReasoning  = "_reasoning_ms"
	extraIncomplete = "_incomplete"
	extraSuperseded = "_superseded"
	extraUID        = "_message_uid"
	extraS3Key      = "s3_key"
)

// converter turns one owner's old rows into restore values.
type converter struct {
	owner    kernel.OwnerID
	src      V0
	blobs    V0Blobs
	images   Images
	registry *wire.Registry
	report   *Report
	ids      map[kernel.NodeID]bool
	// own are the agents imported as the owner's presets, whose names the
	// history reads now.
	own map[string]bool
}

// node is one old message as a history node. Its id is the message uid an
// assistant reply carried, else m<id>; a hidden user message is context
// the model saw and the user did not (an injection); images are stored as
// blobs; the extra keys the old history read become the node's fields,
// and of the rest only what a provider may receive back is kept.
func (c *converter) node(ctx context.Context, m Message) (wire.Node, error) {
	var em msg.Message
	if err := json.Unmarshal(m.Data, &em); err != nil {
		return wire.Node{}, fmt.Errorf("%w: message_data: %w", ErrTreeShape, err)
	}
	if em.Role == "" {
		em.Role = msg.RoleType(m.Role)
	}
	role, ok := map[msg.RoleType]wire.Role{"user": wire.RoleUser, "assistant": wire.RoleAssistant, "tool": wire.RoleTool}[em.Role]
	if !ok {
		return wire.Node{}, fmt.Errorf("%w: role %q", errSkipped, em.Role)
	}
	extra := em.Extra
	em.Extra = nil
	mode, agent := ldomain.Mode(m.Role, m.Mode, m.AgentID)
	meta := msg.NodeMeta{Kind: role, Origin: wire.Origin{Agent: agent, Mode: mode, Model: m.Model}}
	// The old history named an agent whoever made it; one the owner was
	// not given keeps the name it showed, which can no longer change.
	if agent != "" && !c.own[agent] {
		meta.Origin.AgentName = m.AgentName
	}
	// The history shows every message's model column as it was, as the
	// old one did, not the catalog name of the model it names.
	meta.Origin.Upstream = m.Model
	if hidden, _ := extra[extraHidden].(bool); hidden {
		if role == wire.RoleUser {
			meta.Kind = wire.RoleInjection
		} else {
			c.report.HiddenShown++
		}
	}
	if d, ok := extra[extraDisplay]; ok && d != nil {
		if b, err := json.Marshal(d); err == nil {
			meta.Display = b
		}
	}
	if ms, ok := extra[extraReasoning].(float64); ok {
		meta.ReasoningMs = int64(ms)
	}
	meta.Incomplete, _ = extra[extraIncomplete].(bool)
	meta.Superseded, _ = extra[extraSuperseded].(bool)
	uid, _ := extra[extraUID].(string)
	id := c.nodeID(m.ID, role, uid)
	if role == wire.RoleTool || role == wire.RoleUser && meta.Kind != wire.RoleInjection {
		meta.ClientID = uid
	}
	if rm := em.ResponseMeta; rm != nil {
		meta.FinishReason = rm.FinishReason
		if u := rm.Usage; u != nil {
			meta.Usage = &wire.TokenUsage{Input: int64(u.PromptTokens), CacheRead: int64(u.PromptTokenDetails.CachedTokens),
				CacheWrite: int64(u.PromptTokenDetails.CacheWriteTokens), Output: int64(u.CompletionTokens),
				Reasoning: int64(u.CompletionTokensDetails.ReasoningTokens), Total: int64(u.TotalTokens)}
		}
	}
	em.ResponseMeta, em.Name = nil, ""
	extra = liftPartSignatures(extra, em.AssistantGenMultiContent)
	if err := c.media(ctx, &em); err != nil {
		return wire.Node{}, err
	}
	provider, err := c.providerExtras(liftCallSignatures(extra, em.ToolCalls))
	if err != nil {
		return wire.Node{}, fmt.Errorf("%w: extra: %w", ErrTreeShape, err)
	}
	em.Extra = provider
	n, err := msg.ToWire(c.registry, msg.Node{ID: id, Meta: meta, Msg: &em})
	if err != nil {
		return wire.Node{}, fmt.Errorf("%w: %w", ErrTreeShape, err)
	}
	return n, nil
}

// Gemini's thought signature key, and the keys this server keeps a reply's part
// signatures under, in part order, and its call signatures under, by call
// id (model/data/protocol geminiSignature, geminiPartSignatures and
// geminiCallSignatures; legacy may not import that package).
const (
	geminiSignature      = "gemini_thought_signature"
	geminiPartSignatures = "gemini_part_signatures"
	geminiCallSignatures = "gemini_call_signatures"
)

// liftPartSignatures adds to the reply's extra the Gemini signatures its
// old output parts kept on themselves, one entry per part that is not
// reasoning (null where it had none), as this server keeps them; history stores no
// part extra, so without this a continued image round would send its
// parts unsigned. It runs before media, which replaces a lost image's
// part in place.
func liftPartSignatures(extra map[string]any, parts []msg.MessageOutputPart) map[string]any {
	var sigs []any
	signed := false
	for i := range parts {
		p := &parts[i]
		if p.Type == "reasoning" {
			continue
		}
		sig, ok := p.Extra[geminiSignature]
		sigs = append(sigs, sig)
		if ok && sig != nil {
			signed = true
			delete(p.Extra, geminiSignature)
		}
	}
	if !signed {
		return extra
	}
	out := maps.Clone(extra)
	if out == nil {
		out = map[string]any{}
	}
	out[geminiPartSignatures] = sigs
	return out
}

// liftCallSignatures adds to the reply's extra the Gemini signatures its
// old calls kept on themselves, by call id, as this server keeps them; history
// stores no call extra, so without this a continued reply would send its
// calls unsigned.
func liftCallSignatures(extra map[string]any, calls []msg.ToolCall) map[string]any {
	sigs := map[string]any{}
	for _, tc := range calls {
		if sig, ok := tc.Extra[geminiSignature]; ok && tc.ID != "" {
			sigs[tc.ID] = sig
		}
	}
	if len(sigs) == 0 {
		return extra
	}
	out := maps.Clone(extra)
	if out == nil {
		out = map[string]any{}
	}
	out[geminiCallSignatures] = sigs
	return out
}

// errSkipped is a message history does not keep: a system message, which
// no run ever sent from history, the configuration built it.
var errSkipped = errors.New("legacy: message not kept")

// nodeID is the assistant reply's uid when it is a well-formed id not
// taken yet; a reply kept without one (before the old system named
// replies) is wire.UnnamedReply, which history shows without a uid as the
// old one did; anything else is m<id>.
func (c *converter) nodeID(id int64, role wire.Role, uid string) kernel.NodeID {
	if role == wire.RoleAssistant {
		if n, err := kernel.ParseID[kernel.NodeID](uid); err == nil && !c.ids[n] {
			c.ids[n] = true
			return n
		}
	}
	n := kernel.NodeID(fmt.Sprintf("m%d", id))
	if role == wire.RoleAssistant && uid == "" {
		n = wire.UnnamedReply(id)
	}
	c.ids[n] = true
	return n
}

// providerExtras are the extra keys a provider may receive back, those
// the registry knows (eino's own start with _, as the Claude thinking
// signature), as their codecs read them from the old JSON; the old
// system's own keys are not registered, they are history fields or state
// the new system keeps elsewhere.
func (c *converter) providerExtras(extra map[string]any) (map[string]any, error) {
	old := wire.Extras{}
	for k, v := range extra {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		if old.Values == nil {
			old.Values = map[string]json.RawMessage{}
		}
		old.Values[k] = b
	}
	return c.registry.Decode(old)
}

// media gives the message the content history can hold: a user message
// keeps its parts alone, its text joined into them as the old one kept
// both; each image becomes a stored blob, from its inline bytes or from
// the old store; an image neither has is a text note.
func (c *converter) media(ctx context.Context, m *msg.Message) error {
	if len(m.MultiContent) > 0 && len(m.UserInputMultiContent) == 0 && m.Role != "assistant" {
		for _, p := range m.MultiContent {
			in := msg.MessageInputPart{Type: p.Type, Text: p.Text}
			if p.ImageURL != nil {
				url := p.ImageURL.URL
				in.Image = &msg.MessageInputImage{MessagePartCommon: msg.MessagePartCommon{URL: &url, MIMEType: p.ImageURL.MIMEType}}
			}
			m.UserInputMultiContent = append(m.UserInputMultiContent, in)
		}
	}
	m.MultiContent = nil
	if len(m.UserInputMultiContent) > 0 && m.Role == "user" {
		if m.Content != "" && !hasText(m.UserInputMultiContent) {
			m.UserInputMultiContent = append([]msg.MessageInputPart{{Type: "text", Text: m.Content}}, m.UserInputMultiContent...)
		}
		m.Content = ""
	}
	oneOutputBody(m)
	for i := range m.UserInputMultiContent {
		p := &m.UserInputMultiContent[i]
		if p.Image == nil {
			continue
		}
		key, mime, ok, err := c.image(ctx, &p.Image.MessagePartCommon)
		if err != nil {
			return err
		}
		if !ok {
			*p = msg.MessageInputPart{Type: "text", Text: missingImage}
			continue
		}
		p.Image.MessagePartCommon = msg.MessagePartCommon{MIMEType: mime}
		msg.SetInputBlobKey(p, key)
	}
	for i := range m.AssistantGenMultiContent {
		p := &m.AssistantGenMultiContent[i]
		if p.Image == nil {
			continue
		}
		key, mime, ok, err := c.image(ctx, &p.Image.MessagePartCommon)
		if err != nil {
			return err
		}
		if !ok {
			*p = msg.MessageOutputPart{Type: "text", Text: missingImage}
			continue
		}
		p.Image.MessagePartCommon = msg.MessagePartCommon{MIMEType: mime}
		msg.SetOutputBlobKey(p, key)
	}
	return nil
}

// oneOutputBody gives a reply that kept its text twice one body, its
// parts: the old stream stored content beside output parts that held the
// same text (Gemini's chunks), or beside reasoning-only parts, whose text
// reasoning_content repeated (the Responses API's); its text follows the
// reasoning, as the model sent it. Content the parts contradict is left
// for the history to refuse.
func oneOutputBody(m *msg.Message) {
	if len(m.AssistantGenMultiContent) == 0 {
		return
	}
	var text, thought strings.Builder
	onlyReasoning := true
	for _, p := range m.AssistantGenMultiContent {
		switch {
		case p.Type == "text":
			text.WriteString(p.Text)
			onlyReasoning = false
		case p.Type == "reasoning" && p.Reasoning != nil:
			thought.WriteString(p.Reasoning.Text)
		default:
			onlyReasoning = false
		}
	}
	if m.ReasoningContent != "" && m.ReasoningContent == thought.String() {
		m.ReasoningContent = ""
	}
	switch {
	case m.Content == "":
	case m.Content == text.String():
		m.Content = ""
	case onlyReasoning:
		m.AssistantGenMultiContent = append(m.AssistantGenMultiContent, msg.MessageOutputPart{Type: "text", Text: m.Content})
		m.Content = ""
	}
}

// missingImage stands in for an image whose bytes are in neither the
// message nor the old store.
const missingImage = "[image not kept]"

func hasText(ps []msg.MessageInputPart) bool {
	for _, p := range ps {
		if p.Type == "text" && p.Text != "" {
			return true
		}
	}
	return false
}

// image stores the part's bytes and returns the stored blob key and MIME type;
// ok is false when it has no bytes to store.
func (c *converter) image(ctx context.Context, p *msg.MessagePartCommon) (string, string, bool, error) {
	var data []byte
	mime := p.MIMEType
	//lint:ignore SA1019 the old messages name a stored image in extra
	key, _ := p.Extra[extraS3Key].(string)
	switch {
	case p.Base64Data != nil:
		b, err := rundomain.DecodeBase64(*p.Base64Data)
		if err != nil {
			c.report.MissingImages++
			return "", "", false, nil
		}
		data = b
	case key != "":
		b, err := c.blobs.Get(ctx, key)
		if errors.Is(err, fs.ErrNotExist) {
			c.report.MissingImages++
			return "", "", false, nil
		}
		if err != nil {
			return "", "", false, err
		}
		data = b
	case p.URL != nil && strings.HasPrefix(*p.URL, "data:"):
		b, m, err := rundomain.DecodeImage(*p.URL, mime)
		if err != nil {
			c.report.MissingImages++
			return "", "", false, nil
		}
		data, mime = b, m
	default:
		c.report.MissingImages++
		return "", "", false, nil
	}
	stored := mime
	if stored == "" {
		stored = "application/octet-stream"
	}
	k, err := c.images.PutImage(ctx, c.owner, stored, bytes.NewReader(data))
	if err != nil {
		return "", "", false, fmt.Errorf("legacy: store image: %w", err)
	}
	c.report.Images++
	return k, mime, true, nil
}
