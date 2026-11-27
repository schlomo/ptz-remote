package camera

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// UVC 1.1 constants, see "USB Device Class Definition for Video Devices".
const (
	classVideo           = 0x0e
	subclassVideoControl = 0x01
	descInterface        = 0x04
	descCSInterface      = 0x24
	vcInputTerminal      = 0x02
	itypeCamera          = 0x0201

	ctZoomAbsolute    = 0x0B
	ctPanTiltAbsolute = 0x0D
	bitZoomAbsolute   = 9
	bitPanTiltAbs     = 11

	setCur = 0x01
	getCur = 0x81
	getMin = 0x82
	getMax = 0x83
	getRes = 0x84
	getDef = 0x87

	// Class-specific request to an interface/entity, host-to-device and back.
	reqTypeSet = 0x21
	reqTypeGet = 0xA1

	arcsecPerDegree = 3600
)

// cameraTerminal is the UVC entity that owns the pan/tilt/zoom controls.
type cameraTerminal struct {
	iface, id     uint8
	panTilt, zoom bool
}

// parseCameraTerminal finds the camera terminal in a full configuration
// descriptor and reports which absolute PTZ controls it supports.
func parseCameraTerminal(config []byte) (cameraTerminal, bool) {
	inVideoControl := false
	var iface uint8
	for i := 0; i+2 < len(config); {
		length := int(config[i])
		if length < 3 || i+length > len(config) {
			break
		}
		d := config[i : i+length]
		switch d[1] {
		case descInterface:
			inVideoControl = length >= 7 && d[5] == classVideo && d[6] == subclassVideoControl
			iface = d[2]
		case descCSInterface:
			if inVideoControl && d[2] == vcInputTerminal && length >= 15 &&
				binary.LittleEndian.Uint16(d[4:6]) == itypeCamera {
				size := int(d[14])
				if 15+size > length {
					return cameraTerminal{}, false
				}
				var controls uint64
				for j, b := range d[15 : 15+size] {
					controls |= uint64(b) << (8 * j)
				}
				t := cameraTerminal{
					iface:   iface,
					id:      d[3],
					panTilt: controls&(1<<bitPanTiltAbs) != 0,
					zoom:    controls&(1<<bitZoomAbsolute) != 0,
				}
				return t, t.panTilt || t.zoom
			}
		}
		i += length
	}
	return cameraTerminal{}, false
}

// transfer performs a USB control transfer on the device's default pipe and
// returns the number of bytes transferred.
type transfer func(requestType, request uint8, value, index uint16, data []byte) (int, error)

// uvcCamera speaks raw UVC control requests; it backs the macOS
// implementation, where no OS-level PTZ API exists.
type uvcCamera struct {
	name     string
	xfer     transfer
	terminal cameraTerminal
	limits   State
	close    func() error
}

func newUVCCamera(name string, xfer transfer, t cameraTerminal, closeFn func() error) (*uvcCamera, error) {
	c := &uvcCamera{name: name, xfer: xfer, terminal: t, close: closeFn, limits: State{Name: name}}
	if t.panTilt {
		var ax [2]Axis
		for _, r := range []struct {
			req   uint8
			field func(*Axis) *float64
		}{
			{getMin, func(a *Axis) *float64 { return &a.Min }},
			{getMax, func(a *Axis) *float64 { return &a.Max }},
			{getRes, func(a *Axis) *float64 { return &a.Step }},
			{getDef, func(a *Axis) *float64 { return &a.Default }},
		} {
			pan, tilt, err := c.readPanTilt(r.req)
			if err != nil {
				return nil, err
			}
			*r.field(&ax[0]), *r.field(&ax[1]) = pan, tilt
		}
		c.limits.Pan, c.limits.Tilt = &ax[0], &ax[1]
	}
	if t.zoom {
		var z Axis
		for req, field := range map[uint8]*float64{getMin: &z.Min, getMax: &z.Max, getRes: &z.Step, getDef: &z.Default} {
			v, err := c.readZoom(req)
			if err != nil {
				return nil, err
			}
			*field = v
		}
		c.limits.Zoom = &z
	}
	return c, nil
}

// requestAttempts covers cameras (e.g. the DJI Osmo) that sporadically abort
// a control request; all requests used here are idempotent.
const requestAttempts = 3

func (c *uvcCamera) request(reqType, req, selector uint8, data []byte) error {
	index := uint16(c.terminal.id)<<8 | uint16(c.terminal.iface)
	var n int
	var err error
	for attempt := range requestAttempts {
		if attempt > 0 {
			time.Sleep(20 * time.Millisecond)
		}
		if n, err = c.xfer(reqType, req, uint16(selector)<<8, index, data); err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("UVC request 0x%02x selector 0x%02x: %w", req, selector, err)
	}
	if n != len(data) {
		return fmt.Errorf("UVC request 0x%02x selector 0x%02x: short transfer %d/%d", req, selector, n, len(data))
	}
	return nil
}

func (c *uvcCamera) readPanTilt(req uint8) (pan, tilt float64, err error) {
	buf := make([]byte, 8)
	if err := c.request(reqTypeGet, req, ctPanTiltAbsolute, buf); err != nil {
		return 0, 0, err
	}
	pan = float64(int32(binary.LittleEndian.Uint32(buf[0:4]))) / arcsecPerDegree
	tilt = float64(int32(binary.LittleEndian.Uint32(buf[4:8]))) / arcsecPerDegree
	return pan, tilt, nil
}

func (c *uvcCamera) readZoom(req uint8) (float64, error) {
	buf := make([]byte, 2)
	if err := c.request(reqTypeGet, req, ctZoomAbsolute, buf); err != nil {
		return 0, err
	}
	return float64(binary.LittleEndian.Uint16(buf)), nil
}

func (c *uvcCamera) State() (State, error) {
	s := c.limits
	if s.Pan != nil {
		pan, tilt, err := c.readPanTilt(getCur)
		if err != nil {
			return State{}, err
		}
		p, t := *s.Pan, *s.Tilt
		p.Value, t.Value = pan, tilt
		s.Pan, s.Tilt = &p, &t
	}
	if s.Zoom != nil {
		v, err := c.readZoom(getCur)
		if err != nil {
			return State{}, err
		}
		z := *s.Zoom
		z.Value = v
		s.Zoom = &z
	}
	return s, nil
}

func (c *uvcCamera) Set(m Move) error {
	if c.terminal.panTilt && (m.Pan != nil || m.Tilt != nil) {
		pan, tilt, err := c.readPanTilt(getCur)
		if err != nil {
			return err
		}
		if m.Pan != nil {
			pan = *m.Pan
		}
		if m.Tilt != nil {
			tilt = *m.Tilt
		}
		buf := make([]byte, 8)
		binary.LittleEndian.PutUint32(buf[0:4], uint32(int32(math.Round(pan*arcsecPerDegree))))
		binary.LittleEndian.PutUint32(buf[4:8], uint32(int32(math.Round(tilt*arcsecPerDegree))))
		if err := c.request(reqTypeSet, setCur, ctPanTiltAbsolute, buf); err != nil {
			return err
		}
	}
	if c.terminal.zoom && m.Zoom != nil {
		buf := make([]byte, 2)
		binary.LittleEndian.PutUint16(buf, uint16(math.Round(*m.Zoom)))
		if err := c.request(reqTypeSet, setCur, ctZoomAbsolute, buf); err != nil {
			return err
		}
	}
	return nil
}

func (c *uvcCamera) Close() error { return c.close() }
