package logs

import (
	"context"
	"strings"
	"time"
)

// Problems is a summary of what looks wrong on the server right now: failed
// services, warning and error lines from the journal, and containers that
// stopped badly or logged errors. The Logs page shows it, and the AI
// assistant reads it to explain problems.
type Problems struct {
	Since       string             `json:"since"`
	FailedUnits []Unit             `json:"failedUnits"`
	System      []Line             `json:"system"`
	SystemError string             `json:"systemError,omitempty"`
	Containers  []ContainerProblem `json:"containers"`
	DockerError string             `json:"dockerError,omitempty"`
}

// ContainerProblem is one container with a bad state or error lines.
type ContainerProblem struct {
	Container
	Lines []Line `json:"lines"`
}

// Problems collects problems from the last since (default one hour).
// perSource caps the lines kept for the journal and for each container.
func (r *Reader) Problems(ctx context.Context, since time.Duration, perSource int) Problems {
	if since <= 0 {
		since = time.Hour
	}
	p := Problems{Since: since.String(), FailedUnits: []Unit{}, System: []Line{}, Containers: []ContainerProblem{}}
	if units, err := r.Units(ctx); err == nil {
		for _, u := range units {
			if u.Active == "failed" {
				p.FailedUnits = append(p.FailedUnits, u)
			}
		}
	}
	sys, err := r.Read(ctx, Query{Source: "system", Since: since, Level: "warn", Lines: perSource})
	if err != nil {
		p.SystemError = err.Error()
	} else if sys != nil {
		p.System = sys
	}
	cs, err := r.Containers(ctx)
	if err != nil {
		p.DockerError = err.Error()
		return p
	}
	for _, c := range cs {
		lines, _ := r.Read(ctx, Query{Source: "container:" + c.Name, Since: since, Level: "warn", Lines: perSource})
		if len(lines) == 0 && !badState(c) {
			continue
		}
		if lines == nil {
			lines = []Line{}
		}
		p.Containers = append(p.Containers, ContainerProblem{Container: c, Lines: lines})
	}
	return p
}

// badState reports a container that is restarting, dead, or exited non-zero.
func badState(c Container) bool {
	switch c.State {
	case "restarting", "dead":
		return true
	case "exited":
		return !strings.HasPrefix(c.Status, "Exited (0)")
	}
	return false
}
