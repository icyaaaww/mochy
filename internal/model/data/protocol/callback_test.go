package protocol_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components"
	"github.com/cloudwego/eino/schema"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestCallbacksFireOncePerModelCall(t *testing.T) {
	for _, f := range []domain.Format{domain.FormatOpenAI, domain.FormatAnthropic, domain.FormatGoogle, domain.FormatOpenAIResponses} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", f, stream), func(t *testing.T) {
				var a *attempt
				switch f {
				case domain.FormatAnthropic:
					a = newNative(t, claudeText("ok")).attempt(f, nativeCfg(f))
				case domain.FormatGoogle:
					response := geminiJSON(geminiOK)
					if stream {
						response = geminiSSE(geminiOK)
					}
					a = newNative(t, response).attempt(f, nativeCfg(f))
				case domain.FormatOpenAIResponses:
					a = newNative(t, respReply(stream, "ok")).attempt(f, nativeCfg(f))
				default:
					up := fakeoai.New(t, fakeoai.Text("ok"))
					a = newAttempt(t, up, newUpstream(up), app.ModelConfig{})
				}
				var starts, ends atomic.Int32
				handler := callbacks.NewHandlerBuilder().
					OnStartFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackInput) context.Context {
						if info.Component == components.ComponentOfChatModel {
							starts.Add(1)
						}
						return ctx
					}).
					OnEndFn(func(ctx context.Context, info *callbacks.RunInfo, _ callbacks.CallbackOutput) context.Context {
						if info.Component == components.ComponentOfChatModel {
							ends.Add(1)
						}
						return ctx
					}).
					OnEndWithStreamOutputFn(func(ctx context.Context, info *callbacks.RunInfo, out *schema.StreamReader[callbacks.CallbackOutput]) context.Context {
						out.Close()
						if info.Component == components.ComponentOfChatModel {
							ends.Add(1)
						}
						return ctx
					}).Build()
				ctx := callbacks.InitCallbacks(t.Context(), nil, handler)
				var msg *schema.Message
				var err error
				if stream {
					var sr *schema.StreamReader[*schema.Message]
					if sr, err = a.client.Stream(ctx, hi()); err == nil {
						msg, err = concat(sr)
					}
				} else {
					msg, err = a.client.Generate(ctx, hi())
				}
				if err != nil {
					t.Fatal(err)
				}
				if msg.Content != "ok" || starts.Load() != 1 || ends.Load() != 1 {
					t.Fatalf("content=%q starts=%d ends=%d", msg.Content, starts.Load(), ends.Load())
				}
			})
		}
	}
}
