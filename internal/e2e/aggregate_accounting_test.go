//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/sqlite"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestAggregatePublicBillMatchesSourceAudit(t *testing.T) {
	t.Parallel()
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) {
			for _, tc := range []struct {
				name    string
				grant   int
				recover bool
				timeout string
			}{
				{"backup serves after metered failure", 100, true, ""},
				{"failed usage exhausts balance", 11, false, ""},
				{"idle timeout after usage exhausts balance", 11, false, "idle_timeout"},
				{"first response timeout after usage exhausts balance", 11, false, "first_frame_timeout"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					// Inject after the role, text, finish and usage chunks. The upstream
					// has reported billable tokens even though the stream fails.
					first := fakeoai.Reply{Content: []string{"abandoned"}, Usage: &fakeoai.Usage{PromptTokens: 7, CompletionTokens: 2, TotalTokens: 9}, Inject: fakeoai.MalformedChunk, InjectBefore: 4}
					policy := "{max_retries: 0}"
					if tc.timeout != "" {
						gate := fakeoai.NewGate()
						defer gate.Release()
						first.Inject = ""
						first.Hold, first.HoldBefore = gate, 4
						if tc.timeout == "first_frame_timeout" {
							first.Content = nil
							first.HoldBefore = 3
						}
						policy = "{max_retries: 0, " + tc.timeout + ": 2s}"
					}
					ok := fakeoai.Reply{Content: []string{"replacement"}, Usage: &fakeoai.Usage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}}
					up := fakeoai.New(t, first, ok)
					dsn := eng.dsn(t)
					s := startServer(t, "server", dsn, t.TempDir(), "--deploy-config", aggregateRouteConfig(t, up, tc.grant, policy))
					adm := newAggregateRun(s)
					es := s.follow(adm, "").toEnd(t)
					sent := []string{"private-a"}
					input, output, charge, end, status := 7, 2, 11, "RUN_ERROR", "failed"
					if tc.recover {
						sent = append(sent, "private-b")
						input, output, charge, end, status = 12, 5, 22, "RUN_FINISHED", "completed"
					}
					checkSourceRequests(t, up, sent)
					if got := es[len(es)-1].Type; got != end {
						t.Fatalf("terminal event %s, want %s: %s", got, end, types(es))
					}
					var officials struct {
						Channels []struct {
							ID      string
							Balance *float64
						}
					}
					s.call(http.MethodGet, "/api/v1/providers/official", nil, http.StatusOK, &officials)
					if len(officials.Channels) != 1 || officials.Channels[0].ID != "managed:public" || officials.Channels[0].Balance == nil {
						t.Fatalf("missing public balance: %+v", officials)
					}
					if got, want := *officials.Channels[0].Balance, float64(tc.grant-charge); got != want {
						t.Fatalf("official balance %v, want %v", got, want)
					}
					q := url.Values{"tree": {adm.Tree}, "from": {time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)}, "to": {time.Now().UTC().Add(time.Hour).Format(time.RFC3339)}}
					var raw json.RawMessage
					s.call(http.MethodGet, "/api/usage/requests?"+q.Encode(), nil, http.StatusOK, &raw)
					if strings.Contains(string(raw), "private-") || strings.Contains(string(raw), "source_id") {
						t.Fatalf("private data in public bill: %s", raw)
					}
					var bill struct {
						Requests []struct {
							ID      string `json:"request_id"`
							Channel string `json:"channel_id"`
							Model   string `json:"upstream_model"`
							Status  string
							Usage   struct{ Input, Output int }
						}
					}
					if err := json.Unmarshal(raw, &bill); err != nil {
						t.Fatal(err)
					}
					if len(bill.Requests) != 1 {
						t.Fatalf("public bill = %s", raw)
					}
					row := bill.Requests[0]
					if row.Channel != "managed:public" || row.Model != "published" || row.Status != status || row.Usage.Input != input || row.Usage.Output != output {
						t.Fatalf("public bill = %s", raw)
					}
					// Reopen the committed database as an operator, including SQLite's exclusive directory.
					s.terminate()
					open := sqlite.Open
					if eng.name == "pg" {
						open = pg.Open
					}
					db, err := open(t.Context(), dsn, nil)
					if err != nil {
						t.Fatal(err)
					}
					defer func() {
						if err := db.Close(); err != nil {
							t.Error(err)
						}
					}()
					checkAggregateAudit(t, db, row.ID, tc.recover)
				})
			}
		})
	}
}

func checkAggregateAudit(t *testing.T, db store.DB, publicID string, recovered bool) {
	t.Helper()
	type attempt struct {
		Seq                   int
		Source, Model, Status string
		Input, Output         int
	}
	var got []attempt
	err := db.Read(t.Context(), func(_ context.Context, snap store.Snapshot) error {
		rows, err := query.Of(snap).Query(`SELECT a.source_attempt,a.source_id,a.source_model,a.status,a.input,a.output
		FROM usage_source_attempts a JOIN usage_records head ON head.request_id=? AND a.owner=head.owner AND a.logical_id=head.logical_id
		ORDER BY a.source_attempt`, publicID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a attempt
			if err := rows.Scan(&a.Seq, &a.Source, &a.Model, &a.Status, &a.Input, &a.Output); err != nil {
				return err
			}
			got = append(got, a)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []attempt{{1, "a", "private-a", "failed", 7, 2}}
	if recovered {
		want = append(want, attempt{2, "b", "private-b", "completed", 5, 3})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("operator audit %+v, want %+v", got, want)
	}
}
