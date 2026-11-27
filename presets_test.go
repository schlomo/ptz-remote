package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/schlomo/ptz-remote/camera"
)

func TestPresetsPersistPerCamera(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "presets.json")
	a, _ := loadPresets(path, "cam A")
	pan := 12.0
	if err := a.save("1", camera.Move{Pan: &pan}); err != nil {
		t.Fatal(err)
	}
	if m, ok := mustLoad(t, path, "cam A").get("1"); !ok || *m.Pan != 12 {
		t.Fatalf("not persisted: %+v", m)
	}
	if _, ok := mustLoad(t, path, "cam B").get("1"); ok {
		t.Fatal("presets leaked across cameras")
	}
}

func TestCorruptPresetsFileDoesNotBlockStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "presets.json")
	os.WriteFile(path, []byte("{truncated"), 0o600)
	if all := mustLoad(t, path, "cam").allForCamera(); len(all) != 0 {
		t.Fatalf("got %v", all)
	}
}

func mustLoad(t *testing.T, path, cam string) *presetStore {
	t.Helper()
	p, err := loadPresets(path, cam)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNullPresetsFileStillSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "presets.json")
	os.WriteFile(path, []byte("null"), 0o600)
	pan := 1.0
	if err := mustLoad(t, path, "cam").save("1", camera.Move{Pan: &pan}); err != nil {
		t.Fatal(err)
	}
}

func TestFailedSaveKeepsMemoryAsOnDisk(t *testing.T) {
	dir := t.TempDir()
	p := mustLoad(t, filepath.Join(dir, "presets.json"), "cam")
	os.Chmod(dir, 0o500)
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	pan := 1.0
	if err := p.save("1", camera.Move{Pan: &pan}); err == nil {
		t.Skip("directory is writable anyway (running as root?)")
	}
	if _, ok := p.get("1"); ok {
		t.Fatal("unsaved preset is visible")
	}
}
