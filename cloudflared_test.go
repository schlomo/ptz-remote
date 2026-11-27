package main

import (
	"bytes"
	"compress/gzip"
	"os"
	"testing"
)

func gzipped(t *testing.T, data string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write([]byte(data))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestUnpackCloudflared(t *testing.T) {
	dir := t.TempDir()
	path, err := unpackCloudflared(dir, gzipped(t, "binary v1"), "2026.1.0")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(got) != "binary v1" || (info.Mode().Perm()&0o100 == 0 && os.PathSeparator == '/') {
		t.Fatalf("unpacked %q mode %v", got, info.Mode())
	}
	again, err := unpackCloudflared(dir, gzipped(t, "binary v1"), "2026.1.0")
	if err != nil || again != path {
		t.Fatalf("second unpack: %q %v", again, err)
	}
	other, _ := unpackCloudflared(dir, gzipped(t, "binary v2"), "2026.1.0")
	if other == path {
		t.Fatal("a different bundle reused the old file")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatalf("left %d files behind", len(entries))
	}
}

func TestUnpackCloudflaredRejectsCorruptBundle(t *testing.T) {
	if _, err := unpackCloudflared(t.TempDir(), []byte("not gzip"), "x"); err == nil {
		t.Fatal("corrupt bundle accepted")
	}
}
