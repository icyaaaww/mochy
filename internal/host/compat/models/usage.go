package models

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	identityapp "github.com/mochyai/mochy/internal/identity/app"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// usageCell is old biz.UsageCell, one (user, model) bucket. The server's rollups
// keep no latency, so AvgLatencyMs is 0; CostUSD is usage's rough
// estimate, at this finest grain so totals match however a client groups.
type usageCell struct {
	UserID           string  `json:"user_id"`
	UserName         string  `json:"user_name"`
	Model            string  `json:"model"`
	Calls            int64   `json:"calls"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CachedTokens     int64   `json:"cached_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	TotalTokens      int64   `json:"total_tokens"`
	AvgLatencyMs     int64   `json:"avg_latency_ms"`
	Failures         int64   `json:"failures"`
	CostUSD          float64 `json:"cost_usd"`
}

// usageRow is one user's sums for one model, named as the old cell named
// the user.
type usageRow struct {
	UserID, UserName                          string
	Model                                     string
	Completed, Failed, Cancelled, Interrupted int64
	Input, CachedInput, CacheWrite, Output    int64
}

// Usage are the reads the old summary joins: usage's site-wide rows for
// the admin in ctx (identity.ErrNotAdmin otherwise), identity's names of
// owners (an unknown owner left out) and the catalog client keys of
// models (a model since deleted left out). usage/app.SiteStats,
// identity/app.Directory and model/app.Catalog have them.
type Usage struct {
	Stats interface {
		Do(ctx context.Context, from, to time.Time) ([]usageapp.SiteRow, error)
	}
	Names interface {
		Names(ctx context.Context, owners []kernel.OwnerID) (map[kernel.OwnerID]identityapp.Entry, error)
	}
	Keys interface {
		Keys(ctx context.Context, ids []modeldomain.ModelID) (map[modeldomain.ModelID]string, error)
	}
}

type usage struct {
	reads Usage
	clock kernel.Clock
	log   *slog.Logger
}

var errNotAdmin = errors.New("admin access required")

// RegisterUsage mounts the old GET /v1/usage/summary on mux over reads.
func RegisterUsage(mux *http.ServeMux, reads Usage, clock kernel.Clock, log *slog.Logger) {
	u := usage{reads: reads, clock: clock, log: log}
	mux.HandleFunc("GET /v1/usage/summary", u.summary)
}

// summary is old UsageHandler.summary: admin only (403 otherwise), cells
// for every user in [from, to] (RFC3339, an unparseable one is no bound),
// largest total first; the range is widened to whole UTC hours.
func (u usage) summary(w http.ResponseWriter, r *http.Request) {
	from, to := u.window(r.URL.Query().Get("from"), r.URL.Query().Get("to"))
	var cells []usageCell
	if from.IsZero() || from.Before(to) {
		rows, err := u.rows(r.Context(), from, to)
		if errors.Is(err, identity.ErrNotAdmin) {
			kit.JSON(w, http.StatusForbidden, map[string]string{"error": errNotAdmin.Error()})
			return
		}
		if err != nil {
			u.log.ErrorContext(r.Context(), "compat: usage summary", "err", err)
			kit.JSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		cells = summarize(rows)
	}
	kit.JSON(w, http.StatusOK, cells)
}

// rows are the site's rows in [from, to), each owner named by subject and
// display name (one without an account keeps its id and no name) and each
// model by its client key, as the old summary named them (one since
// deleted keeps its id). The old summary read any window; a window wider
// than usage's MaxStatsSpan, or one with no start, keeps its last
// MaxStatsSpan.
func (u usage) rows(ctx context.Context, from, to time.Time) ([]usageRow, error) {
	if earliest := to.Add(-usageapp.MaxStatsSpan); from.Before(earliest) {
		from = earliest
	}
	rows, err := u.reads.Stats.Do(ctx, from, to)
	if err != nil {
		return nil, err
	}
	owners := make([]kernel.OwnerID, 0, len(rows))
	var ids []modeldomain.ModelID
	for _, r := range rows {
		owners = append(owners, r.Owner)
		if !slices.Contains(ids, modeldomain.ModelID(r.CatalogModelID)) {
			ids = append(ids, modeldomain.ModelID(r.CatalogModelID))
		}
	}
	names, err := u.reads.Names.Names(ctx, owners)
	if err != nil {
		return nil, err
	}
	keys, err := u.reads.Keys.Keys(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]usageRow, len(rows))
	for i, r := range rows {
		c, t := r.Counts, r.Tokens
		id, name := string(r.Owner), ""
		if e, ok := names[r.Owner]; ok {
			id, name = e.Subject, e.DisplayName
		}
		model := r.CatalogModelID
		if k, ok := keys[modeldomain.ModelID(model)]; ok {
			model = k
		}
		out[i] = usageRow{UserID: id, UserName: name, Model: model, Completed: c.Completed,
			Failed: c.Failed, Cancelled: c.Cancelled, Interrupted: c.Interrupted,
			Input: t.Input, CachedInput: t.CachedInput, CacheWrite: t.CacheWrite, Output: t.Output}
	}
	return out, nil
}

// window is [from, to) on UTC hours covering the old inclusive range; no
// from is a zero one.
func (u usage) window(fromS, toS string) (from, to time.Time) {
	to = u.clock.Now()
	if t, ok := parseTime(toS); ok {
		to = t
	}
	to = to.UTC().Truncate(time.Hour).Add(time.Hour)
	if t, ok := parseTime(fromS); ok {
		from = t.UTC().Truncate(time.Hour)
	}
	return from, to
}

func parseTime(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	return t, s != "" && err == nil
}

// summarize sums rows per (user, model). A call is a finished request; a
// failure is one that did not complete.
func summarize(rows []usageRow) []usageCell {
	byModel := map[[2]string]*usageCell{}
	var out []usageCell
	for _, row := range rows {
		key := [2]string{row.UserID, row.Model}
		c := byModel[key]
		if c == nil {
			c = &usageCell{UserID: row.UserID, UserName: row.UserName, Model: row.Model}
			byModel[key] = c
		}
		c.Calls += row.Completed + row.Failed + row.Cancelled + row.Interrupted
		c.Failures += row.Failed + row.Cancelled + row.Interrupted
		c.PromptTokens += row.Input
		c.CompletionTokens += row.Output
		c.CachedTokens += row.CachedInput
		c.CacheWriteTokens += row.CacheWrite
		c.TotalTokens += row.Input + row.Output
	}
	for _, c := range byModel {
		c.CostUSD = usagedomain.EstimateUSD(c.Model, c.TotalTokens)
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b usageCell) int {
		return cmp.Or(cmp.Compare(b.TotalTokens, a.TotalTokens), cmp.Compare(a.UserID, b.UserID), cmp.Compare(a.Model, b.Model))
	})
	return out
}
