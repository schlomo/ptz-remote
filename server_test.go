package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schlomo/ptz-remote/camera"
)

const testToken = "secret-token"

type fakeCamera struct {
	mu    sync.Mutex
	state camera.State
}

func newFakeCamera() *fakeCamera {
	return &fakeCamera{state: camera.State{
		Name: "fake",
		Pan:  &camera.Axis{Min: -90, Max: 90, Step: 1},
		Tilt: &camera.Axis{Min: -30, Max: 30, Step: 1},
		Zoom: &camera.Axis{Min: 100, Max: 400, Step: 1, Default: 100, Value: 100},
	}}
}

func (f *fakeCamera) State() (camera.State, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.state
	p, t, z := *s.Pan, *s.Tilt, *s.Zoom
	s.Pan, s.Tilt, s.Zoom = &p, &t, &z
	return s, nil
}

func (f *fakeCamera) Set(m camera.Move) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range []struct {
		target *float64
		axis   *camera.Axis
	}{{m.Pan, f.state.Pan}, {m.Tilt, f.state.Tilt}, {m.Zoom, f.state.Zoom}} {
		if x.target != nil {
			x.axis.Value = *x.target
		}
	}
	return nil
}

func (f *fakeCamera) Close() error { return nil }

// moveExternally simulates someone using the camera's own joystick or app.
func (f *fakeCamera) moveExternally(pan float64) {
	f.mu.Lock()
	f.state.Pan.Value = pan
	f.mu.Unlock()
}

func setup(t *testing.T) (*fakeCamera, *server, *httptest.Server) {
	t.Helper()
	cam := newFakeCamera()
	srv, err := newServer(cam, testToken, filepath.Join(t.TempDir(), "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.handler())
	t.Cleanup(ts.Close)
	return cam, srv, ts
}

func do(t *testing.T, ts *httptest.Server, method, path, token, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

// poller long-polls like a page does and returns a function yielding each
// new snapshot.
func poller(t *testing.T, ts *httptest.Server, id string) func() snapshot {
	t.Helper()
	var version uint64
	return func() snapshot {
		t.Helper()
		res := do(t, ts, "GET", fmt.Sprintf("/api/state?since=%d&viewer=%s", version, id), testToken, "")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("poll: %d", res.StatusCode)
		}
		var s snapshot
		if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
		version = s.Version
		return s
	}
}

// nextMatching polls until cond holds.
func nextMatching(t *testing.T, next func() snapshot, cond func(snapshot) bool) snapshot {
	t.Helper()
	for range 10 {
		if s := next(); cond(s) {
			return s
		}
	}
	t.Fatal("expected snapshot never arrived")
	return snapshot{}
}

func TestOnlyPTZEndpointsExist(t *testing.T) {
	_, _, ts := setup(t)
	for _, c := range []struct {
		method, path, token string
		want                int
	}{
		{"GET", "/", "", http.StatusOK},
		{"GET", "/api/state?since=0&viewer=abcdefgh", "", http.StatusUnauthorized},
		{"GET", "/api/state?since=0&viewer=abcdefgh", "wrong", http.StatusUnauthorized},
		{"GET", "/api/state?since=0&viewer=x", testToken, http.StatusBadRequest},
		{"GET", "/api/state?since=-1&viewer=abcdefgh", testToken, http.StatusBadRequest},
		{"GET", "/api/state?since=0&viewer=../../../etc", testToken, http.StatusBadRequest},
		{"GET", "/api/state?since=0&viewer=abcdefgh&rtt=-1", testToken, http.StatusBadRequest},
		{"GET", "/api/state?since=0&viewer=abcdefgh&rtt=fast", testToken, http.StatusBadRequest},
		{"GET", "/api/state?since=0&viewer=abcdefgh&rtt=60001", testToken, http.StatusBadRequest},
		{"POST", "/api/move", "", http.StatusUnauthorized},
		{"POST", "/api/preset", "wrong", http.StatusUnauthorized},
		{"GET", "/api/move", testToken, http.StatusMethodNotAllowed},
		{"GET", "/index.html", "", http.StatusNotFound},
		{"GET", "/../etc/passwd", "", http.StatusNotFound},
		{"GET", "/api/events", testToken, http.StatusNotFound},
	} {
		if res := do(t, ts, c.method, c.path, c.token, ""); res.StatusCode != c.want {
			t.Errorf("%s %s token=%q: got %d, want %d", c.method, c.path, c.token, res.StatusCode, c.want)
		}
	}
	res := do(t, ts, "GET", "/", "", "")
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("missing CSP: %q", csp)
	}
}

func TestMoveIsClampedAndSeenByAllViewers(t *testing.T) {
	cam, _, ts := setup(t)
	alice, bob := poller(t, ts, "alice-0001"), poller(t, ts, "bob-00001")
	alice()
	bob()

	if res := do(t, ts, "POST", "/api/move", testToken, `{"pan":500,"zoom":200}`); res.StatusCode != http.StatusNoContent {
		t.Fatalf("move: %d", res.StatusCode)
	}
	moved := func(s snapshot) bool { return s.Camera.Pan.Value == 90 && s.Camera.Zoom.Value == 200 }
	nextMatching(t, alice, moved)
	nextMatching(t, bob, moved)
	if s, _ := cam.State(); s.Pan.Value != 90 {
		t.Fatalf("camera not clamped: %v", s.Pan.Value)
	}
}

func TestExternalChangesReachViewers(t *testing.T) {
	cam, srv, ts := setup(t)
	next := poller(t, ts, "viewer-001")
	next()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go srv.watch(ctx, 10*time.Millisecond)

	cam.moveExternally(-42)
	nextMatching(t, next, func(s snapshot) bool { return s.Camera.Pan.Value == -42 })
}

func TestPresetsAreSharedAndRecalled(t *testing.T) {
	cam, _, ts := setup(t)
	next := poller(t, ts, "viewer-001")

	do(t, ts, "POST", "/api/move", testToken, `{"pan":10,"tilt":5}`)
	if res := do(t, ts, "POST", "/api/preset", testToken, `{"slot":"2","action":"save"}`); res.StatusCode != http.StatusNoContent {
		t.Fatalf("save: %d", res.StatusCode)
	}
	nextMatching(t, next, func(s snapshot) bool { _, ok := s.Presets["2"]; return ok })

	do(t, ts, "POST", "/api/move", testToken, `{"pan":0,"tilt":0}`)
	do(t, ts, "POST", "/api/preset", testToken, `{"slot":"2","action":"recall"}`)
	if s, _ := cam.State(); s.Pan.Value != 10 || s.Tilt.Value != 5 {
		t.Fatalf("recall went to %v/%v", s.Pan.Value, s.Tilt.Value)
	}
}

func TestRejectsMalformedRequests(t *testing.T) {
	_, _, ts := setup(t)
	for _, c := range []struct{ path, body string }{
		{"/api/move", `{"pan":"left"}`},
		{"/api/move", `{"pan":1,"exec":"rm -rf /"}`},
		{"/api/move", `{"pan":` + strings.Repeat("1", 2000) + `}`},
		{"/api/preset", `{"slot":"9","action":"save"}`},
		{"/api/preset", `{"slot":"4","action":"save"}`},
		{"/api/preset", `{"slot":"../../x","action":"save"}`},
		{"/api/preset", `{"slot":"1","action":"delete"}`},
	} {
		if res := do(t, ts, "POST", c.path, testToken, c.body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s %s: got %d, want 400", c.path, c.body[:min(len(c.body), 40)], res.StatusCode)
		}
	}
	if res := do(t, ts, "POST", "/api/preset", testToken, `{"slot":"3","action":"recall"}`); res.StatusCode != http.StatusNotFound {
		t.Errorf("empty preset: got %d", res.StatusCode)
	}
}

func TestPollWaitsForChange(t *testing.T) {
	_, _, ts := setup(t)
	next := poller(t, ts, "waiter-01")
	first := next()
	go func() {
		time.Sleep(200 * time.Millisecond)
		do(t, ts, "POST", "/api/move", testToken, `{"pan":7}`)
	}()
	start := time.Now()
	s := next()
	if s.Version <= first.Version || s.Camera.Pan.Value != 7 {
		t.Fatalf("got version %d pan %v", s.Version, s.Camera.Pan.Value)
	}
	if waited := time.Since(start); waited < 150*time.Millisecond || waited > pollTimeout/2 {
		t.Fatalf("poll returned after %v", waited)
	}
}

func TestViewersAreCountedAndCapped(t *testing.T) {
	_, srv, ts := setup(t)
	poller(t, ts, "viewer-aaa")()
	if s := poller(t, ts, "viewer-bbb")(); s.Viewers != 2 {
		t.Fatalf("got %d viewers", s.Viewers)
	}
	for i := range maxViewers + 5 {
		poller(t, ts, fmt.Sprintf("flood-%04d", i))()
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if len(srv.viewers) != maxViewers {
		t.Fatalf("viewer map grew to %d", len(srv.viewers))
	}
}

func TestParkedPollsAreBounded(t *testing.T) {
	_, srv, ts := setup(t)
	for range maxWaiting {
		srv.waiting <- struct{}{}
	}
	start := time.Now()
	poller(t, ts, "late-viewer")() // gets the initial snapshot at once anyway
	next := poller(t, ts, "late-viewer")
	next()
	next() // would normally park; must answer immediately when full
	if time.Since(start) > time.Second {
		t.Fatal("poll parked although the server was full")
	}
}

func TestCSPAllowsOnlyThePageScript(t *testing.T) {
	if strings.Contains(contentSecurityPolicy, "unsafe-inline';") && strings.Contains(contentSecurityPolicy, "script-src 'unsafe-inline'") {
		t.Fatal("scripts must not be unsafe-inline")
	}
	if !strings.Contains(contentSecurityPolicy, "script-src 'sha256-") {
		t.Fatalf("no script hash in %q", contentSecurityPolicy)
	}
}

func TestViewerStatsSummarizeReportedLatency(t *testing.T) {
	_, srv, ts := setup(t)
	if st := srv.viewerStats(); st != (viewerStats{}) {
		t.Fatalf("no viewers yet, got %+v", st)
	}
	for _, q := range []string{"viewer=slow-0001&rtt=300", "viewer=fast-0001&rtt=20", "viewer=new-00001", "viewer=fast-0001"} {
		if res := do(t, ts, "GET", "/api/state?since=0&"+q, testToken, ""); res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", q, res.StatusCode)
		}
	}
	want := viewerStats{Count: 3, Measured: 2, Min: 20 * time.Millisecond, Avg: 160 * time.Millisecond, Max: 300 * time.Millisecond}
	if st := srv.viewerStats(); st != want {
		t.Fatalf("got %+v, want %+v", st, want)
	}
}

func TestDriveStepsAtRateAndExpires(t *testing.T) {
	cam, srv, ts := setup(t)
	if res := do(t, ts, "POST", "/api/drive", testToken, `{"pan":10,"tilt":-1000}`); res.StatusCode != http.StatusNoContent {
		t.Fatalf("drive: %d", res.StatusCode)
	}
	start := srv.drive.last
	step := func(after time.Duration) camera.State {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if err := srv.driveStepLocked(start.Add(after)); err != nil {
			t.Fatal(err)
		}
		s, _ := cam.State()
		return s
	}
	if s := step(500 * time.Millisecond); s.Pan.Value != 5 || s.Tilt.Value != -30 {
		t.Fatalf("after 0.5 s at 10°/s, tilt clamped to its limit: pan %v tilt %v", s.Pan.Value, s.Tilt.Value)
	}
	if s := step(driveTimeout + time.Millisecond); s.Pan.Value != 5 {
		t.Fatalf("drive continued past its timeout: pan %v", s.Pan.Value)
	}
}

func TestDriveStopsOnZeroRateAndOnMoves(t *testing.T) {
	_, srv, ts := setup(t)
	for _, stop := range []struct{ path, body string }{
		{"/api/drive", `{"pan":0,"tilt":0}`},
		{"/api/move", `{"pan":3}`},
	} {
		do(t, ts, "POST", "/api/drive", testToken, `{"pan":10}`)
		if srv.drive.until.IsZero() {
			t.Fatal("drive did not start")
		}
		do(t, ts, "POST", stop.path, testToken, stop.body)
		if !srv.drive.until.IsZero() {
			t.Fatalf("%s %s did not stop the drive", stop.path, stop.body)
		}
	}
	if res := do(t, ts, "POST", "/api/drive", testToken, `{"pan":1,"zoom":2}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", res.StatusCode)
	}
}

func TestEndReachesWaitingPages(t *testing.T) {
	cam, srv, ts := setup(t)
	next := poller(t, ts, "viewer-end")
	next()
	go func() {
		time.Sleep(100 * time.Millisecond)
		srv.end()
	}()
	if s := next(); !s.Ended {
		t.Fatalf("waiting page did not learn the session ended: %+v", s)
	}
	cam.moveExternally(42)
	srv.mu.Lock()
	srv.refreshLocked()
	srv.mu.Unlock()
	if s := poller(t, ts, "late-viewer")(); !s.Ended {
		t.Fatal("a later snapshot forgot that the session ended")
	}
}

func TestEndedSessionRefusesChanges(t *testing.T) {
	_, srv, ts := setup(t)
	srv.end()
	for path, body := range map[string]string{
		"/api/move":   `{"pan":10}`,
		"/api/drive":  `{"pan":10}`,
		"/api/preset": `{"slot":"1","action":"save"}`,
	} {
		if res := do(t, ts, "POST", path, testToken, body); res.StatusCode != http.StatusGone {
			t.Errorf("%s after end: %d, want 410", path, res.StatusCode)
		}
	}
}

func TestCameraTroubleLogsOnlyLastingFailures(t *testing.T) {
	var out strings.Builder
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	var c cameraTrouble
	t0 := time.Now()
	aborted := errors.New("aborted")

	if c.failed(aborted, t0) || c.failed(aborted, t0.Add(time.Second)) {
		t.Fatal("a short hiccup counts as trouble")
	}
	c.ok()
	if out.Len() != 0 {
		t.Fatalf("hiccup was logged: %q", out.String())
	}

	if c.failed(aborted, t0) || !c.failed(aborted, t0.Add(troubleAfter)) {
		t.Fatal("lasting failure not reported")
	}
	c.failed(aborted, t0.Add(troubleAfter+time.Second))
	c.ok()
	if got := strings.Count(out.String(), "camera: aborted"); got != 1 {
		t.Fatalf("logged %d times: %q", got, out.String())
	}
	if !strings.Contains(out.String(), "working again") {
		t.Fatalf("recovery not logged: %q", out.String())
	}
}
