package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strconv"
	"strings"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// eventRow is how a row reads its framed stream. handle applies one event:
// end reports that the reply is over, an error ends the call. eof, when
// set, is called once at the body's clean end and reports whether the
// reply is whole there, so that end is no interruption; it may send the
// reply's last chunk first. A row without it needs handle to end the reply.
type eventRow struct {
	handle  func(data []byte) (end bool, err error)
	eof     func() (whole bool)
	onAbort func() bool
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
			if r.eof == nil || !r.eof() {
				if r.onAbort != nil && r.onAbort() {
					slog.Debug("protocol: stream EOF finalized as terminal refusal", "row", row)
					return
				}
				sw.Send(nil, fmt.Errorf("protocol: %s stream ended before the reply did", row))
			}
			return
		}
		if err != nil {
			if r.onAbort != nil && r.onAbort() {
				slog.Debug("protocol: stream read error ignored after terminal refusal", "row", row, "err", err)
				return
			}
			sw.Send(nil, fmt.Errorf("protocol: read %s stream: %w", row, err))
			return
		}
		end, err := r.handle(data)
		if err != nil {
			if r.onAbort != nil && r.onAbort() {
				slog.Debug("protocol: stream event error ignored after terminal refusal", "row", row, "err", err)
				return
			}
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

// streamEvent decodes one event's data into v. Data that is only white
// space is no event (skip): relays send it as a heartbeat. Invalid UTF-8
// inside strings becomes U+FFFD, as encoding/json makes it, since the SDK
// decoders keep it and history cannot store it; replaced reports that, for
// a row whose replayed data must stay as the upstream signed it. Data that
// is not JSON fails the call, with its start for the failure text.
func streamEvent(row string, data []byte, v any) (clean []byte, replaced, skip bool, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, true, nil
	}
	clean = bytes.ToValidUTF8(data, []byte("\uFFFD"))
	replaced = !bytes.Equal(clean, data)
	if err := json.Unmarshal(clean, v); err != nil {
		return nil, replaced, false, fmt.Errorf("protocol: %s stream event is not valid JSON: %w: %s",
			row, err, clean[:min(len(clean), 512)])
	}
	return clean, replaced, false, nil
}

// errUsageRange is a token count that is not a whole number in the
// integer range: the count cannot be billed, so the reply fails as broken.
var errUsageRange = errors.New("protocol: usage count is not an integer in range")

// usageCounts reads a reply's token counts from their raw JSON, one rule
// for every row: the SDKs decode an integer beyond the int64 range into a
// wrapped value they still report valid, and some counts reach a row only
// as raw JSON. A missing or null count is zero. An integer literal counts
// as written, up to the int64 range; a number written another way (1e2,
// 1.0) is read as a float64, exact up to 2^53, far beyond any token count,
// and must be whole, finite and below 2^63. A whole count below zero,
// which no upstream may report, is zero. Anything else fails the reply.
type usageCounts struct{ bad bool }

// count is the count raw holds. Both parsers take time linear in raw's
// length, whatever its exponent.
func (c *usageCounts) count(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return 0
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return int(max(n, 0))
	}
	f, err := strconv.ParseFloat(raw, 64)
	switch {
	case err != nil || f != math.Trunc(f):
		c.bad = true
		return 0
	case f < 0:
		return 0
	case f >= 1<<63:
		c.bad = true
		return 0
	}
	return int(f)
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
