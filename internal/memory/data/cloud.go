package data

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"strings"
	"time"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// Cloud is app.Cloud on the owner's cloud space: the memory root is the
// entries under .agents/memories/, real Markdown files the user sees and
// edits, read and written as the owner.
type Cloud struct {
	Lister  *filesapp.ListSpace
	Reader  *filesapp.ReadEntry
	Writer  *filesapp.WriteEntry
	Deleter *filesapp.DeleteEntry
}

var _ app.Cloud = Cloud{}

func (Cloud) LocalRoot() string { return "" }

func actor(o kernel.OwnerID) filesdomain.Actor { return filesdomain.Actor{Owner: o} }

func entryPath(p string) (filesdomain.Path, error) {
	return filesdomain.ParsePath(domain.CloudRoot + "/" + p)
}

func cloudErr(p string, err error) error {
	switch {
	case errors.Is(err, filesdomain.ErrNotFound):
		return fmt.Errorf("%s: %w", p, fs.ErrNotExist)
	case errors.Is(err, filesdomain.ErrVersionConflict):
		return fmt.Errorf("%s: %w", p, app.ErrConflict)
	}
	return err
}

// List walks the root's directories, every file with its token.
func (c Cloud) List(ctx context.Context, o kernel.OwnerID) (map[string]string, error) {
	root, err := filesdomain.ParseDir(domain.CloudRoot)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	pending := []filesdomain.Path{root}
	for len(pending) > 0 {
		dir := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		for cursor := ""; ; {
			l, err := c.Lister.Do(ctx, actor(o), dir, cursor, filesapp.MaxListLimit)
			if errors.Is(err, filesdomain.ErrNotFound) {
				break
			}
			if err != nil {
				return nil, err
			}
			for _, e := range l.Entries {
				out[strings.TrimPrefix(e.Path.String(), domain.CloudRoot+"/")] = string(e.Token)
			}
			pending = append(pending, l.Dirs...)
			if cursor = l.Next; cursor == "" {
				break
			}
		}
	}
	return out, nil
}

func (c Cloud) Read(ctx context.Context, o kernel.OwnerID, p string) ([]byte, string, error) {
	ep, err := entryPath(p)
	if err != nil {
		return nil, "", err
	}
	v, rc, err := c.Reader.Do(ctx, actor(o), ep, 0, filesapp.WholeFile)
	if err != nil {
		return nil, "", cloudErr(p, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	return b, string(v.Token), err
}

// writeRequest is the files write of data to the memory file p.
func writeRequest(o kernel.OwnerID, p string, data []byte, expected string) (filesapp.WriteRequest, error) {
	ep, err := entryPath(p)
	if err != nil {
		return filesapp.WriteRequest{}, err
	}
	media := "application/octet-stream"
	if strings.HasSuffix(p, ".md") {
		media = "text/markdown; charset=utf-8"
	}
	return filesapp.WriteRequest{Actor: actor(o), Path: ep, Data: data, MediaType: media, Expected: filesdomain.EntryToken(expected)}, nil
}

func (c Cloud) PrepareWrite(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) (app.CloudWrite, error) {
	req, err := writeRequest(o, p, data, expected)
	if err != nil {
		return nil, err
	}
	w, err := c.Writer.Prepare(ctx, req)
	if err != nil {
		return nil, cloudErr(p, err)
	}
	return func(ctx context.Context, tx store.Tx) error { return cloudErr(p, w.ApplyIn(ctx, tx)) }, nil
}

func (c Cloud) Write(ctx context.Context, o kernel.OwnerID, p string, data []byte, expected string) error {
	req, err := writeRequest(o, p, data, expected)
	if err != nil {
		return err
	}
	_, err = c.Writer.Do(ctx, req)
	return cloudErr(p, err)
}

func (c Cloud) Delete(ctx context.Context, o kernel.OwnerID, p string, expected string) error {
	ep, err := entryPath(p)
	if err != nil {
		return err
	}
	return cloudErr(p, c.Deleter.Do(ctx, actor(o), ep, filesdomain.EntryToken(expected)))
}

// Sources is app.Sources on conversation's read use cases, each read in
// one snapshot View opens.
type Sources struct {
	View func(ctx context.Context, fn func(ctx context.Context, r convapp.Reads) error) error
}

var _ app.Sources = Sources{}

// historyPage is how many entries one backward read takes.
const historyPage = 200

func gone(err error) error {
	if errors.Is(err, convdomain.ErrBranchDeleted) || errors.Is(err, convdomain.ErrBranchNotFound) || errors.Is(err, convdomain.ErrTreeNotFound) {
		return app.ErrSourceGone
	}
	return err
}

// Records pages the branch's raw history backwards; segments (the model's
// compacted context) are never read, and nodes are only the stored ones.
func (s Sources) Records(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) iter.Seq2[wire.Node, error] {
	return func(yield func(wire.Node, error) bool) {
		var before wire.NodeRef
		for {
			var (
				page []wire.PathEntry
				next *wire.NodeRef
			)
			err := s.View(ctx, func(ctx context.Context, r convapp.Reads) (err error) {
				page, next, err = convapp.NewReadHistory(r.Branches()).Do(ctx, o, b, before, historyPage)
				return err
			})
			if err != nil {
				yield(wire.Node{}, gone(err))
				return
			}
			for i := len(page) - 1; i >= 0; i-- {
				n, ok := page[i].Entry.(wire.Node)
				if !ok || nodeSize(n) > domain.MaxRecordBytes {
					continue
				}
				if !yield(n, nil) {
					return
				}
			}
			if next == nil {
				return
			}
			before = *next
		}
	}
}

// nodeSize is the node's text size, the part a record's limit bounds.
func nodeSize(n wire.Node) int {
	size := 0
	for _, p := range n.Parts {
		switch p := p.(type) {
		case wire.Text:
			size += len(p.Text)
		case wire.ToolResult:
			size += len(p.Content)
		case wire.ToolCall:
			size += len(p.Args)
		}
	}
	return size
}

func (s Sources) Lineage(ctx context.Context, o kernel.OwnerID, tree kernel.TreeID, b kernel.BranchID) (app.Lineage, error) {
	var m convdomain.TreeMap
	err := s.View(ctx, func(ctx context.Context, r convapp.Reads) (err error) {
		t := tree
		if t == "" {
			v, err := r.Branches().WriteView(ctx, b)
			if err != nil {
				return err
			}
			if err := v.Authorize(o); err != nil {
				return err
			}
			t = v.Tree
		}
		m, err = convapp.NewGetTreeMap(r.Trees(), r.Branches()).Do(ctx, o, t)
		return err
	})
	if err != nil {
		return app.Lineage{}, gone(err)
	}
	row, ok := m.Rows[b]
	if !ok {
		return app.Lineage{}, app.ErrSourceGone
	}
	if row.Kind == wire.BranchDelegate {
		return app.Lineage{Delegate: true}, nil
	}
	var ancestors []kernel.BranchID
	seen := map[kernel.BranchID]bool{b: true}
	for cur := row.Parent; cur != "" && !seen[cur]; {
		seen[cur] = true
		ar, ok := m.Rows[cur]
		if !ok || ar.Kind == wire.BranchDelegate {
			break
		}
		ancestors = append(ancestors, cur)
		cur = ar.Parent
	}
	return app.Lineage{Ancestors: ancestors}, nil
}

func (s Sources) Alive(ctx context.Context, o kernel.OwnerID, b kernel.BranchID) (bool, error) {
	err := s.View(ctx, func(ctx context.Context, r convapp.Reads) error {
		_, err := convapp.NewResolveLeaf(r.Branches()).Do(ctx, o, b, nil)
		return err
	})
	if errors.Is(gone(err), app.ErrSourceGone) {
		return false, nil
	}
	return err == nil, err
}

func (s Sources) Recent(ctx context.Context, o kernel.OwnerID, except kernel.BranchID, from, to time.Time, limit int) ([]app.Activity, error) {
	var got []convdomain.BranchActivity
	err := s.View(ctx, func(ctx context.Context, r convapp.Reads) (err error) {
		got, err = convapp.NewRecentBranches(r.Trees()).Do(ctx, o, except, from, to, limit)
		return err
	})
	out := make([]app.Activity, len(got))
	for i, a := range got {
		out[i] = app.Activity{Branch: a.Branch, At: a.At}
	}
	return out, err
}
