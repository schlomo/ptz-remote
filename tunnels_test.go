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
		want      string // "" with wantErr false: no tunnel
		wantErr   bool
	}{
		{"auto", []string{"ngrok", "cloudflared"}, "ngrok, cloudflared", false},
		{"auto", []string{"cloudflared"}, "cloudflared", false},
		{"auto", nil, "", true},
		{"cloudflared", []string{"ngrok", "cloudflared"}, "cloudflared", false},
		{"cloudflared", []string{"ngrok"}, "", true},
		{"ngrok", nil, "", true},
		{"ngrok", []string{"ngrok"}, "ngrok", false},
		{"localhost.run", nil, "localhost.run", false},
		{"none", []string{"ngrok"}, "", false},
		{"carrier-pigeon", nil, "", true},
	} {
		fakeClients(t, c.installed...)
		plan, err := planTunnels(c.choice)
		if (err != nil) != c.wantErr || names(plan) != c.want {
			t.Errorf("%s with %v: got [%s] %v, want [%s]", c.choice, c.installed, names(plan), err, c.want)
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
