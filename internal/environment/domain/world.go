package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Trust classifies whether a branch or world belongs to the owner's personal
// trust domain or an isolated untrusted boundary.
type Trust string

const (
	TrustPersonal Trust = "personal"
	TrustIsolated Trust = "isolated"
)

// Valid reports whether t is an explicit Trust value.
func (t Trust) Valid() bool {
	return t == TrustPersonal || t == TrustIsolated
}

// Effective maps an empty persisted trust column to TrustPersonal while
// keeping explicit values unchanged.
func (t Trust) Effective() Trust {
	if t == "" {
		return TrustPersonal
	}
	return t
}

// Boundary is the immutable trust boundary of a branch or world. Personal
// boundaries carry an empty ID; isolated boundaries carry an immutable UUID
// inherited across forks and delegated child trees.
type Boundary struct {
	Trust Trust
	ID    string
}

// PersonalBoundary returns the explicit personal boundary.
func PersonalBoundary() Boundary { return Boundary{Trust: TrustPersonal} }

// IsolatedBoundary returns an isolated boundary pinned to id.
func IsolatedBoundary(id string) Boundary { return Boundary{Trust: TrustIsolated, ID: id} }

// IsIsolated reports whether b is an isolated boundary.
func (b Boundary) IsIsolated() bool { return b.Trust == TrustIsolated }

// EffectiveTrust returns b's trust, treating an unset trust as TrustPersonal.
func (b Boundary) EffectiveTrust() Trust { return b.Trust.Effective() }

// Valid reports whether b satisfies the trust/ID pairing invariant.
func (b Boundary) Valid() bool {
	switch b.Trust {
	case "", TrustPersonal:
		return b.ID == ""
	case TrustIsolated:
		return b.ID != ""
	default:
		return false
	}
}

// Equal reports whether b and other represent the same effective boundary.
func (b Boundary) Equal(other Boundary) bool {
	return b.EffectiveTrust() == other.EffectiveTrust() && b.ID == other.ID
}

// Profile names a sandbox resource profile.
type Profile string

const (
	ProfileDefault Profile = "default"
	ProfileHeavy   Profile = "heavy"
)

// Valid reports whether p is a recognized sandbox profile.
func (p Profile) Valid() bool {
	return p == ProfileDefault || p == ProfileHeavy
}

// CapabilityTier names the Linux capability tier granted to a sandbox world.
type CapabilityTier string

const (
	TierStandard CapabilityTier = "standard"
	TierElevated CapabilityTier = "elevated"
)

// Valid reports whether c is a recognized capability tier.
func (c CapabilityTier) Valid() bool {
	return c == TierStandard || c == TierElevated
}

// Lifecycle names the two sandbox world lifecycles.
const (
	LifecyclePersistentWorkspace = "persistent_workspace"
	LifecycleEphemeralSandbox    = "ephemeral_sandbox"
)

// DefaultWorkspaceName is the neutral default name of the first persistent
// workspace; subsequent workspaces auto-number as "工作区 2", "工作区 3", ...
const DefaultWorkspaceName = "工作区"

// NextWorkspaceName returns the next unused neutral workspace name
// ("工作区", "工作区 2", "工作区 3", ...).
func NextWorkspaceName(existingNames []string) string {
	used := make(map[string]bool, len(existingNames))
	for _, n := range existingNames {
		if trimmed := strings.TrimSpace(n); trimmed != "" {
			used[trimmed] = true
		}
	}
	if !used[DefaultWorkspaceName] {
		return DefaultWorkspaceName
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s %d", DefaultWorkspaceName, i)
		if !used[cand] {
			return cand
		}
	}
}

// World is the persisted identity, configuration, and lifecycle fence record
// for one sandbox execution world.
type World struct {
	ID             string
	Owner          kernel.OwnerID
	Provider       string
	DaemonID       string
	WorldKey       string
	Name           string
	SourceTreeID   kernel.TreeID
	SourceBranchID kernel.BranchID
	ContainerName  string
	Handle         string
	Trust          Trust
	BoundaryID     string
	Persistent     bool
	IsDefault      bool
	CapabilityTier CapabilityTier
	Profile        Profile
	NetworkMode    string
	Image          string
	HomeDir        string
	StartupCmd     string
	MachineID      string
	MacAddress     string
	VolumeName     string
	LegacyNoVolume bool
	CreatingBy     string
	CreatingAt     time.Time
	StoppingBy     string
	StoppingAt     time.Time
	ReclaimingBy   string
	ReclaimingAt   time.Time
	LastActiveAt   time.Time
	StoppedAt      time.Time
	ReclaimedAt    time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Lifecycle returns "persistent_workspace" or "ephemeral_sandbox".
func (w World) Lifecycle() string {
	if w.Persistent {
		return LifecyclePersistentWorkspace
	}
	return LifecycleEphemeralSandbox
}

// DisplayName returns w's explicit Name or its neutral fallback.
func (w World) DisplayName() string {
	if n := strings.TrimSpace(w.Name); n != "" {
		return n
	}
	if w.Persistent {
		return DefaultWorkspaceName
	}
	return "临时沙箱"
}

// Boundary returns the world's trust boundary.
func (w World) Boundary() Boundary {
	return Boundary{Trust: w.Trust, ID: w.BoundaryID}
}

// IsPrimary reports whether w is the owner's default primary persistent world.
func (w World) IsPrimary() bool {
	return w.Trust == TrustPersonal && w.Persistent && w.IsDefault
}

// IsLegacyAdopted reports whether w is an adopted pre-volume container without
// a dedicated persistent volume.
func (w World) IsLegacyAdopted() bool {
	return w.LegacyNoVolume
}

// Reclaimed reports whether w has been permanently reclaimed.
func (w World) Reclaimed() bool { return !w.ReclaimedAt.IsZero() }

// Stopped reports whether w is currently hibernated and not reclaimed.
func (w World) Stopped() bool { return !w.StoppedAt.IsZero() && w.ReclaimedAt.IsZero() }

// Fenced reports whether any lifecycle operation fence is currently held.
func (w World) Fenced() bool {
	return w.CreatingBy != "" || w.StoppingBy != "" || w.ReclaimingBy != ""
}

// CanAutoReclaim reports whether idle-reclaim may permanently delete w.
// All non-persistent (ephemeral) worlds are eligible regardless of trust
// domain; persistent workspaces are never auto-reclaimed.
func (w World) CanAutoReclaim() bool {
	return !w.Persistent && w.ReclaimedAt.IsZero()
}

// CanUpgradeSpec reports whether w may be rebuilt in place for a spec or
// profile upgrade. Legacy Docker containers without a dedicated persistent
// volume cannot be upgraded safely without losing overlay state.
func (w World) CanUpgradeSpec() bool {
	return !w.IsLegacyAdopted() && w.ReclaimedAt.IsZero()
}

// Validate checks w's core invariants before persistence.
func (w World) Validate() error {
	switch {
	case w.ID == "":
		return fmt.Errorf("%w: empty id", ErrInvalidWorld)
	case w.Owner == "":
		return fmt.Errorf("%w: empty owner", ErrInvalidWorld)
	case w.Provider == "":
		return fmt.Errorf("%w: empty provider", ErrInvalidWorld)
	case w.WorldKey == "":
		return fmt.Errorf("%w: empty world_key", ErrInvalidWorld)
	case !w.Trust.Valid():
		return fmt.Errorf("%w: invalid trust %q", ErrInvalidWorld, w.Trust)
	case !w.Boundary().Valid():
		return fmt.Errorf("%w: boundary mismatch (%q, %q)", ErrInvalidBoundary, w.Trust, w.BoundaryID)
	case w.IsDefault && (w.Trust != TrustPersonal || !w.Persistent):
		return fmt.Errorf("%w: default world must be personal and persistent", ErrInvalidWorld)
	case w.Profile != "" && !w.Profile.Valid():
		return fmt.Errorf("%w: invalid profile %q", ErrInvalidWorld, w.Profile)
	case w.CapabilityTier != "" && !w.CapabilityTier.Valid():
		return fmt.Errorf("%w: invalid capability_tier %q", ErrInvalidWorld, w.CapabilityTier)
	}
	return nil
}

// HoldKind identifies the owner activity keeping a sandbox world awake or
// protected from auto-reclaim.
type HoldKind string

const (
	HoldRun           HoldKind = "run"
	HoldBgExec        HoldKind = "bg_exec"
	HoldMonitorStream HoldKind = "monitor_stream"
	HoldMonitorClock  HoldKind = "monitor_clock"
	HoldTerminal      HoldKind = "terminal"
	HoldPreviewWS     HoldKind = "preview_ws"
	HoldIO            HoldKind = "io"
)

// Valid reports whether k is a recognized hold kind.
func (k HoldKind) Valid() bool {
	switch k {
	case HoldRun, HoldBgExec, HoldMonitorStream, HoldMonitorClock, HoldTerminal, HoldPreviewWS, HoldIO:
		return true
	default:
		return false
	}
}

// DefaultPreventsSleep reports whether holds of kind k normally block idle
// hibernation. Command-bearing clock monitors allow sleep between ticks while
// still blocking auto-reclaim.
func (k HoldKind) DefaultPreventsSleep() bool {
	return k != HoldMonitorClock
}

// IsDurable reports whether holds of kind k survive process restarts (holder == "").
func (k HoldKind) IsDurable() bool {
	return k == HoldBgExec || k == HoldMonitorStream || k == HoldMonitorClock
}

// Hold is one row in environment_world_holds. Any hold prevents auto-reclaim;
// only holds with PreventsSleep prevent hibernation. Holder is empty for
// durable holds and carries a process ID for process-bound holds.
type Hold struct {
	WorldID       string
	HoldKey       string
	Kind          HoldKind
	PreventsSleep bool
	Holder        string
	AttemptID     string
	CreatedAt     time.Time
}

// Durable reports whether h survives process crashes and is immune to
// dead-holder pruning.
func (h Hold) Durable() bool { return h.Holder == "" }

// Validate checks h's core invariants before persistence.
func (h Hold) Validate() error {
	switch {
	case h.WorldID == "":
		return fmt.Errorf("%w: empty world_id", ErrInvalidHold)
	case h.HoldKey == "":
		return fmt.Errorf("%w: empty hold_key", ErrInvalidHold)
	case !h.Kind.Valid():
		return fmt.Errorf("%w: invalid kind %q", ErrInvalidHold, h.Kind)
	}
	return nil
}
