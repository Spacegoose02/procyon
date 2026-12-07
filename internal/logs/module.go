package logs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Module serves the Logs page API under /api/logs/.
type Module struct {
	R *Reader
}

// New returns the logs module. It also tees Procyon's own log output into an
// in-memory buffer so the "Procyon" source works without systemd.
func New() *Module {
	ring := NewRing(2000)
	log.SetOutput(io.MultiWriter(log.Writer(), ring))
	return &Module{R: &Reader{Self: ring, Unit: os.Getenv("PROCYON_UNIT")}}
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/logs/sources", authed(m.sources))
	mux.Handle("GET /api/logs/read", authed(m.read))
	mux.Handle("GET /api/logs/stream", authed(m.stream))
	mux.Handle("GET /api/logs/download", authed(m.download))
	mux.Handle("GET /api/logs/problems", authed(m.problems))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// queryFrom reads source, lines, since, q and level from the URL.
func queryFrom(r *http.Request, limit int) (Query, error) {
	v := r.URL.Query()
	q := Query{Source: v.Get("source"), Grep: v.Get("q"), Level: v.Get("level")}
	if s := v.Get("lines"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return q, fmt.Errorf("bad lines %q", s)
		}
		q.Lines = n
	}
	d, err := ParseSince(v.Get("since"))
	if err != nil {
		return q, err
	}
	q.Since = d
	return q, q.Normalize(limit)
}

func (m *Module) sources(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res := map[string]any{"containers": []Container{}, "units": []Unit{}}
	if cs, err := m.R.Containers(ctx); err != nil {
		res["dockerError"] = err.Error()
	} else if cs != nil {
		res["containers"] = cs
	}
	if us, err := m.R.Units(ctx); err != nil {
		res["unitsError"] = err.Error()
	} else if us != nil {
		res["units"] = us
	}
	writeJSON(w, 200, res)
}

func (m *Module) read(w http.ResponseWriter, r *http.Request) {
	q, err := queryFrom(r, maxLines)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	lines, err := m.R.Read(ctx, q)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	if lines == nil {
		lines = []Line{}
	}
	writeJSON(w, 200, map[string]any{"source": q.Source, "lines": lines})
}

func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	q, err := queryFrom(r, maxDownload)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	lines, err := m.R.Read(ctx, q)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	name := strings.NewReplacer(":", "-", "/", "-", "@", "-").Replace(q.Source)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="procyon-%s-%s.log"`, name, time.Now().Format("20060102-150405")))
	_ = WriteText(w, lines)
}

// WriteText writes lines as plain text: "time [source] level: text".
func WriteText(w io.Writer, lines []Line) error {
	for _, l := range lines {
		var b strings.Builder
		if !l.Time.IsZero() {
			b.WriteString(l.Time.Local().Format("2006-01-02 15:04:05.000 "))
		}
		if l.Source != "" {
			b.WriteString("[" + l.Source + "] ")
		}
		if l.Level != "" {
			b.WriteString(strings.ToUpper(l.Level) + ": ")
		}
		b.WriteString(l.Text)
		b.WriteByte('\n')
		if _, err := io.WriteString(w, b.String()); err != nil {
			return err
		}
	}
	return nil
}

// stream follows a source as Server-Sent Events. Each event's data is one
// JSON Line. An "end" event is sent when the source stops (for example the
// container exited), and an "error" event if it couldn't start.
func (m *Module) stream(w http.ResponseWriter, r *http.Request) {
	q, err := queryFrom(r, maxLines)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	_ = rc.Flush()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	lines := make(chan Line, 512)
	done := make(chan error, 1)
	go func() { done <- m.R.Follow(ctx, q, lines) }()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	send := func(event string, v any) bool {
		b, _ := json.Marshal(v)
		if event != "" {
			if _, err := fmt.Fprintf(w, "event: %s\n", event); err != nil {
				return false
			}
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	for {
		select {
		case <-ctx.Done():
			return
		case l := <-lines:
			if q.Match(l) && !send("", l) {
				return
			}
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		case err := <-done:
			// Drain anything still buffered before saying goodbye.
		drain:
			for {
				select {
				case l := <-lines:
					if q.Match(l) {
						send("", l)
					}
				default:
					break drain
				}
			}
			if err != nil && ctx.Err() == nil {
				send("error", map[string]string{"error": err.Error()})
			} else {
				send("end", map[string]string{})
			}
			return
		}
	}
}

func (m *Module) problems(w http.ResponseWriter, r *http.Request) {
	since, err := ParseSince(r.URL.Query().Get("since"))
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	writeJSON(w, 200, m.R.Problems(ctx, since, 100))
}
