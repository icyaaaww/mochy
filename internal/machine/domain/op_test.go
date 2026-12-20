package domain

import "testing"

func TestPreviewRequiresDeviceSupport(t *testing.T) {
	if SupportsPreview(OriginPaired, ProtoPreview, Capabilities{Process: true}) || SupportsPreview(OriginPaired, ProtoRename, Capabilities{Preview: true}) {
		t.Fatal("preview requires both the device capability and the negotiated version")
	}
	if !SupportsPreview(OriginPaired, ProtoPreview, Capabilities{Preview: true}) || !SupportsPreview(OriginLocal, ProtocolVersion{}, Capabilities{}) {
		t.Fatal("preview unavailable for a supported device")
	}
}
