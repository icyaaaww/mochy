package app

import (
	"context"
	"io"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/domain"
)

func (m *candidateModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (
	*schema.StreamReader[*schema.Message], error) {
	a, err := m.open(ctx, input)
	if err != nil {
		return nil, err
	}
	in, h, err := a.begin(a.watched, opts)
	if fit := fitOutput(a, err); fit > 0 {
		if a, err = m.reopenFitted(ctx, a, err, input, fit); err != nil {
			return nil, err
		}
		in, h, err = a.begin(a.watched, opts)
	}
	if err != nil {
		return nil, a.fail(ctx, err, false)
	}
	out, w := schema.Pipe[*schema.Message](1)
	go a.pump(ctx, in, h, w)
	return out, nil
}

// head is the first receive of an upstream stream: a chunk, or io.EOF.
type head struct {
	msg *schema.Message
	err error
}

// begin opens the upstream stream and waits for its first receive, so a
// failure before any chunk can still be retried. Only a failure is
// returned as err; an empty stream is a head of io.EOF. A stream ends at
// io.EOF itself: an error that wraps one is a failure (a dropped
// connection, as the Gemini client reports it).
func (a *attempt) begin(ctx context.Context, opts []einomodel.Option) (*schema.StreamReader[*schema.Message], head, error) {
	a.startedAt = a.c.r.opts.clock.Now()
	stop := a.responseTimer(false)
	in, err := a.client.Stream(ctx, a.input, opts...)
	if err != nil {
		stop()
		return nil, head{}, a.responseError(err)
	}
	msg, err := in.Recv()
	stop()
	if err != nil && err != io.EOF {
		in.Close()
		return nil, head{}, a.responseError(err)
	}
	return in, head{msg: msg, err: err}, nil
}

// pump forwards the upstream stream, h first. The end serves the call and
// settles usage: the frames' reports merge into one (MergeUsage), made
// billable once merged (billable), which is recorded and sent as the last
// frame. Bookkeeping happens before the end
// or the error is forwarded, so ShouldFailover sees this attempt's
// decision. A consumer that closes early ends the attempt as Canceled. ctx
// is the call's, not the attempt's watched one: a switch the user makes
// mid-stream fails the attempt as a skip.
func (a *attempt) pump(ctx context.Context, in *schema.StreamReader[*schema.Message], h head,
	w *schema.StreamWriter[*schema.Message]) {
	defer in.Close()
	defer w.Close()
	var u schema.TokenUsage
	reported, output := false, false
	for first := true; ; first = false {
		msg, err := h.msg, h.err
		if !first {
			stop := a.responseTimer(true)
			msg, err = in.Recv()
			stop()
		}
		if err == nil && msg != nil && msg.ResponseMeta != nil && msg.ResponseMeta.Usage != nil {
			MergeUsage(&u, msg.ResponseMeta.Usage)
			reported = true
		}
		// A timer may have fired while the SDK was delivering already received usage.
		err = a.responseError(err)
		if err == nil && ctx.Err() != nil {
			// A chunk the transport read as the call was stopped is not
			// shown: the stop wins over it.
			err = context.Cause(ctx)
		}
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
