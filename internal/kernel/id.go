// Package kernel is the shared kernel: the values every context must compute
// and compare the same way (IDs, fence keys, concurrency tokens, Principal,
// Secret, ThinkingLevel, the image formats the server accepts, the list page
// cursor form and the application Clock). It imports only stdlib.
package kernel

import (
	"errors"
	"fmt"
)

// ErrInvalidID reports a string that is not a well-formed ID.
var ErrInvalidID = errors.New("kernel: invalid id")

// MaxIDLen bounds an ID so it fits every key and index column.
const MaxIDLen = 128

// Cross-context references use these ID types only.
type (
	OwnerID   string
	TreeID    string
	BranchID  string
	NodeID    string
	RunID     string
	ExecID    string
	MachineID string
	RequestID string
)

// A run is its root execution: one minted id is both its RunID
// and its root ExecID. ExecOf and RunOf convert between the two types.
func ExecOf(r RunID) ExecID { return ExecID(r) }
func RunOf(e ExecID) RunID  { return RunID(e) }

// IDType is the set of ID types ParseID accepts.
type IDType interface {
	~string
}

// ParseID is the single parse function for every ID type. An ID is 1 to
// MaxIDLen bytes of ASCII letters, digits, '-' and '_'. The separators of the
// composite keys (':' and '/') are excluded, so a key built from IDs reads
// back unambiguously.
func ParseID[T IDType](s string) (T, error) {
	if s == "" || len(s) > MaxIDLen {
		return "", fmt.Errorf("%w: length %d", ErrInvalidID, len(s))
	}
	for i := 0; i < len(s); i++ {
		if !idByte(s[i]) {
			return "", fmt.Errorf("%w: byte %q at %d", ErrInvalidID, s[i], i)
		}
	}
	return T(s), nil
}

func idByte(c byte) bool {
	switch {
	case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		return true
	}
	return c == '-' || c == '_'
}
