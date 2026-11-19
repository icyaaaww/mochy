package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

func jsonStrings(raw json.RawMessage, out *[]string) error {
	*out = []string{}
	return json.Unmarshal(raw, out)
}

// managedPrefix names a deployment channel in the old usage rows, as the
// new channel ids of deployment channels do.
const managedPrefix = "managed:"

// usage restores the user's usage events as finished request records and
// the user's balances on the deployment's channels. An event names its
// channel by the old provider id (the client key the channel keeps) and
// its model by catalog key; either is kept as written when the new
// catalog has none.
func (u *Import) usage(ctx context.Context, rep *Report, owner kernel.OwnerID, user string, es []UsageEvent) error {
	credits, err := u.d.Source.Credits(ctx, user)
	if err != nil || len(es) == 0 && len(credits) == 0 {
		return err
	}
	channels, err := u.d.Channels.List(ctx, modeldomain.OwnerScope(owner))
	if err != nil {
		return err
	}
	byKey := map[string]string{}
	for _, c := range channels {
		byKey[c.Key] = string(c.ID)
	}
	models, err := u.d.Catalog.List(ctx, owner)
	if err != nil {
		return err
	}
	rs := make([]usagedomain.Snapshot, len(es))
	for i, e := range es {
		rs[i] = recordOf(owner, e, byKey, models)
	}
	bs := make([]usageapp.RestoredBalance, len(credits))
	for i, c := range credits {
		bs[i] = usageapp.RestoredBalance{Owner: owner, Channel: c.Provider, Micro: c.Balance}
	}
	if err := u.d.Usage.Do(ctx, rs, bs); err != nil {
		return err
	}
	rep.Usage += len(rs)
	return nil
}

// recordOf is an old usage event as a finished request record: it began
// and ended at the event's time, on an attempt of its own.
func recordOf(owner kernel.OwnerID, e UsageEvent, byKey map[string]string, models []modelapp.ModelEntry) usagedomain.Snapshot {
	channel := e.Provider
	if id, ok := byKey[e.Provider]; ok && !strings.HasPrefix(e.Provider, managedPrefix) {
		channel = id
	}
	if channel == "" {
		channel = "unknown"
	}
	model := e.Model
	if m := modelapp.FindModel(models, e.Model); m != nil && m.Key == e.Model {
		model = string(m.ID)
	}
	purpose := "run"
	if e.Agent == "memory_stage1" || e.Agent == "memory_consolidation" {
		purpose = e.Agent
	}
	status := usagedomain.StatusCompleted
	if !e.Success {
		status = usagedomain.StatusFailed
	}
	// The output is what the old total holds beyond the prompt: rows whose
	// completion left out the reasoning the total counts (Gemini before
	// 10-13, Grok) bill it as output too, as this server's records do.
	usage := usagedomain.TokenUsage{Input: e.Prompt, CachedInput: e.Cached, CacheWrite: e.CacheWrite,
		Output: max(e.Completion, e.Total-e.Prompt)}
	usage.Known = usage != (usagedomain.TokenUsage{})
	attempt := usagedomain.AttemptIDOf(kernel.LeaseRef{Key: fmt.Sprintf("v0-usage:%d", e.ID)})
	return usagedomain.Snapshot{ID: kernel.RequestID(fmt.Sprintf("v0-usage-%d", e.ID)), StartedAt: e.CreatedAt, EndedAt: e.CreatedAt,
		Status: status, Usage: usage, Attribution: usagedomain.Attribution{Owner: owner, AttemptID: attempt, Purpose: purpose,
			CatalogModelID: model, ChannelID: channel, UpstreamModel: e.Model}}
}

// memory restores the user's memory pipeline state, the sessions' memory
// rows of the trees restored, and the memory root of the user's cloud
// space.
func (u *Import) memory(ctx context.Context, rep *Report, owner kernel.OwnerID, user string, threads []memoryapp.Thread) error {
	m, err := u.d.Source.Memory(ctx, user)
	if err != nil {
		return err
	}
	files, err := u.memoryFiles(ctx, user)
	if err != nil {
		return err
	}
	if len(threads) == 0 && len(m.Outputs) == 0 && len(m.Watermarks) == 0 && len(files) == 0 && m.MaxThreadCount == 0 {
		return nil
	}
	s := memoryapp.RestoredState{Owner: owner, Threads: threads, Watermarks: m.Watermarks, MaxThreadCount: m.MaxThreadCount,
		NotBefore: m.NotBefore, Files: files}
	for _, o := range m.Outputs {
		s.Outputs = append(s.Outputs, memoryapp.RestoredOutput{ThreadID: o.ThreadID, SourceUpdatedAt: o.SourceUpdatedAt,
			RawMemory: o.RawMemory, Summary: o.Summary, Slug: o.Slug, GeneratedAt: o.GeneratedAt, UsageCount: o.UsageCount,
			LastUsage: o.LastUsage, Selected: o.Selected, SelectedSourceUpdatedAt: o.SelectedSourceUpdatedAt})
	}
	if err := u.d.Memory.Do(ctx, s); err != nil {
		return err
	}
	rep.MemoryOutputs += len(s.Outputs)
	rep.MemoryFiles += len(files)
	return nil
}

// memoryRoot is where the old cloud space kept a user's memory: under
// u/<user>/ (u/ with auth off) at .agents/memories/. Its .git is the old
// consolidation's own bookkeeping.
func memoryRoot(user string) string {
	if user == "" {
		return "u/.agents/memories/"
	}
	return "u/" + user + "/.agents/memories/"
}

func (u *Import) memoryFiles(ctx context.Context, user string) (map[string][]byte, error) {
	root := memoryRoot(user)
	keys, err := u.d.Blobs.List(ctx, root)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, k := range keys {
		rel := strings.TrimPrefix(k, root)
		if rel == "" || rel == ".git" || strings.HasPrefix(rel, ".git/") || strings.HasSuffix(rel, "/") {
			continue
		}
		b, err := u.d.Blobs.Get(ctx, k)
		if err != nil {
			return nil, err
		}
		out[rel] = b
	}
	return out, nil
}

// v0Hash marks an old receipt's hash: the new hash of the same request
// differs, so a repeat after the switch is the conflict of another
// content under the key, never a second copy.
const v0Hash = "v0:"

// receipts keeps the user's import keys taken.
func (u *Import) receipts(ctx context.Context, rep *Report, owner kernel.OwnerID, user string) error {
	rs, err := u.d.Source.Receipts(ctx, user)
	if err != nil {
		return err
	}
	for _, r := range rs {
		rc := convdomain.ImportReceipt{Key: convdomain.RestoreImportKey(r.Source, r.Key, v0Hash+r.Hash), Owner: owner,
			Tree: kernel.TreeID(r.Tree), Branch: kernel.BranchID(r.Session), Nos: r.MessageIDs}
		if err := u.d.Conv.Receipt(ctx, rc); err != nil {
			return err
		}
		rep.Receipts++
	}
	return nil
}

// outcomes are the old run statuses as the list's outcomes; a run left
// running ended interrupted, as the old server ended it at its next start.
var outcomes = map[string]actdomain.RunOutcome{"succeeded": actdomain.OutcomeCompleted, "failed": actdomain.OutcomeFailed,
	"cancelled": actdomain.OutcomeCancelled, "interrupted": actdomain.OutcomeInterrupted, "running": actdomain.OutcomeInterrupted}

// runs puts the tree's ended runs and the user's read marks on the list,
// so it shows each branch's latest run and unread ones as the old list
// did. Only the list keeps them: no run is restored to continue.
func (u *Import) runs(ctx context.Context, rep *Report, owner kernel.OwnerID, user, tree string) error {
	rs, unread, err := u.d.Source.Runs(ctx, user, tree)
	if err != nil || len(rs) == 0 && len(unread) == 0 {
		return err
	}
	out := make([]actapp.RestoredRun, 0, len(rs))
	for _, r := range rs {
		id, err := kernel.ParseID[kernel.RunID](r.ID)
		if err != nil {
			sum := sha256.Sum256([]byte(r.ID))
			id = kernel.RunID("v0-" + hex.EncodeToString(sum[:16]))
		}
		rr := actapp.RestoredRun{Branch: kernel.BranchID(r.Session), Run: id, ClientRun: r.ID, Outcome: outcomes[r.Status],
			FinalNo: r.Final, At: r.StartedAt, Read: r.Read && r.Status != "running"}
		if r.Stop != nil && rr.Outcome == actdomain.OutcomeFailed {
			var st wire.RunStop
			if json.Unmarshal(*r.Stop, &st) == nil && st.Kind != "" {
				rr.Stop = &st
			}
		}
		out = append(out, rr)
	}
	marks := make([]kernel.BranchID, len(unread))
	for i, s := range unread {
		marks[i] = kernel.BranchID(s)
	}
	if err := u.d.Runs.Do(ctx, owner, out, marks); err != nil {
		return err
	}
	rep.Runs += len(out)
	return nil
}
