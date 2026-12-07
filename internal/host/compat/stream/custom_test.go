package stream

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/runevent"
)

// Ports TestAGUIStreamEncoder_WritesEveryFieldOfAChunk: the writers emit
// one old chunk's fields as consecutive events, which compat keeps in
// order; tool_progress is dropped; inbox entries take the old shape.
func TestCustomEventsInOrder(t *testing.T) {
	entry := runevent.InboxEntry{Item: "it_1", Seq: 7, Kind: runevent.InboxUserMessage, Key: "run-q", MessageID: "n5",
		Message: json.RawMessage(`{"role":"user","content":"hi"}`)}
	expires := int64(1000)
	l := newLog(t).genStart(1, 0).openRound(1, "").
		custom(toolProgressName, map[string]string{"tool_call_id": "tc1"}).
		custom(runevent.AskUserQuestionName, runevent.AskUserQuestion{ToolCallID: "tc1", Status: runevent.QuestionPending, ExpiresInMS: &expires}).
		custom(runevent.InboxDeliveredName, entry).
		custom("machine_mount", map[string]string{"machine": "m"}).
		custom(runevent.InboxWithdrawnName, []runevent.InboxEntry{entry}).
		ev(runevent.NewToolCallResult("n6", "tc1", "")).
		custom(runevent.ToolResultMetadataName, runevent.ToolResultMetadata{ToolCallID: "tc1"}).
		custom(runevent.MessageUsageName, runevent.MessageUsage{MessageID: "m", Usage: runevent.Usage{Total: 3}}).
		seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	want := "RUN_STARTED ask_user_question#3 inbox_delivered#4 machine_mount#5 inbox_withdrawn#6 TOOL_CALL_RESULT#7 " +
		"tool_result_metadata#8 message_usage#9 RUN_FINISHED"
	if got := types(fs); got != want {
		t.Fatalf("frames\n %s\nwant\n %s", got, want)
	}
	// The old fields only, the message carrying the extra GET inbox shows.
	delivered := map[string]any{"inbox_id": float64(7), "kind": "user_message", "message_id": "inbox_7",
		"message": map[string]any{"role": "user", "content": "hi", "extra": map[string]any{
			"_inbox_id": float64(7), "_inbox_kind": "user_message", "_inbox_submission_id": "run-q", "_message_uid": "inbox_7"}},
		"submission_id": "run-q"}
	checkEntry(t, fs[2].ev["value"], delivered)
	ws, _ := fs[4].ev["value"].([]any)
	if len(ws) != 1 {
		t.Fatalf("inbox_withdrawn value %v, want one entry", fs[4].ev["value"])
	}
	checkEntry(t, ws[0], map[string]any{"inbox_id": float64(7), "kind": "user_message",
		"message":       map[string]any{"role": "user", "content": "hi", "extra": map[string]any{"_inbox_submission_id": "run-q"}},
		"submission_id": "run-q"})
	if r := fs[5].ev; r["content"] != "" || r["toolCallId"] != "tc1" {
		t.Fatalf("TOOL_CALL_RESULT %v", r)
	}
	if v, _ := fs[1].ev["value"].(map[string]any); v["status"] != "pending" || v["expires_in_ms"] != float64(1000) {
		t.Fatalf("ask_user_question passed through as %v", v)
	}
}

func checkEntry(t *testing.T, got any, want map[string]any) {
	t.Helper()
	g, _ := got.(map[string]any)
	if len(g) != len(want) {
		t.Fatalf("entry %v, want %v", g, want)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(want)
	if string(gb) != string(wb) {
		t.Fatalf("entry %s, want %s", gb, wb)
	}
}

// Ports TestFollowRun_UndecodableChunkIsNoLostStream (main 403602b): a
// stored chunk that does not decode is no lost read, a reconnect would read
// it again; the stream closes what it opened and ends with RUN_ERROR.
func TestUndecodableChunkEndsWithRunError(t *testing.T) {
	cases := []struct {
		name    string
		payload []byte
	}{
		{"chunk", []byte("{")},
		{"custom value", []byte(`{"type":"CUSTOM","name":"inbox_delivered","value":1}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := newLog(t).genStart(1, 0).openRound(1, "").ev(runevent.NewTextMessageStart("m1"))
			l.add(domainData(tc.payload))
			l.seal(completed)
			fs, aborted := serve(t, Fresh(), &follower{l: l})
			if aborted {
				t.Fatal("a chunk that does not decode dropped the connection")
			}
			if got, want := types(fs), "RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_END RUN_ERROR"; got != want {
				t.Fatalf("frames %s, want %s", got, want)
			}
			last := fs[len(fs)-1].ev
			msg, _ := last["message"].(string)
			if last["code"] != "internal_error" || !strings.HasPrefix(msg, "服务端内部错误：") {
				t.Fatalf("RUN_ERROR %v", last)
			}
		})
	}
}

func domainData(b []byte) domain.Chunk { return domain.Chunk{Kind: domain.ChunkData, Payload: b} }

// A message queued with no submission id has a generated key: the stream
// names no submission, as GET inbox does.
func TestInboxEntryGeneratedKey(t *testing.T) {
	e := runevent.InboxEntry{Seq: 3, Kind: runevent.InboxUserMessage, Key: kit.GeneratedKey + "ab",
		Message: json.RawMessage(`{"id":"inbox_3","role":"user","content":"q"}`)}
	l := newLog(t).genStart(1, 0).openRound(1, "").custom(runevent.InboxDeliveredName, e).seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	checkEntry(t, fs[1].ev["value"], map[string]any{"inbox_id": float64(3), "kind": "user_message", "message_id": "inbox_3",
		"message": map[string]any{"role": "user", "content": "q", "extra": map[string]any{
			"_inbox_id": float64(3), "_inbox_kind": "user_message", "_inbox_submission_id": "", "_message_uid": "inbox_3"}}})
}

// Main #163: reasoning_duration reaches the old stream as the loop wrote
// it, in place: {message_id, duration_ms}, the frontend reads both.
func TestReasoningDurationPassesThrough(t *testing.T) {
	l := newLog(t).genStart(1, 0).openRound(1, "").
		custom(runevent.ReasoningDurationName, runevent.ReasoningDuration{MessageID: "n2", DurationMS: 2300}).
		seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	if got := types(fs); got != "RUN_STARTED reasoning_duration#2 RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
	if v, _ := fs[1].ev["value"].(map[string]any); len(v) != 2 || v["message_id"] != "n2" || v["duration_ms"] != float64(2300) {
		t.Fatalf("value %v", fs[1].ev["value"])
	}
}

// Old TestMidStreamFailureDiscardsTheRound on the wire: a try of the round
// that failed midway is withdrawn with round_discard naming its message,
// never ended, and the round goes on under a new one; the notices of the
// retry and the stop pass through in order, run_stopped after the round's
// streams close and before RUN_ERROR.
func TestRetriedRoundIsDiscarded(t *testing.T) {
	failed := domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureUnavailable, Reason: "stream reset"}
	l := newLog(t).genStart(1, 0).openRound(1, "").
		ev(runevent.NewTextMessageStart("n1"), runevent.NewTextMessageContent("n1", "hal")).
		ev(runevent.RoundReset(1)).
		custom("run_retry", map[string]any{"reason": "request_failed", "attempt": 1}).
		ev(runevent.NewTextMessageStart("n2"), runevent.NewTextMessageContent("n2", "half")).
		ev(runevent.NewTextMessageEnd("n2")).
		custom("run_stopped", map[string]any{"kind": "all_channels_failed", "error": "stream reset"}).
		seal(failed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	want := "RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_CONTENT#3 round_discard#4 run_retry#5 " +
		"TEXT_MESSAGE_START#6 TEXT_MESSAGE_CONTENT#7 TEXT_MESSAGE_END#8 run_stopped#9 RUN_ERROR"
	if got := types(fs); got != want {
		t.Fatalf("frames\n %s\nwant\n %s", got, want)
	}
	if v, _ := fs[3].ev["value"].(map[string]any); v["message_id"] != "n1" {
		t.Fatalf("round_discard %v", fs[3].ev["value"])
	}
	if fs[len(fs)-1].ev["message"] != "stream reset" {
		t.Fatalf("RUN_ERROR %v", fs[len(fs)-1].ev)
	}
}

// Port of TestAGUIStreamEncoder_MachineMountEvent: the machine the agent's
// approved request mounted reaches the old client as the old machine_mount
// event, {"machine_id"}, right before the call's result, bytes as the old
// encoder wrote them (the timestamp aside).
func TestMachineMountEvent(t *testing.T) {
	ev, err := runevent.NewCustom(runevent.MachineMountName, runevent.MachineMount{MachineID: "m-1"})
	if err != nil {
		t.Fatal(err)
	}
	l := newLog(t).genStart(1, 0).openRound(1, "").ev(ev).ev(runevent.NewToolCallResult("n6", "tc1", "{}")).seal(completed)
	rec := httptest.NewRecorder()
	Serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil), started, Fresh(), (&follower{l: l}).follow)
	want := `,"type":"CUSTOM","name":"machine_mount","value":{"machine_id":"m-1"}}` + "\n\nid: 3\ndata: "
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("stream lacks %s:\n%s", want, rec.Body.String())
	}
	if got := types(parse(t, rec.Body.String())); !strings.Contains(got, "machine_mount#2 TOOL_CALL_RESULT#3") {
		t.Fatalf("frames %s", got)
	}
}

// Delivered and withdrawn inbox entries carrying image attachments sign each
// key through Started.Sign and emit user_input_multi_content for both
// image-only and mixed text+image turns.
func TestInboxStreamEntriesPreserveSignedImages(t *testing.T) {
	mixed := runevent.InboxEntry{
		Item:      "it_8",
		Seq:       8,
		Kind:      runevent.InboxUserMessage,
		Key:       "sub-mix",
		MessageID: "inbox_8",
		Message:   json.RawMessage(`{"id":"inbox_8","role":"user","content":"look"}`),
		Files:     []string{"image/png;u/o1/a.png", "image/webp;u/o1/bad.webp"},
	}
	imageOnly := runevent.InboxEntry{
		Item:      "it_9",
		Seq:       9,
		Kind:      runevent.InboxUserMessage,
		Key:       "sub-img",
		MessageID: "inbox_9",
		Message:   json.RawMessage(`{"id":"inbox_9","role":"user","content":""}`),
		Files:     []string{"image/png;u/o1/only.png"},
	}
	l := newLog(t).genStart(1, 0).openRound(1, "").
		custom(runevent.InboxDeliveredName, mixed).
		custom(runevent.InboxWithdrawnName, []runevent.InboxEntry{imageOnly}).
		seal(completed)

	s := started
	s.Sign = func(_ context.Context, key string) (string, error) {
		if strings.HasSuffix(key, "bad.webp") {
			return "", errors.New("forbidden")
		}
		return "https://signed/" + key, nil
	}
	rec := httptest.NewRecorder()
	Serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil), s, Fresh(), (&follower{l: l}).follow)
	fs := parse(t, rec.Body.String())
	if got := types(fs); got != "RUN_STARTED inbox_delivered#2 inbox_withdrawn#3 RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}

	checkEntry(t, fs[1].ev["value"], map[string]any{
		"inbox_id":      float64(8),
		"kind":          "user_message",
		"message_id":    "inbox_8",
		"submission_id": "sub-mix",
		"message": map[string]any{
			"role":    "user",
			"content": "look",
			"user_input_multi_content": []any{
				map[string]any{"type": "text", "text": "look"},
				map[string]any{
					"type": "image_url",
					"image": map[string]any{
						"url":       "https://signed/u/o1/a.png",
						"mime_type": "image/png",
						"extra":     map[string]any{"s3_key": "u/o1/a.png"},
					},
				},
				map[string]any{
					"type": "image_url",
					"image": map[string]any{
						"mime_type": "image/webp",
						"extra":     map[string]any{"s3_key": "u/o1/bad.webp"},
					},
				},
			},
			"extra": map[string]any{
				"_inbox_id":            float64(8),
				"_inbox_kind":          "user_message",
				"_inbox_submission_id": "sub-mix",
				"_message_uid":         "inbox_8",
			},
		},
	})

	ws, _ := fs[2].ev["value"].([]any)
	if len(ws) != 1 {
		t.Fatalf("inbox_withdrawn = %v", fs[2].ev["value"])
	}
	checkEntry(t, ws[0], map[string]any{
		"inbox_id":      float64(9),
		"kind":          "user_message",
		"submission_id": "sub-img",
		"message": map[string]any{
			"role":    "user",
			"content": "",
			"user_input_multi_content": []any{
				map[string]any{
					"type": "image_url",
					"image": map[string]any{
						"url":       "https://signed/u/o1/only.png",
						"mime_type": "image/png",
						"extra":     map[string]any{"s3_key": "u/o1/only.png"},
					},
				},
			},
			"extra": map[string]any{"_inbox_submission_id": "sub-img"},
		},
	})
}

func TestDeliveredNoticeKeepsTimingAndContinuity(t *testing.T) {
	entry := runevent.InboxEntry{Seq: 7, Kind: runevent.InboxTaskNotification, ContentAt: 123456,
		Message: json.RawMessage(`{"role":"user","content":"done","extra":{"_continues_run":true,"_display":{"system_reminder":true}}}`)}
	frames, _ := serve(t, Fresh(), &follower{l: newLog(t).genStart(1, 0).custom(runevent.InboxDeliveredName, entry).seal(completed)})
	value := frames[1].ev["value"].(map[string]any)
	extra := value["message"].(map[string]any)["extra"].(map[string]any)
	if value["content_at"] != float64(123456) || extra["_continues_run"] != true || extra["_display"] == nil {
		t.Fatalf("delivered notice lost display facts: %v", value)
	}
}

func TestContentTimeSurvivesStreamEncoding(t *testing.T) {
	event := runevent.NewTextMessageContent("m1", "answer")
	event.ContentAt, event.PreviousContentAt = 123456, 123000
	frames, _ := serve(t, Fresh(), &follower{l: newLog(t).genStart(1, 0).ev(runevent.NewTextMessageStart("m1")).ev(event).seal(completed)})
	for _, frame := range frames {
		if frame.ev["type"] == "TEXT_MESSAGE_CONTENT" {
			if frame.ev["contentAt"] != float64(123456) || frame.ev["previousContentAt"] != float64(123000) {
				t.Fatalf("encoding replaced content time: %v", frame.ev)
			}
			return
		}
	}
	t.Fatal("missing content event")
}

func TestCompatDropsCompactionStartedAndContextNotice(t *testing.T) {
	l := newLog(t).genStart(1, 0).openRound(1, "").
		ev(runevent.NewStepStarted("context_compaction")).
		custom(runevent.CompactionStartedName, runevent.CompactionStarted{MessageID: 2, UID: "a1"}).
		custom(runevent.ContextNoticeName, runevent.ContextNotice{
			ID:     "ctx:b1:4",
			Kind:   runevent.ContextNoticeSkillUpdate,
			Skills: &runevent.SkillChanges{Added: []string{"alpha"}},
			Text:   "<system-reminder>added alpha</system-reminder>",
		}).
		ev(runevent.NewStepFinished("context_compaction")).
		seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	want := "RUN_STARTED STEP_STARTED#2 STEP_FINISHED#5 RUN_FINISHED"
	if got := types(fs); got != want {
		t.Fatalf("frames %s, want %s", got, want)
	}
}
