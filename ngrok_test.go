package main

import "testing"

func TestParseNgrokLog(t *testing.T) {
	for line, want := range map[string]ngrokEvent{
		`{"lvl":"info","msg":"started tunnel","url":"https://996a-2003-ea.ngrok-free.app"}`: {url: "https://996a-2003-ea.ngrok-free.app"},
		`{"lvl":"info","msg":"started tunnel","url":"http://plain.ngrok-free.app"}`:         {},
		`{"lvl":"info","msg":"started tunnel","url":"https://x.ngrok.app/../evil"}`:         {},
		`{"lvl":"info","msg":"started tunnel","url":"https://x\u001b[2J.ngrok.app"}`:        {},
		`{"lvl":"info","msg":"open config file","err":null}`:                                {},
		`{"lvl":"eror","msg":"session closing","err":"authentication failed"}`:              {problem: "session closing: authentication failed"},
		`{"lvl":"crit","msg":"bad\u001b[2J"}`:                                               {problem: `"bad\x1b[2J"`},
		`not json`:                                                                          {},
	} {
		if got := parseNgrokLog([]byte(line)); got != want {
			t.Errorf("%s: got %+v, want %+v", line, got, want)
		}
	}
}
