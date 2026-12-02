package loop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/runevent"
)

// CUSTOM event names the loop sends besides those runevent names.
const (
	// RunRetryName announces a retry of a model request (old run_retry),
	// ProviderFallbackName a move to another channel (old
	// provider_fallback), RunStoppedName how the run stopped on its
	// channels, just before its RUN_ERROR (old run_stopped).
	RunRetryName         = "run_retry"
	ProviderFallbackName = "provider_fallback"
	RunStoppedName       = "run_stopped"
	// ContextStateName announces the active branch instructions hash whenever
	// an Epoch opens or a SetInstructions Delta commits.
	ContextStateName = "context_state"
)

// ContextState is the value of context_state.
type ContextState struct {
	InstructionsHash string `json:"instructions_hash"`
}

// ImageContent is the value of image_content (runevent.ImageContentName,
// old internal/api/chat.go). Key is the stored image's internal blob key;
// runevent.SignImages rewrites it to a fetchable url on each client stream.
type ImageContent struct {
	MessageID string `json:"messageId"`
	MIMEType  string `json:"mime_type"`
	Key       string `json:"key"`
}

// shownImage is one image of tool_result_metadata.images (old
// toolResultImagePayload).
type shownImage struct {
	MIMEType string `json:"mime_type"`
	Key      string `json:"key"`
}

// resultMedia stores the images of a tool result by key and returns them
// as the result node's parts, in order. An image the tool already stored
// keeps its key; inline bytes go through Attachments, idempotent per exec
// and part. An image that is neither is dropped: history holds keys only.
func (a *attempt) resultMedia(ctx context.Context, exec string, r *schema.ToolResult) (wire.Parts, error) {
	if r == nil {
		return nil, nil
	}
	var out wire.Parts
	for i, p := range r.Parts {
		if p.Type != schema.ToolPartTypeImage || p.Image == nil {
			continue
		}
		img := p.Image.MessagePartCommon
		var key string
		switch k, ok := msg.ToolBlobKey(p); {
		case ok:
			key = k
		case img.Base64Data != nil:
			k, err := a.putBase64(ctx, fmt.Sprintf("%s/%d", exec, i), img.MIMEType, *img.Base64Data)
			if err != nil {
				return nil, fmt.Errorf("store tool image: %w", err)
			}
			key = k
		default:
			a.d.log.Warn("tool image is not stored; dropped", "run", a.spec.Run, "exec", exec)
			continue
		}
		out = append(out, wire.Image{Key: key, Mime: img.MIMEType})
	}
	return out, nil
}

// shownImages lists a result node's images for its metadata.
func shownImages(n wire.Node) []shownImage {
	var out []shownImage
	for _, p := range n.Parts {
		if img, ok := p.(wire.Image); ok {
			out = append(out, shownImage{MIMEType: img.Mime, Key: img.Key})
		}
	}
	return out
}

// resultMetadata is the tool_result_metadata event of result node n, the
// display-only data a client shows with the result: n's display with its
// call's id, and its images. A node with neither has none (nil); a display
// that is not an object is an error.
func resultMetadata(n wire.Node) (*runevent.Event, error) {
	images := shownImages(n)
	if len(n.Display) == 0 && len(images) == 0 {
		return nil, nil
	}
	var m runevent.ToolResultMetadata
	if len(n.Display) > 0 {
		if err := json.Unmarshal(n.Display, &m); err != nil {
			return nil, fmt.Errorf("tool result display is not an object: %w", err)
		}
	}
	res, _ := n.Result()
	m.ToolCallID = res.CallID
	ev, err := runevent.NewCustom(runevent.ToolResultMetadataName, withImages(m, images))
	if err != nil {
		return nil, err
	}
	return &ev, nil
}

// withImages adds images to a tool_result_metadata value.
func withImages(m runevent.ToolResultMetadata, images []shownImage) any {
	if len(images) == 0 {
		return m
	}
	return struct {
		runevent.ToolResultMetadata
		Images []shownImage `json:"images"`
	}{m, images}
}

// imageContentEvents builds one image_content event per stored image of m.
func imageContentEvents(msgID string, m *schema.Message) ([]runevent.Event, error) {
	var out []runevent.Event
	for _, p := range m.AssistantGenMultiContent {
		if p.Image == nil {
			continue
		}
		key, ok := msg.OutputBlobKey(p)
		if !ok {
			continue
		}
		ev, err := runevent.NewCustom(runevent.ImageContentName, ImageContent{
			MessageID: msgID,
			MIMEType:  p.Image.MIMEType,
			Key:       key,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, nil
}

// emitImages sends one image_content per image of the committed reply m,
// whose images are stored by now. Caller holds mu.
func (a *attempt) emitImages(id string, m *schema.Message) {
	evs, err := imageContentEvents(id, m)
	if err != nil {
		a.d.log.Warn("image_content not encodable; not sent", "run", a.spec.Run, "err", err)
		return
	}
	for _, ev := range evs {
		a.emit(ev)
	}
}

// oneBody gives a reply with output parts one body: a provider that sends
// the text both as Content and as a text part sends it once, as the part;
// Content without a text part becomes the first part (model row 62).
func oneBody(m *schema.Message) {
	if len(m.AssistantGenMultiContent) == 0 || m.Content == "" {
		return
	}
	if partText(m) == "" {
		m.AssistantGenMultiContent = append([]schema.MessageOutputPart{
			{Type: schema.ChatMessagePartTypeText, Text: m.Content}}, m.AssistantGenMultiContent...)
	}
	m.Content = ""
}

// partText joins the text parts of a reply.
func partText(m *schema.Message) string {
	var b strings.Builder
	for _, p := range m.AssistantGenMultiContent {
		if p.Type == schema.ChatMessagePartTypeText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// storeMedia replaces inline model images with blob keys using keyPrefix
// for idempotency keys (e.g. M1, M2, or M1/fallback), outside the Tx and before
// it so history never stores raw image bytes.
func (a *attempt) storeMedia(ctx context.Context, keyPrefix string, m *schema.Message) error {
	if len(m.AssistantGenMultiContent) == 0 {
		return nil
	}
	parts := append([]schema.MessageOutputPart(nil), m.AssistantGenMultiContent...)
	for i, p := range parts {
		if p.Image == nil || p.Image.Base64Data == nil {
			continue
		}
		img := *p.Image
		key, err := a.putBase64(ctx, fmt.Sprintf("%s/%d", keyPrefix, i), img.MIMEType, *img.Base64Data)
		if err != nil {
			return fmt.Errorf("store model image: %w", err)
		}
		img.URL, img.Base64Data = nil, nil
		parts[i].Image = &img
		msg.SetOutputBlobKey(&parts[i], key)
	}
	m.AssistantGenMultiContent = parts
	return nil
}

func (a *attempt) putBase64(ctx context.Context, idem, mime, data string) (string, error) {
	return a.d.p.Attachments.Put(ctx, a.spec.Owner, idem, mime, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
}

// reuseStoredMedia replaces inline base64 images in dst with blob keys already
// stored while preparing Keep/Remnant, avoiding duplicate orphan blob uploads
// for the concurrent-stop fallback node.
func reuseStoredMedia(dst, keepRaw, keepStored, remRaw, remStored *schema.Message) {
	if dst == nil || len(dst.AssistantGenMultiContent) == 0 {
		return
	}
	type imgKey struct{ mime, data string }
	stored := map[imgKey]string{}
	collect := func(raw, out *schema.Message) {
		if raw == nil || out == nil {
			return
		}
		var rawImgs []*schema.MessageOutputImage
		var outParts []schema.MessageOutputPart
		for _, p := range raw.AssistantGenMultiContent {
			if p.Image != nil {
				rawImgs = append(rawImgs, p.Image)
			}
		}
		for _, p := range out.AssistantGenMultiContent {
			if p.Image != nil {
				outParts = append(outParts, p)
			}
		}
		for i := 0; i < len(rawImgs) && i < len(outParts); i++ {
			if key, ok := msg.OutputBlobKey(outParts[i]); ok && rawImgs[i].Base64Data != nil {
				stored[imgKey{rawImgs[i].MIMEType, *rawImgs[i].Base64Data}] = key
			}
		}
	}
	collect(keepRaw, keepStored)
	collect(remRaw, remStored)
	if len(stored) == 0 {
		return
	}
	parts := append([]schema.MessageOutputPart(nil), dst.AssistantGenMultiContent...)
	for i, p := range parts {
		if p.Image == nil || p.Image.Base64Data == nil {
			continue
		}
		if key, ok := stored[imgKey{p.Image.MIMEType, *p.Image.Base64Data}]; ok {
			img := *p.Image
			img.URL, img.Base64Data = nil, nil
			parts[i].Image = &img
			msg.SetOutputBlobKey(&parts[i], key)
		}
	}
	dst.AssistantGenMultiContent = parts
}
