package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/schlomo/ptz-remote/camera"
)

//go:embed web/index.html
var indexHTML []byte

const (
	maxBodyBytes = 1024
	presetSlots  = 3
	maxViewers   = 32               // beyond this, the longest-idle viewer is forgotten
	maxWaiting   = 64               // concurrent long polls; extra polls answer at once
	pollTimeout  = 25 * time.Second // well below typical proxy idle timeouts
	viewerExpiry = 40 * time.Second
	maxRTT       = time.Minute // larger reported round trips are rejected
	maxDriveRate = 180.0       // degrees per second
	driveTimeout = time.Second // a drive stops unless the page renews it
	driveTick    = 50 * time.Millisecond
)

var viewerID = regexp.MustCompile(`^[A-Za-z0-9-]{8,64}$`)

// contentSecurityPolicy allows exactly the page's own inline script by hash.
var contentSecurityPolicy = func() string {
	_, rest, _ := bytes.Cut(indexHTML, []byte("<script>"))
	script, _, _ := bytes.Cut(rest, []byte("</script>"))
	sum := sha256.Sum256(script)
	return fmt.Sprintf("default-src 'none'; script-src 'sha256-%s'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
		base64.StdEncoding.EncodeToString(sum[:]))
}()

// snapshot is what every page sees. Version increases with every change.
type snapshot struct {
	Version uint64                 `json:"version"`
	Camera  camera.State           `json:"camera"`
	Presets map[string]camera.Move `json:"presets"`
	Viewers int                    `json:"viewers"`
	Ended   bool                   `json:"ended,omitempty"` // the session is over; pages say so
}

// server shares one camera between all holders of the token. All camera
// access is serialized by mu. Pages long-poll for new snapshot versions,
// which works through every proxy (Cloudflare quick tunnels drop streams).
type server struct {
	token   string
	presets *presetStore
	waiting chan struct{} // semaphore for parked long polls

	mu      sync.Mutex
	cam     camera.Camera
	state   camera.State
	current snapshot
	changed chan struct{} // closed and replaced on every new version
	viewers map[string]viewer
	drive   drive
	ended   bool

	watchTrouble, steerTrouble cameraTrouble
}

// troubleAfter is how long camera requests must keep failing before a
// background loop reports it. The Osmo aborts a request now and then, even
// after retries; the next one works.
const troubleAfter = 2 * time.Second

// cameraTrouble tracks failing camera requests of one background loop. It
// logs only lasting failures, a repeated message at most once a minute, and
// when the camera works again.
type cameraTrouble struct {
	since, reported time.Time
	last            string
}

// failed records err and reports whether the camera has been failing for
// troubleAfter.
func (c *cameraTrouble) failed(err error, now time.Time) bool {
	if c.since.IsZero() {
		c.since = now
	}
	if now.Sub(c.since) < troubleAfter {
		return false
	}
	if msg := err.Error(); msg != c.last || now.Sub(c.reported) > time.Minute {
		log.Printf("camera: %v", err)
		c.last, c.reported = msg, now
	}
	return true
}

func (c *cameraTrouble) ok() {
	if !c.reported.IsZero() {
		log.Print("camera: working again")
	}
	*c = cameraTrouble{}
}

// drive steers pan/tilt at a constant rate. The camera runs to any absolute
// target at its own (fast) speed, so the server feeds it small steps every
// driveTick; pages only send rates, which keeps motion smooth however slow
// the tunnel is.
type drive struct {
	pan, tilt   float64 // degrees per second
	toPan       float64 // targets advanced on every step
	toTilt      float64
	until, last time.Time
}

// driveRequest is the body of POST /api/drive; zero rates stop.
type driveRequest struct {
	Pan  float64 `json:"pan"`
	Tilt float64 `json:"tilt"`
}

// viewer is one open page. rtt is the round trip the page last measured to
// this server, through the tunnel; zero until it reports one.
type viewer struct {
	seen time.Time
	rtt  time.Duration
}

// viewerStats summarizes the open pages for the terminal status line.
// Latencies cover only viewers that reported one (Measured).
type viewerStats struct {
	Count, Measured int
	Min, Avg, Max   time.Duration
}

// newServer reads the camera once and loads its saved positions from
// presetPath ("" keeps them in memory only).
func newServer(cam camera.Camera, token, presetPath string) (*server, error) {
	state, err := cam.State()
	if err != nil {
		return nil, fmt.Errorf("read camera state: %w", err)
	}
	presets, err := loadPresets(presetPath, state.Name)
	if err != nil {
		return nil, fmt.Errorf("load presets: %w", err)
	}
	s := &server{
		cam: cam, token: token, presets: presets, state: state,
		waiting: make(chan struct{}, maxWaiting),
		changed: make(chan struct{}),
		viewers: map[string]viewer{},
	}
	s.publishLocked(state)
	return s, nil
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})
	mux.Handle("GET /api/state", s.authorized(s.poll))
	mux.Handle("POST /api/move", s.authorized(s.move))
	mux.Handle("POST /api/preset", s.authorized(s.preset))
	mux.Handle("POST /api/drive", s.authorized(s.startDrive))
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *server) authorized(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		given, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(given), []byte(s.token)) != 1 {
			http.Error(w, "invalid or missing token", http.StatusUnauthorized)
			return
		}
		next(w, r)
	})
}

// poll answers with the current snapshot once its version is newer than
// ?since=, waiting up to pollTimeout for a change. ?viewer= is a random
// per-page id used only to count viewers; the optional ?rtt= is that page's
// last measured round trip in milliseconds, shown in the terminal.
func (s *server) poll(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("viewer")
	since, err := strconv.ParseUint(q.Get("since"), 10, 64)
	rtt, rttOK := parseRTT(q.Get("rtt"))
	if !viewerID.MatchString(id) || err != nil || !rttOK {
		http.Error(w, "invalid viewer, since or rtt", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.seeViewerLocked(id, rtt)
	current, changed := s.current, s.changed
	s.mu.Unlock()

	if current.Version <= since {
		select {
		case s.waiting <- struct{}{}:
			select {
			case <-changed:
			case <-time.After(pollTimeout):
			case <-r.Context().Done():
			}
			<-s.waiting
		default: // too many parked polls: answer now, the page retries shortly
		}
		s.mu.Lock()
		current = s.current
		s.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(current)
}

func (s *server) move(w http.ResponseWriter, r *http.Request) {
	var m camera.Move
	if !decode(w, r, &m) {
		return
	}
	s.apply(w, m)
}

type presetRequest struct {
	Slot   string `json:"slot"`
	Action string `json:"action"` // "save" or "recall"
}

func (s *server) preset(w http.ResponseWriter, r *http.Request) {
	var req presetRequest
	if !decode(w, r, &req) {
		return
	}
	if !validSlot(req.Slot) {
		http.Error(w, "invalid slot", http.StatusBadRequest)
		return
	}
	switch req.Action {
	case "save":
		respond(w, s.savePreset(req.Slot))
	case "recall":
		m, ok := s.presets.get(req.Slot)
		if !ok {
			http.Error(w, "position "+req.Slot+" is empty", http.StatusNotFound)
			return
		}
		s.apply(w, m)
	default:
		http.Error(w, "invalid action", http.StatusBadRequest)
	}
}

func (s *server) startDrive(w http.ResponseWriter, r *http.Request) {
	var req driveRequest
	if !decode(w, r, &req) {
		return
	}
	limit := func(v float64) float64 { return math.Max(-maxDriveRate, math.Min(maxDriveRate, v)) }
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		respond(w, errEnded)
		return
	}
	if req.Pan == 0 && req.Tilt == 0 {
		s.stopDriveLocked()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.drive.until.IsZero() {
		// start from where the camera is now, not the last watched state
		if err := s.refreshLocked(); err != nil {
			respond(w, err)
			return
		}
		s.drive.toPan, s.drive.toTilt = valueOf(s.state.Pan), valueOf(s.state.Tilt)
		s.drive.last = time.Now()
	}
	s.drive.pan, s.drive.tilt = limit(req.Pan), limit(req.Tilt)
	s.drive.until = time.Now().Add(driveTimeout) // after the lock: slow USB must not eat the renewal
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) stopDriveLocked() {
	s.drive = drive{}
}

// steer runs active drives until ctx ends.
func (s *server) steer(ctx context.Context) {
	t := time.NewTicker(driveTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.mu.Lock()
			if err := s.driveStepLocked(time.Now()); err == nil {
				s.steerTrouble.ok()
			} else if s.steerTrouble.failed(err, time.Now()) {
				s.stopDriveLocked() // the page renews it if the camera recovers
			}
			s.mu.Unlock()
		}
	}
}

// driveStepLocked advances an active drive to time now.
func (s *server) driveStepLocked(now time.Time) error {
	d := &s.drive
	if d.until.IsZero() {
		return nil
	}
	if now.After(d.until) {
		s.stopDriveLocked()
		return nil
	}
	dt := max(0, now.Sub(d.last).Seconds())
	d.last = now
	d.toPan += d.pan * dt
	d.toTilt += d.tilt * dt
	m := camera.Move{}
	if s.state.Pan != nil {
		m.Pan = &d.toPan
	}
	if s.state.Tilt != nil {
		m.Tilt = &d.toTilt
	}
	m = m.Clamped(s.state)
	if m.Pan != nil {
		d.toPan = *m.Pan
	}
	if m.Tilt != nil {
		d.toTilt = *m.Tilt
	}
	return s.cam.Set(m)
}

func valueOf(a *camera.Axis) float64 {
	if a == nil {
		return 0
	}
	return a.Value
}

func (s *server) savePreset(slot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return errEnded
	}
	state, err := s.cam.State()
	if err != nil {
		return err
	}
	if err = s.presets.save(slot, positionOf(state)); err != nil {
		err = fmt.Errorf("%w: %w", errSavePosition, err)
	}
	s.publishLocked(state)
	return err
}

// errEnded answers changes requested after the session ended.
var errEnded = errors.New("the session has ended")

// errSavePosition marks a preset that could not be written to disk.
var errSavePosition = errors.New("could not save the position")

func (s *server) apply(w http.ResponseWriter, m camera.Move) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		respond(w, errEnded)
		return
	}
	s.stopDriveLocked()
	err := s.cam.Set(m.Clamped(s.state))
	if err == nil {
		err = s.refreshLocked()
	}
	respond(w, err)
}

// watch polls the camera so changes made elsewhere (the local DJI app, the
// physical joystick) reach every page too.
func (s *server) watch(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.mu.Lock()
			s.expireViewersLocked()
			if err := s.refreshLocked(); err == nil {
				s.watchTrouble.ok()
			} else {
				s.watchTrouble.failed(err, time.Now())
			}
			s.mu.Unlock()
		}
	}
}

func (s *server) refreshLocked() error {
	state, err := s.cam.State()
	if err != nil {
		return err
	}
	s.publishLocked(state)
	return nil
}

// publishLocked records state and, if anything visible changed, issues a new
// snapshot version and wakes all waiting polls.
func (s *server) publishLocked(state camera.State) {
	s.state = state
	next := snapshot{Version: s.current.Version + 1, Camera: state, Presets: s.presets.allForCamera(), Viewers: len(s.viewers), Ended: s.ended}
	prev := s.current
	prev.Version = next.Version
	a, _ := json.Marshal(prev)
	b, _ := json.Marshal(next)
	if bytes.Equal(a, b) && s.current.Version > 0 {
		return
	}
	s.current = next
	close(s.changed)
	s.changed = make(chan struct{})
}

func parseRTT(text string) (time.Duration, bool) {
	if text == "" {
		return 0, true
	}
	ms, err := strconv.ParseUint(text, 10, 32)
	rtt := time.Duration(ms) * time.Millisecond
	return rtt, err == nil && rtt <= maxRTT
}

// seeViewerLocked records a request from page id; rtt 0 keeps the last known
// round trip.
// end tells every page that the session is over and stops any drive.
func (s *server) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopDriveLocked()
	s.ended = true
	s.publishLocked(s.state)
}

func (s *server) seeViewerLocked(id string, rtt time.Duration) {
	v, known := s.viewers[id]
	v.seen = time.Now()
	if rtt > 0 {
		v.rtt = rtt
	}
	s.viewers[id] = v
	if known {
		return
	}
	if len(s.viewers) > maxViewers {
		oldest := id
		for v, seen := range s.viewers {
			if seen.seen.Before(s.viewers[oldest].seen) {
				oldest = v
			}
		}
		delete(s.viewers, oldest)
	}
	s.publishLocked(s.state)
}

func (s *server) expireViewersLocked() {
	before := len(s.viewers)
	maps.DeleteFunc(s.viewers, func(_ string, v viewer) bool { return time.Since(v.seen) > viewerExpiry })
	if len(s.viewers) != before {
		s.publishLocked(s.state)
	}
}

func (s *server) viewerStats() viewerStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := viewerStats{Count: len(s.viewers)}
	var sum time.Duration
	for _, v := range s.viewers {
		if v.rtt == 0 {
			continue
		}
		if st.Measured == 0 || v.rtt < st.Min {
			st.Min = v.rtt
		}
		st.Max = max(st.Max, v.rtt)
		sum += v.rtt
		st.Measured++
	}
	if st.Measured > 0 {
		st.Avg = sum / time.Duration(st.Measured)
	}
	return st
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		http.Error(w, "invalid request: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func respond(w http.ResponseWriter, err error) {
	if errors.Is(err, errEnded) {
		http.Error(w, err.Error(), http.StatusGone)
		return
	}
	if errors.Is(err, errSavePosition) {
		log.Printf("presets: %v", err)
		http.Error(w, errSavePosition.Error(), http.StatusInternalServerError)
		return
	}
	if err != nil {
		log.Printf("camera: %v", err)
		http.Error(w, "camera error", http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func positionOf(s camera.State) camera.Move {
	value := func(a *camera.Axis) *float64 {
		if a == nil {
			return nil
		}
		v := a.Value
		return &v
	}
	return camera.Move{Pan: value(s.Pan), Tilt: value(s.Tilt), Zoom: value(s.Zoom)}
}

func validSlot(slot string) bool {
	return len(slot) == 1 && slot[0] >= '1' && slot[0] < '1'+presetSlots
}
