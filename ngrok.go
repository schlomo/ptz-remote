package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"regexp"
)

// runNgrok runs the ngrok agent at path. ngrok handles its own credentials
// (`ngrok config add-authtoken` or NGROK_AUTHTOKEN); this program never sees
// them.
func runNgrok(ctx context.Context, path, localURL string, announce func(string)) error {
	cmd, err := agentCommand(ctx, path, "http", localURL, "--log", "stdout", "--log-format", "json")
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := startAgent(cmd); err != nil {
		return err
	}
	announced := map[string]bool{}
	scanLines(stdout, func(line []byte) {
		event := parseNgrokLog(line)
		switch {
		case event.url != "" && !announced[event.url]:
			announced[event.url] = true
			announce(event.url)
		case event.problem != "":
			log.Printf("ngrok: %s", event.problem)
		}
	})
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return fmt.Errorf("ngrok exited: %w", err)
	}
	return nil
}

type ngrokEvent struct {
	url     string // set when a tunnel started
	problem string // set for errors worth showing
}

var printable = regexp.MustCompile(`^[[:print:]]*$`)

// parseNgrokLog reads one line of `ngrok --log-format json`. Only HTTPS
// tunnel URLs with a plain host are accepted; error text is reduced to
// printable characters before it reaches the terminal.
func parseNgrokLog(line []byte) ngrokEvent {
	var entry struct {
		Level string `json:"lvl"`
		Msg   string `json:"msg"`
		URL   string `json:"url"`
		Err   any    `json:"err"`
	}
	if json.Unmarshal(line, &entry) != nil {
		return ngrokEvent{}
	}
	if entry.Msg == "started tunnel" {
		u, err := url.Parse(entry.URL)
		if err == nil && u.Scheme == "https" && u.Host != "" && u.Path == "" && u.User == nil && validHostname.MatchString(u.Host) {
			return ngrokEvent{url: "https://" + u.Host}
		}
		return ngrokEvent{}
	}
	if entry.Level != "eror" && entry.Level != "crit" {
		return ngrokEvent{}
	}
	problem := entry.Msg
	if entry.Err != nil {
		problem = fmt.Sprintf("%s: %v", entry.Msg, entry.Err)
	}
	if !printable.MatchString(problem) {
		problem = fmt.Sprintf("%q", problem)
	}
	return ngrokEvent{problem: problem}
}

var validHostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
