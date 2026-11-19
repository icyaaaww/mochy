// Package imports is the old conversation import contract: POST
// /v1/conversation-imports takes a batch of eino conversations and answers
// one result per conversation. The body is checked as the old handler did;
// conversation's Import owns idempotency, the limit and the append, which
// the routes translate.
package imports

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// importer is conversation's Import.
type importer interface {
	Do(ctx context.Context, p kernel.Principal, source string, n int,
		item func(ctx context.Context, i int) (convapp.ImportItem, error)) ([]convapp.ImportResult, error)
}

// deps: registry is the deployment's Extras registry imported messages
// convert with.
type deps struct {
	imports  importer
	images   kit.ImageStore
	registry *wire.Registry
	log      *slog.Logger
}

// Register mounts the import route on mux.
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{imports: s.Imports, images: s.Files, registry: s.Registry, log: s.Log()}
	mux.HandleFunc("POST /v1/conversation-imports", d.importConversations)
}

type batchResponse struct {
	Results []result `json:"results"`
}

type result struct {
	Index          int          `json:"index"`
	IdempotencyKey string       `json:"idempotency_key"`
	Status         string       `json:"status"`
	TreeID         string       `json:"tree_id,omitempty"`
	SessionID      string       `json:"session_id,omitempty"`
	MessageIDs     []int64      `json:"message_ids,omitempty"`
	Error          *resultError `json:"error,omitempty"`
}

type resultError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (d *deps) importConversations(w http.ResponseWriter, r *http.Request) {
	req, err := decode(w, r)
	if err != nil {
		status := http.StatusBadRequest
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}
		kit.JSON(w, status, map[string]string{"code": "invalid_import_request", "error": err.Error()})
		return
	}
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusForbidden, map[string]string{"code": "forbidden", "error": "forbidden"})
		return
	}
	resp := batchResponse{Results: make([]result, len(req.Conversations))}
	var valid []int
	for i, c := range req.Conversations {
		if err := check(c); err != nil {
			resp.Results[i] = failed(i, c.IdempotencyKey, codeInvalid, err.Error())
			continue
		}
		valid = append(valid, i)
	}
	if len(valid) > 0 {
		rs, err := d.imports.Do(r.Context(), p, req.Source, len(valid), func(ctx context.Context, i int) (convapp.ImportItem, error) {
			c := req.Conversations[valid[i]]
			ic, err := content(ctx, d.images, d.registry, p.Owner, c)
			return convapp.ImportItem{Key: c.IdempotencyKey, ImportContent: ic}, err
		})
		if errors.Is(err, convapp.ErrImportRateLimited) {
			kit.JSON(w, http.StatusTooManyRequests, map[string]string{"code": "rate_limited", "error": "conversation import rate limit exceeded"})
			return
		}
		if err != nil {
			d.log.ErrorContext(r.Context(), "compat: conversation import failed", "source", req.Source, "err", err)
			kit.JSON(w, http.StatusInternalServerError, map[string]string{"code": codeInternal, "error": internalText})
			return
		}
		for j, rs := range rs {
			i := valid[j]
			resp.Results[i] = d.resultOf(r.Context(), i, req.Conversations[i].IdempotencyKey, rs, req.Source)
		}
	}
	kit.JSON(w, http.StatusOK, resp)
}

// The old per-conversation error codes.
const (
	codeInvalid  = "invalid_conversation"
	codeInternal = "internal_error"
	internalText = "conversation import failed"
)

// codes are the errors a client may be told, with their old text; any
// other error is internal_error and only logged.
var codes = []struct {
	err        error
	code, text string
}{
	{convdomain.ErrImportKeyConflict, "idempotency_conflict", "idempotency key was already used with different content"},
	{convdomain.ErrBranchNotFound, "session_not_found", "session not found"},
	{convdomain.ErrForbidden, "forbidden", "forbidden"},
	{convapp.ErrImportBusy, "session_busy", "session is being written; retry later"},
}

func (d *deps) resultOf(ctx context.Context, i int, key string, rs convapp.ImportResult, source string) result {
	if rs.Err == nil {
		status := "imported"
		if rs.Duplicate {
			status = "duplicate"
		}
		return result{Index: i, IdempotencyKey: key, Status: status, TreeID: string(rs.Tree),
			SessionID: string(rs.Branch), MessageIDs: rs.Nos}
	}
	var inv invalidError
	if errors.As(rs.Err, &inv) || errors.Is(rs.Err, convdomain.ErrImportMalformed) {
		return failed(i, key, codeInvalid, rs.Err.Error())
	}
	for _, c := range codes {
		if errors.Is(rs.Err, c.err) {
			return failed(i, key, c.code, c.text)
		}
	}
	d.log.ErrorContext(ctx, "compat: conversation import failed", "source", source, "idempotency_key", key, "index", i, "err", rs.Err)
	return failed(i, key, codeInternal, internalText)
}

func failed(i int, key, code, text string) result {
	return result{Index: i, IdempotencyKey: key, Status: "failed", Error: &resultError{Code: code, Message: text}}
}
