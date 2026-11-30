package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeCloudflaredVersion = "2099.1.0"

// fakeRelease serves a ptz-remote release built from this checkout and a
// pinned fake cloudflared, the way GitHub serves the real ones.
type fakeRelease struct {
	*httptest.Server
	mu         sync.Mutex
	files      map[string][]byte
	downloaded []string
}

func (f *fakeRelease) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	f.downloaded = append(f.downloaded, r.URL.Path)
	w.Write(data)
}

func (f *fakeRelease) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.downloaded
	f.downloaded = nil
	return d
}

func goBuild(t *testing.T, out, pkg string) []byte {
	t.Helper()
	if b, err := exec.Command("go", "build", "-ldflags", "-X main.version=v9.9.9-test", "-o", out, pkg).CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sha(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func newFakeRelease(t *testing.T) *fakeRelease {
	dir := t.TempDir()
	exe := map[bool]string{true: ".exe"}[runtime.GOOS == "windows"]
	asset := "ptz-remote-" + runtime.GOOS + "-" + runtime.GOARCH + exe
	binary := goBuild(t, filepath.Join(dir, asset), ".")
	cloudflared := goBuild(t, filepath.Join(dir, "cloudflared"+exe), "./testdata/fakecloudflared")

	cfAsset := map[string]string{
		"darwin":  "cloudflared-darwin-" + runtime.GOARCH + ".tgz",
		"linux":   "cloudflared-linux-" + runtime.GOARCH,
		"windows": "cloudflared-windows-amd64.exe",
	}[runtime.GOOS]
	if runtime.GOOS == "darwin" {
		cloudflared = tgz(t, "cloudflared", cloudflared)
	}
	f := &fakeRelease{files: map[string][]byte{
		"/release/" + asset:         binary,
		"/release/SHA256SUMS":       []byte(sha(binary) + "  " + asset + "\n"),
		"/release/cloudflared.lock": []byte(fmt.Sprintf("# pinned\nversion %s\n%s  %s\n", fakeCloudflaredVersion, sha(cloudflared), cfAsset)),
		"/cloudflared/" + fakeCloudflaredVersion + "/" + cfAsset: cloudflared,
	}}
	f.Server = httptest.NewServer(f)
	t.Cleanup(f.Close)
	return f
}

func tgz(t *testing.T, name string, data []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	tw.Write(data)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// launch runs run.sh or run.ps1 the way the README's one-liners do: the
// script arrives on stdin, options follow it.
func launch(t *testing.T, f *fakeRelease, cache string, args ...string) (string, error) {
	t.Helper()
	// A launcher that ignores the fake release would run a real ptz-remote
	// for good; the timeout ends that.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = "'" + strings.ReplaceAll(a, "'", "''") + "'"
		}
		cmd = exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command",
			"& ([scriptblock]::Create([Console]::In.ReadToEnd())) "+strings.Join(quoted, " ")+"; exit $LASTEXITCODE")
		cmd.Stdin = mustOpen(t, "run.ps1")
	} else {
		cmd = exec.CommandContext(ctx, "sh", append([]string{"-s", "--"}, args...)...)
		cmd.Stdin = mustOpen(t, "run.sh")
	}
	// Windows PowerShell cannot load its own modules from the PSModulePath
	// that pwsh (CI's shell) passes down; a real console has none of that.
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(strings.ToUpper(kv), "PSMODULEPATH=")
	})
	cmd.Env = append(env,
		"XDG_CACHE_HOME="+cache, "LOCALAPPDATA="+cache,
		"PTZ_REMOTE_RELEASE="+f.URL+"/release",
		"PTZ_REMOTE_CLOUDFLARED_RELEASES="+f.URL+"/cloudflared",
	)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("launcher still running after 2 minutes:\n%s", out)
	}
	return string(out), err
}

func mustOpen(t *testing.T, name string) *os.File {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func TestLaunchersFetchVerifyAndRun(t *testing.T) {
	if testing.Short() {
		t.Skip("builds binaries")
	}
	f := newFakeRelease(t)
	cache := t.TempDir()

	// The pinned cloudflared comes first on PATH, ahead of any installed one.
	out, err := launch(t, f, cache, "--camera", "builtin-demo", "--tunnel", "cloudflared", "--listen", "127.0.0.1:0")
	if err == nil || !strings.Contains(out, "cloudflared exited: exit status 3") {
		t.Fatalf("ptz-remote did not run the fetched cloudflared: %v\n%s", err, out)
	}
	if got := strings.Join(f.take(), " "); !strings.Contains(got, "/release/ptz-remote-") || !strings.Contains(got, "/cloudflared/"+fakeCloudflaredVersion+"/") {
		t.Fatalf("first run downloaded %s", got)
	}

	// Cached binaries are reused; options with spaces arrive intact.
	out, err = launch(t, f, cache, "--tunnel", "carrier pigeon")
	if err == nil || !strings.Contains(out, `unknown --tunnel "carrier pigeon"`) {
		t.Fatalf("options did not reach ptz-remote: %v\n%s", err, out)
	}
	for _, path := range f.take() {
		if !strings.HasSuffix(path, "SHA256SUMS") && !strings.HasSuffix(path, "cloudflared.lock") {
			t.Errorf("cached file downloaded again: %s", path)
		}
	}

	if out, err = launch(t, f, cache, "--version"); err != nil || !strings.Contains(out, "v9.9.9-test") {
		t.Fatalf("--version: %v\n%s", err, out)
	}
}

func TestLaunchersRefuseTamperedDownloads(t *testing.T) {
	if testing.Short() {
		t.Skip("builds binaries")
	}
	for _, prefix := range []string{"/release/ptz-remote-", "/cloudflared/"} {
		f := newFakeRelease(t)
		f.mu.Lock()
		for path, data := range f.files {
			if strings.HasPrefix(path, prefix) {
				f.files[path] = append(bytes.Clone(data), 0)
			}
		}
		f.mu.Unlock()
		out, err := launch(t, f, t.TempDir(), "--version")
		if err == nil || !strings.Contains(out, "checksum mismatch") || strings.Contains(out, "v9.9.9-test") {
			t.Errorf("tampered %s* accepted: %v\n%s", prefix, err, out)
		}
	}
}
