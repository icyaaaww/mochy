package app

import (
	"context"
	"errors"
	"io"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/domain"
)

// maxLeadFrames bounds buffered non-output leading frames (carrying Extra or
// FinishReason) collected before the first output token arrives.
const maxLeadFrames = 16

func (m *candidateModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (
	*schema.StreamReader[*schema.Message], error) {
	a, err := m.open(ctx, input, true)
	if err != nil {
		return nil, err
	}
	in, h, err := a.begin(ctx, opts)
	if fit := fitOutput(a, err); fit > 0 {
		if a, err = m.reopenFitted(ctx, a, err, input, fit); err != nil {
			return nil, err
		}
		in, h, err = a.begin(ctx, opts)
	}
	if err != nil {
		return nil, a.failWithUsage(ctx, err, false, partialUsage(h.usage))
	}
	out, w := schema.Pipe[*schema.Message](1)
	go a.pump(ctx, in, h, w)
	return out, nil
}

// head is the leading state collected by begin: any merged usage through msg,
// bounded non-empty metadata frames to replay, and the first output chunk (or
// io.EOF).
type head struct {
	lead     []*schema.Message
	usage    schema.TokenUsage
	reported bool
	msg      *schema.Message
	err      error
}

func hasLeadMeta(m *schema.Message) bool {
	if m == nil {
		return false
	}
	return len(m.Extra) > 0 || (m.ResponseMeta != nil && m.ResponseMeta.FinishReason != "")
}

// begin opens the upstream stream and waits for its first substantial output
// token (or io.EOF). The routing policy's slow-TTFT and first-frame timeout
// timers stay active across empty heartbeats and leading usage/metadata
// frames; the deployment's per-request limits bound opening the stream and
// its first frame of any kind, then each later receive. Only a failure is
// returned as err; an empty stream is a head of io.EOF. A stream ends at
// io.EOF itself: an error that wraps one is a failure (a dropped connection).
func (a *attempt) begin(ctx context.Context, opts []einomodel.Option) (*schema.StreamReader[*schema.Message], head, error) {
	a.startedAt = a.c.r.opts.clock.Now()
	stop := a.beginFirstFrameTimers()
	stopRecv := a.responseTimer(false)
	in, err := a.client.Stream(a.watched, a.input, opts...)
	var h head
	if err != nil {
		stopRecv()
		stop()
		// A stream that failed before it opened may still have billed (a
		// row that streams by generating first): that usage settles too.
		var billedErr *UsageError
		if errors.As(err, &billedErr) {
			h.usage, h.reported = billedErr.Usage, true
		}
		return nil, h, a.beginTimeoutError(a.responseError(ctx, err))
	}
	for {
		msg, err := in.Recv()
		stopRecv()
		if err == nil && msg != nil && msg.ResponseMeta != nil && msg.ResponseMeta.Usage != nil {
			MergeUsage(&h.usage, msg.ResponseMeta.Usage)
			h.reported = true
		}
		if err != nil {
			stop()
			if err == io.EOF {
				if rerr := a.responseError(ctx, nil); rerr != nil {
					in.Close()
					return nil, h, a.beginTimeoutError(rerr)
				}
				h.err = io.EOF
				return in, h, nil
			}
			in.Close()
			return nil, h, a.beginTimeoutError(a.responseError(ctx, err))
		}
		if hasOutput(msg) {
			stop()
			if rerr := a.responseError(ctx, nil); rerr != nil {
				in.Close()
				return nil, h, a.beginTimeoutError(rerr)
			}
			h.msg = msg
			return in, h, nil
		}
		if rerr := a.responseError(ctx, nil); rerr != nil {
			stop()
			in.Close()
			return nil, h, a.beginTimeoutError(rerr)
		}
		if hasLeadMeta(msg) && len(h.lead) < maxLeadFrames {
			h.lead = append(h.lead, msg)
		}
		stopRecv = a.responseTimer(true)
	}
}

// pump forwards the upstream stream, h.lead and h first. The end serves the
// call and settles usage: the frames' reports merge into one (MergeUsage),
// made billable once merged (billable), which is recorded and sent as the last
// frame. Bookkeeping happens before the end or the error is forwarded, so
// ShouldFailover sees this attempt's decision. A consumer that closes early
// ends the attempt as Canceled. ctx is the call's, not the attempt's watched
// one: a switch the user makes mid-stream fails the attempt as a skip.
func (a *attempt) pump(ctx context.Context, in *schema.StreamReader[*schema.Message], h head,
	w *schema.StreamWriter[*schema.Message]) {
	defer in.Close()
	defer w.Close()
	u, reported, output := h.usage, h.reported, false
	for _, lead := range h.lead {
		if err := a.responseError(ctx, nil); err != nil {
			w.Send(nil, a.failWithUsage(ctx, err, output, partialUsage(u)))
			return
		}
		if w.Send(withoutUsage(lead), nil) {
			a.ended()
			f := Failure{Class: domain.FailCanceled, Message: "consumer closed the stream"}
			a.c.r.finishUsage(ctx, a.id, partialUsage(u), &f)
			return
		}
	}
	for first := true; ; first = false {
		msg, err := h.msg, h.err
		if !first {
			stop := a.responseTimer(true)
			msg, err = in.Recv()
			stop()
			if err == nil && msg != nil && msg.ResponseMeta != nil && msg.ResponseMeta.Usage != nil {
				MergeUsage(&u, msg.ResponseMeta.Usage)
				reported = true
			}
		}
		// A timer may have fired while the SDK was delivering already received usage.
		err = a.responseError(ctx, err)
		if err == io.EOF {
			a.ended()
			a.c.served(ctx, a.cand, a.startedAt)
			u = billable(u)
			a.finish(ctx, usageFrom(&u))
			if reported {
				w.Send(usageFrame(u), nil)
			}
			return
		}
		if err != nil {
			w.Send(nil, a.failWithUsage(ctx, err, output, partialUsage(u)))
			return
		}
		output = output || hasOutput(msg)
		if w.Send(withoutUsage(msg), nil) {
			a.ended()
			f := Failure{Class: domain.FailCanceled, Message: "consumer closed the stream"}
			a.c.r.finishUsage(ctx, a.id, partialUsage(u), &f)
			return
		}
	}
}
