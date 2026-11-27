package camera

import (
	"encoding/binary"
	"fmt"
	"os"
	"testing"
)

func TestParseCameraTerminal(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		want    cameraTerminal
	}{
		{"testdata/cfg_2ca3_0023.bin", cameraTerminal{iface: 0, id: 1, panTilt: true, zoom: true}}, // DJI Osmo Pocket 4P
		{"testdata/cfg_046d_085e.bin", cameraTerminal{iface: 0, id: 1, panTilt: true, zoom: true}}, // Logitech BRIO
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			config, err := os.ReadFile(tc.fixture)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := parseCameraTerminal(config)
			if !ok || got != tc.want {
				t.Fatalf("got %+v ok=%v, want %+v", got, ok, tc.want)
			}
		})
	}
}

func TestParseCameraTerminalRejectsGarbage(t *testing.T) {
	for _, config := range [][]byte{nil, {0}, {2, 4}, {9, 2, 0, 0}, {255, 4, 0, 0, 0, 14, 1, 0, 0}} {
		if _, ok := parseCameraTerminal(config); ok {
			t.Errorf("accepted %v", config)
		}
	}
}

// fakeUVC emulates a camera terminal (id 1 on interface 0) answering
// pan/tilt in arc seconds and zoom in raw units.
type fakeUVC struct {
	panTilt [2]int32
	zoom    uint16
}

func (f *fakeUVC) transfer(reqType, req uint8, value, index uint16, data []byte) (int, error) {
	if index != 1<<8 {
		return 0, fmt.Errorf("wrong entity/interface 0x%04x", index)
	}
	selector := uint8(value >> 8)
	pt := map[uint8][2]int32{getMin: {-180 * 3600, -90 * 3600}, getMax: {180 * 3600, 90 * 3600}, getRes: {3600, 3600}, getDef: {0, 0}}
	zoom := map[uint8]uint16{getMin: 100, getMax: 500, getRes: 1, getDef: 100}
	switch {
	case reqType == reqTypeSet && req == setCur && selector == ctPanTiltAbsolute:
		f.panTilt = [2]int32{int32(binary.LittleEndian.Uint32(data)), int32(binary.LittleEndian.Uint32(data[4:]))}
	case reqType == reqTypeSet && req == setCur && selector == ctZoomAbsolute:
		f.zoom = binary.LittleEndian.Uint16(data)
	case reqType == reqTypeGet && selector == ctPanTiltAbsolute:
		v := f.panTilt
		if req != getCur {
			v = pt[req]
		}
		binary.LittleEndian.PutUint32(data, uint32(v[0]))
		binary.LittleEndian.PutUint32(data[4:], uint32(v[1]))
	case reqType == reqTypeGet && selector == ctZoomAbsolute:
		v := f.zoom
		if req != getCur {
			v = zoom[req]
		}
		binary.LittleEndian.PutUint16(data, v)
	default:
		return 0, fmt.Errorf("unexpected request 0x%02x/0x%02x", reqType, req)
	}
	return len(data), nil
}

func ptr(v float64) *float64 { return &v }

func TestUVCCamera(t *testing.T) {
	dev := &fakeUVC{panTilt: [2]int32{-36000, 7200}, zoom: 150}
	cam, err := newUVCCamera("fake", dev.transfer, cameraTerminal{iface: 0, id: 1, panTilt: true, zoom: true}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	s, err := cam.State()
	if err != nil {
		t.Fatal(err)
	}
	if *s.Pan != (Axis{Min: -180, Max: 180, Step: 1, Default: 0, Value: -10}) || s.Tilt.Value != 2 || *s.Zoom != (Axis{Min: 100, Max: 500, Step: 1, Default: 100, Value: 150}) {
		t.Fatalf("unexpected state %+v %+v %+v", *s.Pan, *s.Tilt, *s.Zoom)
	}

	if err := cam.Set(Move{Pan: ptr(12.5)}); err != nil {
		t.Fatal(err)
	}
	if dev.panTilt != [2]int32{45000, 7200} {
		t.Fatalf("pan-only move should keep tilt: %v", dev.panTilt)
	}
	if err := cam.Set(Move{Tilt: ptr(-3), Zoom: ptr(321)}); err != nil {
		t.Fatal(err)
	}
	if dev.panTilt != [2]int32{45000, -10800} || dev.zoom != 321 {
		t.Fatalf("got pan/tilt %v zoom %d", dev.panTilt, dev.zoom)
	}
}

func TestMoveClamped(t *testing.T) {
	s := State{Pan: &Axis{Min: -10, Max: 10}, Zoom: &Axis{Min: 100, Max: 200}}
	m := Move{Pan: ptr(99), Tilt: ptr(5), Zoom: ptr(-1)}.Clamped(s)
	if *m.Pan != 10 || m.Tilt != nil || *m.Zoom != 100 {
		t.Fatalf("got %+v", m)
	}
}

func TestUVCRetriesTransientFailures(t *testing.T) {
	dev := &fakeUVC{zoom: 120}
	failures := 2
	flaky := func(reqType, req uint8, value, index uint16, data []byte) (int, error) {
		if req == getCur && failures > 0 {
			failures--
			return 0, fmt.Errorf("IOKit error 0xe00002eb")
		}
		return dev.transfer(reqType, req, value, index, data)
	}
	cam, err := newUVCCamera("flaky", flaky, cameraTerminal{id: 1, zoom: true}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if s, err := cam.State(); err != nil || s.Zoom.Value != 120 {
		t.Fatalf("got %v, %v", s.Zoom, err)
	}
}
