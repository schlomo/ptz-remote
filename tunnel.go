package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// localhost.run host keys, pinned so the token cannot leak to an impostor.
var localhostRunHostKeys = []string{
	"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILVqOuSMnyeGDVO1lG6EaG5In/dXABCchhmHKkuRU2s9",
	"ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQC3lJnhW1oCXuAYV9IBdcJA+Vx7AHL5S/ZQvV2fhceOAPgO2kNQZla6xvUwoE4iw8lYu3zoE1KtieCU9yInWOVI6W/wFaT/ETH1tn55T2FVsK/zaxPiHZVJGLPPdEEid0vS2p1JDfc9onZ0pNSHLl1QusIOeMUyZ2bUMMLLgw46KOT9S3s/LmxgoJ3PocVUn5rVXz/Dng7Y8jYNe4IFrZOAUsi7hNBa+OYja6ceefpDvNDEJ1BdhbYfGolBdNA7f+FNl0kfaWru4Cblr843wBe2ckO/sNqgeAMXO/qH+SSgQxUXF2AgAw+TGp3yCIyYoOPvOgvcPsQziJLmDbUuQpnH",
}

func pinnedHostKeys(authorized []string) (ssh.HostKeyCallback, error) {
	var keys [][]byte
	for _, line := range authorized {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			return nil, err
		}
		keys = append(keys, key.Marshal())
	}
	return func(host string, _ net.Addr, key ssh.PublicKey) error {
		for _, k := range keys {
			if bytes.Equal(k, key.Marshal()) {
				return nil
			}
		}
		return fmt.Errorf("unknown host key for %s: %s", host, ssh.FingerprintSHA256(key))
	}, nil
}

// localhostRunEvent is the CloudEvent localhost.run prints with --output json.
type localhostRunEvent struct {
	Type string `json:"type"`
	Data struct {
		Address string `json:"address"`
	} `json:"data"`
}

var localhostRunAddress = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.(lhr\.life|localhost\.run)$`)

func parseLocalhostRunURL(line []byte) (string, bool) {
	var ev localhostRunEvent
	if json.Unmarshal(line, &ev) != nil || ev.Type != "run.localhost.tunnel.registered" || !localhostRunAddress.MatchString(ev.Data.Address) {
		return "", false
	}
	return "https://" + ev.Data.Address, true
}

const (
	sshTimeout        = 15 * time.Second
	maxTunnelChannels = 64
)

// runLocalhostRun keeps an in-process SSH reverse tunnel to localhost.run
// open, reconnecting on failure. Each connection may get a new address.
// Forwarded connections are proxied to the local HTTP server at localAddr, so
// both tunnel types share one hardened server.
func runLocalhostRun(ctx context.Context, localAddr string, announce func(string)) error {
	hostKeys, err := pinnedHostKeys(localhostRunHostKeys)
	if err != nil {
		return err
	}
	for {
		err := serveLocalhostRunOnce(ctx, localAddr, hostKeys, announce)
		if ctx.Err() != nil {
			return nil
		}
		log.Printf("tunnel: %q; reconnecting in 5s", err.Error())
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
		}
	}
}

func dialSSH(ctx context.Context, addr string, config *ssh.ClientConfig) (*ssh.Client, error) {
	conn, err := (&net.Dialer{Timeout: sshTimeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(sshTimeout)) // bound the handshake too
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		conn.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

func serveLocalhostRunOnce(ctx context.Context, localAddr string, hostKeys ssh.HostKeyCallback, announce func(string)) error {
	client, err := dialSSH(ctx, "localhost.run:22", &ssh.ClientConfig{User: "nokey", HostKeyCallback: hostKeys})
	if err != nil {
		return fmt.Errorf("connect localhost.run: %w", err)
	}
	defer client.Close()

	// localhost.run only accepts the literal bind address "localhost", which
	// ssh.Client.Listen cannot send, so the forward is requested by hand.
	forwarded := client.HandleChannelOpen("forwarded-tcpip")
	request := ssh.Marshal(struct {
		Addr string
		Port uint32
	}{"localhost", 80})
	if ok, _, err := client.SendRequest("tcpip-forward", true, request); err != nil || !ok {
		return fmt.Errorf("request port forward: ok=%v err=%v", ok, err)
	}
	go proxyChannels(forwarded, localAddr)

	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	output, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	// The server never answers want-reply session requests, so exec is sent
	// without waiting; it makes localhost.run print a JSON registration event.
	if _, err := session.SendRequest("exec", false, ssh.Marshal(struct{ Command string }{"--output json"})); err != nil {
		return err
	}
	go scanLines(output, func(line []byte) {
		if url, ok := parseLocalhostRunURL(line); ok {
			announce(url)
		}
	})

	done := make(chan error, 1)
	go func() { done <- client.Wait() }()
	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			return fmt.Errorf("connection closed: %v", err)
		case <-keepalive.C:
			if err := ping(ctx, client); err != nil {
				return err
			}
		}
	}
}

// ping sends an SSH keepalive that cannot hang on a half-dead connection.
func ping(ctx context.Context, client *ssh.Client) error {
	result := make(chan error, 1)
	go func() {
		_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
		result <- err
	}()
	select {
	case err := <-result:
		if err != nil {
			return fmt.Errorf("keepalive: %w", err)
		}
		return nil
	case <-time.After(sshTimeout):
		return fmt.Errorf("keepalive: no answer in %v", sshTimeout)
	case <-ctx.Done():
		return nil
	}
}

// proxyChannels pipes each forwarded SSH channel to the local HTTP server,
// rejecting channels beyond maxTunnelChannels.
func proxyChannels(channels <-chan ssh.NewChannel, localAddr string) {
	slots := make(chan struct{}, maxTunnelChannels)
	for nc := range channels {
		select {
		case slots <- struct{}{}:
		default:
			nc.Reject(ssh.ResourceShortage, "too many connections")
			continue
		}
		go func() {
			defer func() { <-slots }()
			ch, reqs, err := nc.Accept()
			if err != nil {
				return
			}
			go ssh.DiscardRequests(reqs)
			defer ch.Close()
			local, err := net.DialTimeout("tcp", localAddr, sshTimeout)
			if err != nil {
				return
			}
			defer local.Close()
			copied := make(chan struct{}, 2)
			go func() { io.Copy(local, ch); copied <- struct{}{} }()
			go func() { io.Copy(ch, local); copied <- struct{}{} }()
			<-copied // either side finished: tear down both
		}()
	}
}

var cloudflaredURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// runCloudflared starts a Cloudflare quick tunnel to localURL with the
// cloudflared binary at path.
func runCloudflared(ctx context.Context, path, localURL string, announce func(string)) error {
	cmd, err := agentCommand(ctx, path, "tunnel", "--no-autoupdate", "--url", localURL)
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := startAgent(cmd); err != nil {
		return err
	}
	// DNS waits end with this cloudflared, so a dead tunnel's link is never
	// announced after a fallback tunnel took over.
	waitCtx, stopWaits := context.WithCancel(ctx)
	var waits sync.WaitGroup
	defer waits.Wait()
	defer stopWaits()
	announced := map[string]bool{}
	scanLines(stderr, func(line []byte) {
		if match := cloudflaredURL.Find(line); match != nil && !announced[string(match)] {
			url := string(match) // copy: the scanner reuses line's buffer
			announced[url] = true
			// The hostname needs a few seconds to appear in DNS; announcing
			// earlier makes resolvers cache "not found" for a while.
			waits.Go(func() {
				err := waitForDNS(waitCtx, strings.TrimPrefix(url, "https://"))
				if waitCtx.Err() != nil {
					return
				}
				if err != nil {
					log.Printf("tunnel: %v; the link may need a minute to work", err)
				}
				announce(url)
			})
		}
	})
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("cloudflared exited: %w", err)
	}
	return nil
}

// waitForDNS polls a public resolver directly, keeping the local resolver
// from caching a negative answer.
func waitForDNS(ctx context.Context, host string) error {
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, "1.1.1.1:53")
	}}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if addrs, err := resolver.LookupHost(ctx, host); err == nil && len(addrs) > 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("could not confirm %s in public DNS (is DNS to 1.1.1.1 blocked?)", host)
}

// scanLines hands each line to handle and keeps draining r afterwards, so a
// child process never blocks on a full pipe.
func scanLines(r io.Reader, handle func([]byte)) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		handle(scanner.Bytes())
	}
	io.Copy(io.Discard, r)
}
