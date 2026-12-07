package logs

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
	"time"
)

// logPrefix is the date the standard log package puts on each line; the
// Logs page shows its own time column.
var logPrefix = regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(\.\d+)? `)

// Ring keeps the last lines Procyon wrote to its own log, so the Logs page
// can show them when Procyon isn't running under systemd (dev, Docker, WSL).
// Use it as an io.Writer behind log.SetOutput.
type Ring struct {
	mu   sync.Mutex
	buf  []Line
	size int
	part []byte
	subs map[chan Line]struct{}
}

// NewRing returns a buffer that keeps the last size lines.
func NewRing(size int) *Ring {
	return &Ring{size: size, subs: map[chan Line]struct{}{}}
}

// Write splits p into lines and stores them.
func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.part = append(r.part, p...)
	for {
		i := bytes.IndexByte(r.part, '\n')
		if i < 0 {
			break
		}
		text := logPrefix.ReplaceAllString(strings.TrimRight(string(r.part[:i]), "\r"), "")
		r.part = r.part[i+1:]
		l := Line{Time: time.Now().UTC(), Source: "procyon", Text: text, Level: Classify(text)}
		r.buf = append(r.buf, l)
		if len(r.buf) > r.size {
			r.buf = r.buf[len(r.buf)-r.size:]
		}
		for ch := range r.subs {
			select {
			case ch <- l:
			default: // slow reader: drop rather than block logging
			}
		}
	}
	return len(p), nil
}

// Lines returns a copy of the buffered lines, newer than since if set.
func (r *Ring) Lines(since time.Duration) []Line {
	r.mu.Lock()
	defer r.mu.Unlock()
	cut := time.Time{}
	if since > 0 {
		cut = time.Now().Add(-since)
	}
	var out []Line
	for _, l := range r.buf {
		if !l.Time.Before(cut) {
			out = append(out, l)
		}
	}
	return out
}

// Subscribe returns a channel of new lines and a function to stop.
func (r *Ring) Subscribe() (<-chan Line, func()) {
	ch := make(chan Line, 256)
	r.mu.Lock()
	r.subs[ch] = struct{}{}
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		delete(r.subs, ch)
		r.mu.Unlock()
	}
}
