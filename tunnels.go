package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
)

// tunnel is one way for remote pages to reach this computer. run blocks until
// ctx ends or the tunnel fails, calling announce with each public URL.
type tunnel struct {
	name string
	run  func(ctx context.Context, localURL, localAddr string, announce func(string)) error
}

// lookPath finds tunnel clients; tests replace it.
var lookPath = exec.LookPath

// planTunnels turns --tunnel into the tunnels to try, in order. "auto" prefers
// ngrok (fastest to connect, lowest latency), then an installed cloudflared,
// then the one bundled in release builds. "none" plans no tunnel.
func planTunnels(choice string) ([]tunnel, error) {
	var ngrok, installedCF, bundledCF []tunnel
	if path, err := lookPath("ngrok"); err == nil {
		ngrok = append(ngrok, tunnel{"ngrok", func(ctx context.Context, localURL, _ string, announce func(string)) error {
			return runNgrok(ctx, path, localURL, announce)
		}})
	}
	if path, err := lookPath("cloudflared"); err == nil {
		installedCF = append(installedCF, tunnel{"cloudflared (installed)", func(ctx context.Context, localURL, _ string, announce func(string)) error {
			return runCloudflared(ctx, path, localURL, announce)
		}})
	}
	if bundledCloudflared != nil {
		bundledCF = append(bundledCF, tunnel{"cloudflared (bundled " + bundledCloudflaredVersion + ")", func(ctx context.Context, localURL, _ string, announce func(string)) error {
			path, err := unpackBundledCloudflared()
			if err != nil {
				return err
			}
			return runCloudflared(ctx, path, localURL, announce)
		}})
	}
	localhostRun := tunnel{"localhost.run", func(ctx context.Context, _, localAddr string, announce func(string)) error {
		return runLocalhostRun(ctx, localAddr, announce)
	}}

	var plan []tunnel
	switch choice {
	case "auto":
		plan = concat(ngrok, installedCF, bundledCF)
		if len(plan) == 0 {
			return nil, errors.New("no tunnel client found: install ngrok or cloudflared, or use --tunnel localhost.run or --listen")
		}
	case "ngrok":
		if plan = ngrok; len(plan) == 0 {
			return nil, errors.New("--tunnel ngrok needs the ngrok agent on PATH")
		}
	case "cloudflared":
		if plan = concat(installedCF, bundledCF); len(plan) == 0 {
			return nil, errors.New("--tunnel cloudflared needs cloudflared on PATH in development builds")
		}
		plan = plan[:1]
	case "localhost.run":
		plan = []tunnel{localhostRun}
	case "none":
	default:
		return nil, fmt.Errorf("unknown --tunnel %q (use auto, ngrok, cloudflared, localhost.run or none)", choice)
	}
	return plan, nil
}

func concat(lists ...[]tunnel) []tunnel {
	var all []tunnel
	for _, l := range lists {
		all = append(all, l...)
	}
	return all
}

// runTunnels runs the first tunnel of plan that comes up. A tunnel that fails
// before announcing a URL hands over to the next one; once a link is out,
// its failure ends the session, since that link is dead.
func runTunnels(ctx context.Context, plan []tunnel, localURL, localAddr string, announce func(string), status *statusLine) error {
	for i, t := range plan {
		status.Set(fmt.Sprintf("tunnel: connecting via %s…", t.name))
		var up atomic.Bool
		err := t.run(ctx, localURL, localAddr, func(url string) {
			if !up.Swap(true) {
				log.Printf("tunnel: %s is up", t.name)
			}
			announce(url)
		})
		if err == nil {
			err = errors.New("stopped by itself")
		}
		switch {
		case ctx.Err() != nil:
			return nil
		case up.Load() || i == len(plan)-1:
			return fmt.Errorf("%s: %w", t.name, err)
		}
		log.Printf("tunnel: %s did not come up (%v), trying %s", t.name, err, plan[i+1].name)
	}
	return nil
}

func unpackBundledCloudflared() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return unpackCloudflared(filepath.Join(cache, "ptz-remote"), bundledCloudflared, bundledCloudflaredVersion)
}
