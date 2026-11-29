package norm

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// transcript builds a recording whose ids and times are the given ones.
func transcript(session, run, msg, at, text string, types ...string) map[string]any {
	var frames []any
	for i, t := range types {
		frames = append(frames, map[string]any{"offset": string(rune('1' + i)),
			"event": map[string]any{"type": t, "sessionId": session, "runId": run, "timestamp": at, "delta": text}})
	}
	return map[string]any{
		"http": []any{map[string]any{"status": 200, "body": map[string]any{
			"id": json.Number(msg), "created_at": at,
			"content": "queued as ID: " + session + " at " + at + " took 1.25s"}}},
		"streams": map[string]any{"chat": frames},
	}
}

func encode(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTranscriptEquality(t *testing.T) {
	base := transcript("sess_0a1b2c3d4e5f", "run_00112233aabb", "41", "2026-10-30T10:00:00.123Z", "hello", "RUN_STARTED", "TEXT", "RUN_FINISHED")
	tests := []struct {
		name  string
		other map[string]any
		equal bool
	}{
		{"fresh ids and times", transcript("sess_ffeeddccbbaa", "run_99887766ffee", "97", "2027-01-02T03:04:05Z", "hello", "RUN_STARTED", "TEXT", "RUN_FINISHED"), true},
		{"different text", transcript("sess_ffeeddccbbaa", "run_99887766ffee", "97", "2027-01-02T03:04:05Z", "hullo", "RUN_STARTED", "TEXT", "RUN_FINISHED"), false},
		{"different order", transcript("sess_ffeeddccbbaa", "run_99887766ffee", "97", "2027-01-02T03:04:05Z", "hello", "RUN_STARTED", "RUN_FINISHED", "TEXT"), false},
		{"ids swapped roles", transcript("run_99887766ffee", "sess_ffeeddccbbaa", "97", "2027-01-02T03:04:05Z", "hello", "RUN_STARTED", "TEXT", "RUN_FINISHED"), true},
	}
	want := encode(t, Transcript(base))
	for _, tt := range tests {
		got := encode(t, Transcript(tt.other))
		if (got == want) != tt.equal {
			t.Errorf("%s: equal=%v, want %v\n old %s\n new %s", tt.name, got == want, tt.equal, want, got)
		}
	}
}

func TestEmbeddedIDBecomesTheSamePlaceholder(t *testing.T) {
	out := Transcript(transcript("sess_0a1b2c3d4e5f", "run_00112233aabb", "41", "2026-10-30T10:00:00Z", "x", "RUN_STARTED"))
	body := out["http"].([]any)[0].(map[string]any)["body"].(map[string]any)
	frame := out["streams"].(map[string]any)["chat"].([]any)[0].(map[string]any)
	session := frame["event"].(map[string]any)["sessionId"]
	if body["content"] != "queued as ID: "+session.(string)+" at <ts> took <dur>" {
		t.Fatalf("content %q, session placeholder %v", body["content"], session)
	}
	if id, _ := body["id"].(string); !strings.HasPrefix(id, "<id") || id == session || body["created_at"] != "<ts>" {
		t.Fatalf("body %v", body)
	}
}

func TestUnknownIDShapesInText(t *testing.T) {
	n := New()
	n.Learn(map[string]any{})
	got := n.Value("task 3f2b8c1e-1111-4222-8333-944455556666 and call_0123abcd9f done; sleep 60 seconds")
	if got != "task <id1> and <id2> done; sleep 60 seconds" {
		t.Fatalf("got %q", got)
	}
}

// The month a run happened in is a fact of the run, like a timestamp.
func TestMonthInText(t *testing.T) {
	n := New()
	n.Learn(map[string]any{})
	for _, in := range []string{"The current month is June 2026.", "The current month is December 2031."} {
		if got := n.Value(in); got != "The current month is <month>." {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if got := n.Value("May the build pass in 2026"); got != "May the build pass in 2026" {
		t.Errorf("not a month: got %q", got)
	}
}

func TestOffsetsAndBusinessFieldsKept(t *testing.T) {
	out := Transcript(map[string]any{"streams": map[string]any{"s": []any{
		map[string]any{"offset": "17", "event": map[string]any{"type": "RUN_ERROR", "code": "internal_error", "status": "failed", "yield_time_ms": json.Number("30000")}}}}})
	got := encode(t, out)
	for _, want := range []string{`"offset":"17"`, `"code":"internal_error"`, `"status":"failed"`, `"yield_time_ms":30000`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing from %s", want, got)
		}
	}
}

func TestProbesDoNotShiftComparedNumbering(t *testing.T) {
	with := Transcript(map[string]any{"probes": map[string]any{"a": []any{map[string]any{"id": "zzzz_first"}}},
		"http": []any{map[string]any{"body": map[string]any{"id": "sess_1"}}}})
	without := Transcript(map[string]any{"http": []any{map[string]any{"body": map[string]any{"id": "sess_2"}}}})
	if encode(t, with["http"]) != encode(t, without["http"]) {
		t.Fatalf("with probes %s, without %s", encode(t, with["http"]), encode(t, without["http"]))
	}
}

func TestKnownIDDoesNotSplitAUUID(t *testing.T) {
	n := New()
	n.Learn(map[string]any{"messageId": "1f2e3d4c", "_message_uid": "1f2e3d4c-653d-44d1-b98f-2b30d7be62ff"})
	got := n.Value(map[string]any{"text": "uid 1f2e3d4c-653d-44d1-b98f-2b30d7be62ff, short 1f2e3d4c", "_message_uid": "x-1"})
	want := map[string]any{"_message_uid": "<id1>", "text": "uid <id2>, short <id3>"}
	if encode(t, got) != encode(t, want) {
		t.Fatalf("got %s", encode(t, got))
	}
}

func TestHostFactsInTextBecomeHost(t *testing.T) {
	out := Transcript(map[string]any{"http": []any{map[string]any{"body": map[string]any{
		"hostname": "build-box-7", "os": "darwin",
		"content": `{"Meta":{"hostname":"build-box-7","os":"darwin"}}`}}}})
	body := out["http"].([]any)[0].(map[string]any)["body"].(map[string]any)
	if body["hostname"] != "<host>" || body["content"] != `{"Meta":{"hostname":"<host>","os":"<host>"}}` {
		t.Fatalf("body %v", body)
	}
}

// A short host fact ("Mac", "arm", "sh") is also a common word: it becomes
// <host> as the whole value of a host key in embedded JSON, and nowhere else.
func TestShortHostFactOnlyAsHostKeyValue(t *testing.T) {
	n := New()
	n.Learn(map[string]any{"machines": []any{map[string]any{"hostname": "Mac", "arch": "arm", "os": "sh"}}})
	tests := []struct{ in, want string }{
		{`{"Meta":{"arch":"arm","hostname":"Mac","os":"sh","shell":"/bin/sh"}}`,
			`{"Meta":{"arch":"<host>","hostname":"<host>","os":"<host>","shell":"/bin/sh"}}`},
		{`{"Hostname": "Mac"}`, `{"Hostname": "<host>"}`},
		{"a Mac with an arm chip runs sh", "a Mac with an arm chip runs sh"},
		{`{"name":"Mac","label":"arm"}`, `{"name":"Mac","label":"arm"}`},
		{`{"hostname":"MacBook","os":"shell"}`, `{"hostname":"MacBook","os":"shell"}`},
		{`"hostname" is "Mac"`, `"hostname" is "Mac"`},
	}
	for _, tt := range tests {
		if got := n.Value(tt.in); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.in, got, tt.want)
		}
	}
	if got, _ := n.Value(map[string]any{"hostname": "Mac"}).(map[string]any); got["hostname"] != "<host>" {
		t.Errorf("under a host key: %v", got)
	}
}

// The same run on a host with a short name normalizes as on one with a
// long name: the golden recorded on one host compares equal on the other.
func TestShortHostnameMatchesLongHostname(t *testing.T) {
	run := func(host string) string {
		return encode(t, Transcript(map[string]any{
			"http":     []any{map[string]any{"body": map[string]any{"machines": []any{map[string]any{"hostname": host, "os": "darwin"}}}}},
			"upstream": map[string]any{"main": []any{map[string]any{"text": `{"Meta":{"hostname":"` + host + `","os":"darwin"}}`}}},
		}))
	}
	if long, short := run("build-box-7"), run("Mac"); long != short {
		t.Fatalf("long %s\nshort %s", long, short)
	}
}

// A countdown read at encode time (an open question's expires_in_ms) is a
// duration; its total (timeout_ms) is configuration and kept.
func TestCountdownIsADuration(t *testing.T) {
	q := func(left int) any {
		return map[string]any{"value": map[string]any{"expires_in_ms": json.Number(strings.Repeat("9", left)), "timeout_ms": json.Number("600000")}}
	}
	a, b := New().Value(q(6)), New().Value(q(5))
	if encode(t, a) != encode(t, b) {
		t.Fatalf("normalized %s and %s", encode(t, a), encode(t, b))
	}
	v := a.(map[string]any)["value"].(map[string]any)
	if v["expires_in_ms"] != "<dur>" || v["timeout_ms"] != json.Number("600000") {
		t.Fatalf("value %v", v)
	}
}

// A usage cell's average latency is measured time: any key naming a
// latency is a duration, its call counts are kept.
func TestLatencyIsADuration(t *testing.T) {
	cell := func(ms int) any {
		return map[string]any{"avg_latency_ms": json.Number(strconv.Itoa(ms)), "calls": json.Number("10"), "failures": json.Number("6")}
	}
	a, b := New().Value(cell(2)), New().Value(cell(31))
	if encode(t, a) != encode(t, b) {
		t.Fatalf("normalized %s and %s", encode(t, a), encode(t, b))
	}
	c := a.(map[string]any)
	if c["avg_latency_ms"] != "<dur>" || c["calls"] != json.Number("10") || c["failures"] != json.Number("6") {
		t.Fatalf("cell %v", c)
	}
}

// A prefixed uuid (the old message uid msg_<uuid>) is one id in free text
// and under any key.
func TestPrefixedUUIDIsOneID(t *testing.T) {
	ev := func(uid string) any {
		return map[string]any{"type": "RUN_STARTED", "roundAfter": uid, "note": "after " + uid}
	}
	a := New().Value(ev("msg_1aad4f57-e50e-4070-93e4-bdc25d639062"))
	b := New().Value(ev("msg_537c3f0d-bb3f-4b49-809e-0b4e786c021b"))
	if encode(t, a) != encode(t, b) {
		t.Fatalf("normalized %s and %s", encode(t, a), encode(t, b))
	}
	if m := a.(map[string]any); m["roundAfter"] != "<id1>" || m["note"] != "after <id1>" {
		t.Fatalf("value %v", m)
	}
}

// The new server names objects with crypto/rand.Text (files/domain NewObjectID): 26
// characters of base32, as in u/<owner>/images/uploaded/<id>.png.
func TestRandTextIDInText(t *testing.T) {
	n := New()
	n.Learn(map[string]any{})
	got := n.Value("u/0123456789abcdef0123456789abcdef/images/uploaded/LG6IZTJROSGPQYLPNRU5YHWXL6.png and ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	if got != "u/0123456789abcdef0123456789abcdef/images/uploaded/<id1>.png and ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		t.Fatalf("got %q", got)
	}
}

// A stored object's s3_key is an opaque name: the systems name it
// differently (owner-scoped or not), so the whole value is one id and the
// difference does not shift the later ids.
func TestS3KeyIsOneID(t *testing.T) {
	ev := func(key string) any {
		return map[string]any{"extra": map[string]any{"s3_key": key}}
	}
	a := New().Value(ev("u/images/uploaded/0a1b2c3d-0000-4000-8000-000000000001.png"))
	b := New().Value(ev("u/0123456789abcdef0123456789abcdef/images/uploaded/LG6IZTJROSGPQYLPNRU5YHWXL6.png"))
	if encode(t, a) != encode(t, b) {
		t.Fatalf("normalized %s and %s", encode(t, a), encode(t, b))
	}
}

// Inbox ids and message ids are separate sequences: whether an inbox id
// happens to equal a message id must not change the normalized transcript.
func TestInboxIDsNumberedApart(t *testing.T) {
	run := func(inbox, msg string) map[string]any {
		return map[string]any{
			"steps": []any{map[string]any{"result": map[string]any{"body": map[string]any{
				"deliver": "next_call", "id": json.Number(inbox)}}}},
			"http": []any{map[string]any{"body": map[string]any{"messages": []any{
				map[string]any{"id": json.Number(msg), "extra": map[string]any{"_inbox_id": json.Number(inbox)}},
				map[string]any{"id": json.Number("9"), "parent_id": json.Number(msg)},
			}}}},
		}
	}
	want := encode(t, Transcript(run("3", "2")))
	if !strings.Contains(want, `"\u003cinbox1\u003e"`) {
		t.Fatalf("inbox id not numbered apart: %s", want)
	}
	tests := []struct{ name, inbox, msg string }{
		{"inbox id equals a message id", "2", "2"},
		{"other numbers", "7", "5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := encode(t, Transcript(run(tc.inbox, tc.msg))); got != want {
				t.Fatalf("got %s\nwant %s", got, want)
			}
		})
	}
}

// An image's base64data is bytes: a run of them that looks like an id, a
// time or a duration is not one, so the bytes are compared as they are,
// while the same id in text still becomes its placeholder.
func TestImageBytesKeptAsIs(t *testing.T) {
	image := func(data string) map[string]any {
		return map[string]any{"http": []any{map[string]any{"body": map[string]any{
			"session_id": "sess_0a1b2c3d4e5f", "text": "see sess_0a1b2c3d4e5f",
			"image": map[string]any{"base64data": data, "mime_type": "image/png"}}}}}
	}
	looks := "iVBORsess_0a1b2c3d4e5f2026-10-30T10:00:00Z1.25s+/="
	body := Transcript(image(looks))["http"].([]any)[0].(map[string]any)["body"].(map[string]any)
	if got := body["image"].(map[string]any)["base64data"]; got != looks {
		t.Errorf("base64data %q, want it as is", got)
	}
	if body["text"] != "see "+body["session_id"].(string) {
		t.Errorf("text %q, session %q", body["text"], body["session_id"])
	}
	tests := []struct {
		name, a, b string
		equal      bool
	}{
		{"same bytes", looks, looks, true},
		{"other bytes", looks, "iVBORw0KGgo=", false},
		{"bytes differing only where a time would be", "AA2026-10-30T10:00:00Z", "AA2027-01-02T03:04:05Z", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := encode(t, Transcript(image(tc.a))) == encode(t, Transcript(image(tc.b))); got != tc.equal {
				t.Fatalf("equal = %v, want %v", got, tc.equal)
			}
		})
	}
}

// history is a history read whose reply names its run and dates its body
// and its call's card, and a stream frame naming the call.
func history(run, call, model string, start, end int64) map[string]any {
	span := map[string]any{"start": json.Number(strconv.FormatInt(start, 10)), "end": json.Number(strconv.FormatInt(end, 10))}
	return map[string]any{
		"http": []any{map[string]any{"status": 200, "body": map[string]any{"messages": []any{map[string]any{
			"role": "assistant", "extra": map[string]any{"_reply_run": run, "_speaker_model": model,
				"_content_timing": map[string]any{"body": span, "tools": map[string]any{call: span}}}}}}}},
		"streams": map[string]any{"chat": []any{map[string]any{"event": map[string]any{"type": "TOOL_CALL_START", "toolCallId": call}}}},
	}
}

// A reply's run id and its content times differ every run; the model that
// spoke does not.
func TestReplyRunAndContentTiming(t *testing.T) {
	want := encode(t, Transcript(history("x3cb01e237c2fd592dff470836c90c54a", "call_a1b2c3d4", "m1", 1795883109993, 1795883109999)))
	if got := encode(t, Transcript(history("xfcd216676c0281f744a4e15e00017a5a", "call_e5f6a7b8", "m1", 1795883200000, 1795883200001))); got != want {
		t.Fatalf("fresh run, call and times differ:\n old %s\n new %s", want, got)
	}
	if got := encode(t, Transcript(history("xfcd216676c0281f744a4e15e00017a5a", "call_e5f6a7b8", "m2", 1795883200000, 1795883200001))); got == want {
		t.Fatal("another speaker model compares equal")
	}
	out := Transcript(history("x3cb01e237c2fd592dff470836c90c54a", "call_a1b2c3d4", "m1", 1, 2))
	msg := out["http"].([]any)[0].(map[string]any)["body"].(map[string]any)["messages"].([]any)[0].(map[string]any)
	extra := msg["extra"].(map[string]any)
	call := out["streams"].(map[string]any)["chat"].([]any)[0].(map[string]any)["event"].(map[string]any)["toolCallId"].(string)
	timing := extra["_content_timing"].(map[string]any)
	if run, _ := extra["_reply_run"].(string); !strings.HasPrefix(run, "<id") || run == call {
		t.Fatalf("_reply_run %v", extra["_reply_run"])
	}
	tools := timing["tools"].(map[string]any)
	if body := timing["body"].(map[string]any); body["start"] != "<ts>" || body["end"] != "<ts>" || tools[call] == nil {
		t.Fatalf("_content_timing %v, call placeholder %s", timing, call)
	}
}
