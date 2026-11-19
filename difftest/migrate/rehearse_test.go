package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/difftest/scenario"
)

// TestRehearse compares two running servers for one real user: the old
// server on a copy of a production database and the new server on its import.
// It reads what the user's list names (every listed session's history, tree
// and leaf) and the configuration, from both as the same user, and judges
// the transcripts with the same decided differences as the tests above. It
// writes nothing and calls no model. Set DIFFTEST_REHEARSE_OLD and DIFFTEST_REHEARSE_NEW to the
// servers' /api roots, DIFFTEST_REHEARSE_TOKEN to the user's ID token on
// the old server and DIFFTEST_REHEARSE_NEW_TOKEN to the session token of
// the same user's login on the new server (its mochy_session cookie);
// DIFFTEST_REHEARSE_ADMIN=1 also reads the usage summary, and
// DIFFTEST_REHEARSE_REPORT names the import's report, whose problems name
// the trees the new server was not given (D-mp50-9).
func TestRehearse(t *testing.T) {
	oldBase, newBase := os.Getenv("DIFFTEST_REHEARSE_OLD"), os.Getenv("DIFFTEST_REHEARSE_NEW")
	token, newToken := os.Getenv("DIFFTEST_REHEARSE_TOKEN"), os.Getenv("DIFFTEST_REHEARSE_NEW_TOKEN")
	if oldBase == "" || newBase == "" || token == "" || newToken == "" {
		t.Skip("set DIFFTEST_REHEARSE_OLD, DIFFTEST_REHEARSE_NEW, DIFFTEST_REHEARSE_TOKEN and DIFFTEST_REHEARSE_NEW_TOKEN")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	left, err := leftOutBy(os.Getenv("DIFFTEST_REHEARSE_REPORT"))
	if err != nil {
		t.Fatal(err)
	}
	n, report, ok, err := rehearse(ctx, oldBase, newBase, token, newToken, os.Getenv("DIFFTEST_REHEARSE_ADMIN") == "1", os.Getenv("DIFFTEST_MIGRATE_DUMP"), left)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d sessions read on both", n)
	if !ok {
		t.Fatalf("old and new differ:\n%s", report)
	}
	t.Logf("consistent:\n%s", report)
}

// rehearse reads, as the user of the two tokens, every session the old list names
// and the configuration from both servers and judges the transcripts; it
// returns how many sessions it read.
func rehearse(ctx context.Context, oldBase, newBase, oldToken, newToken string, admin bool, dump string, left leftOut) (int, string, bool, error) {
	const user = "rehearsal"
	oc := newClient(oldBase, map[string]string{user: oldToken})
	list, err := oc.must(ctx, "list", user, http.MethodGet, "/v1/sessions/activity", nil)
	if err != nil {
		return 0, "", false, err
	}
	w := &written{sessions: map[string]string{}, trees: map[string]string{}, owner: map[string]string{}}
	acts, _ := at(list, "activities").(map[string]any)
	for tree, a := range acts {
		if left.trees[tree] {
			continue
		}
		bs, _ := at(a, "branches").([]any)
		for _, b := range bs {
			s, _ := at(b, "session_id").(string)
			w.add(s, user, tree, s)
		}
	}
	oc.tr.HTTP = nil
	r := reads{users: []string{user}, w: w}
	if admin {
		r.admin = user
	}
	if err := r.run(ctx, oc); err != nil {
		return 0, "", false, fmt.Errorf("old: %w", err)
	}
	nc := newClient(newBase, map[string]string{user: newToken})
	if err := r.run(ctx, nc); err != nil {
		return 0, "", false, fmt.Errorf("new: %w", err)
	}
	set := left.drop(oc.tr)
	report, ok, applied := judge(oc.tr, nc.tr)
	if set != "" {
		report = set + report
	}
	if dump != "" {
		for side, v := range map[string]any{"old": applied[0], "new": applied[1]} {
			if err := writeJSONFile(filepath.Join(dump, "rehearsal-"+side+".json"), v); err != nil {
				return 0, "", false, err
			}
		}
	}
	return len(w.sessions), report, ok, nil
}

// leftOut is what the import's report names as not given to the new server: trees the new server
// refused, whose sessions are not read and which leave the old side's
// list, in one report line. Every channel is imported (an unpaired
// computer's unbound, D-imp-2), so channels are judged whole.
type leftOut struct{ trees map[string]bool }

func leftOutBy(path string) (leftOut, error) {
	l := leftOut{trees: map[string]bool{}}
	if path == "" {
		return l, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return l, err
	}
	var rep struct {
		Problems []struct{ Item string } `json:"problems"`
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		return l, err
	}
	for _, p := range rep.Problems {
		if kind, id, _ := strings.Cut(p.Item, " "); kind == "tree" {
			l.trees[id] = true
		}
	}
	return l, nil
}

// drop takes the trees left out off the old side's list.
func (l leftOut) drop(tr scenario.Transcript) string {
	trees := 0
	for i := range tr.HTTP {
		f := &tr.HTTP[i]
		if !strings.HasSuffix(f.Path, "/v1/sessions/activity") {
			continue
		}
		acts, _ := at(f.Body, "activities").(map[string]any)
		for id := range acts {
			if l.trees[id] {
				delete(acts, id)
				trees++
			}
		}
	}
	if trees == 0 {
		return ""
	}
	return fmt.Sprintf("import report (D-mp50-9): %d listed trees the new server refused are not read\n", trees)
}
