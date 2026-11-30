//go:build !windows

package main

import (
	"bufio"
	"context"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestMain lets the test binary act as the agent supervisor, as ptz-remote does.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == superviseArg {
		os.Exit(superviseAgent(os.Args[2:], os.Stdin))
	}
	os.Exit(m.Run())
}

func TestAgentStopsWhenPtzRemoteGoesAway(t *testing.T) {
	cmd, err := agentCommand(context.Background(), "/bin/sh", "-c", "echo $$; exec sleep 60")
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := startAgent(cmd); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	agent, _ := strconv.Atoi(line[:len(line)-1])
	if syscall.Kill(agent, 0) != nil {
		t.Fatal("agent not running")
	}

	cmd.Cancel() // closes the supervisor's stdin, as the kernel does when ptz-remote dies
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(agent, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatal("agent survived")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cmd.Wait()
}
