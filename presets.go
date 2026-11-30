package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"github.com/schlomo/ptz-remote/camera"
)

// presetStore keeps saved positions per camera in a JSON file so they
// survive restarts. An empty path keeps them in memory only.
type presetStore struct {
	path   string
	camera string

	mu  sync.Mutex
	all map[string]map[string]camera.Move // camera name -> slot -> position
}

func defaultPresetPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "ptz-remote", "presets.json")
}

func loadPresets(path, cameraName string) (*presetStore, error) {
	p := &presetStore{path: path, camera: cameraName, all: map[string]map[string]camera.Move{}}
	if path == "" {
		return p, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &p.all)
	}
	if err == nil && p.all == nil {
		err = errors.New("no presets in it")
	}
	if err != nil {
		log.Printf("ignoring unreadable presets file %q: %v", path, err)
		p.all = map[string]map[string]camera.Move{}
	}
	return p, nil
}

func (p *presetStore) get(slot string) (camera.Move, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m, ok := p.all[p.camera][slot]
	return m, ok
}

func (p *presetStore) allForCamera() map[string]camera.Move {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.all[p.camera])
}

// save stores m in slot; memory changes only once the file is written.
func (p *presetStore) save(slot string, m camera.Move) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := maps.Clone(p.all)
	slots := maps.Clone(next[p.camera])
	if slots == nil {
		slots = map[string]camera.Move{}
	}
	slots[slot] = m
	next[p.camera] = slots
	if err := p.writeLocked(next); err != nil {
		return err
	}
	p.all = next
	return nil
}

func (p *presetStore) writeLocked(all map[string]map[string]camera.Move) error {
	if p.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o700); err != nil {
		return err
	}
	// Write-then-rename keeps the old file intact if we crash mid-write.
	tmp, err := os.CreateTemp(filepath.Dir(p.path), ".presets-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil { // survive power loss between write and rename
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p.path)
}
