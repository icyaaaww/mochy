package app

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/mochyai/mochy/internal/work/domain"
)

// ItemRef names an item by ID or by {Kind, Key}; exactly one form is set.
// {Kind, Key} resolves to the live item under that key.
type ItemRef struct {
	ID   domain.ItemID
	Kind domain.KindName
	Key  domain.DedupeKey
}

// RefID names an item by its ID.
func RefID(id domain.ItemID) ItemRef { return ItemRef{ID: id} }

// RefKey names the live item of kind under key.
func RefKey(kind domain.KindName, key domain.DedupeKey) ItemRef {
	return ItemRef{Kind: kind, Key: key}
}

// Validate requires exactly one of ID and a complete {Kind, Key}.
func (r ItemRef) Validate() error {
	byID := r.ID != ""
	byKey := r.Kind != "" && r.Key != ""
	partial := !byKey && (r.Kind != "" || r.Key != "")
	if byID == byKey || partial {
		return ErrInvalidRef
	}
	return nil
}

// NewItemID returns a random item id: 32 hex digits, never derived from
// business identity.
func NewItemID() domain.ItemID {
	var b [16]byte
	rand.Read(b[:])
	return domain.ItemID(hex.EncodeToString(b[:]))
}
