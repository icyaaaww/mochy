package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

const maxPage = 500

// entryJSON is one history entry in its stored shape: kind, version and
// body, plus where it sits on the path.
type entryJSON struct {
	Ref  refJSON `json:"ref"`
	Kind string  `json:"kind"`
	V    int     `json:"v"`
	Body any     `json:"body"`
}

type historyJSON struct {
	Entries          []entryJSON `json:"entries"`
	Next             string      `json:"next,omitempty"`
	InstructionsHash string      `json:"instructions_hash,omitempty"`
	EpochHasMemory   bool        `json:"epoch_has_memory,omitempty"`
}

// history serves GET /branches/{id}/history?before=<branch>:<seq>&limit=n,
// the raw path history newest page first; next is the before of the
// following older page. On page 1 (empty before), instructions_hash reports
// the active Epoch/Delta instructions digest when an Epoch exists on the path.
func (h *handler) history(w http.ResponseWriter, r *http.Request) {
	o, ok := owner(w, r)
	if !ok {
		return
	}
	b, err := kernel.ParseID[kernel.BranchID](r.PathValue("id"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	before, limit, err := pageParams(r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var out historyJSON
	err = h.reads.View(r.Context(), func(ctx context.Context, rd app.Reads) error {
		rh := app.NewReadHistory(rd.Branches())
		var (
			entries []wire.PathEntry
			next    *wire.NodeRef
			cursor  *app.HistoryCursor
		)
		if before == (domain.NodeRef{}) {
			cursor, err = rh.From(ctx, o, b, wire.NodeRef{})
			if err != nil {
				return err
			}
			entries, next, err = cursor.Read(ctx, limit)
		} else {
			entries, next, err = rh.Do(ctx, o, b, before, limit)
		}
		if err != nil {
			return err
		}
		out.Entries = make([]entryJSON, len(entries))
		for i, e := range entries {
			if n, ok := e.Entry.(wire.Node); ok {
				e.Entry = n.Public()
			}
			t := e.Entry.Type()
			out.Entries[i] = entryJSON{Ref: refOf(e.Ref), Kind: t.Kind, V: t.Version, Body: e.Entry}
		}
		if next != nil {
			out.Next = wire.FormatRef(*next)
		}
		if cursor != nil {
			hash, hasMemory, err := cursor.ContextState(ctx, entries, next != nil)
			if err != nil {
				return err
			}
			out.InstructionsHash = hash
			out.EpochHasMemory = hasMemory
		}
		return nil
	})
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	if err := h.requireVisibleBranch(r.Context(), o, b); err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func pageParams(r *http.Request) (domain.NodeRef, int, error) {
	var before domain.NodeRef
	q := r.URL.Query()
	if s := q.Get("before"); s != "" {
		bs, seq, ok := strings.Cut(s, ":")
		b, err := kernel.ParseID[kernel.BranchID](bs)
		n, nerr := strconv.ParseInt(seq, 10, 64)
		if !ok || err != nil || nerr != nil || n < 1 {
			return before, 0, fmt.Errorf("%w: before %q", errBadRequest, s)
		}
		before = domain.NodeRef{Branch: b, Seq: kernel.Seq(n)}
	}
	limit := 0
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxPage {
			return before, 0, fmt.Errorf("%w: limit %q (1..%d)", errBadRequest, s, maxPage)
		}
		limit = n
	}
	return before, limit, nil
}

// patchJSON names the fields to change; absent fields stay as they are.
type patchJSON struct {
	Title  *string `json:"title"`
	Pinned *bool   `json:"pinned"`
}

// patchBranch serves PATCH /branches/{id}: a title set here is the user's.
func (h *handler) patchBranch(w http.ResponseWriter, r *http.Request) {
	o, ok := owner(w, r)
	if !ok {
		return
	}
	b, err := kernel.ParseID[kernel.BranchID](r.PathValue("id"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var p patchJSON
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		h.writeError(w, r, fmt.Errorf("%w: %v", errBadRequest, err))
		return
	}
	if p.Title == nil && p.Pinned == nil {
		h.writeError(w, r, fmt.Errorf("%w: nothing to change", errBadRequest))
		return
	}
	if p.Title != nil && strings.TrimSpace(*p.Title) == "" {
		h.writeError(w, r, fmt.Errorf("%w: empty title", errBadRequest))
		return
	}
	if p.Title != nil {
		if err := h.setTitle.Do(r.Context(), o, b, domain.Title{Text: *p.Title, Source: titleUser}); err != nil {
			h.writeError(w, r, err)
			return
		}
	}
	if p.Pinned != nil {
		if err := h.setPinned.Do(r.Context(), o, b, *p.Pinned); err != nil {
			h.writeError(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// titleUser is wire.TitleUser; entry packages do not import msg/wire.
const titleUser = "user"
