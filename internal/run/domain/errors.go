package domain

import "errors"

var (
	ErrSlotBusy            = errors.New("run: branch already has an active run")
	ErrIdempotencyConflict = errors.New("run: admit key reused with a different request")
	ErrRunFinished         = errors.New("run: run already ended")
	ErrNotContinuable      = errors.New("run: branch has nothing to continue")
	ErrInvalidRun          = errors.New("run: invalid run")
	ErrRunNotFound         = errors.New("run: run not found")
	// ErrRunCancelled: the client stopped the run by its admit key before
	// it was admitted; the admission writes nothing.
	ErrRunCancelled = errors.New("run: stopped by its key before admission")
	// ErrReceiptDelivered: the queued receipt a stop by key names was
	// already delivered into a running run, which continues.
	ErrReceiptDelivered = errors.New("run: queued receipt already delivered")
	// ErrForbidden: a request names another owner's branch or tree, a
	// tree that is not its branch's, or a fork node of another tree (the
	// old biz.ErrForbidden).
	ErrForbidden = errors.New("forbidden")
	// ErrRegenerateNeedsBranch: a regenerate that names no branch.
	ErrRegenerateNeedsBranch = errors.New("regenerate requires an existing branch")
	// ErrNoUserMessage: the branch has no visible user node to regenerate.
	ErrNoUserMessage = errors.New("regenerate: no user message to continue from")
	// ErrNothingToCompact: the branch has no uncompacted completed turn to summarize.
	ErrNothingToCompact = errors.New("run: nothing to compact")
	// ErrCompactionUnsupported: the selected model does not support context compaction.
	ErrCompactionUnsupported = errors.New("run: model does not support context compaction")
)
