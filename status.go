package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// statusLine keeps one status line at the bottom of an interactive terminal.
// Log output written through it appears above that line. Without a terminal
// (a service, a container, a pipe) every new status becomes a timestamped log
// line instead, so the output stays plain text.
type statusLine struct {
	mu    sync.Mutex
	out   io.Writer
	tty   bool
	text  string
	shown int // characters of the status currently on screen
}

func newStatusLine(f *os.File) *statusLine {
	return &statusLine{out: f, tty: isTerminal(f)}
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (l *statusLine) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.clearLocked()
	_, err := l.out.Write(p)
	l.drawLocked()
	return len(p), err
}

func (l *statusLine) Set(text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if text == l.text {
		return
	}
	l.text = text
	if !l.tty {
		fmt.Fprintln(l.out, time.Now().Format("15:04:05"), text)
		return
	}
	l.clearLocked()
	l.drawLocked()
}

// Close removes the status line so later output starts on a clean line.
func (l *statusLine) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.clearLocked()
	l.text = ""
}

// clearLocked overwrites the status with spaces; plain \r and spaces work on
// every terminal, including Windows consoles without ANSI support.
func (l *statusLine) clearLocked() {
	if l.shown > 0 {
		fmt.Fprint(l.out, "\r"+strings.Repeat(" ", l.shown)+"\r")
		l.shown = 0
	}
}

func (l *statusLine) drawLocked() {
	if l.tty && l.text != "" {
		fmt.Fprint(l.out, l.text)
		l.shown = utf8.RuneCountInString(l.text)
	}
}

// describeViewers renders viewer stats for the status line. Latency is left
// out where the status is logged line by line, so jitter adds no noise.
func describeViewers(st viewerStats, withLatency bool) string {
	switch {
	case st.Count == 0:
		return "viewers: none connected"
	case !withLatency:
		return fmt.Sprintf("viewers: %d connected", st.Count)
	case st.Measured == 0:
		return fmt.Sprintf("viewers: %d connected | latency: measuring", st.Count)
	}
	ms := func(d time.Duration) int64 { return d.Milliseconds() }
	return fmt.Sprintf("viewers: %d connected | latency: %d-%d ms, avg %d ms",
		st.Count, ms(st.Min), ms(st.Max), ms(st.Avg))
}

// showViewers refreshes the status line every second until done closes.
func showViewers(done <-chan struct{}, status *statusLine, srv *server) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		status.Set(describeViewers(srv.viewerStats(), status.tty))
		select {
		case <-done:
			return
		case <-t.C:
		}
	}
}
