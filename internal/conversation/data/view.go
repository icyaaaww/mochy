package data

import (
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// viewJSON is the part of a WriteView kept in the branch row's view column;
// the identity, head, leaf and deleted flag are columns of their own.
type viewJSON struct {
	Owner      kernel.OwnerID `json:"owner"`
	Path       []prefixJSON   `json:"path"`
	LastClosed wire.NodeRef   `json:"last_closed"`
	OpenCalls  []callJSON     `json:"open_calls,omitempty"`
	Segment    *segmentJSON   `json:"segment,omitempty"`
}

type prefixJSON struct {
	Branch kernel.BranchID `json:"branch"`
	UpTo   kernel.Seq      `json:"up_to"`
}

type callJSON struct {
	CallID string       `json:"call_id"`
	Name   string       `json:"name"`
	At     wire.NodeRef `json:"at"`
	Run    kernel.RunID `json:"run,omitempty"`
}

type segmentJSON struct {
	Ref     wire.NodeRef `json:"ref"`
	Segment wire.Segment `json:"segment"`
}

func encodeView(v domain.WriteView) (string, error) {
	j := viewJSON{Owner: v.Owner, LastClosed: v.LastClosed}
	for _, p := range v.Path {
		j.Path = append(j.Path, prefixJSON(p))
	}
	for _, c := range v.OpenCalls {
		j.OpenCalls = append(j.OpenCalls, callJSON(c))
	}
	if s := v.Segment; s != nil {
		j.Segment = &segmentJSON{Ref: s.Ref, Segment: s.Segment}
	}
	b, err := json.Marshal(j)
	return string(b), err
}

// branchCols are the columns scanView reads, in scan order.
const branchCols = "id, tree, kind, head, leaf, deleted, view"

func scanView(scan func(dest ...any) error) (domain.WriteView, error) {
	var v domain.WriteView
	var view string
	if err := scan(&v.Branch, &v.Tree, &v.Kind, &v.Head, &v.Leaf, &v.Deleted, &view); err != nil {
		return domain.WriteView{}, err
	}
	var j viewJSON
	if err := json.Unmarshal([]byte(view), &j); err != nil {
		return domain.WriteView{}, fmt.Errorf("conversation/sqlstore: view of %s: %w", v.Branch, err)
	}
	v.Owner, v.LastClosed = j.Owner, j.LastClosed
	for _, p := range j.Path {
		v.Path = append(v.Path, domain.PrefixRef(p))
	}
	for _, c := range j.OpenCalls {
		v.OpenCalls = append(v.OpenCalls, wire.OpenCall(c))
	}
	if s := j.Segment; s != nil {
		v.Segment = &wire.PathSegment{Ref: s.Ref, Segment: s.Segment}
	}
	return v, nil
}
