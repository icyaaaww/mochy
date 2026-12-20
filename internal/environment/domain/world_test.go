package domain

import (
	"errors"
	"testing"
	"time"
)

func TestBoundaryInvariants(t *testing.T) {
	for _, tc := range []struct {
		name     string
		b        Boundary
		valid    bool
		isolated bool
		eff      Trust
	}{
		{"zero is personal", Boundary{}, true, false, TrustPersonal},
		{"explicit personal", PersonalBoundary(), true, false, TrustPersonal},
		{"personal with id invalid", Boundary{Trust: TrustPersonal, ID: "b1"}, false, false, TrustPersonal},
		{"zero trust with id invalid", Boundary{ID: "b1"}, false, false, TrustPersonal},
		{"isolated valid", IsolatedBoundary("uuid-1"), true, true, TrustIsolated},
		{"isolated empty id invalid", Boundary{Trust: TrustIsolated}, false, true, TrustIsolated},
		{"unknown trust invalid", Boundary{Trust: Trust("other"), ID: "x"}, false, false, Trust("other")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.b.Valid(); got != tc.valid {
				t.Errorf("Valid() = %v, want %v", got, tc.valid)
			}
			if got := tc.b.IsIsolated(); got != tc.isolated {
				t.Errorf("IsIsolated() = %v, want %v", got, tc.isolated)
			}
			if got := tc.b.EffectiveTrust(); got != tc.eff {
				t.Errorf("EffectiveTrust() = %q, want %q", got, tc.eff)
			}
		})
	}
	if !(Boundary{}).Equal(PersonalBoundary()) {
		t.Fatal("zero boundary and PersonalBoundary should be equal")
	}
	if IsolatedBoundary("a").Equal(IsolatedBoundary("b")) {
		t.Fatal("distinct isolated boundaries must not be equal")
	}
}

func TestWorldInvariants(t *testing.T) {
	base := World{
		ID: "w-1", Owner: "o1", Provider: "docker", WorldKey: "primary/o1",
		Trust: TrustPersonal, Persistent: true, IsDefault: true,
		Profile: ProfileDefault, CapabilityTier: TierStandard, VolumeName: "mochy-home-w-1",
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid primary world failed: %v", err)
	}
	if !base.IsPrimary() || base.CanAutoReclaim() || !base.CanUpgradeSpec() || base.IsLegacyAdopted() {
		t.Fatalf("unexpected primary flags: primary=%v reclaim=%v upgrade=%v legacy=%v",
			base.IsPrimary(), base.CanAutoReclaim(), base.CanUpgradeSpec(), base.IsLegacyAdopted())
	}

	legacy := base
	legacy.IsDefault = false
	legacy.VolumeName = ""
	legacy.LegacyNoVolume = true
	if !legacy.IsLegacyAdopted() || legacy.CanUpgradeSpec() || legacy.CanAutoReclaim() {
		t.Fatalf("legacy world flags wrong: legacy=%v upgrade=%v reclaim=%v",
			legacy.IsLegacyAdopted(), legacy.CanUpgradeSpec(), legacy.CanAutoReclaim())
	}

	snapWorld := base
	snapWorld.Provider = "cloud-vm"
	snapWorld.VolumeName = ""
	snapWorld.LegacyNoVolume = false
	if snapWorld.IsLegacyAdopted() || !snapWorld.CanUpgradeSpec() {
		t.Fatalf("snapshot world flags wrong: legacy=%v upgrade=%v",
			snapWorld.IsLegacyAdopted(), snapWorld.CanUpgradeSpec())
	}

	iso := World{
		ID: "w-iso", Owner: "o1", Provider: "docker", WorldKey: "isolated/b1",
		Trust: TrustIsolated, BoundaryID: "b1", Persistent: false, IsDefault: false,
		VolumeName: "mochy-home-w-iso",
	}
	if err := iso.Validate(); err != nil {
		t.Fatalf("valid isolated world failed: %v", err)
	}
	if !iso.CanAutoReclaim() || !iso.CanUpgradeSpec() {
		t.Fatalf("isolated world flags wrong: reclaim=%v upgrade=%v", iso.CanAutoReclaim(), iso.CanUpgradeSpec())
	}
	isoReclaimed := iso
	isoReclaimed.ReclaimedAt = t0
	if isoReclaimed.CanAutoReclaim() || isoReclaimed.CanUpgradeSpec() || !isoReclaimed.Reclaimed() {
		t.Fatalf("reclaimed isolated world flags wrong")
	}

	// Invalid world configurations.
	badDefault := iso
	badDefault.IsDefault = true
	if err := badDefault.Validate(); !errors.Is(err, ErrInvalidWorld) {
		t.Fatalf("isolated default world err = %v, want ErrInvalidWorld", err)
	}
	badBoundary := iso
	badBoundary.BoundaryID = ""
	if err := badBoundary.Validate(); !errors.Is(err, ErrInvalidBoundary) {
		t.Fatalf("isolated world without boundary_id err = %v, want ErrInvalidBoundary", err)
	}
	badProfile := base
	badProfile.Profile = "mega"
	if err := badProfile.Validate(); !errors.Is(err, ErrInvalidWorld) {
		t.Fatalf("bad profile err = %v, want ErrInvalidWorld", err)
	}
}

func TestHoldInvariants(t *testing.T) {
	if HoldMonitorClock.DefaultPreventsSleep() {
		t.Fatal("monitor_clock must allow sleep between ticks")
	}
	for _, k := range []HoldKind{HoldRun, HoldBgExec, HoldMonitorStream, HoldTerminal, HoldPreviewWS, HoldIO} {
		if !k.Valid() || !k.DefaultPreventsSleep() {
			t.Errorf("%q: valid=%v prevents_sleep=%v", k, k.Valid(), k.DefaultPreventsSleep())
		}
	}
	if !HoldBgExec.IsDurable() || !HoldMonitorStream.IsDurable() || !HoldMonitorClock.IsDurable() {
		t.Fatal("bg_exec and monitor holds must be durable")
	}
	if HoldRun.IsDurable() || HoldTerminal.IsDurable() || HoldPreviewWS.IsDurable() || HoldIO.IsDurable() {
		t.Fatal("process-bound holds must not be durable")
	}
	if err := (Hold{WorldID: "w1", HoldKey: "k1", Kind: HoldKind("nope")}).Validate(); !errors.Is(err, ErrInvalidHold) {
		t.Fatalf("invalid kind err = %v", err)
	}
}

func TestValidateInitialPathAndPreviewGrant(t *testing.T) {
	for _, good := range []string{"/", "/index.html", "/app/dashboard?tab=1#top", "/a/b/c"} {
		if err := ValidateInitialPath(good); err != nil {
			t.Errorf("ValidateInitialPath(%q) = %v, want nil", good, err)
		}
	}
	for _, bad := range []string{"", "index.html", "//evil.com", "//evil.com/x", "/ok\r\nHeader: x", "/ok\nline", "/ok\x00", "/\\evil.com", "/\t/evil.com", "/ok\x1f", "/ok\x7f"} {
		if err := ValidateInitialPath(bad); !errors.Is(err, ErrInvalidPreviewPath) {
			t.Errorf("ValidateInitialPath(%q) = %v, want ErrInvalidPreviewPath", bad, err)
		}
	}

	sb := PreviewGrant{
		ID: "p1", TargetKind: TargetSandbox, WorldID: "w1", Owner: "o1",
		Port: 3000, InitialPath: "/", ExpiresAt: t0.Add(time.Hour), CreatedAt: t0,
	}
	if err := sb.Validate(); err != nil {
		t.Fatalf("valid sandbox grant failed: %v", err)
	}
	if !sb.Active(t0) || sb.Active(t0.Add(time.Hour)) {
		t.Fatal("Active window check failed")
	}
	sb.RevokedAt = t0.Add(time.Minute)
	if sb.Active(t0) {
		t.Fatal("revoked grant reported active")
	}

	lh := PreviewGrant{
		ID: "p2", TargetKind: TargetLocalHost, MachineID: "m-local", Owner: "o1",
		Port: 5173, InitialPath: "/app", ExpiresAt: t0.Add(time.Hour), CreatedAt: t0,
	}
	if err := lh.Validate(); err != nil {
		t.Fatalf("valid local_host grant failed: %v", err)
	}

	badPort := sb
	badPort.RevokedAt = time.Time{}
	badPort.Port = 0
	if err := badPort.Validate(); !errors.Is(err, ErrInvalidPreviewPort) {
		t.Fatalf("port 0 err = %v, want ErrInvalidPreviewPort", err)
	}

	badTarget := lh
	badTarget.WorldID = "w1"
	if err := badTarget.Validate(); !errors.Is(err, ErrInvalidPreview) {
		t.Fatalf("local_host with world_id err = %v, want ErrInvalidPreview", err)
	}

	tk := PreviewTicket{Nonce: "n1", PreviewID: "p1", Owner: "o1", ExpiresAt: t0.Add(time.Minute)}
	if !tk.Consumable(t0) || tk.Consumable(t0.Add(time.Minute)) {
		t.Fatal("Consumable window check failed")
	}
	tk.UsedAt = t0
	if tk.Consumable(t0) {
		t.Fatal("used ticket reported consumable")
	}
}
