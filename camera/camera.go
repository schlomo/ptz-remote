// Package camera controls pan, tilt and zoom of PTZ webcams through the
// operating system's native interface: raw UVC requests over IOKit on macOS,
// V4L2 on Linux and DirectShow on Windows.
package camera

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// Axis describes one controllable axis. Pan and tilt are in degrees, zoom is
// in the camera's own units.
type Axis struct {
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Step    float64 `json:"step"`
	Default float64 `json:"default"`
	Value   float64 `json:"value"`
}

func (a Axis) clamp(v float64) float64 {
	return math.Max(a.Min, math.Min(a.Max, v))
}

// State is a snapshot of all axes a camera supports; unsupported axes are nil.
type State struct {
	Name string `json:"name"`
	Pan  *Axis  `json:"pan,omitempty"`
	Tilt *Axis  `json:"tilt,omitempty"`
	Zoom *Axis  `json:"zoom,omitempty"`
}

// Move holds absolute targets; nil fields stay unchanged.
type Move struct {
	Pan  *float64 `json:"pan,omitempty"`
	Tilt *float64 `json:"tilt,omitempty"`
	Zoom *float64 `json:"zoom,omitempty"`
}

// Clamped returns the move limited to the axis ranges of s, dropping targets
// for axes the camera does not have.
func (m Move) Clamped(s State) Move {
	limit := func(target *float64, axis *Axis) *float64 {
		if target == nil || axis == nil {
			return nil
		}
		v := axis.clamp(*target)
		return &v
	}
	return Move{Pan: limit(m.Pan, s.Pan), Tilt: limit(m.Tilt, s.Tilt), Zoom: limit(m.Zoom, s.Zoom)}
}

// Camera is an opened PTZ camera.
type Camera interface {
	State() (State, error)
	Set(Move) error
	Close() error
}

// ErrNotFound is returned when no matching PTZ camera is attached.
var ErrNotFound = errors.New("no PTZ camera found")

// candidate is an attached PTZ-capable camera found by the platform's discover.
type candidate struct {
	name    string
	open    func() (Camera, error)
	release func() // frees resources of a candidate that is not opened; may be nil
}

func releaseAll(cs []candidate) {
	for _, c := range cs {
		if c.release != nil {
			c.release()
		}
	}
}

// Open opens the first PTZ camera whose name contains selector
// (case-insensitive); an empty selector matches any PTZ camera. DemoName
// opens the built-in demo camera.
func Open(selector string) (Camera, error) {
	if selector == DemoName {
		return newDemo(), nil
	}
	found, err := discover()
	if err != nil {
		return nil, err
	}
	if selector == "" {
		return openPreferMechanical(found)
	}
	var names []string
	for i, c := range found {
		if strings.Contains(strings.ToLower(c.name), strings.ToLower(selector)) {
			releaseAll(found[:i])
			releaseAll(found[i+1:])
			return c.open()
		}
		names = append(names, c.name)
	}
	releaseAll(found)
	if len(names) == 0 {
		return nil, ErrNotFound
	}
	return nil, fmt.Errorf("%w matching %q, available: %s", ErrNotFound, selector, strings.Join(names, ", "))
}

// openPreferMechanical opens the first camera with a motorized pan/tilt
// head, or else the first camera, since webcams like the Logitech BRIO also
// report digital pan/tilt.
func openPreferMechanical(found []candidate) (Camera, error) {
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	var first Camera
	for i, c := range found {
		cam, err := c.open()
		if err != nil {
			if first != nil {
				first.Close()
			}
			releaseAll(found[i+1:])
			return nil, fmt.Errorf("%q: %w", c.name, err)
		}
		s, err := cam.State()
		if err == nil && s.Mechanical() {
			if first != nil {
				first.Close()
			}
			releaseAll(found[i+1:])
			return cam, nil
		}
		if first == nil {
			first = cam
		} else {
			cam.Close()
		}
	}
	return first, nil
}

// Mechanical reports whether pan or tilt span at least 60°, which digital
// pan/tilt (cropping the sensor image) never does.
func (s State) Mechanical() bool {
	span := func(a *Axis) float64 {
		if a == nil {
			return 0
		}
		return a.Max - a.Min
	}
	return max(span(s.Pan), span(s.Tilt)) >= 60
}

// List opens every attached PTZ camera once and returns its state, which
// describes the axes it supports, their ranges and current values.
func List() ([]State, error) {
	found, err := discover()
	if err != nil {
		return nil, err
	}
	var states []State
	for _, c := range found {
		cam, err := c.open()
		if err != nil {
			return states, fmt.Errorf("%q: %w", c.name, err)
		}
		s, err := cam.State()
		cam.Close()
		if err != nil {
			return states, fmt.Errorf("%q: %w", c.name, err)
		}
		states = append(states, s)
	}
	return states, nil
}
