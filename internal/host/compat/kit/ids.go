package kit

import (
	"github.com/mochyai/mochy/internal/kernel"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// The old frontend's ids are native ids passed through as opaque strings: a
// sessionId is a branch id and a threadId a tree id.

// Session parses an old sessionId as the branch it names.
func Session(s string) (kernel.BranchID, error) { return kernel.ParseID[kernel.BranchID](s) }

// Thread parses an old threadId as the tree it names.
func Thread(s string) (kernel.TreeID, error) { return kernel.ParseID[kernel.TreeID](s) }

// AdmitKey is the native admit key of an old client runId or submission id:
// the id itself, as the old server used it everywhere as an opaque string
// (old internal/api/chat.go:340-343), so the active list and a resumed
// RUN_STARTED name the run as the client does. An empty id is the empty
// key. Every key the server mints (GeneratedKey, run's delegate: and
// wake:) carries ':', so a client id with ':' is refused rather than let
// into that keyspace; the old frontend's ids never carry it. An id longer
// than the run domain's key bound is refused too.
func AdmitKey(id string) (rundomain.AdmitKey, error) {
	key, err := rundomain.ParseAdmitKey(id)
	if err != nil {
		return "", BadInput("", "id must not contain ':' or exceed %d bytes", rundomain.MaxAdmitKeyLen)
	}
	return key, nil
}
