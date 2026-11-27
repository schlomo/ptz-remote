package main

import (
	"net"
	"strings"
	"testing"

	"github.com/schlomo/ptz-remote/camera"
)

func TestDescribe(t *testing.T) {
	got := describe(camera.State{
		Name: "Cam",
		Pan:  &camera.Axis{Min: -38, Max: 215, Step: 1, Value: 20.5},
		Zoom: &camera.Axis{Min: 100, Max: 1800, Step: 1, Default: 100, Value: 100},
	})
	want := "\"Cam\" (motorized pan/tilt, preferred by default)\n" +
		"  pan   -38° … 215°  step 1°  home 0°  now 20.5°\n" +
		"  tilt  not supported\n" +
		"  zoom  100 … 1800  step 1  home 100  now 100\n"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestDescribeDigitalPanTilt(t *testing.T) {
	got := describe(camera.State{Name: "Webcam", Pan: &camera.Axis{Min: -10, Max: 10}, Tilt: &camera.Axis{Min: -10, Max: 10}})
	if !strings.HasPrefix(got, "\"Webcam\" (digital pan/tilt)\n") {
		t.Fatalf("got %q", got)
	}
}

func TestLocalHostPort(t *testing.T) {
	for _, tc := range []struct{ addr, want string }{
		{"0.0.0.0:8080", "127.0.0.1:8080"},
		{"[::]:8080", "127.0.0.1:8080"},
		{"127.0.0.1:1234", "127.0.0.1:1234"},
		{"[::1]:1234", "[::1]:1234"},
	} {
		addr, err := net.ResolveTCPAddr("tcp", tc.addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := localHostPort(addr); got != tc.want {
			t.Errorf("localHostPort(%s) = %s, want %s", tc.addr, got, tc.want)
		}
	}
}
