package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// TargetKind distinguishes a sandbox container preview from a desktop local
// host loopback preview.
type TargetKind string

const (
	TargetSandbox   TargetKind = "sandbox"
	TargetLocalHost TargetKind = "local_host"
)

// Valid reports whether k is a recognized preview target kind.
func (k TargetKind) Valid() bool {
	return k == TargetSandbox || k == TargetLocalHost
}

// ValidateInitialPath enforces safe relative URL paths for preview redirects:
// must start with "/", must not start with "//" (protocol-relative redirect),
// and must not contain backslashes or ASCII control characters (< 0x20 or DEL,
// including CR, LF, TAB, and NUL).
func ValidateInitialPath(p string) error {
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: must start with '/'", ErrInvalidPreviewPath)
	}
	if strings.HasPrefix(p, "//") {
		return fmt.Errorf("%w: must not start with '//'", ErrInvalidPreviewPath)
	}
	for i := 0; i < len(p); i++ {
		if p[i] < 0x20 || p[i] == 0x7f || p[i] == '\\' {
			return fmt.Errorf("%w: contains forbidden character", ErrInvalidPreviewPath)
		}
	}
	return nil
}

// PreviewGrant authorizes proxying a loopback port of a sandbox world or the
// desktop's local host on a dedicated preview origin.
type PreviewGrant struct {
	ID          string
	TargetKind  TargetKind
	WorldID     string
	MachineID   kernel.MachineID
	Owner       kernel.OwnerID
	Port        uint16
	InitialPath string
	Title       string
	ExpiresAt   time.Time
	RevokedAt   time.Time
	CreatedAt   time.Time
}

// Active reports whether g is neither revoked nor expired at now.
func (g PreviewGrant) Active(now time.Time) bool {
	return g.RevokedAt.IsZero() && now.Before(g.ExpiresAt)
}

// Validate checks g's invariants before persistence.
func (g PreviewGrant) Validate() error {
	switch {
	case g.ID == "":
		return fmt.Errorf("%w: empty id", ErrInvalidPreview)
	case !g.TargetKind.Valid():
		return fmt.Errorf("%w: invalid target_kind %q", ErrInvalidPreview, g.TargetKind)
	case g.TargetKind == TargetSandbox && (g.WorldID == "" || g.MachineID != ""):
		return fmt.Errorf("%w: sandbox preview requires world_id and no machine_id", ErrInvalidPreview)
	case g.TargetKind == TargetLocalHost && (g.MachineID == "" || g.WorldID != ""):
		return fmt.Errorf("%w: local_host preview requires machine_id and no world_id", ErrInvalidPreview)
	case g.Owner == "":
		return fmt.Errorf("%w: empty owner", ErrInvalidPreview)
	case g.Port == 0:
		return ErrInvalidPreviewPort
	case g.ExpiresAt.IsZero():
		return fmt.Errorf("%w: zero expires_at", ErrInvalidPreview)
	}
	return ValidateInitialPath(g.InitialPath)
}

// PreviewTicket is a short-lived, single-use nonce exchanged on the preview
// origin for a host-only preview cookie.
type PreviewTicket struct {
	Nonce            string
	PreviewID        string
	Owner            kernel.OwnerID
	SessionID        string
	SessionExpiresAt time.Time
	ExpiresAt        time.Time
	UsedAt           time.Time
}

// Consumable reports whether t has not been used and has not expired at now.
func (t PreviewTicket) Consumable(now time.Time) bool {
	return t.UsedAt.IsZero() && now.Before(t.ExpiresAt)
}
