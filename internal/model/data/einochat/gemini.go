package einochat

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/cloudwego/eino-ext/components/model/gemini"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
	"google.golang.org/genai"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// google is the Gemini API row (old formatFactories "google"): Gemini's
// own format, the one that carries thought signatures (memory-1#56). A
// functionResponse carries images itself.
var google = format{
	newClient:  newGemini,
	slot:       egress.AuthSlot{Header: "x-goog-api-key"},
	toolImages: true,
	found:      geminiFound,
}

// The Extra keys of a Gemini reply's thought signatures. The client keeps
// a reply's under geminiSignature on the message only when it has no
// output parts; otherwise each part keeps its own, and each functionCall
// its own on its ToolCall. History stores neither a part's nor a call's
// Extra, so they move onto the message: geminiPartSignatures, one entry
// per output part that is not reasoning, nil where the part had none, and
// geminiCallSignatures, by call id.
const (
	geminiSignature      = "gemini_thought_signature"
	geminiPartSignatures = "gemini_part_signatures"
	geminiCallSignatures = "gemini_call_signatures"
)

// untimedStreamKey must equal msg.UntimedStreamKey, which the loop reads;
// einochat may not import msg (05-layout), so the value is repeated here.
const untimedStreamKey = "_untimed_stream"

// newGemini builds a Gemini API client (old newGemini). The genai client
// reads no environment and does not retry; responses lose their draft
// images. Thinking is the client's, the channel's params extra body
// fields. No configuration declares response modalities: Google's default
// per model holds, and image models still answer with images (commits-2#3).
// A search request carries the google_search tool.
func newGemini(ctx context.Context, cfg app.ModelConfig, hc *http.Client) (einomodel.ToolCallingChatModel, error) {
	filtered := *hc
	filtered.Transport = thoughtImageFilter{base: hc.Transport}
	opts := genai.HTTPOptions{BaseURL: cfg.BaseURL}
	if len(cfg.Params) > 0 {
		opts.ExtraBody = make(map[string]any, len(cfg.Params))
		for k, v := range cfg.Params {
			opts.ExtraBody[k] = v
		}
	}
	gc, err := genai.NewClient(ctx, &genai.ClientConfig{APIKey: egress.PlaceholderKey, Backend: genai.BackendGeminiAPI,
		HTTPClient: &filtered, HTTPOptions: opts})
	if err != nil {
		return nil, fmt.Errorf("einochat: gemini client: %w", err)
	}
	gcfg := &gemini.Config{Client: gc, Model: cfg.Upstream, ThinkingConfig: geminiThinking(cfg)}
	if cfg.Effort != "" {
		gcfg.ThinkingConfig = &genai.ThinkingConfig{ThinkingLevel: genai.ThinkingLevel(strings.ToUpper(cfg.Effort))}
	}
	if cfg.Search != nil {
		gcfg.EnableGoogleSearch = &genai.GoogleSearch{}
	}
	if cfg.Output != nil {
		gcfg.ResponseJSONSchema = &jsonschema.Schema{}
		if err := json.Unmarshal(cfg.Output.Schema, gcfg.ResponseJSONSchema); err != nil {
			return nil, fmt.Errorf("einochat: output schema: %w", err)
		}
	}
	raw, err := gemini.NewChatModel(ctx, gcfg)
	if err != nil {
		return nil, err
	}
	return &geminiModel{raw: raw, generateOnly: generateOnly(cfg.Upstream), noTools: gemini2xImage(cfg.Upstream)}, nil
}

// geminiFound is what a reply's Google searches found: the web pages of
// its grounding chunks. Their URIs are Google's redirect links, so Site is
// the page's domain where Google reports it (Vertex AI), else the title
// when it is a bare host name, as the Gemini API's titles usually are.
func geminiFound(m *schema.Message) app.SearchFound {
	var found app.SearchFound
	if gm := gemini.GetGroundMetadata(m); gm != nil {
		for _, c := range gm.GroundingChunks {
			if c != nil && c.Web != nil && c.Web.URI != "" {
				site := c.Web.Domain
				if site == "" && !strings.ContainsAny(c.Web.Title, " /:") && strings.Contains(c.Web.Title, ".") {
					site = c.Web.Title
				}
				found.Hits = append(found.Hits, domain.SearchHit{Title: c.Web.Title, URL: c.Web.URI, Site: site})
			}
		}
	}
	return found
}

// geminiThinking is the thinking config cfg sends (old
// injectThinkingConfig, commits-1#7): none unset, as Gemini then thinks
// dynamically, its default; a level is Gemini's thinking level (its enum
// is upper case), thoughts shown, or thinking only for a family without
// effort words. Gemini's ladder is low to high, so off and minimal go as
// low and nothing above high is sent. Off on a user's ladder is a zero
// budget, Gemini's own way to stop thinking.
func geminiThinking(cfg app.ModelConfig) *genai.ThinkingConfig {
	level := familyLevel(cfg)
	switch {
	case level == "":
		return nil
	case level == kernel.ThinkingOff:
		return &genai.ThinkingConfig{ThinkingBudget: genai.Ptr[int32](0)}
	}
	c := &genai.ThinkingConfig{IncludeThoughts: true}
	if cfg.CustomThinking || familyEffort(cfg.Family.Name) {
		c.ThinkingLevel = genai.ThinkingLevel(strings.ToUpper(string(level)))
	}
	return c
}

// geminiModel keeps the signatures of a reply's calls on the message and
// gives them back to the calls before a request; a model that only
// generates is streamed by cutting its whole reply into frames; a 2.x
// image model is bound no tools.
type geminiModel struct {
	raw                   einomodel.ToolCallingChatModel
	generateOnly, noTools bool
}

func (m *geminiModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	out, err := m.raw.Generate(ctx, withSignatures(input), opts...)
	if err != nil {
		return nil, err
	}
	liftCallSignatures(out)
	liftPartSignatures(out)
	return out, nil
}

func (m *geminiModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (
	*schema.StreamReader[*schema.Message], error) {
	if m.generateOnly {
		out, err := m.Generate(ctx, input, opts...)
		if err != nil {
			return nil, err
		}
		return schema.StreamReaderFromArray(simulatedChunks(out)), nil
	}
	sr, err := m.raw.Stream(ctx, withSignatures(input), opts...)
	if err != nil {
		return nil, err
	}
	signed := false
	return schema.StreamReaderWithConvert(sr, func(c *schema.Message) (*schema.Message, error) {
		liftCallSignatures(c)
		signed = liftChunkSignature(c, signed)
		return c, nil
	}), nil
}

// WithTools binds no tools to a 2.x image model, which has no function
// calling (old geminiAdapter.WithTools).
func (m *geminiModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	if len(tools) == 0 || m.noTools {
		return m, nil
	}
	raw, err := m.raw.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &geminiModel{raw: raw, generateOnly: m.generateOnly}, nil
}

// liftCallSignatures moves each call's signature onto m, by call id.
func liftCallSignatures(m *schema.Message) {
	if m == nil {
		return
	}
	var sigs map[string][]byte
	for i := range m.ToolCalls {
		tc := &m.ToolCalls[i]
		sig, ok := tc.Extra[geminiSignature].([]byte)
		if !ok {
			continue
		}
		if sigs == nil {
			sigs = map[string][]byte{}
		}
		sigs[tc.ID] = sig
		delete(tc.Extra, geminiSignature)
		if len(tc.Extra) == 0 {
			tc.Extra = nil
		}
	}
	if sigs == nil {
		return
	}
	if m.Extra == nil {
		m.Extra = map[string]any{}
	}
	m.Extra[geminiCallSignatures] = sigs
}

// withCallSignatures gives the calls of each reply their signatures back,
// copying the messages and calls it changes.
func withCallSignatures(input []*schema.Message) []*schema.Message {
	var out []*schema.Message
	for i, m := range input {
		if m == nil || len(m.ToolCalls) == 0 {
			continue
		}
		sigs, ok := m.Extra[geminiCallSignatures].(map[string][]byte)
		if !ok {
			continue
		}
		if out == nil {
			out = append([]*schema.Message(nil), input...)
		}
		c := *m
		c.ToolCalls = append([]schema.ToolCall(nil), m.ToolCalls...)
		for j := range c.ToolCalls {
			tc := &c.ToolCalls[j]
			if sig, ok := sigs[tc.ID]; ok {
				tc.Extra = maps.Clone(tc.Extra)
				if tc.Extra == nil {
					tc.Extra = map[string]any{}
				}
				tc.Extra[geminiSignature] = sig
			}
		}
		out[i] = &c
	}
	if out == nil {
		return input
	}
	return out
}

// withSignatures gives each reply its calls' and its parts' signatures back.
func withSignatures(input []*schema.Message) []*schema.Message {
	return withPartSignatures(withCallSignatures(input))
}

// liftPartSignatures moves the signatures of a whole reply's output parts
// onto m as geminiPartSignatures. An image round signs several parts, the
// text and each image, so each part keeps its own place.
func liftPartSignatures(m *schema.Message) {
	if m == nil {
		return
	}
	var sigs [][]byte
	signed := false
	for i := range m.AssistantGenMultiContent {
		p := &m.AssistantGenMultiContent[i]
		if p.Type == schema.ChatMessagePartTypeReasoning {
			continue
		}
		sig, _ := p.Extra[geminiSignature].([]byte)
		sigs = append(sigs, sig)
		if sig != nil {
			signed = true
			delete(p.Extra, geminiSignature)
			if len(p.Extra) == 0 {
				p.Extra = nil
			}
		}
	}
	if !signed {
		return
	}
	if m.Extra == nil {
		m.Extra = map[string]any{}
	}
	m.Extra[geminiPartSignatures] = sigs
}

// liftChunkSignature moves a streamed chunk's part signature onto the
// chunk as geminiSignature, where the client puts one that came on a part
// of its own: a streamed reply is text, its parts joined into one when the
// chunks are, so its signature is the message's either way. signed says an
// earlier chunk of the reply already carries one; the reply keeps that
// first, since chunks that each carry one cannot be joined (eino refuses
// two non-zero values of a key). It returns signed for the next chunk.
func liftChunkSignature(c *schema.Message, signed bool) bool {
	if c == nil {
		return signed
	}
	if _, has := c.Extra[geminiSignature]; has {
		if signed {
			delete(c.Extra, geminiSignature)
		}
		signed = true
	}
	for i := range c.AssistantGenMultiContent {
		p := &c.AssistantGenMultiContent[i]
		sig, ok := p.Extra[geminiSignature].([]byte)
		if !ok {
			continue
		}
		delete(p.Extra, geminiSignature)
		if len(p.Extra) == 0 {
			p.Extra = nil
		}
		if signed {
			continue
		}
		if c.Extra == nil {
			c.Extra = map[string]any{}
		}
		c.Extra[geminiSignature] = sig
		signed = true
	}
	return signed
}

// withPartSignatures gives the output parts of each reply their
// signatures back, copying the messages and parts it changes. History may
// add a text part before the parts (a reply whose parts held none), never
// after, so the signatures are matched from the last part back. A reply
// history gives back as plain Content carries its one signature as
// geminiSignature, which the client sends on that text.
func withPartSignatures(input []*schema.Message) []*schema.Message {
	var out []*schema.Message
	for i, m := range input {
		if m == nil {
			continue
		}
		sigs, ok := m.Extra[geminiPartSignatures].([][]byte)
		if !ok || len(sigs) == 0 {
			continue
		}
		if out == nil {
			out = append([]*schema.Message(nil), input...)
		}
		c := *m
		if len(c.AssistantGenMultiContent) == 0 {
			c.Extra = maps.Clone(c.Extra)
			for j := len(sigs) - 1; j >= 0; j-- {
				if sigs[j] != nil {
					c.Extra[geminiSignature] = sigs[j]
					break
				}
			}
			out[i] = &c
			continue
		}
		c.AssistantGenMultiContent = append([]schema.MessageOutputPart(nil), m.AssistantGenMultiContent...)
		k := len(sigs) - 1
		for j := len(c.AssistantGenMultiContent) - 1; j >= 0 && k >= 0; j-- {
			p := &c.AssistantGenMultiContent[j]
			if p.Type == schema.ChatMessagePartTypeReasoning {
				continue
			}
			if sig := sigs[k]; sig != nil {
				p.Extra = maps.Clone(p.Extra)
				if p.Extra == nil {
					p.Extra = map[string]any{}
				}
				p.Extra[geminiSignature] = sig
			}
			k--
		}
		out[i] = &c
	}
	if out == nil {
		return input
	}
	return out
}

// simulatedChunks cuts a whole reply into the frames of a stream: the
// first is marked untimed (its frames arrive back to back, so their gaps
// time no thinking), the reply's usage and finish reason ride the last;
// resp itself is not changed.
func simulatedChunks(resp *schema.Message) []*schema.Message {
	chunks := splitResponseToChunks(resp)
	chunks[len(chunks)-1].ResponseMeta = resp.ResponseMeta
	first := maps.Clone(chunks[0].Extra)
	if first == nil {
		first = map[string]any{}
	}
	first[untimedStreamKey] = true
	chunks[0].Extra = first
	return chunks
}

// splitResponseToChunks is old splitResponseToChunks (code:model#57,
// commits-1#2): reasoning by paragraph, else by line; the text and the
// generated parts in one frame, as in a real stream, since the encoder
// sends a part's text only when its frame has no Content; the calls in a
// frame of their own; the Extra on the last frame; an empty reply is one
// empty frame.
func splitResponseToChunks(resp *schema.Message) []*schema.Message {
	var chunks []*schema.Message
	if resp.ReasoningContent != "" {
		paras := strings.Split(resp.ReasoningContent, "\n\n")
		if len(paras) <= 1 {
			paras = strings.Split(resp.ReasoningContent, "\n")
		}
		for _, p := range paras {
			if p = strings.TrimSpace(p); p != "" {
				chunks = append(chunks, &schema.Message{Role: schema.Assistant, ReasoningContent: p + "\n"})
			}
		}
	}
	if resp.Content != "" || len(resp.AssistantGenMultiContent) > 0 {
		chunks = append(chunks, &schema.Message{Role: schema.Assistant, Content: resp.Content,
			AssistantGenMultiContent: resp.AssistantGenMultiContent})
	}
	if len(resp.ToolCalls) > 0 {
		chunks = append(chunks, &schema.Message{Role: schema.Assistant, ToolCalls: resp.ToolCalls})
	}
	if len(chunks) == 0 {
		chunks = []*schema.Message{{Role: schema.Assistant}}
	}
	if len(resp.Extra) > 0 {
		chunks[len(chunks)-1].Extra = resp.Extra
	}
	return chunks
}

// generateOnlyModels must be asked with generateContent (old capability
// table, RequiresNonStreaming), the legacy ids kept for catalogs created
// before the upgrade; matched exactly or as a lowercase substring.
var generateOnlyModels = []string{"gemini-3-pro-image", "gemini-nano-banana-2.1", "gemini-3.1-flash-image",
	"gemini-3-pro-image-preview", "gemini-2.5-flash-image"}

func generateOnly(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, id := range generateOnlyModels {
		if m != "" && strings.Contains(m, id) {
			return true
		}
	}
	return false
}

// gemini2xImage: a Gemini 2.x image variant (gemini-2.5-flash-image) has
// no function calling (old isGemini2xImage).
func gemini2xImage(model string) bool {
	m := strings.ToLower(model)
	return strings.HasPrefix(m, "gemini-2") && strings.Contains(m, "image")
}
