package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// PostRun is a foreground run's follow-up (KindPostRun). While memory is on
// and no reset came after the run, it settles any legacy global directory
// layout, records last_tool_model, Read heat and citations, refreshes section
// routing after an explicit card write, refines the branch's due time from its
// measured increment, and on first enablement runs cold-start backfill and
// legacy migration.
func (s *Service) PostRun(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalidOutcome
	}
	now := s.d.Clock.Now()
	runNodes, err := s.readRunNodes(ctx, t.Owner, t.Branch, t.Run)
	if err != nil && !isGone(err) {
		return s.failed(ctx, err)
	}
	var (
		on       bool
		st       domain.MemoryState
		upTo     kernel.Seq
		hasPrior bool
	)
	if err := s.tx.do(ctx, func(r Repos) error {
		set, _, err := r.Settings.Get(ctx, t.Owner)
		if err != nil {
			return err
		}
		on = set.Enabled()
		if st, _, err = r.V2.GetState(t.Owner, t.ScopeID); err != nil {
			return err
		}
		if cur, found, err := r.V2.GetCursor(t.Owner, t.ScopeID, t.Branch); err != nil {
			return err
		} else if found {
			upTo = cur.BranchUpToSeq
		}
		if t.FirstEnable {
			// The previous release registered a thread for every session,
			// learning or not; only its outputs and consolidations show it
			// learned.
			consolidated, err := r.State.MaxThreadCount(t.Owner)
			if err != nil {
				return err
			}
			outs, err := r.State.ListLegacyOutputs(t.Owner)
			if err != nil {
				return err
			}
			hasPrior = consolidated > 0 || len(outs) > 0
		}
		return nil
	}); err != nil {
		return s.failed(ctx, err)
	}
	if err := s.settleGlobalDir(ctx, t.Owner, t.ScopeID, st.ResetEpoch); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
		return s.failed(ctx, err)
	}
	if !on || t.Epoch != st.ResetEpoch {
		return succeededOutcome
	}
	if err := s.recordUse(ctx, t, runNodes, now); err != nil {
		return s.failed(ctx, err)
	}
	if s.d.Conv != nil {
		if err := s.refineBranchDue(ctx, t.Owner, t.ScopeID, t.Branch, upTo, t.Model, st.ResetEpoch, now); err != nil {
			s.d.Log.WarnContext(ctx, "memory: refine branch due_at", "owner", t.Owner, "branch", t.Branch, "err", err)
		}
	}
	if !t.FirstEnable {
		return succeededOutcome
	}
	// An owner the previous release already learned from is not backfilled:
	// its migrated outputs and consolidated summary cover that window.
	if !hasPrior {
		if err := s.coldStartBackfill(ctx, t.Owner, t.ScopeID, t.Branch, st.ResetEpoch, now); err != nil {
			s.d.Log.WarnContext(ctx, "memory: cold-start backfill", "owner", t.Owner, "err", err)
		}
	}
	if err := s.MigrateLegacy(ctx, t.Owner, t.ScopeID, st.ResetEpoch); err != nil && !errors.Is(err, domain.ErrEpochMismatch) {
		s.d.Log.WarnContext(ctx, "memory: initial legacy migration", "owner", t.Owner, "err", err)
	}
	return succeededOutcome
}

// recordUse records the run's model as the last text+tool model, its card
// reads and citations as heat, and refreshes the routing of sections whose
// cards it wrote.
func (s *Service) recordUse(ctx context.Context, t Task, runNodes []wire.Node, now time.Time) error {
	eligible, err := s.isTextToolModel(ctx, t.Owner, t.Model)
	if err != nil {
		return err
	}
	reads, written, cited := s.scanRunMemoryActivity(runNodes)
	// Verify cited cards actually exist in the memory store outside any DB Tx
	// so hallucinated paths never create stats rows while real cards without a
	// prior stats row still get upserted.
	var verifiedCited []string
	if len(cited) > 0 && s.d.Cloud != nil {
		listed, err := s.d.Cloud.List(ctx, t.Owner)
		if err != nil {
			return err
		}
		for _, rel := range cited {
			if _, ok := listed[rel]; ok {
				verifiedCited = append(verifiedCited, rel)
			}
		}
	}
	return s.inEpoch(ctx, t.Owner, t.ScopeID, t.Epoch, func(ctx context.Context, tx store.Tx, r Repos) error {
		if t.Succeeded && eligible {
			if err := r.V2.SetLastToolModel(t.Owner, t.ScopeID, t.Model); err != nil {
				return err
			}
		}
		for _, rc := range reads {
			if _, err := r.V2.RecordCardRead(t.Owner, t.ScopeID, rc.relPath, t.Run, rc.callID, now); err != nil {
				return err
			}
		}
		for _, rel := range verifiedCited {
			if err := r.V2.RecordCardCitation(t.Owner, t.ScopeID, rel, t.Run, now); err != nil {
				return err
			}
		}
		if len(written) > 0 {
			return s.scheduleRefreshTx(ctx, tx, t.Owner, t.ScopeID, t.Epoch, now)
		}
		return nil
	})
}

func (s *Service) refineBranchDue(ctx context.Context, o kernel.OwnerID, scopeID string, b kernel.BranchID, upTo kernel.Seq, modelName string, epoch int64, now time.Time) error {
	deltaTokens := 0
	err := s.pages(ctx, o, b, upTo+1, func(entries []convdomain.PhysicalEntry) bool {
		for _, entry := range entries {
			if n, ok := entry.Entry.(wire.Node); ok {
				for _, p := range n.Parts {
					if txt, ok := p.(wire.Text); ok {
						deltaTokens += domain.EstimateTokens(txt.Text)
					}
				}
			}
		}
		return deltaTokens < domain.ImmediateDueTokens
	})
	if err != nil {
		return err
	}
	dueAt := now.Add(domain.ComputeDueDelay(deltaTokens))
	return s.inEpoch(ctx, o, scopeID, epoch, func(ctx context.Context, tx store.Tx, r Repos) error {
		minDue, err := r.V2.ScheduleBranchDue(o, scopeID, b, dueAt, modelName)
		if err != nil || minDue == nil {
			return err
		}
		return s.scheduleMaintainTx(ctx, tx, o, scopeID, epoch, *minDue)
	})
}

func (s *Service) coldStartBackfill(ctx context.Context, o kernel.OwnerID, scopeID string, except kernel.BranchID, epoch int64, now time.Time) error {
	if s.d.Conv == nil || s.cfg.MaxRolloutAgeDays <= 0 || !s.cfg.GenerateMemories {
		return nil
	}
	from := now.Add(-time.Duration(s.cfg.MaxRolloutAgeDays) * 24 * time.Hour)
	var acts []convdomain.BranchActivity
	if err := s.d.Conv.View(ctx, func(ctx context.Context, r convapp.Reads) (err error) {
		acts, err = convapp.NewRecentBranches(r.Trees()).Do(ctx, o, except, from, now, domain.ScanLimit)
		return err
	}); err != nil || len(acts) == 0 {
		return err
	}
	// A librarian's own branch, until its cleanup deletes it, is no session to learn from.
	learnable := acts[:0:0]
	for _, a := range acts {
		if s.d.Runs != nil {
			last, err := s.d.Runs.Last(ctx, a.Branch)
			if err != nil {
				return err
			}
			if last != nil && last.Kind == rundomain.KindMemoryMaintenance {
				continue
			}
		}
		learnable = append(learnable, a)
	}
	return s.inEpoch(ctx, o, scopeID, epoch, func(ctx context.Context, tx store.Tx, repos Repos) error {
		var minDue *time.Time
		for _, a := range learnable {
			if err := s.ensureCursorIn(ctx, tx, repos, o, scopeID, a.Branch); err != nil {
				return err
			}
			var err error
			if minDue, err = repos.V2.ScheduleBranchDue(o, scopeID, a.Branch, now, ""); err != nil {
				return err
			}
		}
		if minDue == nil {
			return nil
		}
		return s.scheduleMaintainTx(ctx, tx, o, scopeID, epoch, *minDue)
	})
}

type readCardHit struct {
	relPath string
	callID  string
}

func (s *Service) scanRunMemoryActivity(nodes []wire.Node) (reads []readCardHit, writtenSections []string, cited []string) {
	callTool := map[string]struct{ name, relPath string }{}
	secSet := map[string]bool{}
	citedSet := map[string]bool{}

	for _, n := range nodes {
		if n.Superseded {
			continue
		}
		switch n.Role {
		case wire.RoleAssistant:
			for _, p := range n.Parts {
				switch part := p.(type) {
				case wire.ToolCall:
					if rel, ok := s.extractMemRelPath(part.Args); ok {
						callTool[part.CallID] = struct{ name, relPath string }{name: part.Name, relPath: rel}
					}
				case wire.Text:
					for _, rel := range extractCardPathsFromText(part.Text, s.LocalRoot()) {
						if !citedSet[rel] {
							citedSet[rel] = true
							cited = append(cited, rel)
						}
					}
				}
			}
		case wire.RoleTool:
			if res, ok := n.Result(); ok && res.Status == wire.ToolOK {
				if ct, found := callTool[res.CallID]; found {
					switch ct.name {
					case toolsdomain.ToolRead:
						if domain.IsCardRelPath(ct.relPath) {
							reads = append(reads, readCardHit{relPath: ct.relPath, callID: res.CallID})
						}
					case toolsdomain.ToolWrite, toolsdomain.ToolEdit:
						if domain.IsCardRelPath(ct.relPath) {
							if sec := domain.SectionOfRelPath(ct.relPath); sec != "" {
								secSet[sec] = true
							}
						}
					}
				}
			}
		}
	}
	for sec := range secSet {
		writtenSections = append(writtenSections, sec)
	}
	slices.Sort(writtenSections)
	return reads, writtenSections, cited
}

func (s *Service) extractMemRelPath(argsJSON string) (string, bool) {
	var a struct {
		FilePath string `json:"file_path"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &a); err != nil || a.FilePath == "" {
		return "", false
	}
	root := s.memRootRule()
	target := a.FilePath
	if root.Space == toolrt.PathSpaceCloud {
		ref, err := resourceuri.Parse(target)
		if err != nil || ref.Kind != resourceuri.KindSpace {
			return "", false
		}
		target = ref.Path
	}
	rel, ok := toolrt.RelUnderRoot(root.Space, target, root.Prefix)
	if !ok || domain.ValidateRelPath(rel) != nil {
		return "", false
	}
	return rel, true
}

func extractCardPathsFromText(text, localRoot string) []string {
	var (
		out  []string
		seen = map[string]bool{}
	)
	addCand := func(raw string) {
		cand := normalizeCardCitationCandidate(raw, localRoot)
		if cand == "" || seen[cand] {
			return
		}
		seen[cand] = true
		out = append(out, cand)
	}
	// Parse standard Markdown links [Title](rel/path.md), including links whose
	// title contains spaces or punctuation.
	for rest := text; ; {
		mid := strings.Index(rest, "](")
		if mid < 0 {
			break
		}
		after := rest[mid+2:]
		end := strings.IndexByte(after, ')')
		if end < 0 {
			break
		}
		target := strings.TrimSpace(after[:end])
		// Strip optional Markdown link title after whitespace: [T](path "title").
		if sp := strings.IndexAny(target, " \t"); sp > 0 {
			target = target[:sp]
		}
		addCand(target)
		rest = after[end+1:]
	}
	// Also keep bare whitespace-delimited card paths or space:/ URIs.
	for field := range strings.FieldsSeq(text) {
		addCand(field)
	}
	return out
}

func normalizeCardCitationCandidate(raw, localRoot string) string {
	cand := strings.Trim(raw, "`\"'()[]<>.,;:")
	if hash := strings.IndexByte(cand, '#'); hash >= 0 {
		cand = cand[:hash]
	}
	if cand == "" {
		return ""
	}
	if localRoot != "" {
		cleanLocal := strings.TrimRight(localRoot, "/") + "/"
		if rel, ok := strings.CutPrefix(cand, cleanLocal); ok {
			cand = rel
		}
	}
	if ref, err := resourceuri.Parse(cand); err == nil && ref.Kind == resourceuri.KindSpace {
		rel, ok := strings.CutPrefix(ref.Path, domain.CloudRoot+"/")
		if !ok {
			return ""
		}
		cand = rel
	}
	if domain.IsCardRelPath(cand) {
		return cand
	}
	return ""
}

func (s *Service) readRunNodes(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, runID kernel.RunID) ([]wire.Node, error) {
	if s.d.Conv == nil || b == "" {
		return nil, nil
	}
	var out []wire.Node
	for n, err := range s.d.Conv.Range(ctx, o, b) {
		if err != nil {
			return nil, err
		}
		if n.Origin.Run == runID {
			out = append(out, n)
		}
	}
	return out, nil
}
