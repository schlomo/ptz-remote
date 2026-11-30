package main

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func fakeClients(t *testing.T, installed ...string) {
	t.Helper()
	orig := lookPath
	t.Cleanup(func() { lookPath = orig })
	lookPath = func(name string) (string, error) {
		for _, n := range installed {
			if n == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", exec.ErrNotFound
	}
}

func fakeBundle(t *testing.T, bundled bool) {
	t.Helper()
	orig, origVersion := bundledCloudflared, bundledCloudflaredVersion
	t.Cleanup(func() { bundledCloudflared, bundledCloudflaredVersion = orig, origVersion })
	bundledCloudflared, bundledCloudflaredVersion = nil, ""
	if bundled {
		bundledCloudflared, bundledCloudflaredVersion = []byte("gz"), "2026.1.0"
	}
}

func names(plan []tunnel) string {
	var n []string
	for _, t := range plan {
		n = append(n, t.name)
	}
	return strings.Join(n, ", ")
}

func TestPlanTunnels(t *testing.T) {
	for _, c := range []struct {
		choice    string
		installed []string
		bundled   bool
		want      string // "" with wantErr false: no tunnel
		wantErr   bool
	}{
		{"auto", []string{"ngrok", "cloudflared"}, true, "ngrok, cloudflared (installed), cloudflared (bundled 2026.1.0)", false},
		{"auto", nil, true, "cloudflared (bundled 2026.1.0)", false},
		{"auto", []string{"cloudflared"}, false, "cloudflared (installed)", false},
		{"auto", nil, false, "", true},
		{"cloudflared", []string{"ngrok", "cloudflared"}, true, "cloudflared (installed)", false},
		{"cloudflared", nil, true, "cloudflared (bundled 2026.1.0)", false},
		{"cloudflared", nil, false, "", true},
		{"ngrok", nil, true, "", true},
		{"ngrok", []string{"ngrok"}, false, "ngrok", false},
		{"localhost.run", nil, false, "localhost.run", false},
		{"none", []string{"ngrok"}, true, "", false},
		{"carrier-pigeon", nil, true, "", true},
	} {
		fakeClients(t, c.installed...)
		fakeBundle(t, c.bundled)
		plan, err := planTunnels(c.choice)
		if (err != nil) != c.wantErr || names(plan) != c.want {
			t.Errorf("%s with %v, bundled %v: got [%s] %v, want [%s]", c.choice, c.installed, c.bundled, names(plan), err, c.want)
		}
	}
}

func TestRunTunnelsFallsBackOnlyBeforeALinkIsOut(t *testing.T) {
	failing := tunnel{"broken", func(context.Context, string, string, func(string)) error { return errors.New("no account") }}
	up := tunnel{"works", func(_ context.Context, _, _ string, announce func(string)) error {
		announce("https://up.example")
		return errors.New("dropped later")
	}}
	var links []string
	status := &statusLine{out: &strings.Builder{}}
	err := runTunnels(context.Background(), []tunnel{failing, up, failing}, "", "", func(u string) { links = append(links, u) }, status)
	if len(links) != 1 || err == nil || !strings.Contains(err.Error(), "works: dropped later") {
		t.Fatalf("links %v, err %v", links, err)
	}
	err = runTunnels(context.Background(), []tunnel{failing, failing}, "", "", func(string) {}, status)
	if err == nil || !strings.Contains(err.Error(), "no account") {
		t.Fatalf("last failure not reported: %v", err)
	}
}

func TestTunnelStoppingByItselfIsReportedReadably(t *testing.T) {
	quits := tunnel{"quits", func(_ context.Context, _, _ string, announce func(string)) error {
		announce("https://up.example")
		return nil
	}}
	status := &statusLine{out: &strings.Builder{}}
	err := runTunnels(context.Background(), []tunnel{quits}, "", "", func(string) {}, status)
	if err == nil || err.Error() != "quits: stopped by itself" {
		t.Fatalf("got %v", err)
	}
}
