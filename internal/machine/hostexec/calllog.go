//go:build darwin || linux || windows

package hostexec

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/machine/proto"
)

// callLog is one call's log line: the op is the message, so each line
// starts with what ran, and args says on what.
type callLog struct {
	op    string
	args  string
	start time.Time
}

// maxLogArgs bounds args, so a long script stays one readable line.
const maxLogArgs = 200

// newCallLog describes c for the log; the output polls, which run many
// times a command, get no line. A payload that does not decode logs its op
// alone: the call itself then fails and says why.
func newCallLog(c proto.Call) callLog {
	if c.Kind == OpProcessRead || c.Kind == OpProcessWait {
		return callLog{}
	}
	// The message goes to a terminal unescaped, so only a known op is one;
	// any other kind is a value, which the handler escapes.
	if _, ok := handlers[c.Kind]; !ok && c.Kind != OpHTTPRelay {
		return callLog{op: "unknown op", args: c.Kind}
	}
	args := callArgs(c)
	if len(args) > maxLogArgs {
		n := maxLogArgs
		for n > 0 && !utf8.RuneStart(args[n]) {
			n--
		}
		args = args[:n] + "…"
	}
	// Raw: the log handlers quote and escape values themselves.
	return callLog{op: c.Kind, args: args}
}

func callArgs(c proto.Call) string {
	p := c.Payload
	switch c.Kind {
	case OpWorldEnsure:
		return describe(p, func(r struct{ Key string }) string { return r.Key })
	case OpWorldDestroy:
		return describe(p, func(r DestroyReq) string { return r.World.Key })
	case OpFSGrep:
		return describe(p, func(r struct{ Pattern, Path string }) string { return r.Pattern + " in " + r.Path })
	case OpExecRun:
		return describe(p, func(r struct {
			Argv   []string
			Script string
		}) string {
			return command(r.Argv, r.Script)
		})
	case OpProcessStart:
		return describe(p, func(r struct {
			Key    string
			Argv   []string
			Script string
		}) string {
			return r.Key + ": " + command(r.Argv, r.Script)
		})
	case OpProcessInput: // the input may be a password: only its size
		return describe(p, func(r InputReq) string { return fmt.Sprintf("%s (%d bytes)", r.Key, len(r.Data)) })
	case OpProcessResize:
		return describe(p, func(r ResizeReq) string { return fmt.Sprintf("%s %dx%d", r.Key, r.Cols, r.Rows) })
	case OpProcessKill, OpProcessRelease, OpProcessInterrupt:
		return describe(p, func(r struct{ Key string }) string { return r.Key })
	case OpHTTPRelay:
		line, _, _ := strings.Cut(string(p), "\n")
		return describe([]byte(line), func(r relayRequest) string { return r.Method + " " + relayURL(r.URL) })
	}
	// fs.* name a path; a write's data is not decoded.
	return describe(p, func(r struct{ Path string }) string { return r.Path })
}

// describe decodes only the fields f reads.
func describe[R any](payload []byte, f func(R) string) string {
	var r R
	if json.Unmarshal(payload, &r) != nil {
		return ""
	}
	return f(r)
}

func command(argv []string, script string) string {
	if script != "" {
		return script
	}
	return strings.Join(argv, " ")
}

// relayURL drops the query and any user info, where a provider may carry
// its key; the headers, which carry it too, are never logged.
func relayURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User, u.RawQuery = nil, ""
	return u.String()
}

// logCall logs a call that ended after dur: a refused or failed one is a
// warning, so it stands out among the rest.
func (e *Executor) logCall(l callLog, dur time.Duration, end proto.End, refused *Error) {
	attrs := []any{"args", l.args, "dur", logDuration(dur)}
	level := slog.LevelInfo
	if end.Outcome != proto.OutcomeCompleted {
		level = slog.LevelWarn
		attrs = append(attrs, "outcome", string(end.Outcome))
		if end.Detail != "" {
			attrs = append(attrs, "err", errors.New(end.Detail))
		}
	} else if refused != nil {
		level = slog.LevelWarn
		attrs = append(attrs, "err", error(refused))
	}
	e.log.Log(e.ctx, level, l.op, attrs...)
}

// logDuration is d to the millisecond, or to the microsecond under one, so
// a fast call shows how long it took instead of 0s.
func logDuration(d time.Duration) time.Duration {
	if d < time.Millisecond {
		return d.Round(time.Microsecond)
	}
	return d.Round(time.Millisecond)
}
