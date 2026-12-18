package domain_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/monitor/domain"
)

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestViewOfAnActiveIntervalMonitor(t *testing.T) {
	m := admit(t, withCommand(every(90*time.Second)))
	got := jsonOf(t, m.View())
	want := `{"id":"` + string(m.ID) + `","description":"watch CI","prompt":"report the result","interval_ms":90000,` +
		`"has_command":true,"command":"gh run list | grep fail","recurring":true,"status":"active","fires":0,"check_errors":0,` +
		`"next_at":"2026-12-04T09:01:30Z","expires_at":"2026-12-11T09:00:00Z","created_at":"2026-12-04T09:00:00Z","branch":"b2"}`
	if got != want {
		t.Fatalf("view\n%s\nwant\n%s", got, want)
	}
}

func TestViewOfAnEndedOneTimeMonitor(t *testing.T) {
	m := admit(t, once(time.Hour))
	s := m.Advance(domain.Outcome{Verdict: domain.NoCommand}, m.NextAt.Add(1500*time.Millisecond))
	got := jsonOf(t, s.Row.View())
	want := `{"id":"` + string(m.ID) + `","description":"remind","prompt":"check the deploy","at":"2026-12-04T10:00:00Z",` +
		`"has_command":false,"recurring":false,"status":"done","fires":1,"check_errors":0,"next_at":"2026-12-04T10:00:00Z",` +
		`"expires_at":"2026-12-11T09:00:00Z","last_fired_at":"2026-12-04T10:00:01.5Z","created_at":"2026-12-04T09:00:00Z",` +
		`"ended_at":"2026-12-04T10:00:01.5Z","branch":"b2"}`
	if got != want {
		t.Fatalf("view\n%s\nwant\n%s", got, want)
	}
}

// Entry and Receipt keep a time's milliseconds: a monitor created off a
// whole second is due off one.
func TestEntryAndReceipt(t *testing.T) {
	m, err := domain.Admit(withCommand(every(10*time.Minute)), origin, t0.Add(250*time.Millisecond+999*time.Microsecond))
	if err != nil {
		t.Fatal(err)
	}
	m = tick(m, timedOut).Row
	got := jsonOf(t, m.Entry())
	want := `{"task_id":"` + string(m.ID) + `","description":"watch CI","schedule":"every 10m","has_command":true,"status":"active",` +
		`"fires":0,"next_fire_at":"2026-12-04T09:20:00.25Z","expires_at":"2026-12-11T09:00:00.25Z","last_error":` + jsonOf(t, m.LastError) + `}`
	if got != want {
		t.Fatalf("entry\n%s\nwant\n%s", got, want)
	}
	if got := jsonOf(t, m.Receipt()); got != `{"task_id":"`+string(m.ID)+`","next_fire_at":"2026-12-04T09:20:00.25Z","expires_at":"2026-12-11T09:00:00.25Z"}` {
		t.Fatalf("receipt %s", got)
	}
}

func TestEntryOmitsEmptyAndEndedTimes(t *testing.T) {
	active := admit(t, withCommand(every(10*time.Minute)))
	wantActive := `{"task_id":"` + string(active.ID) + `","description":"watch CI","schedule":"every 10m","has_command":true,"status":"active",` +
		`"fires":0,"next_fire_at":"2026-12-04T09:10:00Z","expires_at":"2026-12-11T09:00:00Z"}`
	if got := jsonOf(t, active.Entry()); got != wantActive {
		t.Fatalf("active entry without error\n%s\nwant\n%s", got, wantActive)
	}

	ended := admit(t, once(time.Hour))
	ended = ended.Advance(domain.Outcome{Verdict: domain.NoCommand}, ended.NextAt).Row
	wantEnded := `{"task_id":"` + string(ended.ID) + `","description":"remind","schedule":"at 2026-12-04T10:00:00Z","has_command":false,"status":"done","fires":1}`
	if got := jsonOf(t, ended.Entry()); got != wantEnded {
		t.Fatalf("ended entry\n%s\nwant\n%s", got, wantEnded)
	}

	failing := admit(t, withCommand(every(10*time.Minute)))
	for range domain.MaxConsecutiveErrors {
		failing = tick(failing, timedOut).Row
	}
	wantFailing := `{"task_id":"` + string(failing.ID) + `","description":"watch CI","schedule":"every 10m","has_command":true,"status":"check_failing",` +
		`"fires":0,"last_error":` + jsonOf(t, failing.LastError) + `}`
	if got := jsonOf(t, failing.Entry()); got != wantFailing {
		t.Fatalf("ended entry with error\n%s\nwant\n%s", got, wantFailing)
	}
}

func TestStreamReceiptOmitsEmptyTimes(t *testing.T) {
	noExpiry := admit(t, stream(nil))
	if got, want := jsonOf(t, noExpiry.Receipt()), `{"task_id":"`+string(noExpiry.ID)+`"}`; got != want {
		t.Fatalf("stream receipt without expiry = %s, want %s", got, want)
	}
	withExpiry := admit(t, stream(func(r *domain.Request) { r.ExpiresInMS = msOf(time.Hour) }))
	if got, want := jsonOf(t, withExpiry.Receipt()), `{"task_id":"`+string(withExpiry.ID)+`","expires_at":"2026-12-04T10:00:00Z"}`; got != want {
		t.Fatalf("stream receipt with expiry = %s, want %s", got, want)
	}
}

func TestSchedule(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Minute:                        "every 1m",
		10 * time.Minute:                   "every 10m",
		90 * time.Second:                   "every 1m30s",
		25 * time.Hour:                     "every 1d1h",
		2*time.Hour + 500*time.Millisecond: "every 2h500ms",
	} {
		if got := (domain.Monitor{Interval: d}).Schedule(); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
	at := time.Date(2026, 12, 5, 1, 2, 3, 4e6, time.UTC)
	if got := (domain.Monitor{At: at}).Schedule(); got != "at 2026-12-05T01:02:03.004Z" {
		t.Errorf("at: %q", got)
	}
}
