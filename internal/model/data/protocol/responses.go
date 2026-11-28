package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"

	"github.com/mochyai/mochy/internal/egress"
	"github.com/mochyai/mochy/internal/model/app"
)

// openAIResponses is the OpenAI Responses API row, built on the official
// SDK's responses service with the stream framed here (sseReader). Every
// request is stateless: nothing is stored upstream, the whole history goes
// each turn, and reasoning comes back encrypted for the next turn to send
// (responsesItemsKey). Tool results carry their images themselves.
var openAIResponses = format{
	newClient:  newResponses,
	slot:       egress.AuthSlot{Header: "Authorization", Prefix: "Bearer "},
	toolImages: true,
	found:      responsesFound,
}

// responsesDefaultBase is the official API, for a channel that names none.
const responsesDefaultBase = "https://api.openai.com/v1"

// responsesModel is one attempt's Responses client.
type responsesModel struct {
	svc    responses.ResponseService
	cfg    app.ModelConfig
	params []option.RequestOption
	tools  []*schema.ToolInfo
}

// newResponses builds the client. The service is built directly, not
// through the SDK's client, which reads the environment and would link
// every other API; the SDK does not retry, and the base is always given.
func newResponses(_ context.Context, cfg app.ModelConfig, hc *http.Client) (einomodel.ToolCallingChatModel, error) {
	params, err := responsesParams(cfg)
	if err != nil {
		return nil, err
	}
	base := cfg.BaseURL
	if base == "" {
		base = responsesDefaultBase
	}
	svc := responses.NewResponseService(option.WithHTTPClient(hc), option.WithBaseURL(base),
		option.WithAPIKey(egress.PlaceholderKey), option.WithMaxRetries(0))
	return &responsesModel{svc: svc, cfg: cfg, params: params}, nil
}

func (m *responsesModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	c := *m
	c.tools = tools
	return &c, nil
}

// IsCallbacksEnabled: the client reports its own start and end, once per
// call, as the SDK clients of the other rows do.
func (m *responsesModel) IsCallbacksEnabled() bool { return true }

func (m *responsesModel) GetType() string { return "OpenAIResponses" }

func (m *responsesModel) Generate(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (out *schema.Message, err error) {
	ctx = callbacks.EnsureRunInfo(ctx, m.GetType(), components.ComponentOfChatModel)
	req, cbIn, err := m.responsesRequest(in, opts)
	ctx = callbacks.OnStart(ctx, cbIn)
	defer func() {
		if err != nil {
			callbacks.OnError(ctx, err)
		}
	}()
	if err != nil {
		return nil, err
	}
	var raw *http.Response
	call := append(append([]option.RequestOption(nil), m.params...), option.WithResponseBodyInto(&raw))
	if _, err = m.svc.New(ctx, req, call...); err != nil {
		return nil, err
	}
	resp, err := responseBody(raw)
	if err != nil {
		return nil, err
	}
	if out, err = responseMessage(resp, m.cfg.Search != nil); err != nil {
		return nil, err
	}
	callbacks.OnEnd(ctx, callbackOutput(out, cbIn.Config))
	return out, nil
}

// Stream sends the request with stream set and frames the reply itself, so
// every event reaches the state machine (responsesStream), whatever the
// upstream's framing quirks.
func (m *responsesModel) Stream(ctx context.Context, in []*schema.Message, opts ...einomodel.Option) (
	_ *schema.StreamReader[*schema.Message], err error) {
	ctx = callbacks.EnsureRunInfo(ctx, m.GetType(), components.ComponentOfChatModel)
	req, cbIn, err := m.responsesRequest(in, opts)
	ctx = callbacks.OnStart(ctx, cbIn)
	defer func() {
		if err != nil {
			callbacks.OnError(ctx, err)
		}
	}()
	if err != nil {
		return nil, err
	}
	var raw *http.Response
	call := append(append([]option.RequestOption(nil), m.params...), option.WithJSONSet("stream", true),
		option.WithResponseBodyInto(&raw))
	if _, err = m.svc.New(ctx, req, call...); err != nil {
		return nil, err
	}
	if err = eventStream(raw); err != nil {
		raw.Body.Close()
		return nil, err
	}
	sr, sw := schema.Pipe[*einomodel.CallbackOutput](8)
	go pumpResponses(raw.Body, sw, cbIn.Config, m.cfg.Search != nil)
	_, sr = callbacks.OnEndWithStreamOutput(ctx, sr)
	return schema.StreamReaderWithConvert(sr, func(o *einomodel.CallbackOutput) (*schema.Message, error) {
		return o.Message, nil
	}), nil
}

// pumpResponses reads the stream into sw until the reply ends, the stream
// breaks or the reader is closed. A panic in the state machine becomes the
// stream's error, never the process's.
func pumpResponses(body io.ReadCloser, sw *schema.StreamWriter[*einomodel.CallbackOutput], conf *einomodel.Config, searching bool) {
	defer body.Close()
	defer sw.Close()
	defer func() {
		if r := recover(); r != nil {
			sw.Send(nil, fmt.Errorf("protocol: responses stream failed: %v", r))
		}
	}()
	s := newResponsesStream(func(m *schema.Message) bool {
		return !sw.Send(callbackOutput(m, conf), nil)
	}, searching)
	events := newSSEReader(body)
	for !s.stopped {
		data, err := events.Next()
		if errors.Is(err, io.EOF) {
			sw.Send(nil, errors.New("protocol: responses stream ended before the reply did"))
			return
		}
		if err != nil {
			sw.Send(nil, fmt.Errorf("protocol: read responses stream: %w", err))
			return
		}
		end, err := s.handle(data)
		if err != nil {
			sw.Send(nil, err)
			return
		}
		if end {
			return
		}
	}
}

// responseBody reads a non-streamed reply. The body is read here rather
// than by the SDK so invalid UTF-8 inside strings becomes U+FFFD, as
// encoding/json makes it, before the SDK's decoder keeps it as is.
func responseBody(raw *http.Response) (*responses.Response, error) {
	defer raw.Body.Close()
	if mt, _, err := mime.ParseMediaType(raw.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		body, rerr := io.ReadAll(io.LimitReader(raw.Body, errBodyLimit))
		if rerr != nil {
			return nil, fmt.Errorf("protocol: read non-JSON reply: %w", rerr)
		}
		return nil, fmt.Errorf("protocol: upstream answered %q instead of a JSON reply: %s",
			raw.Header.Get("Content-Type"), bytes.TrimSpace(body))
	}
	body, err := io.ReadAll(raw.Body)
	if err != nil {
		return nil, fmt.Errorf("protocol: read responses reply: %w", err)
	}
	var r responses.Response
	if err := json.Unmarshal(bytes.ToValidUTF8(body, []byte("\uFFFD")), &r); err != nil {
		return nil, fmt.Errorf("protocol: responses reply is not valid JSON: %w", err)
	}
	return &r, nil
}

func callbackOutput(m *schema.Message, conf *einomodel.Config) *einomodel.CallbackOutput {
	out := &einomodel.CallbackOutput{Message: m, Config: conf}
	if m.ResponseMeta != nil && m.ResponseMeta.Usage != nil {
		u := m.ResponseMeta.Usage
		out.TokenUsage = &einomodel.TokenUsage{PromptTokens: u.PromptTokens,
			PromptTokenDetails: einomodel.PromptTokenDetails{CachedTokens: u.PromptTokenDetails.CachedTokens,
				CacheWriteTokens: u.PromptTokenDetails.CacheWriteTokens},
			CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens,
			CompletionTokensDetails: einomodel.CompletionTokensDetails{ReasoningTokens: u.CompletionTokensDetails.ReasoningTokens}}
	}
	return out
}
