// ptz-remote lets anyone holding a link steer the PTZ camera attached
// to this computer through a web page, without accounts or installs.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/schlomo/ptz-remote/camera"
)

var version = "dev"

// minTokenLength is 128 bits in unpadded base64url.
const minTokenLength = 22

func main() {
	if len(os.Args) > 2 && superviseArg != "" && os.Args[1] == superviseArg {
		os.Exit(superviseAgent(os.Args[2:], os.Stdin))
	}
	cameraName := flag.String("camera", "", "use the first PTZ camera whose name contains this text, or "+camera.DemoName+" for a simulated one")
	tunnel := flag.String("tunnel", "auto", "how remote users reach this computer: auto (ngrok, else cloudflared installed, else bundled), ngrok, cloudflared, localhost.run or none")
	listen := flag.String("listen", "", "listen address; without --tunnel this serves plain HTTP with no tunnel, e.g. :8080 behind your own HTTPS proxy")
	token := flag.String("token", "", "access token for the remote page (default: random)")
	list := flag.Bool("list", false, "list PTZ cameras with their pan/tilt/zoom ranges and exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	log.SetFlags(log.Ltime)

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *list {
		cameras, err := camera.List()
		for _, c := range cameras {
			fmt.Print(describe(c))
		}
		if err == nil && len(cameras) == 0 {
			err = camera.ErrNotFound
		}
		if err != nil {
			fail(err)
		}
		return
	}
	if err := run(*cameraName, *tunnel, *listen, *token); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	if errors.Is(err, camera.ErrNotFound) {
		fmt.Fprintf(os.Stderr, "to try ptz-remote without a PTZ camera: --camera %s\n", camera.DemoName)
	}
	os.Exit(1)
}

func run(cameraName, tunnelChoice, listen, token string) error {
	if tunnelChoice == "auto" && listen != "" {
		tunnelChoice = "none" // --listen alone serves directly, e.g. behind your own proxy
	}
	tunnels, err := planTunnels(tunnelChoice)
	if err != nil {
		return err
	}
	if listen == "" {
		listen = "127.0.0.1:0"
		if tunnelChoice == "none" {
			listen = ":8080"
		}
	}
	if token == "" {
		token = randomToken()
	}
	if len(token) < minTokenLength {
		return fmt.Errorf("--token must be at least %d characters", minTokenLength)
	}

	cam, err := camera.Open(cameraName)
	if err != nil {
		return err
	}
	defer cam.Close()
	srv, err := newServer(cam, token, defaultPresetPath())
	if err != nil {
		return err
	}
	log.Printf("camera: %q", srv.state.Name)

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	httpServer := &http.Server{
		Handler:           srv.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second, // requests are tiny
		WriteTimeout:      pollTimeout + 10*time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	go httpServer.Serve(ln)
	defer httpServer.Close()
	addr := ln.Addr().(*net.TCPAddr)
	localURL := "http://" + localHostPort(addr)
	log.Printf("local control page: %s/#%s", localURL, token)

	status := newStatusLine(os.Stderr)
	log.SetOutput(status)
	defer log.SetOutput(os.Stderr)
	defer status.Close()

	// On Ctrl+C or SIGTERM, pages first learn that the session ended, then
	// the tunnel goes down.
	signalled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-signalled.Done()
		stop() // a second Ctrl+C kills right away
		if ctx.Err() != nil {
			return
		}
		srv.end()
		if srv.viewerStats().Count > 0 {
			time.Sleep(farewell)
		}
		cancel()
	}()
	var loops sync.WaitGroup
	defer loops.Wait() // before cam.Close
	loops.Go(func() { srv.watch(ctx, 500*time.Millisecond) })
	loops.Go(func() { srv.steer(ctx) })
	defer cancel()

	var viewersShown sync.Once
	showViewersOnce := func() { viewersShown.Do(func() { go showViewers(ctx.Done(), status, srv) }) }
	share := func(link string) {
		if !isTerminal(os.Stdout) {
			fmt.Println(link) // stdout carries only links, for scripts
		}
		showViewersOnce()
	}

	if len(tunnels) == 0 {
		log.Printf("serving plain HTTP on %s; put an HTTPS reverse proxy in front for remote use", ln.Addr())
		share(fmt.Sprintf("http://%s/#%s", shareHostPort(addr), token))
		<-ctx.Done()
	} else {
		err = runTunnels(ctx, tunnels, localURL, ln.Addr().String(), func(publicURL string) {
			link := publicURL + "/#" + token
			log.Printf("share this link; anyone who has it can steer the camera, so keep it off shared screens:\n\n    %s\n", link)
			share(link)
		}, status)
	}
	log.Print("bye")
	return err
}

// localHostPort is where this process reaches its own listener.
func localHostPort(addr *net.TCPAddr) string {
	ip := addr.IP
	if ip.IsUnspecified() {
		ip = net.IPv4(127, 0, 0, 1)
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(addr.Port))
}

// shareHostPort is how other computers reach the listener: the host name when
// it listens on all addresses.
func shareHostPort(addr *net.TCPAddr) string {
	if addr.IP.IsUnspecified() {
		if host, err := os.Hostname(); err == nil {
			return net.JoinHostPort(host, strconv.Itoa(addr.Port))
		}
	}
	return addr.String()
}

// farewell is how long pages get to learn that the session ended.
const farewell = 1500 * time.Millisecond

// describe renders a camera's PTZ capabilities for --list.
func describe(s camera.State) string {
	var b strings.Builder
	kind := "digital pan/tilt"
	if s.Mechanical() {
		kind = "motorized pan/tilt, preferred by default"
	}
	fmt.Fprintf(&b, "%q (%s)\n", s.Name, kind)
	for _, axis := range []struct {
		name, unit string
		a          *camera.Axis
	}{{"pan", "°", s.Pan}, {"tilt", "°", s.Tilt}, {"zoom", "", s.Zoom}} {
		if axis.a == nil {
			fmt.Fprintf(&b, "  %-4s  not supported\n", axis.name)
			continue
		}
		u := axis.unit
		fmt.Fprintf(&b, "  %-4s  %g%s … %g%s  step %g%s  home %g%s  now %g%s\n",
			axis.name, axis.a.Min, u, axis.a.Max, u, axis.a.Step, u, axis.a.Default, u, math.Round(axis.a.Value*10)/10, u)
	}
	return b.String()
}

func randomToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
