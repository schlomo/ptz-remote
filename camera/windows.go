//go:build windows

package camera

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"unsafe"
)

// DirectShow exposes PTZ through IAMCameraControl on the capture filter;
// usbvideo.sys translates it to UVC requests. Pan/tilt are in degrees.
// COM is called through raw vtables to stay free of cgo and dependencies.

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidSystemDeviceEnum         = guid{0x62BE5D10, 0x60EB, 0x11d0, [8]byte{0xBD, 0x3B, 0x00, 0xA0, 0xC9, 0x11, 0xCE, 0x86}}
	clsidVideoInputDeviceCategory = guid{0x860BB310, 0x5D01, 0x11d0, [8]byte{0xBD, 0x3B, 0x00, 0xA0, 0xC9, 0x11, 0xCE, 0x86}}
	iidICreateDevEnum             = guid{0x29840822, 0x5B84, 0x11D0, [8]byte{0xBD, 0x3B, 0x00, 0xA0, 0xC9, 0x11, 0xCE, 0x86}}
	iidIBaseFilter                = guid{0x56a86895, 0x0ad4, 0x11ce, [8]byte{0xb0, 0x3a, 0x00, 0x20, 0xaf, 0x0b, 0xa7, 0x70}}
	iidIAMCameraControl           = guid{0xC6E13370, 0x30AC, 0x11d0, [8]byte{0xA1, 0x8C, 0x00, 0xA0, 0xC9, 0x11, 0x89, 0x56}}
	iidIPropertyBag               = guid{0x55272A00, 0x42CB, 0x11CE, [8]byte{0x81, 0x35, 0x00, 0xAA, 0x00, 0x4B, 0xB8, 0x51}}
	ole32                         = syscall.NewLazyDLL("ole32.dll")
	oleaut32                      = syscall.NewLazyDLL("oleaut32.dll")
	procCoInitializeEx            = ole32.NewProc("CoInitializeEx")
	procCoCreateInstance          = ole32.NewProc("CoCreateInstance")
	procVariantClear              = oleaut32.NewProc("VariantClear")
)

const (
	coinitMultithreaded = 0x0
	clsctxInproc        = 0x1
	vtBSTR              = 8

	// IAMCameraControl property and flag values (CameraControlProperty).
	ccPan        = 0
	ccTilt       = 1
	ccZoom       = 3
	ccFlagManual = 0x2

	// vtable slots
	slotRelease               = 2
	slotCreateClassEnumerator = 3
	slotEnumNext              = 3
	slotBindToObject          = 8
	slotBindToStorage         = 9
	slotPropertyBagRead       = 3
	slotGetRange              = 3
	slotCCSet                 = 4
	slotCCGet                 = 5
)

// comObject is any COM interface pointer: a pointer to its vtable.
type comObject struct{ vtbl *[16]uintptr }

// call invokes vtable slot of COM object obj and converts a failing HRESULT.
// uintptrescapes keeps pointers passed as uintptr alive and unmoved until
// the call returns, as for x/sys/windows Proc.Call.
//
//go:uintptrescapes
func call(obj *comObject, slot int, args ...uintptr) (uintptr, error) {
	hr, _, _ := syscall.SyscallN(obj.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(obj))}, args...)...)
	if int32(hr) < 0 {
		return hr, fmt.Errorf("HRESULT 0x%08x", uint32(hr))
	}
	return hr, nil
}

func release(obj *comObject) {
	if obj != nil {
		call(obj, slotRelease)
	}
}

// variant mirrors the 24-byte (64-bit) / 16-byte (32-bit) VARIANT layout.
type variant struct {
	VT   uint16
	_    [3]uint16
	BSTR *uint16
	_    uintptr
}

func comInit() {
	runtime.LockOSThread()
	procCoInitializeEx.Call(0, coinitMultithreaded)
}

func discover() ([]candidate, error) {
	comInit()
	defer runtime.UnlockOSThread()

	var devEnum *comObject
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidSystemDeviceEnum)), 0, clsctxInproc,
		uintptr(unsafe.Pointer(&iidICreateDevEnum)), uintptr(unsafe.Pointer(&devEnum)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("CoCreateInstance(SystemDeviceEnum): HRESULT 0x%08x", uint32(hr))
	}
	defer release(devEnum)

	var enum *comObject
	hr, err := call(devEnum, slotCreateClassEnumerator, uintptr(unsafe.Pointer(&clsidVideoInputDeviceCategory)), uintptr(unsafe.Pointer(&enum)), 0)
	if err != nil || hr == 1 /* S_FALSE: no devices */ {
		return nil, err
	}
	defer release(enum)

	var found []candidate
	for {
		var moniker *comObject
		var fetched uint32
		if hr, err := call(enum, slotEnumNext, 1, uintptr(unsafe.Pointer(&moniker)), uintptr(unsafe.Pointer(&fetched))); err != nil || hr != 0 || fetched == 0 {
			break
		}
		name := friendlyName(moniker)
		var filter *comObject
		_, err := call(moniker, slotBindToObject, 0, 0, uintptr(unsafe.Pointer(&iidIBaseFilter)), uintptr(unsafe.Pointer(&filter)))
		release(moniker)
		if err != nil {
			continue
		}
		var control *comObject
		_, err = call(filter, 0 /* QueryInterface */, uintptr(unsafe.Pointer(&iidIAMCameraControl)), uintptr(unsafe.Pointer(&control)))
		if err != nil {
			release(filter)
			continue
		}
		cam := &dshowCamera{filter: filter, control: control, limits: State{Name: name}}
		if !cam.readLimits() {
			cam.Close()
			continue
		}
		found = append(found, candidate{name: name, open: func() (Camera, error) { return cam, nil }, release: func() { cam.Close() }})
	}
	return found, nil
}

func friendlyName(moniker *comObject) string {
	var bag *comObject
	if _, err := call(moniker, slotBindToStorage, 0, 0, uintptr(unsafe.Pointer(&iidIPropertyBag)), uintptr(unsafe.Pointer(&bag))); err != nil {
		return "unknown camera"
	}
	defer release(bag)
	key, _ := syscall.UTF16PtrFromString("FriendlyName")
	var v variant
	if _, err := call(bag, slotPropertyBagRead, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v)), 0); err != nil || v.VT != vtBSTR || v.BSTR == nil {
		return "unknown camera"
	}
	defer procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	return utf16PtrToString(v.BSTR)
}

func utf16PtrToString(p *uint16) string {
	var s []uint16
	for ptr := unsafe.Pointer(p); *(*uint16)(ptr) != 0; ptr = unsafe.Add(ptr, 2) {
		s = append(s, *(*uint16)(ptr))
	}
	return syscall.UTF16ToString(s)
}

type dshowCamera struct {
	filter, control *comObject
	limits          State
}

func (c *dshowCamera) readLimits() bool {
	for prop, axis := range map[int]**Axis{ccPan: &c.limits.Pan, ccTilt: &c.limits.Tilt, ccZoom: &c.limits.Zoom} {
		var lo, hi, step, def, flags int32
		if _, err := call(c.control, slotGetRange, uintptr(prop), uintptr(unsafe.Pointer(&lo)), uintptr(unsafe.Pointer(&hi)),
			uintptr(unsafe.Pointer(&step)), uintptr(unsafe.Pointer(&def)), uintptr(unsafe.Pointer(&flags))); err != nil || lo == hi {
			continue
		}
		*axis = &Axis{Min: float64(lo), Max: float64(hi), Step: float64(step), Default: float64(def)}
	}
	return c.limits.Pan != nil || c.limits.Tilt != nil || c.limits.Zoom != nil
}

func (c *dshowCamera) State() (State, error) {
	comInit()
	defer runtime.UnlockOSThread()
	s := c.limits
	for prop, axis := range map[int]**Axis{ccPan: &s.Pan, ccTilt: &s.Tilt, ccZoom: &s.Zoom} {
		if *axis == nil {
			continue
		}
		var value, flags int32
		if _, err := call(c.control, slotCCGet, uintptr(prop), uintptr(unsafe.Pointer(&value)), uintptr(unsafe.Pointer(&flags))); err != nil {
			return State{}, fmt.Errorf("IAMCameraControl::Get(%d): %w", prop, err)
		}
		a := **axis
		a.Value = float64(value)
		*axis = &a
	}
	return s, nil
}

func (c *dshowCamera) Set(m Move) error {
	comInit()
	defer runtime.UnlockOSThread()
	for prop, target := range map[int]*float64{ccPan: m.Pan, ccTilt: m.Tilt, ccZoom: m.Zoom} {
		if target == nil {
			continue
		}
		if _, err := call(c.control, slotCCSet, uintptr(prop), uintptr(int32(math.Round(*target))), ccFlagManual); err != nil {
			return fmt.Errorf("IAMCameraControl::Set(%d): %w", prop, err)
		}
	}
	return nil
}

func (c *dshowCamera) Close() error {
	release(c.control)
	release(c.filter)
	return nil
}
