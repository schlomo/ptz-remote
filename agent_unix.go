//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// superviseArg makes ptz-remote run as the supervisor of one tunnel agent.
const superviseArg = "__supervise-agent"

// agentCommand runs a tunnel agent (ngrok, cloudflared) under a supervisor:
// ptz-remote itself in supervisor mode, in its own process group so Ctrl+C
// in the terminal does not stop the tunnel before pages learn that the
// session ended. The supervisor stops the agent when its stdin closes, which
// the kernel does whenever ptz-remote ends, even on kill -9.
func agentCommand(ctx context.Context, path string, args ...string) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, append([]string{superviseArg, path}, args...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = agentStopGrace + 2*time.Second
	return cmd, nil
}

func startAgent(cmd *exec.Cmd) error { return cmd.Start() }

// agentStopGrace is how long an agent gets to exit after SIGTERM.
const agentStopGrace = 3 * time.Second

// superviseAgent runs args as a child sharing this process's stdout and
// stderr, and stops it once stdin reaches EOF. It returns the exit code.
func superviseAgent(args []string, stdin io.Reader) int {
	signal.Ignore(os.Interrupt, syscall.SIGHUP)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start tunnel agent:", err)
		return 1
	}
	go func() {
		io.Copy(io.Discard, stdin)
		cmd.Process.Signal(syscall.SIGTERM)
		time.Sleep(agentStopGrace)
		cmd.Process.Kill()
	}()
	err := cmd.Wait()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return max(1, exit.ExitCode())
	}
	if err != nil {
		return 1
	}
	return 0
}
