package monitor

import (
	"bufio"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"
)

// dockerEvent is the subset of `docker events --format '{{json .}}'`.
type dockerEvent struct {
	Action string `json:"Action"`
	Actor  struct {
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	Time int64 `json:"time"`
}

// toEvent maps a container event to the log, or ok=false to skip it.
func (d dockerEvent) toEvent() (Event, bool) {
	name := d.Actor.Attributes["name"]
	if name == "" {
		return Event{}, false
	}
	ev := Event{T: time.Unix(d.Time, 0).UTC(), Kind: "container", Subject: name, Level: "info"}
	switch {
	case d.Action == "start":
		ev.Text = name + " started"
	case d.Action == "die":
		code := d.Actor.Attributes["exitCode"]
		if code == "" || code == "0" {
			ev.Text = name + " stopped"
		} else {
			ev.Level = "warn"
			ev.Text = name + " exited with code " + code
		}
	case d.Action == "oom":
		ev.Level = "err"
		ev.Text = name + " ran out of memory and was killed"
	case strings.HasPrefix(d.Action, "health_status: unhealthy"):
		ev.Level = "warn"
		ev.Text = name + " is unhealthy"
	default:
		return Event{}, false
	}
	return ev, true
}

// watchDocker streams container events into ev until ctx ends, reconnecting
// with backoff when docker is missing or restarts.
func watchDocker(ctx context.Context, ev *Events) {
	wait := 5 * time.Second
	for ctx.Err() == nil {
		start := time.Now()
		if _, err := exec.LookPath("docker"); err == nil {
			cmd := exec.CommandContext(ctx, "docker", "events", "--format", "{{json .}}",
				"--filter", "type=container", "--filter", "event=start", "--filter", "event=die",
				"--filter", "event=oom", "--filter", "event=health_status")
			if out, err := cmd.StdoutPipe(); err == nil && cmd.Start() == nil {
				sc := bufio.NewScanner(out)
				for sc.Scan() {
					var d dockerEvent
					if json.Unmarshal(sc.Bytes(), &d) != nil {
						continue
					}
					if e, ok := d.toEvent(); ok {
						ev.Add(e)
					}
				}
				_ = cmd.Wait()
			}
		}
		if time.Since(start) > time.Minute {
			wait = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, 5*time.Minute)
	}
}
