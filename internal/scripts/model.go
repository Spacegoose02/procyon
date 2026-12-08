// Package scripts is User Scripts: bash scripts written in the browser that
// run as root on a schedule, at boot, when the storage pool starts, or by
// hand, with live output and a log of recent runs. It is Procyon's version
// of the Unraid User Scripts plugin.
package scripts

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/backups"
)

// Errors that map to HTTP status codes.
var (
	ErrNotFound = errors.New("script not found")
	ErrBusy     = errors.New("script is already running")
)

// Special schedules. Anything else that is not empty is a cron expression.
const (
	AtBoot      = "@boot" // once after the server starts (not when only Procyon restarts)
	AtPoolStart = "@pool" // each time the storage pool is mounted, including at boot
)

// MaxScriptBytes is the largest script body accepted.
const MaxScriptBytes = 256 << 10

// keepRuns is how many runs (and their logs) are kept per script.
const keepRuns = 10

// Script is one user script. Its body lives in scripts/<id>/script.
type Script struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Schedule is "" (run by hand only), @boot, @pool, or a cron expression
	// (5 fields, or @hourly, @daily, @weekly, @monthly).
	Schedule string `json:"schedule,omitempty"`
	Paused   bool   `json:"paused,omitempty"`
	// Timeout in minutes stops a run that takes longer. 0 means no limit.
	Timeout int       `json:"timeout,omitempty"`
	Created time.Time `json:"created"`
	Runs    []Run     `json:"runs"` // newest first, at most keepRuns
}

// Run is one finished run.
type Run struct {
	ID       string    `json:"id"`
	Trigger  string    `json:"trigger"` // manual, schedule, boot, pool, assistant
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	ExitCode int       `json:"exitCode"`
	Status   string    `json:"status"` // ok, failed, canceled, timeout
	Error    string    `json:"error,omitempty"`
}

// State is scripts.json.
type State struct {
	Scripts []Script `json:"scripts"`
	BootID  string   `json:"bootId,omitempty"` // the boot the @boot scripts last ran in
}

var nameRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._()-]{0,63}$`)

// Validate checks the fields a user can set.
func (s *Script) Validate() error {
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.TrimSpace(s.Description)
	s.Schedule = strings.Join(strings.Fields(s.Schedule), " ")
	if !nameRe.MatchString(s.Name) {
		return fmt.Errorf("name must be 1-64 letters, digits, spaces or . _ ( ) -, starting with a letter or digit")
	}
	if len(s.Description) > 500 {
		return fmt.Errorf("description is longer than 500 characters")
	}
	if s.Timeout < 0 || s.Timeout > 7*24*60 {
		return fmt.Errorf("timeout must be 0 (no limit) to 10080 minutes")
	}
	switch s.Schedule {
	case "", AtBoot, AtPoolStart:
	default:
		if _, err := backups.ParseSchedule(s.Schedule); err != nil {
			return err
		}
	}
	return nil
}

// ValidateBody checks a script body.
func ValidateBody(body string) error {
	if len(body) > MaxScriptBytes {
		return fmt.Errorf("script is larger than %d KB", MaxScriptBytes>>10)
	}
	if strings.ContainsRune(body, 0) {
		return fmt.Errorf("script contains a NUL byte")
	}
	return nil
}

// DescribeSchedule puts a schedule into words.
func DescribeSchedule(s string) string {
	switch s {
	case "":
		return "Run by hand"
	case AtBoot:
		return "At server start"
	case AtPoolStart:
		return "When the storage pool starts"
	}
	c, err := backups.ParseSchedule(s)
	if err != nil {
		return "Invalid: " + s
	}
	if f := strings.Fields(s); len(f) == 5 && strings.HasPrefix(f[0], "*/") && f[1] == "*" && f[2] == "*" && f[3] == "*" && f[4] == "*" {
		return "Every " + f[0][2:] + " minutes"
	}
	return c.Describe()
}

// NextRun is the next scheduled time after t, or zero for non-cron schedules.
func NextRun(s string, t time.Time) time.Time {
	switch s {
	case "", AtBoot, AtPoolStart:
		return time.Time{}
	}
	c, err := backups.ParseSchedule(s)
	if err != nil {
		return time.Time{}
	}
	return c.Next(t)
}

// DefaultBody is the starting text of a new script.
const DefaultBody = `#!/bin/bash
# Runs as root on the server. Output appears live in Procyon and in the run log.
# Exit with a non-zero code to mark the run as failed.

echo "Hello from $(hostname) at $(date)"
`
