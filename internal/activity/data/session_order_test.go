package data_test

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

func TestPinnedSessionOrderUsesLineActivity(t *testing.T) {
	engines(t, func(t *testing.T, h *harness) {
		rows := []domain.Entry{
			{Branch: "first", Group: "line", Primary: true, Pinned: true, LastActivityAt: t0},
			{Branch: "second", Group: "other", Primary: true, Pinned: true, LastActivityAt: t0.Add(time.Second)},
			{Branch: "recent", Group: "line", LastActivityAt: t0.Add(2 * time.Second)},
			{Branch: "hidden", LastActivityAt: t0.Add(time.Nanosecond)},
		}
		err := h.db.InTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			for _, r := range rows {
				r.Owner = "alice"
				r.Tree = "tree"
				r.Listed = r.Branch != "hidden"
				if err := h.s.Bind(tx).Entries.Put(ctx, r); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		err = h.db.Read(t.Context(), func(_ context.Context, sn store.Snapshot) error {
			pins, err := h.s.SessionEntries(sn, app.SessionPage{Owner: "alice", Pins: true})
			if err != nil {
				return err
			}
			if len(pins) != 2 || pins[0].Branch != "first" || pins[1].Branch != "second" {
				t.Fatalf("pins: %+v", pins)
			}
			page, err := h.s.SessionEntries(sn, app.SessionPage{Owner: "alice", Recent: true, OnlyLive: true, Live: []kernel.BranchID{"hidden"}, Limit: 1})
			if err != nil {
				return err
			}
			if len(page) != 1 || page[0].Branch != "hidden" {
				t.Fatalf("active hidden session: %+v", page)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
