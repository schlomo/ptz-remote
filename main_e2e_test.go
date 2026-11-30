package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestBinaryWithDemoCamera builds the real binary and drives it over
// HTTP like a page does, from start to Ctrl+C.
func TestBinaryWithDemoCamera(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "ptz-remote")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	cmd := exec.Command(bin, "--camera", "builtin-demo", "--listen", "127.0.0.1:0")
	// Saved positions go to a throwaway config dir, apart from the binary.
	home := filepath.Join(dir, "home")
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home, "APPDATA="+home)
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	link, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("no link on stdout: %v\n%s", err, stderr.String())
	}
	base, token, _ := strings.Cut(strings.TrimSpace(link), "/#")

	call := func(method, path, auth, body string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	expect := func(res *http.Response, status int) {
		t.Helper()
		if res.StatusCode != status {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("%s %s: %d %s, want %d\nptz-remote log:\n%s", res.Request.Method, res.Request.URL.Path, res.StatusCode, b, status, stderr.String())
		}
	}
	state := func(since uint64) snapshot {
		t.Helper()
		res := call("GET", "/api/state?since="+strconv.FormatUint(since, 10)+"&viewer=e2e-viewer-1", token, "")
		expect(res, http.StatusOK)
		var s snapshot
		if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	waitFor := func(what string, cond func(snapshot) bool) snapshot {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if s := state(0); cond(s) {
				return s
			}
		}
		t.Fatalf("timed out waiting for %s", what)
		return snapshot{}
	}

	page := call("GET", "/", "", "")
	expect(page, http.StatusOK)
	if csp := page.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'sha256-") {
		t.Fatalf("CSP: %q", csp)
	}
	expect(call("GET", "/api/state?since=0", "wrong-token", ""), http.StatusUnauthorized)

	expect(call("POST", "/api/move", token, `{"pan":40,"tilt":20}`), http.StatusNoContent)
	waitFor("move", func(s snapshot) bool { return s.Camera.Pan.Value == 40 && s.Camera.Tilt.Value == 20 })

	expect(call("POST", "/api/preset", token, `{"slot":"1","action":"save"}`), http.StatusNoContent)
	expect(call("POST", "/api/drive", token, `{"pan":-60}`), http.StatusNoContent)
	waitFor("drive", func(s snapshot) bool { return s.Camera.Pan.Value < 35 })
	expect(call("POST", "/api/preset", token, `{"slot":"1","action":"recall"}`), http.StatusNoContent)
	waitFor("recall", func(s snapshot) bool { return s.Camera.Pan.Value == 40 && s.Presets["1"].Pan != nil })

	if runtime.GOOS == "windows" {
		return // no Ctrl+C for a single process; Cleanup kills it
	}
	waiting := make(chan snapshot)
	version := state(0).Version
	go func() { waiting <- state(version) }()
	time.Sleep(200 * time.Millisecond)
	cmd.Process.Signal(syscall.SIGTERM)
	if s := <-waiting; !s.Ended {
		t.Fatalf("waiting page did not learn the session ended: %+v", s)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("exit: %v\n%s", err, stderr.String())
	}
}

// lockedBuffer collects the child's stderr while the test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
