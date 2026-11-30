package camera

import (
	"testing"
	"time"
)

func TestDemoMovesAtItsSpeedAndStaysInRange(t *testing.T) {
	cam, err := Open(DemoName)
	if err != nil {
		t.Fatal(err)
	}
	d := cam.(*demo)
	t0 := time.Now()
	d.now = func() time.Time { return t0 }
	pan, zoom := 60.0, 99999.0
	d.Set(Move{Pan: &pan, Zoom: &zoom})

	d.now = func() time.Time { return t0.Add(250 * time.Millisecond) }
	s, _ := d.State()
	if s.Pan.Value != 30 || s.Tilt.Value != 0 || !s.Mechanical() {
		t.Fatalf("after 250 ms: %+v %+v", *s.Pan, *s.Tilt)
	}
	d.now = func() time.Time { return t0.Add(time.Second) }
	s, _ = d.State()
	if s.Pan.Value != 60 || s.Zoom.Value != 1800 {
		t.Fatalf("after 1 s: pan %v zoom %v", s.Pan.Value, s.Zoom.Value)
	}

	back := 0.0 // a new target starts from where the camera is now
	d.Set(Move{Pan: &back})
	d.now = func() time.Time { return t0.Add(1250 * time.Millisecond) }
	if s, _ = d.State(); s.Pan.Value != 30 {
		t.Fatalf("turning back: pan %v", s.Pan.Value)
	}
}
