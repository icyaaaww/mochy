package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

var (
	// ErrImportBusy: the branch an import writes is being written (a run
	// or another import holds its writer lease).
	ErrImportBusy = errors.New("conversation: branch is being written")
	// ErrImportRateLimited: the owner made the window's import requests.
	ErrImportRateLimited = errors.New("conversation: import rate limit reached")
	// ErrForkRace is returned by BranchRepo.MarkDeleted when a fork moved
	// child_epoch; DeleteBranch reruns.
	ErrForkRace = errors.New("conversation: fork raced with delete")
	// ErrLeaseHeld wraps store.ErrLeaseHeld from WriterLeases.
	ErrLeaseHeld = errors.New("conversation: lease held")
	// ErrBadCursor: a history cursor is not on the branch path.
	ErrBadCursor = errors.New("conversation: cursor not on path")
	// ErrImageNotFound: the requested image reference does not exist on the
	// branch's visible path or has no stored blob key.
	ErrImageNotFound = errors.New("conversation: image not found")
	// ErrAttachmentNotImage: the reference names a file attachment where an
	// image is wanted. It is an ErrImageNotFound, so callers that only ask
	// for images need not tell the two apart.
	ErrAttachmentNotImage = fmt.Errorf("%w: the attachment is a file", ErrImageNotFound)

	errImportRace = errors.New("conversation: concurrent import won")
)

// retries bounds the use cases that rerun on a lost CAS.
const retries = 3

func retryListing(ctx context.Context, d Deps, retryOn error, fn func(Repos, *actapp.Listing) error) error {
	var err error
	for range retries {
		if err = d.inTxListing(ctx, fn); !errors.Is(err, retryOn) {
			return err
		}
	}
	return err
}

// newID returns a random ID for a tree or branch created here.
func newID[T kernel.IDType]() T {
	var b [16]byte
	rand.Read(b[:])
	return T(hex.EncodeToString(b[:]))
}

// pointAt resolves ref to a PathPoint: a node through the node index, a
// context entry as the closed point it always is. ok is false when ref
// holds neither.
func pointAt(ctx context.Context, br BranchRepo, ref wire.NodeRef) (domain.PathPoint, bool, error) {
	raw, err := br.ReadRange(ctx, ref.Branch, ref.Seq, ref.Seq)
	if err != nil || len(raw) != 1 {
		return domain.PathPoint{}, false, err
	}
	e, err := wire.Upcast(raw[0])
	if err != nil {
		return domain.PathPoint{}, false, err
	}
	var n wire.Node
	switch e := e.(type) {
	case wire.Node:
		n = e
	case wire.ContextEpochEntry, wire.ContextDeltaEntry:
		return domain.PathPoint{Ref: ref, Closed: true}, true, nil
	default:
		return domain.PathPoint{}, false, nil
	}
	got, closed, err := br.ForkPoint(ctx, n.ID)
	if errors.Is(err, domain.ErrForkPointInvalid) || (err == nil && got != ref) {
		return domain.PathPoint{}, false, nil
	}
	if err != nil {
		return domain.PathPoint{}, false, err
	}
	return domain.PathPoint{Ref: ref, Closed: closed}, true, nil
}

// segmentPoints resolves the ends of segments in entries that are already
// in the log; ends inside the batch are the domain's.
func segmentPoints(ctx context.Context, br BranchRepo, v domain.WriteView, entries []wire.Entry) ([]domain.PathPoint, error) {
	var out []domain.PathPoint
	seen := map[wire.NodeRef]bool{}
	for _, e := range entries {
		s, ok := e.(wire.Segment)
		if !ok {
			continue
		}
		if _, on := v.Path.Ord(s.UpTo); seen[s.UpTo] || !on {
			continue
		}
		seen[s.UpTo] = true
		p, ok, err := pointAt(ctx, br, s.UpTo)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, p)
		}
	}
	return out, nil
}
