package app

import (
	"context"
	"errors"
	"io/fs"
	"maps"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// commitSingleBaselineIn merges one summary path update into st's baseline
// maps, clears any pending_publish record for relPath, and clears any
// Adopted/AdoptedToken marker on handed_edits for relPath (deleting idle
// RunID == "" entries), committing atomically via V2Repo.CommitSummaryPublish
// under reset_epoch fencing.
func commitSingleBaselineIn(v2 V2Repo, o kernel.OwnerID, scopeID string, st domain.MemoryState, relPath, token, text string) error {
	tokens := maps.Clone(st.LastTokens)
	if tokens == nil {
		tokens = map[string]string{}
	}
	summaries := maps.Clone(st.LastGeneratedSummaries)
	if summaries == nil {
		summaries = map[string]string{}
	}
	pending := maps.Clone(st.PendingPublish)
	if pending == nil {
		pending = map[string]domain.PendingSummaryPublish{}
	}
	handed := maps.Clone(st.HandedEdits)
	if handed == nil {
		handed = map[string]domain.HandedEdit{}
	}
	tokens[relPath] = token
	summaries[relPath] = text
	delete(pending, relPath)
	if h, ok := handed[relPath]; ok {
		if h.RunID == "" && h.ObservedRef == "" && (h.TotalBytes == 0 || h.Complete()) {
			delete(handed, relPath)
		} else {
			h.Adopted = false
			h.AdoptedToken = ""
			handed[relPath] = h
		}
	}
	return v2.CommitSummaryPublish(o, scopeID, st.ResetEpoch, tokens, summaries, pending, handed)
}

func (s *Service) selfHealBaseline(ctx context.Context, o kernel.OwnerID, scopeID, sumPath, observedBase, curTok, rendered string, expectedEpoch int64) error {
	return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, st domain.MemoryState) error {
		if st.LastTokens[sumPath] != observedBase {
			return ErrConflict
		}
		return commitSingleBaselineIn(r.V2, o, scopeID, st, sumPath, curTok, rendered)
	})
}

func (s *Service) commitPendingPublish(ctx context.Context, o kernel.OwnerID, scopeID, sumPath, targetTok, targetText string, expectedEpoch int64) error {
	return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, st domain.MemoryState) error {
		p, ok := st.PendingPublish[sumPath]
		if !ok {
			if st.LastTokens[sumPath] == targetTok {
				// Already committed by a concurrent inspectSummary self-heal.
				return nil
			}
			return ErrConflict
		}
		if p.ResetEpoch != expectedEpoch || p.TargetToken != targetTok {
			return ErrConflict
		}
		return commitSingleBaselineIn(r.V2, o, scopeID, st, sumPath, targetTok, targetText)
	})
}

func (s *Service) clearPendingPublish(ctx context.Context, o kernel.OwnerID, scopeID, sumPath, targetTok string, expectedEpoch int64) error {
	return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, st domain.MemoryState) error {
		p, ok := st.PendingPublish[sumPath]
		if !ok || p.ResetEpoch != expectedEpoch || p.TargetToken != targetTok {
			return nil
		}
		pending := maps.Clone(st.PendingPublish)
		delete(pending, sumPath)
		return r.V2.SavePendingPublish(o, scopeID, expectedEpoch, pending)
	})
}

// publishSummary is the single system write path for summary.md files.
//
// On cloud space (LocalRoot == ""), blob upload runs outside DB transactions
// and entry placement + baseline commit share a single LockScope transaction
// fenced by reset_epoch, !resetBusy, and st.LastTokens[relPath] == observedBase.
//
// On desktop local disk (LocalRoot != ""), writes follow a 3-step protocol
// obeying the global lock order (DB write Tx -> Local.mu; never DB.InTx inside
// Local.mu):
//  1. Tx1 (LockScope): verify reset_epoch, !resetBusy, and BaseToken; record
//     pending_publish_json[relPath] stamped with ResetEpoch.
//  2. Disk write (Local.WriteIf): hold Local.mu once, run read-only DB.Read
//     preCheck verifying reset_epoch and pending target token, then write via
//     lock-free strict CAS writeRelLocked using expectedFile ("" for 1A rebuild).
//     If ErrConflict and on-disk token already equals newTok, treat as landed.
//  3. Tx2 (LockScope): verify reset_epoch, !resetBusy, and pending target
//     token (or already-committed baseline); atomically commit baseline and
//     clear pending_publish_json[relPath].
func (s *Service) publishSummary(ctx context.Context, o kernel.OwnerID, scopeID, relPath string, body []byte, expectedFile, observedBase string, expectedEpoch int64) error {
	if s.d.Cloud.LocalRoot() != "" {
		return s.publishSummaryLocal(ctx, o, scopeID, relPath, body, expectedFile, observedBase, expectedEpoch)
	}
	publish, newTok, err := s.d.Cloud.PrepareWrite(ctx, o, relPath, body, expectedFile)
	if err != nil {
		return err
	}
	text := string(body)
	return s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(ctx context.Context, tx store.Tx, r Repos, st domain.MemoryState) error {
		if st.LastTokens[relPath] != observedBase {
			return ErrConflict
		}
		if err := publish(ctx, tx); err != nil {
			return err
		}
		return commitSingleBaselineIn(r.V2, o, scopeID, st, relPath, newTok, text)
	})
}

func (s *Service) publishSummaryLocal(ctx context.Context, o kernel.OwnerID, scopeID, relPath string, body []byte, expectedFile, observedBase string, expectedEpoch int64) error {
	_, newTok, err := s.d.Cloud.PrepareWrite(ctx, o, relPath, body, expectedFile)
	if err != nil {
		return err
	}
	text := string(body)

	// Step 1 (Tx1): register pending_publish_json[relPath] under LockScope.
	if err := s.inActiveScope(ctx, o, scopeID, expectedEpoch, func(_ context.Context, _ store.Tx, r Repos, st domain.MemoryState) error {
		if st.LastTokens[relPath] != observedBase {
			return ErrConflict
		}
		pending := maps.Clone(st.PendingPublish)
		if pending == nil {
			pending = map[string]domain.PendingSummaryPublish{}
		}
		pending[relPath] = domain.PendingSummaryPublish{
			ResetEpoch:   expectedEpoch,
			BaseToken:    observedBase,
			FileExpected: expectedFile,
			TargetToken:  newTok,
			TargetText:   text,
		}
		return r.V2.SavePendingPublish(o, scopeID, expectedEpoch, pending)
	}); err != nil {
		return err
	}

	// Step 2: write disk via Local.WriteIf (holds Local.mu once; read-only
	// DB.Read preCheck verifies reset_epoch and pending target before rename).
	preCheck := func(ctx context.Context) error {
		st, _, busy, err := s.readStateWithReset(ctx, o, scopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch != expectedEpoch || busy {
			return domain.ErrEpochMismatch
		}
		p, ok := st.PendingPublish[relPath]
		if !ok || p.ResetEpoch != expectedEpoch || p.TargetToken != newTok {
			return ErrConflict
		}
		return nil
	}
	if werr := s.d.Cloud.WriteIf(ctx, o, relPath, body, expectedFile, preCheck); werr != nil {
		landed := false
		if errors.Is(werr, ErrConflict) {
			if _, curTok, rerr := s.d.Cloud.Read(ctx, o, relPath); rerr == nil && curTok == newTok {
				landed = true
			} else if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
				s.d.Log.WarnContext(ctx, "memory: probe local summary after conflict", "owner", o, "path", relPath, "err", rerr)
			}
		}
		if !landed {
			if !errors.Is(werr, domain.ErrEpochMismatch) {
				if cerr := s.clearPendingPublish(ctx, o, scopeID, relPath, newTok, expectedEpoch); cerr != nil && !errors.Is(cerr, domain.ErrEpochMismatch) {
					s.d.Log.WarnContext(ctx, "memory: clear failed pending summary publish", "owner", o, "path", relPath, "err", cerr)
				}
			}
			return werr
		}
	}

	// Step 3 (Tx2): atomically commit baseline and clear pending_publish[relPath].
	return s.commitPendingPublish(ctx, o, scopeID, relPath, newTok, text, expectedEpoch)
}
