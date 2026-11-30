package camera

import (
	"math"
	"sync"
	"time"
)

// DemoName selects the built-in demo camera, for trying ptz-remote and for
// tests without a PTZ camera. No real camera's name contains it.
const DemoName = "builtin-demo"

// demo is a simulated PTZ camera shaped like a DJI Osmo Pocket: it moves
// toward each target at a fixed speed, like a motorized head.
type demo struct {
	mu        sync.Mutex
	now       func() time.Time
	pan, tilt demoAxis
	zoom      demoAxis
}

func newDemo() *demo {
	return &demo{
		now:  time.Now,
		pan:  demoAxis{Axis: Axis{Min: -38, Max: 215, Step: 1}, speed: 120},
		tilt: demoAxis{Axis: Axis{Min: -33, Max: 105, Step: 1}, speed: 120},
		zoom: demoAxis{Axis: Axis{Min: 100, Max: 1800, Step: 1, Default: 100, Value: 100}, speed: 2000},
	}
}

// demoAxis moves from Value toward target at speed units per second, starting
// at since.
type demoAxis struct {
	Axis
	target, speed float64
	since         time.Time
}

func (a *demoAxis) at(now time.Time) Axis {
	axis := a.Axis
	if !a.since.IsZero() {
		step := a.speed * now.Sub(a.since).Seconds()
		if d := a.target - a.Value; math.Abs(d) <= step {
			axis.Value = a.target
		} else {
			axis.Value += math.Copysign(step, d)
		}
	}
	return axis
}

func (a *demoAxis) moveTo(target float64, now time.Time) {
	a.Axis = a.at(now)
	a.target, a.since = a.clamp(target), now
}

func (d *demo) State() (State, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	pan, tilt, zoom := d.pan.at(now), d.tilt.at(now), d.zoom.at(now)
	return State{Name: DemoName, Pan: &pan, Tilt: &tilt, Zoom: &zoom}, nil
}

func (d *demo) Set(m Move) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	for _, x := range []struct {
		target *float64
		axis   *demoAxis
	}{{m.Pan, &d.pan}, {m.Tilt, &d.tilt}, {m.Zoom, &d.zoom}} {
		if x.target != nil {
			x.axis.moveTo(*x.target, now)
		}
	}
	return nil
}

func (d *demo) Close() error { return nil }
