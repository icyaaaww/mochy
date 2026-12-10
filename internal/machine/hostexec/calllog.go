//go:build darwin || linux || windows

package hostexec

import (
	"bytes"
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

// callLog is one call's log line: verb is the message (a human-readable
// host action at INFO, or a protocol plumbing op at DEBUG), and args says
// on what.
type callLog struct {
	kind  string
	op    string
	args  string
	level slog.Level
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
		return callLog{op: "unknown op", args: c.Kind, level: slog.LevelInfo}
	}
	verb, level := callVerbAndLevel(c)
	args := callArgs(c)
	if len(args) > maxLogArgs {
		n := maxLogArgs
		for n > 0 && !utf8.RuneStart(args[n]) {
			n--
		}
		args = args[:n] + "…"
	}
	// Raw: the log handlers quote and escape values themselves.
	return callLog{kind: c.Kind, op: verb, args: args, level: level}
}

// callVerbAndLevel maps every known op to a short human-readable verb and
// splits host actions (logged at INFO) from internal protocol plumbing
// (logged at DEBUG, shown with -v). Process termination ops (destroy, kill,
// interrupt) stay at INFO; normal process.release cleanup stays at DEBUG
// (stopping a still-running command warns separately in kill.go).
func callVerbAndLevel(c proto.Call) (string, slog.Level) {
	switch c.Kind {
	case OpFSRead:
		var r struct{ Off int64 }
		if json.Unmarshal(c.Payload, &r) == nil && r.Off > 0 {
			return "read", slog.LevelDebug
		}
		return "read", slog.LevelInfo
	case OpFSGet:
		return "read", slog.LevelInfo
	case OpFSWrite:
		return "write", slog.LevelInfo
	case OpFSPut:
		if head, _, ok := bytes.Cut(c.Payload, []byte{'\n'}); ok {
			var r struct {
				Segs []struct{ Off int64 }
			}
			if json.Unmarshal(head, &r) == nil && len(r.Segs) == 1 && r.Segs[0].Off > 0 {
				return "write", slog.LevelDebug
			}
		}
		return "write", slog.LevelInfo
	case OpFSRemove:
		return "remove", slog.LevelInfo
	case OpFSWalk:
		return "walk", slog.LevelInfo
	case OpFSGrep:
		return "grep", slog.LevelInfo
	case OpExecRun, OpProcessStart:
		return "run", slog.LevelInfo
	case OpProcessInput:
		return "input", slog.LevelInfo
	case OpProcessKill:
		return "kill", slog.LevelInfo
	case OpProcessInterrupt:
		return "interrupt", slog.LevelInfo
	case OpWorldDestroy:
		return "destroy", slog.LevelInfo
	case OpHTTPRelay:
		return "relay", slog.LevelInfo
	case OpFSResolve:
		return "resolve", slog.LevelDebug
	case OpFSStat:
		return "stat", slog.LevelDebug
	case OpFSReadDir:
		return "readdir", slog.LevelDebug
	case OpWorldEnsure:
		return "ensure", slog.LevelDebug
	case OpProcessRelease:
		return "release", slog.LevelDebug
	case OpProcessResize:
		return "resize", slog.LevelDebug
	default:
		return c.Kind, slog.LevelDebug
	}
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
	case OpFSPut:
		head, _, ok := bytes.Cut(p, []byte{'\n'})
		if !ok {
			return ""
		}
		return describe(head, func(r FSPutHead) string {
			switch len(r.Segs) {
			case 0:
				return r.Root
			case 1:
				return r.Segs[0].Path
			default:
				return fmt.Sprintf("%s (%d files)", r.Root, len(r.Segs))
			}
		})
	case OpFSGet:
		return describe(p, func(r FSGetReq) string {
			switch len(r.Paths) {
			case 0:
				return ""
			case 1:
				return r.Paths[0]
			default:
				return fmt.Sprintf("%s (+%d)", r.Paths[0], len(r.Paths)-1)
			}
		})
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

// logCall logs a call that ended after dur: a refused or failed one is
// always elevated to WARN, even for DEBUG plumbing ops.
func (e *Executor) logCall(l callLog, dur time.Duration, end proto.End, refused *Error) {
	attrs := []any{"args", l.args, "dur", logDuration(dur)}
	level := l.level
	if end.Outcome != proto.OutcomeCompleted {
		level = slog.LevelWarn
		attrs = append(attrs, "outcome", string(end.Outcome))
		if end.Detail != "" {
			attrs = append(attrs, "err", errors.New(end.Detail))
		}
	} else if refused != nil {
		// stat returning not_exist is a routine existence probe (e.g. before
		// creating a new file), not a warning-worthy failure.
		if !(l.kind == OpFSStat && refused.Code == CodeNotExist) {
			level = slog.LevelWarn
		}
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
