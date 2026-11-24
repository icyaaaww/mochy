package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	ldomain "github.com/mochyai/mochy/internal/legacy/domain"
	memoryapp "github.com/mochyai/mochy/internal/memory/app"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

// The contexts' use cases the import writes through, declared with only
// the methods it calls.
type (
	Accounts interface {
		Do(ctx context.Context, issuer, subject string, owner kernel.OwnerID, name string) (kernel.OwnerID, error)
	}
	Conversations interface {
		Reserve(ctx context.Context, no int64) error
		Do(ctx context.Context, t convapp.RestoreTree) error
		Receipt(ctx context.Context, rc convdomain.ImportReceipt) error
		// Held counts what the target already holds that an import would
		// collide with: conversation trees and import receipts.
		Held(ctx context.Context) (int64, error)
	}
	Inbox interface {
		Do(ctx context.Context, seq inboxdomain.Seq) error
	}
	Usage interface {
		Do(ctx context.Context, rs []usagedomain.Snapshot, bs []usageapp.RestoredBalance) error
	}
	Memory interface {
		Do(ctx context.Context, s memoryapp.RestoredState) error
	}
	Runs interface {
		Do(ctx context.Context, owner kernel.OwnerID, runs []actapp.RestoredRun, unread []kernel.BranchID) error
	}
	Presets interface {
		Do(ctx context.Context, p kernel.Principal, id agentdomain.PresetID, s agentdomain.Spec) (agentdomain.PresetView, error)
	}
	Catalog interface {
		List(ctx context.Context, owner kernel.OwnerID) ([]modelapp.ModelEntry, error)
	}
	ChannelList interface {
		List(ctx context.Context, scope modeldomain.Scope) ([]modelapp.ChannelView, error)
	}
)

// ErrTargetNotEmpty: the new deployment already holds trees or import
// receipts. An import replays channels, agents and preferences before it
// meets them, so it refuses before its first write.
var ErrTargetNotEmpty = errors.New("legacy: the target already holds imported data; import into an empty store")

// Deps are the old database, its key and blobs, the identity the new
// deployment authenticates with, and the use cases written through, Space
// the new cloud space. API is the old frontend's routes; Registry the
// provider extras history
// keeps.
type Deps struct {
	Source   V0
	Blobs    V0Blobs
	OldKey   []byte
	Identity ldomain.Identity
	Accounts Accounts
	Conv     Conversations
	Inbox    Inbox
	Usage    Usage
	Memory   Memory
	Runs     Runs
	Presets  Presets
	Catalog  Catalog
	Channels ChannelList
	Images   Images
	Space    Space
	API      http.Handler
	Registry *wire.Registry
	Log      *slog.Logger
}

// Import copies the old database into the new contexts, every old user
// under the account the new deployment will resolve them to. A tree or an
// item the new system cannot hold fails alone and is reported; anything
// else stops the import. The target must be empty: what is restored is
// never overwritten.
type Import struct{ d Deps }

func NewImport(d Deps) *Import { return &Import{d: d} }

func (u *Import) Do(ctx context.Context) (*Report, error) {
	rep := &Report{}
	held, err := u.d.Conv.Held(ctx)
	if err != nil {
		return rep, err
	}
	if held > 0 {
		return rep, fmt.Errorf("%w: %d trees and receipts", ErrTargetNotEmpty, held)
	}
	maxID, err := u.d.Source.MaxMessageID(ctx)
	if err != nil {
		return rep, err
	}
	if err := u.d.Conv.Reserve(ctx, maxID); err != nil {
		return rep, err
	}
	users, err := u.users(ctx)
	if err != nil {
		return rep, err
	}
	var maxInbox int64
	for _, user := range users {
		acc, err := ldomain.AccountOf(u.d.Identity, user)
		if errors.Is(err, ldomain.ErrNoAccount) {
			rep.SkippedUsers = append(rep.SkippedUsers, user)
			continue
		}
		if err := u.user(ctx, rep, user, acc, users, &maxInbox); err != nil {
			return rep, fmt.Errorf("legacy: user %q: %w", user, err)
		}
	}
	return rep, nil
}

// users are the old user ids in the database and the blob store, sorted.
func (u *Import) users(ctx context.Context) ([]string, error) {
	users, err := u.d.Source.Users(ctx)
	if err != nil {
		return users, err
	}
	keys, err := u.d.Blobs.List(ctx, "u/")
	if err != nil {
		return nil, err
	}
	sqlUsers := map[string]bool{}
	seen := map[string]bool{}
	for _, usr := range users {
		sqlUsers[usr] = true
		seen[usr] = true
	}
	oidc := u.d.Identity.Issuer != ""
	for _, k := range keys {
		if usr, ok := blobUser(k, oidc, sqlUsers); ok {
			seen[usr] = true
		}
	}
	out := make([]string, 0, len(seen))
	for usr := range seen {
		out = append(out, usr)
	}
	slices.Sort(out)
	return out, nil
}

func (u *Import) user(ctx context.Context, rep *Report, user string, acc ldomain.Account, users []string, maxInbox *int64) error {
	events, err := u.d.Source.Usage(ctx, user)
	if err != nil {
		return err
	}
	owner, err := u.d.Accounts.Do(ctx, acc.Issuer, acc.Subject, acc.Owner, latestName(events))
	if err != nil {
		return err
	}
	rep.Accounts = append(rep.Accounts, AccountReport{User: user, Owner: owner, HashKept: acc.Kept})
	p := kernel.Principal{Owner: owner, Subject: acc.Subject}
	rp := replay{api: u.d.API, p: p, report: rep}
	ch, err := u.d.Source.Channels(ctx, user)
	if err != nil {
		return err
	}
	if err := rp.channels(ctx, u.d.OldKey, ch); err != nil {
		return err
	}
	own, err := u.agents(ctx, rep, p, user)
	if err != nil {
		return err
	}
	prefs, err := u.d.Source.Preferences(ctx, user)
	if err != nil {
		return err
	}
	if err := rp.preferences(ctx, prefs); err != nil {
		return err
	}
	threads, err := u.trees(ctx, rep, owner, user, own, maxInbox)
	if err != nil {
		return err
	}
	if err := u.usage(ctx, rep, owner, user, events); err != nil {
		return err
	}
	if err := u.memory(ctx, rep, owner, user, threads); err != nil {
		return err
	}
	if err := u.space(ctx, rep, owner, user, users); err != nil {
		return err
	}
	return u.receipts(ctx, rep, owner, user)
}

// latestName is the last display name the user's usage recorded.
func latestName(es []UsageEvent) string {
	for i := len(es) - 1; i >= 0; i-- {
		if es[i].UserName != "" {
			return es[i].UserName
		}
	}
	return ""
}

// agents imports the user's agents and returns the ids imported.
func (u *Import) agents(ctx context.Context, rep *Report, p kernel.Principal, user string) (map[string]bool, error) {
	own := map[string]bool{}
	as, err := u.d.Source.Agents(ctx, user)
	if err != nil || len(as) == 0 {
		return own, err
	}
	entries, err := u.d.Catalog.List(ctx, p.Owner)
	if err != nil {
		return nil, err
	}
	for _, a := range as {
		s, ok := specOf(a, entries)
		if !ok {
			rep.problem(user, "agent "+a.ID, "thinking "+*a.Thinking+" is not a level")
		}
		if _, err := u.d.Presets.Do(ctx, p, agentdomain.PresetID(a.ID), s); err != nil {
			if errors.Is(err, agentdomain.ErrInvalidSpec) || errors.Is(err, agentdomain.ErrUnknownSkill) ||
				errors.Is(err, agentdomain.ErrReservedID) || errors.Is(err, agentdomain.ErrConflict) {
				rep.problem(user, "agent "+a.ID, err.Error())
				continue
			}
			return nil, err
		}
		own[a.ID] = true
		rep.Agents++
	}
	return own, nil
}

// specOf is an old agent as a preset, the way the old frontend's write
// stores it: agent mode, the model by its catalog id when the catalog has
// its key, a tool or skill named twice kept once. ok is false when the
// thinking word is not a level, which is then unset.
func specOf(a Agent, entries []modelapp.ModelEntry) (agentdomain.Spec, bool) {
	level, ok := ldomain.Thinking(a.Thinking)
	s := agentdomain.Spec{Name: a.Name, Description: a.Description, Instructions: a.SystemPrompt, Mode: agentdomain.ModeAgent,
		Thinking: level, ToolGroups: unique(a.Tools), Model: agentdomain.CatalogModelID(a.Model)}
	for _, k := range unique(a.Skills) {
		s.Skills = append(s.Skills, agentdomain.SkillName(k))
	}
	for _, e := range entries {
		if a.Model != "" && e.Key == a.Model {
			s.Model = agentdomain.CatalogModelID(e.ID)
			break
		}
	}
	return s, ok
}

func unique(xs []string) []string {
	out := []string{}
	for _, x := range xs {
		if !contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// trees restores the user's trees and returns the memory rows of the
// sessions restored, reserving inbox_items.seq past each converted tree's
// public inbox_<seq> UIDs before writing its batches.
func (u *Import) trees(ctx context.Context, rep *Report, owner kernel.OwnerID, user string, own map[string]bool, maxInbox *int64) ([]memoryapp.Thread, error) {
	ts, err := u.d.Source.Trees(ctx, user)
	if err != nil {
		return nil, err
	}
	c := &converter{owner: owner, src: u.d.Source, blobs: u.d.Blobs, images: u.d.Images, registry: u.d.Registry,
		report: rep, ids: map[kernel.NodeID]bool{}, own: own}
	var threads []memoryapp.Thread
	for _, t := range ts {
		ms, err := u.d.Source.Messages(ctx, t.ID)
		if err != nil {
			return nil, err
		}
		rt, err := c.treeOf(ctx, t, ms)
		if err == nil {
			if hi := maxInboxSeq(rt); hi > *maxInbox {
				if err := u.d.Inbox.Do(ctx, inboxdomain.Seq(hi)); err != nil {
					return nil, fmt.Errorf("tree %s: reserve inbox seq: %w", t.ID, err)
				}
				*maxInbox = hi
			}
			err = u.d.Conv.Do(ctx, rt)
		}
		if errors.Is(err, ErrTreeShape) || errors.Is(err, convdomain.ErrToolCallOpen) || errors.Is(err, convdomain.ErrToolNodeShape) ||
			errors.Is(err, convdomain.ErrToolResultOrphan) {
			rep.problem(user, "tree "+t.ID, err.Error())
			rep.FailedTrees++
			continue
		}
		if err == nil {
			err = u.runs(ctx, rep, owner, user, t.ID)
		}
		if err != nil {
			return nil, fmt.Errorf("tree %s: %w", t.ID, err)
		}
		rep.Trees++
		rep.Messages += len(ms)
		threads = append(threads, threadsOf(owner, t)...)
	}
	return threads, nil
}

// maxInboxSeq is the highest canonical inbox_<seq> public UID on any node in rt.
func maxInboxSeq(rt convapp.RestoreTree) int64 {
	var hi int64
	for _, b := range rt.Branches {
		for _, e := range b.Entries {
			if e.UpTo != "" {
				continue
			}
			if seq, ok := wire.InboxSeq(wire.NodeUID(e.Node)); ok {
				hi = max(hi, seq)
			}
		}
	}
	return hi
}

func threadsOf(owner kernel.OwnerID, t Tree) []memoryapp.Thread {
	var out []memoryapp.Thread
	for _, s := range t.Sessions {
		if !s.HasMemory || s.MemorySource == "" {
			continue
		}
		th := memoryapp.Thread{Owner: owner, Branch: kernel.BranchID(s.ID), Source: s.MemorySource, Mode: s.MemoryMode,
			Delegate: s.Origin == "agent"}
		if s.MemoryContext != nil {
			if err := jsonStrings(*s.MemoryContext, &th.Context); err != nil {
				th.Context = nil
			}
		}
		out = append(out, th)
	}
	return out
}
