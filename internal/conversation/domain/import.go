package domain

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
)

// An owner makes at most DefaultImportsPerMinute import requests per
// ImportWindow unless the deployment sets another limit; a request counts
// once however many conversations it carries.
const (
	DefaultImportsPerMinute = 10
	ImportWindow            = time.Minute
)

// ImportKey names one import: the client's source and idempotency key and
// the server's hash of the content they named. One owner's (source, key)
// is one import.
type ImportKey struct {
	source, key, hash string
}

// RestoreImportKey rebuilds a stored key.
func RestoreImportKey(source, key, contentHash string) ImportKey {
	return ImportKey{source: source, key: key, hash: contentHash}
}

func (k ImportKey) Source() string      { return k.source }
func (k ImportKey) Key() string         { return k.key }
func (k ImportKey) ContentHash() string { return k.hash }

// ImportContent is what one import writes: Raw onto Target's tail, or as a
// new tree titled Title when Target is empty. At is each entry's time as
// the client gave it, zero where it gave none; nil gives none. ToolSnapshots
// optionally bundles content-addressed tool declarations referenced by
// ContextEpoch/ContextDelta entries in Raw (for cross-deployment sync/export).
type ImportContent struct {
	Target        kernel.BranchID
	Title         string
	Raw           []wire.RawEntry
	At            []time.Time
	ToolSnapshots []wire.ToolSnapshot
	// External messages have only positional IDs, never attachment targets.
	SyntheticNodeIDs bool
}

// NewImportKey upcasts c.Raw and hashes the canonical encoding of all of c;
// a client hash is never trusted. It returns the upcast entries for the
// next steps.
func NewImportKey(source, key string, c ImportContent) (ImportKey, []wire.Entry, error) {
	if source == "" || key == "" || len(c.Raw) == 0 || (c.At != nil && len(c.At) != len(c.Raw)) {
		return ImportKey{}, nil, ErrImportMalformed
	}
	entries := make([]wire.Entry, len(c.Raw))
	canon := struct {
		Target        kernel.BranchID     `json:"target,omitempty"`
		Title         string              `json:"title,omitempty"`
		Entries       []wire.RawEntry     `json:"entries"`
		At            []string            `json:"at,omitempty"`
		ToolSnapshots []wire.ToolSnapshot `json:"tool_snapshots,omitempty"`
	}{Target: c.Target, Title: c.Title, Entries: make([]wire.RawEntry, len(c.Raw))}
	for i, r := range c.Raw {
		e, err := wire.Upcast(r)
		if err != nil {
			return ImportKey{}, nil, fmt.Errorf("%w: entry %d: %w", ErrImportMalformed, i, err)
		}
		enc, err := wire.Encode(e)
		if err != nil {
			return ImportKey{}, nil, fmt.Errorf("%w: entry %d: %w", ErrImportMalformed, i, err)
		}
		entries[i], canon.Entries[i] = e, enc
	}
	if slices.ContainsFunc(c.At, func(at time.Time) bool { return !at.IsZero() }) {
		for _, at := range c.At {
			s := ""
			if !at.IsZero() {
				s = at.UTC().Format(time.RFC3339Nano)
			}
			canon.At = append(canon.At, s)
		}
	}
	if len(c.ToolSnapshots) > 0 {
		snaps := make([]wire.ToolSnapshot, len(c.ToolSnapshots))
		for i, s := range c.ToolSnapshots {
			if s.Hash == "" || s.Name == "" {
				return ImportKey{}, nil, fmt.Errorf("%w: tool snapshot %d missing hash or name", ErrImportMalformed, i)
			}
			snaps[i] = s
		}
		slices.SortFunc(snaps, func(a, b wire.ToolSnapshot) int {
			return cmp.Compare(a.Hash, b.Hash)
		})
		canon.ToolSnapshots = snaps
	}
	b, err := json.Marshal(canon)
	if err != nil {
		return ImportKey{}, nil, fmt.Errorf("%w: %w", ErrImportMalformed, err)
	}
	sum := sha256.Sum256(b)
	return ImportKey{source: source, key: key, hash: hex.EncodeToString(sum[:])}, entries, nil
}

// ImportReceipt records a finished import: the tree and branch it wrote
// and the message numbers of its nodes in order, which a repeat returns.
type ImportReceipt struct {
	Key    ImportKey
	Owner  kernel.OwnerID
	Tree   kernel.TreeID
	Branch kernel.BranchID
	Nos    []int64
}

// Match returns nil when k names the content r was written for, a repeat
// of the same import, and ErrImportKeyConflict otherwise.
func (r ImportReceipt) Match(k ImportKey) error {
	if r.Key != k {
		return ErrImportKeyConflict
	}
	return nil
}

// RekeyImport moves the content of a single exported branch onto branch b
// after head: entry i lands at seq head+1+i. A source branch numbers its
// entries from seq 2 (seq 1 is its genesis), so a segment's end moves by
// head-1 and takes b as branch. Every node gets newID(i) and Failure.OnNode
// follows. What only the server may write is cleared or refused: untagged
// injection nodes (or injections carrying file notices or both epoch and delta)
// are malformed, while native ContextEpochEntry/ContextDeltaEntry and legacy
// RoleInjection nodes carrying ContextEpoch or ContextDelta are preserved
// verbatim for cross-deployment sync; Origin.Run, which names a run of another
// history, Extras and every reasoning signature, which only the provider that
// produced them may receive back, are cleared. Annotations are kept.
func (c ImportContent) RekeyImport(entries []wire.Entry, b kernel.BranchID, head kernel.Seq, newID func(i int) kernel.NodeID) ([]wire.Entry, error) {
	ids := map[kernel.NodeID]kernel.NodeID{}
	var images map[resourceuri.AttachmentRef]kernel.NodeID
	if !c.SyntheticNodeIDs {
		images = make(map[resourceuri.AttachmentRef]kernel.NodeID)
	}
	lastSegID := ""
	out := make([]wire.Entry, len(entries))
	for i, e := range entries {
		switch e := e.(type) {
		case wire.Node:
			if e.Role == wire.RoleInjection {
				if (e.ContextEpoch == nil) == (e.ContextDelta == nil) || len(e.Notices) > 0 {
					return nil, fmt.Errorf("%w: injection node %q", ErrImportMalformed, e.ID)
				}
				if err := checkContextToolRefs(e); err != nil {
					return nil, fmt.Errorf("%w: node %q: %w", ErrImportMalformed, e.ID, err)
				}
			} else if e.ContextEpoch != nil || e.ContextDelta != nil {
				return nil, fmt.Errorf("%w: non-injection node %q carries context metadata", ErrImportMalformed, e.ID)
			}
			if _, dup := ids[e.ID]; dup {
				return nil, fmt.Errorf("%w: node id %q repeated", ErrImportMalformed, e.ID)
			}
			id := newID(i)
			ids[e.ID] = id
			e.Parts = importParts(e, id, images)
			e.ID, e.Origin.Run, e.Extras = id, "", wire.Extras{}
			if e.ContextEpoch != nil && e.ContextEpoch.SegmentID != "" && lastSegID != "" {
				ep := *e.ContextEpoch
				ep.SegmentID = lastSegID
				e.ContextEpoch = &ep
			}
			out[i] = e
		case wire.ContextEpochEntry:
			if err := checkToolRefs("epoch", e.Tools); err != nil {
				return nil, fmt.Errorf("%w: entry %d: %w", ErrImportMalformed, i, err)
			}
			if e.SegmentID != "" && lastSegID != "" {
				e.SegmentID = lastSegID
			}
			out[i] = e
		case wire.ContextDeltaEntry:
			if err := checkToolRefs("delta", e.AddTools); err != nil {
				return nil, fmt.Errorf("%w: entry %d: %w", ErrImportMalformed, i, err)
			}
			out[i] = e
		case wire.Failure:
			if e.OnNode != "" {
				id, ok := ids[e.OnNode]
				if !ok {
					return nil, fmt.Errorf("%w: failure on unknown node %q", ErrImportMalformed, e.OnNode)
				}
				e.OnNode = id
			}
			out[i] = e
		case wire.Segment:
			lastSegID = wire.FormatRef(wire.NodeRef{Branch: b, Seq: head + 1 + kernel.Seq(i)})
			e.UpTo = wire.NodeRef{Branch: b, Seq: e.UpTo.Seq + head - 1}
			out[i] = e
		default:
			return nil, fmt.Errorf("%w: %s entry in import", ErrImportMalformed, e.Type().Kind)
		}
	}
	return out, nil
}

func checkContextToolRefs(n wire.Node) error {
	if n.ContextEpoch != nil {
		if err := checkToolRefs("epoch", n.ContextEpoch.Tools); err != nil {
			return err
		}
	}
	if n.ContextDelta != nil {
		if err := checkToolRefs("delta", n.ContextDelta.AddTools); err != nil {
			return err
		}
	}
	return nil
}

func checkToolRefs(kind string, refs []wire.ToolRef) error {
	for _, ref := range refs {
		if ref.Name == "" || ref.Hash == "" {
			return fmt.Errorf("%s tool ref missing name or hash", kind)
		}
	}
	return nil
}

// Only this node and its predecessors can supply an image. Index the
// entire node first: assistant text can precede the image it names.
func importParts(n wire.Node, id kernel.NodeID, images map[resourceuri.AttachmentRef]kernel.NodeID) wire.Parts {
	if images != nil && n.ID != "" {
		for i, idx := range wire.AttachmentIndices(n.Parts) {
			if img, ok := n.Parts[i].(wire.Image); ok && img.Key != "" {
				images[resourceuri.AttachmentRef{Node: n.ID, Index: idx}] = id
			}
		}
	}
	if len(images) == 0 && !slices.ContainsFunc(n.Parts, func(p wire.Part) bool {
		r, ok := p.(wire.Reasoning)
		return ok && r.Signature != ""
	}) {
		return n.Parts
	}
	out := slices.Clone(n.Parts)
	for i, part := range out {
		switch p := part.(type) {
		case wire.Reasoning:
			out[i] = wire.Reasoning{Text: p.Text}
		case wire.Text:
			if n.Role == wire.RoleAssistant {
				p.Text = resourceuri.RekeyAttachments(p.Text, images, "")
				out[i] = p
			}
		case wire.ToolResult:
			// Only the image generator writes self references in its receipt.
			if p.Name == tool.GenerateImage && n.ID != "" {
				p.Content = resourceuri.RekeyAttachments(p.Content, images, n.ID)
				out[i] = p
			}
		case wire.Image:
			if node := images[p.SourceRef]; node != "" {
				p.SourceRef.Node = node
			}
			if node := images[p.QuotedRef]; node != "" {
				p.QuotedRef.Node = node
			}
			out[i] = p
		}
	}
	return out
}

// ValidateImport checks rekeyed content against the branch log rules, as
// if appended to a fresh root, and requires every tool call settled.
func ValidateImport(root kernel.BranchID, entries []wire.Entry) error {
	_, v := NewRootLog("", "", root)
	next, _, _, err := v.Append(v.Head, &kernel.LeaseRef{Key: kernel.WriterKey(root)}, entries, nil)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrImportMalformed, err)
	}
	if len(next.OpenCalls) > 0 {
		return fmt.Errorf("%w: %w", ErrImportMalformed, ErrToolCallOpen)
	}
	return nil
}

// ImportTimes are the times n imported entries record: the client's where
// it gave one, else base plus i microseconds for entry i, so generated
// times keep the entries' order.
func ImportTimes(given []time.Time, n int, base time.Time) []time.Time {
	out := make([]time.Time, n)
	for i := range out {
		if i < len(given) && !given[i].IsZero() {
			out[i] = given[i]
		} else {
			out[i] = base.Add(time.Duration(i) * time.Microsecond)
		}
	}
	return out
}

// TemporaryAgent is the agent id of a run on an unsaved agent; an imported
// message names it, and it is stored as no agent.
const TemporaryAgent = "temporary"

// ImportedOrigin is the Origin of an imported message of role that names
// model and agent: the temporary agent is no agent, and an assistant reply
// is in agent mode when it names an agent, chat mode otherwise.
func ImportedOrigin(role wire.Role, model, agent string) wire.Origin {
	if agent == TemporaryAgent {
		agent = ""
	}
	o := wire.Origin{Model: model, Agent: agent}
	if role == wire.RoleAssistant {
		o.Mode = wire.ModeChat
		if agent != "" {
			o.Mode = wire.ModeAgent
		}
	}
	return o
}
