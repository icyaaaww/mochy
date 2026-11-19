package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// UserAccess is what the user may do under a protected prefix. The zero
// value is the safe one.
type UserAccess int

const (
	ReadOnly UserAccess = iota
	ReadWrite
)

// Grant gives Consumer a protected prefix. Prefix is a directory, with or
// without the trailing '/'.
type Grant struct {
	Prefix     string
	Consumer   ConsumerID
	UserAccess UserAccess
}

type grant struct {
	prefix     Path
	consumer   ConsumerID
	userAccess UserAccess
}

// GrantTable is the immutable protected-prefix table main builds at start.
type GrantTable struct{ grants []grant }

// NewGrantTable normalizes the prefixes and rejects empty consumers and
// overlapping prefixes.
func NewGrantTable(grants ...Grant) (GrantTable, error) {
	var t GrantTable
	for _, g := range grants {
		p, err := ParseDir(g.Prefix)
		if err != nil || p.IsRoot() {
			return GrantTable{}, fmt.Errorf("%w: grant prefix %q", ErrInvalidPath, g.Prefix)
		}
		if g.Consumer == "" {
			return GrantTable{}, fmt.Errorf("files: grant %q has no consumer", g.Prefix)
		}
		for _, o := range t.grants {
			if p.Within(o.prefix) || o.prefix.Within(p) {
				return GrantTable{}, fmt.Errorf("%w: %q and %q", ErrGrantOverlap, p, o.prefix)
			}
		}
		t.grants = append(t.grants, grant{prefix: p, consumer: g.Consumer, userAccess: g.UserAccess})
	}
	return t, nil
}

// lookup returns the grant covering p. Prefixes never overlap, so at most
// one matches and it is the longest.
func (t GrantTable) lookup(p Path) (grant, bool) {
	for _, g := range t.grants {
		if p.Within(g.prefix) {
			return g, true
		}
	}
	return grant{}, false
}

// CanRead allows the owner's user everywhere, and a consumer everywhere but
// under another consumer's prefix. Every refusal is ErrNotFound.
func (t GrantTable) CanRead(a Actor, owner kernel.OwnerID, p Path) error {
	if a.Owner != owner {
		return ErrNotFound
	}
	if g, ok := t.lookup(p); ok && a.Consumer != "" && a.Consumer != g.consumer {
		return ErrNotFound
	}
	return nil
}

// CanWrite allows a protected prefix only to its consumer, and to the user
// when UserAccess is ReadWrite. Paths outside every prefix are writable by
// any actor of the owner.
func (t GrantTable) CanWrite(a Actor, owner kernel.OwnerID, p Path) error {
	if err := t.CanRead(a, owner, p); err != nil {
		return err
	}
	g, ok := t.lookup(p)
	if !ok || a.Consumer == g.consumer || (a.Consumer == "" && g.userAccess == ReadWrite) {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrProtectedPrefix, g.prefix)
}
