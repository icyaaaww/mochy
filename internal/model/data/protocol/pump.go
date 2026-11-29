package protocol

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// eventRow is how a row reads its framed stream. handle applies one event:
// end reports that the reply is over, an error ends the call. whole, when
// set, reports at the body's clean end whether the reply was already
// whole, so that end is no interruption; a row without it needs handle to
// end the reply.
type eventRow struct {
	handle func(data []byte) (end bool, err error)
	whole  func() bool
}

// pumpEvents reads body's events into sw until the row ends the reply, the
// stream breaks or the reader is closed; it then stops reading. A clean end
// of the body before the reply is whole is an interruption. A panic in the
// row becomes the stream's error, never the process's. start builds the
// row around the emit the pump gives it; once the reader has left, emit
// sends nothing, and the pump stops at the row's next output (or when the
// call's context ends the body). row names the row in errors.
func pumpEvents(body io.ReadCloser, sw *schema.StreamWriter[*einomodel.CallbackOutput], conf *einomodel.Config,
	row string, start func(emit func(*schema.Message)) eventRow) {
	defer body.Close()
	defer sw.Close()
	defer func() {
		if r := recover(); r != nil {
			sw.Send(nil, fmt.Errorf("protocol: %s stream failed: %v", row, r))
		}
	}()
	closed := false
	r := start(func(m *schema.Message) {
		if !closed {
			closed = sw.Send(callbackOutput(m, conf), nil)
		}
	})
	events := newSSEReader(body)
	for !closed {
		data, err := events.Next()
		if err == io.EOF {
			if r.whole == nil || !r.whole() {
				sw.Send(nil, fmt.Errorf("protocol: %s stream ended before the reply did", row))
			}
			return
		}
		if err != nil {
			sw.Send(nil, fmt.Errorf("protocol: read %s stream: %w", row, err))
			return
		}
		end, err := r.handle(data)
		if err != nil {
			sw.Send(nil, err)
			return
		}
		if end {
			return
		}
	}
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

// errUsageRange is a token count outside the integer range: the count
// cannot be billed, so the reply fails as broken.
var errUsageRange = errors.New("protocol: usage count is outside the integer range")

// usageCounts reads a reply's token counts. The SDKs decode an integer
// beyond the int64 range into a wrapped value they still report valid, so
// a count written as an integer is checked against its raw JSON, and one
// out of range fails the reply. Counts below zero, which no upstream may
// report, are left at zero.
type usageCounts struct{ bad bool }

// count is the count v decoded from raw.
func (c *usageCounts) count(raw string, v int64) int {
	if integerLiteral(raw) {
		if _, err := strconv.ParseInt(raw, 10, 64); err != nil {
			c.bad = true
		}
	}
	return int(max(v, 0))
}

// integerLiteral reports a JSON number written as an integer.
func integerLiteral(raw string) bool {
	raw = strings.TrimPrefix(raw, "-")
	if raw == "" {
		return false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// sum adds counts, each already at least zero; a sum beyond the integer
// range fails the reply too.
func (c *usageCounts) sum(counts ...int) int {
	total := 0
	for _, n := range counts {
		if total > math.MaxInt-n {
			c.bad = true
			return 0
		}
		total += n
	}
	return total
}

func (c *usageCounts) err() error {
	if c.bad {
		return errUsageRange
	}
	return nil
}
