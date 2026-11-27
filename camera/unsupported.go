//go:build !darwin && !linux && !windows

package camera

import (
	"fmt"
	"runtime"
)

func discover() ([]candidate, error) {
	return nil, fmt.Errorf("camera control is not implemented on %s", runtime.GOOS)
}
