//go:build darwin

package camera

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation
#include <IOKit/IOKitLib.h>
#include <IOKit/IOCFPlugIn.h>
#include <IOKit/usb/IOUSBLib.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

typedef IOUSBDeviceInterface **usbdev;

static int list_usb_devices(io_service_t *out, int max) {
	io_iterator_t it;
	if (IOServiceGetMatchingServices(MACH_PORT_NULL, IOServiceMatching("IOUSBHostDevice"), &it) != KERN_SUCCESS)
		return -1;
	int n = 0;
	io_service_t s;
	while ((s = IOIteratorNext(it))) {
		if (n < max) out[n++] = s; else IOObjectRelease(s);
	}
	IOObjectRelease(it);
	return n;
}

static void string_property(io_service_t s, const char *key, char *buf, int len) {
	buf[0] = 0;
	CFStringRef k = CFStringCreateWithCString(NULL, key, kCFStringEncodingUTF8);
	CFTypeRef v = IORegistryEntryCreateCFProperty(s, k, kCFAllocatorDefault, 0);
	CFRelease(k);
	if (v && CFGetTypeID(v) == CFStringGetTypeID())
		CFStringGetCString((CFStringRef)v, buf, len, kCFStringEncodingUTF8);
	buf[len - 1] = 0;
	if (v) CFRelease(v);
}

static usbdev open_usb_device(io_service_t s) {
	IOCFPlugInInterface **plug = NULL;
	SInt32 score;
	if (IOCreatePlugInInterfaceForService(s, kIOUSBDeviceUserClientTypeID, kIOCFPlugInInterfaceID, &plug, &score) != KERN_SUCCESS || !plug)
		return NULL;
	usbdev dev = NULL;
	(*plug)->QueryInterface(plug, CFUUIDGetUUIDBytes(kIOUSBDeviceInterfaceID), (LPVOID *)&dev);
	IODestroyPlugInInterface(plug);
	return dev;
}

// Requests on the default pipe need no USBDeviceOpen, so this works while
// another app (Meet, Zoom, ...) is streaming from the camera.
static IOReturn control_transfer(usbdev dev, UInt8 type, UInt8 req, UInt16 value, UInt16 index, void *data, UInt16 len, UInt32 *done) {
	IOUSBDevRequestTO r = {
		.bmRequestType = type, .bRequest = req, .wValue = value, .wIndex = index,
		.wLength = len, .pData = data, .noDataTimeout = 1000, .completionTimeout = 1000,
	};
	IOReturn rc = (*dev)->DeviceRequestTO(dev, &r);
	*done = r.wLenDone;
	return rc;
}

static void release_usb_device(usbdev dev) { (*dev)->Release(dev); }
*/
import "C"

import (
	"fmt"
	"unsafe"
)

const maxUSBDevices = 256

func discover() ([]candidate, error) {
	services := make([]C.io_service_t, maxUSBDevices)
	n := int(C.list_usb_devices(&services[0], maxUSBDevices))
	if n < 0 {
		return nil, fmt.Errorf("IOKit: cannot enumerate USB devices")
	}
	var found []candidate
	for _, svc := range services[:n] {
		dev := C.open_usb_device(svc)
		name := stringProperty(svc, "USB Product Name")
		C.IOObjectRelease(C.io_object_t(svc))
		if dev == nil {
			continue
		}
		xfer := deviceTransfer(dev)
		terminal, ok := readCameraTerminal(xfer)
		if !ok {
			C.release_usb_device(dev)
			continue
		}
		release := func() { C.release_usb_device(dev) }
		found = append(found, candidate{name: name, release: release, open: func() (Camera, error) {
			cam, err := newUVCCamera(name, xfer, terminal, func() error { release(); return nil })
			if err != nil {
				release()
			}
			return cam, err
		}})
	}
	return found, nil
}

func stringProperty(svc C.io_service_t, key string) string {
	ckey := C.CString(key)
	defer C.free(unsafe.Pointer(ckey))
	buf := make([]byte, 256)
	C.string_property(svc, ckey, (*C.char)(unsafe.Pointer(&buf[0])), C.int(len(buf)))
	return C.GoString((*C.char)(unsafe.Pointer(&buf[0])))
}

func deviceTransfer(dev C.usbdev) transfer {
	return func(requestType, request uint8, value, index uint16, data []byte) (int, error) {
		buf := C.malloc(C.size_t(max(len(data), 1)))
		defer C.free(buf)
		cbuf := unsafe.Slice((*byte)(buf), len(data))
		copy(cbuf, data)
		var done C.UInt32
		rc := C.control_transfer(dev, C.UInt8(requestType), C.UInt8(request), C.UInt16(value), C.UInt16(index), buf, C.UInt16(len(data)), &done)
		if rc != C.kIOReturnSuccess {
			return 0, fmt.Errorf("IOKit error 0x%08x", uint32(rc))
		}
		copy(data, cbuf)
		return int(done), nil
	}
}

// readCameraTerminal fetches the active configuration descriptor with a
// standard GET_DESCRIPTOR request and looks for a PTZ-capable camera terminal.
func readCameraTerminal(xfer transfer) (cameraTerminal, bool) {
	const getDescriptor, configDescriptor = 0x06, 0x0200
	header := make([]byte, 9)
	if n, err := xfer(0x80, getDescriptor, configDescriptor, 0, header); err != nil || n < 4 {
		return cameraTerminal{}, false
	}
	full := make([]byte, int(header[2])|int(header[3])<<8)
	n, err := xfer(0x80, getDescriptor, configDescriptor, 0, full)
	if err != nil {
		return cameraTerminal{}, false
	}
	return parseCameraTerminal(full[:min(n, len(full))])
}
