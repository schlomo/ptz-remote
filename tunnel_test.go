package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestParseLocalhostRunURL(t *testing.T) {
	line := `{"specversion":"1.0","type":"run.localhost.tunnel.registered","subject":"abc.app.lhr.life","data":{"address":"abc.app.lhr.life","message":"..."}}`
	if url, ok := parseLocalhostRunURL([]byte(line)); !ok || url != "https://abc.app.lhr.life" {
		t.Fatalf("got %q %v", url, ok)
	}
	for _, other := range []string{"Welcome to localhost.run!",
		`{"type":"run.localhost.tunnel.registered","data":{"address":"evil.example/abc.lhr.life"}}`,
		`{"type":"run.localhost.tunnel.registered","data":{"address":"lhr.life.evil.example"}}`,
		`{"type":"run.localhost.tunnel.registered","data":{"address":"x.lhr.life\u001b[2J"}}`, `{"type":"something.else","data":{"address":"x"}}`, `{"type":"run.localhost.tunnel.registered"}`} {
		if _, ok := parseLocalhostRunURL([]byte(other)); ok {
			t.Errorf("accepted %q", other)
		}
	}
}

func TestCloudflaredURL(t *testing.T) {
	line := "2026-11-27T10:00:00Z INF |  https://flashers-gregory-barnes-sons.trycloudflare.com                    |"
	if got := string(cloudflaredURL.Find([]byte(line))); got != "https://flashers-gregory-barnes-sons.trycloudflare.com" {
		t.Fatalf("got %q", got)
	}
}

func TestPinnedHostKeys(t *testing.T) {
	check, err := pinnedHostKeys(localhostRunHostKeys)
	if err != nil {
		t.Fatal(err)
	}
	pinned, _, _, _, _ := ssh.ParseAuthorizedKey([]byte(localhostRunHostKeys[0]))
	if err := check("localhost.run:22", nil, pinned); err != nil {
		t.Fatalf("pinned key rejected: %v", err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	impostor, _ := ssh.NewPublicKey(pub)
	if check("localhost.run:22", nil, impostor) == nil {
		t.Fatal("impostor key accepted")
	}
}
