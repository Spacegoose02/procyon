package logs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Follow sends new lines from q.Source to out until ctx ends or every
// followed process exits. Lines are not filtered; callers apply q.Match.
// Backlog is not sent: call Read first.
func (r *Reader) Follow(ctx context.Context, q Query, out chan<- Line) error {
	switch {
	case q.Source == "procyon" && !r.selfFromJournal():
		ch, stop := r.Self.Subscribe()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case l := <-ch:
				select {
				case out <- l:
				case <-ctx.Done():
					return nil
				}
			}
		}
	case q.Source == "containers":
		cs, err := r.Containers(ctx)
		if err != nil {
			return err
		}
		var names []string
		for _, c := range cs {
			if c.State == "running" || c.State == "restarting" {
				names = append(names, c.Name)
			}
		}
		if len(names) > maxStreams {
			names = names[:maxStreams]
		}
		if len(names) == 0 {
			return errors.New("no containers are running")
		}
		var wg sync.WaitGroup
		for _, n := range names {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = r.follow(ctx, "docker", dockerArgs(n, Query{}, 0, true), func(s string) (Line, bool) { return ParseDocker(n, s), true }, out)
			}()
		}
		wg.Wait()
		return nil
	case strings.HasPrefix(q.Source, "container:"):
		n := strings.TrimPrefix(q.Source, "container:")
		return r.follow(ctx, "docker", dockerArgs(n, Query{}, 0, true), func(s string) (Line, bool) { return ParseDocker(n, s), true }, out)
	default:
		jq := Query{Source: q.Source}
		return r.follow(ctx, "journalctl", r.journalArgs(jq, 0, true), func(s string) (Line, bool) { return ParseJournal([]byte(s)) }, out)
	}
}

// follow runs one long-lived command and parses each output line.
func (r *Reader) follow(ctx context.Context, name string, args []string, parse func(string) (Line, bool), out chan<- Line) error {
	c := r.cmd(ctx, name, args...)
	pr, pw := io.Pipe()
	c.Stdout, c.Stderr = pw, pw
	if err := c.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%s is not installed on this server", name)
		}
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait(); pw.Close() }()
	sc := bufio.NewScanner(pr)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		l, ok := parse(sc.Text())
		if !ok {
			continue
		}
		if l.Time.IsZero() {
			l.Time = time.Now().UTC()
		}
		select {
		case out <- l:
		case <-ctx.Done():
			pr.Close()
			<-done
			return nil
		}
	}
	pr.Close()
	return <-done
}
