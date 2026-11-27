package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// unpackCloudflared writes the gzipped binary into dir unless it is already
// there. The file name carries the version and a hash of the bundle, so a
// rebuilt bundle never reuses a stale or half-written file.
func unpackCloudflared(dir string, gz []byte, version string) (string, error) {
	sum := sha256.Sum256(gz)
	name := fmt.Sprintf("cloudflared-%s-%s", version, hex.EncodeToString(sum[:6]))
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return "", fmt.Errorf("bundled cloudflared: %w", err)
	}
	tmp, err := os.CreateTemp(dir, name+".*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, zr); err != nil {
		tmp.Close()
		return "", fmt.Errorf("unpack cloudflared: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		if _, statErr := os.Stat(path); statErr == nil {
			return path, nil // another ptz-remote unpacked it meanwhile (Windows refuses the rename)
		}
		return "", err
	}
	return path, nil
}
