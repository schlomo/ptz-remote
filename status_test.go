package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestDescribeViewers(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct {
		st          viewerStats
		withLatency bool
		want        string
	}{
		{viewerStats{}, true, "viewers: none connected"},
		{viewerStats{Count: 2}, true, "viewers: 2 connected | latency: measuring"},
		{viewerStats{Count: 3, Measured: 2, Min: 20 * ms, Avg: 160 * ms, Max: 300 * ms}, true, "viewers: 3 connected | latency: 20-300 ms, avg 160 ms"},
		{viewerStats{Count: 3, Measured: 2, Min: 20 * ms, Avg: 160 * ms, Max: 300 * ms}, false, "viewers: 3 connected"},
	} {
		if got := describeViewers(c.st, c.withLatency); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestStatusLineKeepsLogsAboveStatus(t *testing.T) {
	var out bytes.Buffer
	l := &statusLine{out: &out, tty: true}
	l.Set("viewers: 1")
	l.Write([]byte("log line\n"))
	l.Set("viewers: 22")
	l.Close()
	want := "viewers: 1" + "\r          \r" + "log line\n" + "viewers: 1" + "\r          \r" + "viewers: 22" + "\r           \r"
	if out.String() != want {
		t.Fatalf("got %q\nwant %q", out.String(), want)
	}
}

func TestStatusLineWithoutTerminalPrintsChanges(t *testing.T) {
	var out bytes.Buffer
	l := &statusLine{out: &out}
	l.Set("viewers: 1")
	l.Set("viewers: 1")
	l.Write([]byte("log line\n"))
	l.Set("viewers: 2")
	if got := strings.Split(strings.TrimSpace(out.String()), "\n"); len(got) != 3 || !strings.HasSuffix(got[2], " viewers: 2") {
		t.Fatalf("got %q", got)
	}
}
