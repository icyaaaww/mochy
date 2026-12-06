package domain

import (
	"archive/zip"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var updateZones = flag.Bool("update-zones", false, "rewrite zones.txt from the toolchain's tzdata")

// The list is the toolchain's embedded tzdata, name for name, and each of
// its entries loads from that data alone, whatever the host has.
func TestZoneListIsTheEmbeddedTZData(t *testing.T) {
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatalf("go env GOROOT: %v", err)
	}
	z, err := zip.OpenReader(filepath.Join(strings.TrimSpace(string(root)), "lib", "time", "zoneinfo.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := z.Close(); err != nil {
			t.Error(err)
		}
	}()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := time.LoadLocationFromTZData(f.Name, data); err != nil {
			t.Errorf("%s does not load from the embedded data: %v", f.Name, err)
		}
	}
	slices.Sort(names)
	want := strings.Join(names, "\n") + "\n"
	if *updateZones {
		if err := os.WriteFile("zones.txt", []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if zoneList != want {
		t.Fatal("zones.txt differs from the toolchain's tzdata; rerun with -update-zones")
	}
}

func TestParseTimeZone(t *testing.T) {
	for _, name := range []string{"Asia/Shanghai", "America/New_York", "Australia/Lord_Howe", "Asia/Calcutta", "US/Eastern", "UTC", "Etc/GMT+8"} {
		if got, err := ParseTimeZone(name); err != nil || string(got) != name {
			t.Errorf("ParseTimeZone(%q) = %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"", "Local", "posixrules", "./Asia/Shanghai", "/usr/share/zoneinfo/UTC", "../UTC",
		"Asia//Shanghai", "Asia/Shanghai/", "asia/shanghai", " Asia/Shanghai", "posix/Asia/Shanghai", "right/UTC",
		"America/Not_A_Zone", "+VERSION", "zone.tab"} {
		if _, err := ParseTimeZone(name); !errors.Is(err, ErrInvalidTimeZone) {
			t.Errorf("ParseTimeZone(%q) = %v", name, err)
		}
	}
}
