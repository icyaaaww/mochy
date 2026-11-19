// Package domain is the inbox model: queued Items, Questions (structured
// questions and mount approvals), Presence leases, and the pure rules that
// claim, supersede and settle them.
package domain

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/mochyai/mochy/internal/kernel"
)

type (
	ItemID     string
	QuestionID string
)

// ParseItemID and ParseQuestionID accept the kernel ID syntax.
func ParseItemID(s string) (ItemID, error)         { return kernel.ParseID[ItemID](s) }
func ParseQuestionID(s string) (QuestionID, error) { return kernel.ParseID[QuestionID](s) }

// ItemIDFor derives the ID from the dedupe key, so a retried enqueue and a
// replayed one name the same Item without a random source.
func ItemIDFor(o kernel.OwnerID, k IdempotencyKey) ItemID {
	return ItemID("it_" + digest(string(o), string(k)))
}

// QuestionIDFor derives the ID from the natural key (D-inbox-6).
func QuestionIDFor(run kernel.RunID, toolCall string) QuestionID {
	return QuestionID("q_" + digest(string(run), toolCall))
}

func digest(a, b string) string {
	h := sha256.New()
	h.Write([]byte(a))
	h.Write([]byte{0})
	h.Write([]byte(b))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// OwnedBy is the only authorization rule for Items and Questions; app maps
// a mismatch to ErrNotFound (D-inbox-19).
func OwnedBy(rowOwner, caller kernel.OwnerID) bool {
	return rowOwner != "" && rowOwner == caller
}
