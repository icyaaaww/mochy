package domain

import "fmt"

// MaxPlanItems caps one upload plan; a client splits a larger tree.
const MaxPlanItems = 1000

// ManifestItem is one file of a client's upload manifest. Path is raw so
// a bad path becomes a Rejected item instead of failing the whole plan.
// MD5 is the digest a client that sends no Hash names its file by.
type ManifestItem struct {
	Path      string
	Size      int64
	Hash      ContentHash
	MD5       MD5Sum
	MediaType string
}

// Verdict is the plan decision for one manifest item.
type Verdict int

const (
	Upload Verdict = iota
	Unchanged
	Rejected
)

// PlanItem is the decision for one manifest item. Target and Declared are
// set when Verdict is Upload; Reason when Rejected.
type PlanItem struct {
	Path     string
	Verdict  Verdict
	Current  EntryToken
	Target   Path
	Declared Declared
	Reason   error
}

// PlanUpload decides each item against the present entries: invalid path,
// no write access, a bad declaration or too large is Rejected; the same
// hash and size as the present entry is Unchanged; anything else is Upload.
func PlanUpload(a Actor, items []ManifestItem, current map[Path]EntryView, g GrantTable, lim Limits) []PlanItem {
	return plan(a, items, current, g, lim, true)
}

// PlanServerUpload is PlanUpload for a client that names its files by MD5
// and sends their bytes through the server, which hashes them: an item
// needs no SHA-256, and the same size and MD5 as the present entry is
// Unchanged. An entry whose MD5 is not known is never Unchanged, so it is
// uploaded again rather than taken for the same bytes.
func PlanServerUpload(a Actor, items []ManifestItem, current map[Path]EntryView, g GrantTable, lim Limits) []PlanItem {
	return plan(a, items, current, g, lim, false)
}

func plan(a Actor, items []ManifestItem, current map[Path]EntryView, g GrantTable, lim Limits, needHash bool) []PlanItem {
	out := make([]PlanItem, len(items))
	for i, it := range items {
		out[i] = planItem(a, it, current, g, lim, needHash)
	}
	return out
}

func planItem(a Actor, it ManifestItem, current map[Path]EntryView, g GrantTable, lim Limits, needHash bool) PlanItem {
	pi := PlanItem{Path: it.Path, Verdict: Rejected}
	p, err := ParsePath(it.Path)
	if err != nil {
		pi.Reason = err
		return pi
	}
	cur, ok := current[p]
	pi.Current = cur.Token
	sameHash := !it.Hash.IsZero() && cur.Hash == it.Hash
	sameMD5 := !it.MD5.IsZero() && cur.MD5 == it.MD5
	if ok && cur.Size == it.Size && (sameHash || sameMD5) {
		pi.Verdict = Unchanged
		return pi
	}
	d := Declared{Size: it.Size, Hash: it.Hash, MediaType: it.MediaType}
	switch {
	case d.Size < 0 || needHash && d.Hash.IsZero() || d.MediaType == "":
		pi.Reason = fmt.Errorf("%w: size %d, media type %q", ErrInvalidDeclaration, d.Size, d.MediaType)
	case d.Size > lim.MaxSize(UseEntry):
		pi.Reason = fmt.Errorf("%w: %d > %d", ErrTooLarge, d.Size, lim.MaxSize(UseEntry))
	default:
		pi.Reason = g.CanWrite(a, a.Owner, p)
	}
	if pi.Reason == nil {
		pi.Verdict, pi.Target, pi.Declared = Upload, p, d
	}
	return pi
}
