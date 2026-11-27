//go:build linux

package camera

import (
	"bytes"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"unsafe"

	"golang.org/x/sys/unix"
)

// V4L2 ioctls and control IDs from <linux/videodev2.h> / <linux/v4l2-controls.h>.
const (
	vidiocQueryCap  = 0x80685600
	vidiocQueryCtrl = 0xC0445624
	vidiocGCtrl     = 0xC008561B
	vidiocSCtrl     = 0xC008561C

	cidPanAbsolute  = 0x009a0908
	cidTiltAbsolute = 0x009a0909
	cidZoomAbsolute = 0x009a090d

	ctrlFlagDisabled = 0x0001
)

type v4l2Capability struct {
	Driver       [16]byte
	Card         [32]byte
	BusInfo      [32]byte
	Version      uint32
	Capabilities uint32
	DeviceCaps   uint32
	Reserved     [3]uint32
}

type v4l2QueryCtrl struct {
	ID           uint32
	Type         uint32
	Name         [32]byte
	Minimum      int32
	Maximum      int32
	Step         int32
	DefaultValue int32
	Flags        uint32
	Reserved     [2]uint32
}

type v4l2Control struct {
	ID    uint32
	Value int32
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

// v4l2Camera uses the kernel's camera controls; uvcvideo maps them onto the
// same UVC requests, with pan/tilt in arc seconds.
type v4l2Camera struct {
	fd     int
	limits State
	scale  map[uint32]float64 // V4L2 units per reported unit
}

func discover() ([]candidate, error) {
	paths, err := filepath.Glob("/dev/video*")
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var found []candidate
	for _, path := range paths {
		cam, err := openV4L2(path)
		if err != nil {
			continue
		}
		found = append(found, candidate{
			name:    cam.limits.Name,
			open:    func() (Camera, error) { return cam, nil },
			release: func() { cam.Close() },
		})
	}
	return found, nil
}

func openV4L2(path string) (*v4l2Camera, error) {
	fd, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var capability v4l2Capability
	if err := ioctl(fd, vidiocQueryCap, unsafe.Pointer(&capability)); err != nil {
		unix.Close(fd)
		return nil, err
	}
	name := string(bytes.TrimRight(capability.Card[:], "\x00"))
	c := &v4l2Camera{fd: fd, limits: State{Name: fmt.Sprintf("%s (%s)", name, path)}, scale: map[uint32]float64{
		cidPanAbsolute: arcsecPerDegree, cidTiltAbsolute: arcsecPerDegree, cidZoomAbsolute: 1,
	}}
	for id, axis := range map[uint32]**Axis{cidPanAbsolute: &c.limits.Pan, cidTiltAbsolute: &c.limits.Tilt, cidZoomAbsolute: &c.limits.Zoom} {
		q := v4l2QueryCtrl{ID: id}
		if ioctl(fd, vidiocQueryCtrl, unsafe.Pointer(&q)) != nil || q.Flags&ctrlFlagDisabled != 0 {
			continue
		}
		s := c.scale[id]
		*axis = &Axis{Min: float64(q.Minimum) / s, Max: float64(q.Maximum) / s, Step: float64(q.Step) / s, Default: float64(q.DefaultValue) / s}
	}
	if c.limits.Pan == nil && c.limits.Tilt == nil && c.limits.Zoom == nil {
		unix.Close(fd)
		return nil, fmt.Errorf("%s: no PTZ controls", path)
	}
	return c, nil
}

func (c *v4l2Camera) State() (State, error) {
	s := c.limits
	for id, axis := range map[uint32]**Axis{cidPanAbsolute: &s.Pan, cidTiltAbsolute: &s.Tilt, cidZoomAbsolute: &s.Zoom} {
		if *axis == nil {
			continue
		}
		ctrl := v4l2Control{ID: id}
		if err := ioctl(c.fd, vidiocGCtrl, unsafe.Pointer(&ctrl)); err != nil {
			return State{}, fmt.Errorf("VIDIOC_G_CTRL 0x%x: %w", id, err)
		}
		a := **axis
		a.Value = float64(ctrl.Value) / c.scale[id]
		*axis = &a
	}
	return s, nil
}

func (c *v4l2Camera) Set(m Move) error {
	for id, target := range map[uint32]*float64{cidPanAbsolute: m.Pan, cidTiltAbsolute: m.Tilt, cidZoomAbsolute: m.Zoom} {
		if target == nil {
			continue
		}
		ctrl := v4l2Control{ID: id, Value: int32(math.Round(*target * c.scale[id]))}
		if err := ioctl(c.fd, vidiocSCtrl, unsafe.Pointer(&ctrl)); err != nil {
			return fmt.Errorf("VIDIOC_S_CTRL 0x%x: %w", id, err)
		}
	}
	return nil
}

func (c *v4l2Camera) Close() error { return unix.Close(c.fd) }
