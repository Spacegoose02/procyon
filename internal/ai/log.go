package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Entry is one tool call in the action log.
type Entry struct {
	ID   int64     `json:"id"`
	Time time.Time `json:"time"`
	// Source is who asked: "assistant" for the chat, or the name of another
	// AI client.
	Source string `json:"source"`
	Tool   string `json:"tool"`
	// Input is the tool's input with secrets hidden and long text cut.
	Input json.RawMessage `json:"input,omitempty"`
	// Change marks tools that need approval; the rest only look things up.
	Change bool `json:"change,omitempty"`
	// Status is running, ok, error or declined. A call that was running when
	// Procyon stopped becomes "interrupted".
	Status string `json:"status"`
	// Output is the end of the result of a change, or an error.
	Output string `json:"output,omitempty"`
	MS     int64  `json:"ms,omitempty"`
}

const (
	logFile = "ai-log.jsonl"
	// Changes and lookups are kept separately, so a chatty session of
	// lookups can't push out the record of what was changed.
	logKeep       = 1000
	logMaxText    = 2000 // characters kept of each text in the input and of the output
	logCompactAge = 1000 // lines written before the file is rewritten
)

// actionLog keeps the newest tool calls in <data>/ai-log.jsonl (mode 0600).
// Each call is written when it starts and again when it ends, so one that
// takes Procyon down with it still leaves a trace.
type actionLog struct {
	path    string
	mu      sync.Mutex
	entries []Entry // oldest first
	next    int64
	written int
}

func openLog(dataDir string) *actionLog {
	l := &actionLog{path: filepath.Join(dataDir, logFile), next: 1}
	b, err := os.ReadFile(l.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("ai: reading the action log: %v", err)
		}
		return l
	}
	at := map[int64]int{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.ID == 0 {
			continue // a line cut short by a crash
		}
		if i, ok := at[e.ID]; ok {
			l.entries[i] = e
		} else {
			at[e.ID] = len(l.entries)
			l.entries = append(l.entries, e)
		}
		l.next = max(l.next, e.ID+1)
	}
	for i := range l.entries {
		if l.entries[i].Status == "running" {
			l.entries[i].Status = "interrupted"
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.compact()
	return l
}

// compact drops the oldest entries and rewrites the file. Callers hold mu.
func (l *actionLog) compact() {
	n := map[bool]int{}
	keep := make([]bool, len(l.entries))
	for i := len(l.entries) - 1; i >= 0; i-- {
		c := l.entries[i].Change
		n[c]++
		keep[i] = n[c] <= logKeep
	}
	var res []Entry
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for i, e := range l.entries {
		if keep[i] {
			res = append(res, e)
			_ = enc.Encode(e)
		}
	}
	l.entries, l.written = res, 0
	tmp := l.path + ".tmp"
	err := os.WriteFile(tmp, buf.Bytes(), 0o600)
	if err == nil {
		err = os.Rename(tmp, l.path)
	}
	if err != nil {
		log.Printf("ai: writing the action log: %v", err)
	}
}

// put adds or updates an entry. Callers hold mu.
func (l *actionLog) put(e Entry) {
	found := false
	for i := len(l.entries) - 1; i >= 0 && !found; i-- {
		if l.entries[i].ID == e.ID {
			l.entries[i], found = e, true
		}
	}
	if !found {
		l.entries = append(l.entries, e)
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		b, _ := json.Marshal(e)
		_, err = f.Write(append(b, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		log.Printf("ai: writing the action log: %v", err)
	}
	if l.written++; l.written >= logCompactAge {
		l.compact()
	}
}

func (l *actionLog) start(source string, t Tool, input json.RawMessage) Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := Entry{ID: l.next, Time: time.Now(), Source: source, Tool: t.Name, Change: t.Confirm, Status: "running", Input: logInput(input)}
	l.next++
	l.put(e)
	return e
}

func (l *actionLog) finish(e Entry, status, output string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e.Status, e.MS = status, time.Since(e.Time).Milliseconds()
	e.Output = tail(hideSecrets(output), logMaxText)
	l.put(e)
}

// list returns up to n entries older than before (0 for the newest), newest
// first.
func (l *actionLog) list(n int, before int64, changesOnly bool) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	res := []Entry{}
	for i := len(l.entries) - 1; i >= 0 && len(res) < n; i-- {
		if e := l.entries[i]; (before == 0 || e.ID < before) && (!changesOnly || e.Change) {
			res = append(res, e)
		}
	}
	return res
}

// logInput hides secrets in a tool's input and cuts its long texts.
func logInput(in json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(apps.RedactJSON(in), &v) != nil {
		return nil
	}
	var cut func(any) any
	cut = func(v any) any {
		switch v := v.(type) {
		case string:
			return clip(v, logMaxText)
		case []any:
			for i := range v {
				v[i] = cut(v[i])
			}
		case map[string]any:
			for k := range v {
				v[k] = cut(v[k])
			}
		}
		return v
	}
	b, _ := json.Marshal(cut(v))
	return b
}

// hideSecrets hides passwords in plain text, such as command output.
func hideSecrets(s string) string {
	q, _ := json.Marshal(s)
	var res string
	if json.Unmarshal(apps.RedactJSON(q), &res) != nil {
		return ""
	}
	return res
}

// CallTool runs a tool for source ("assistant", or the name of another AI
// client) and records it in the action log. It does not ask for approval:
// check Tool.Confirm first. The UIAction, if any, is for a browser to perform.
func (mod *Module) CallTool(ctx context.Context, source, name string, input json.RawMessage) (Result, *UIAction) {
	r := Result{Name: name}
	t, ok := mod.tool(name)
	if !ok {
		r.Output, r.IsError = fmt.Sprintf("unknown tool %q", name), true
		return r, nil
	}
	e := mod.log.start(source, t, input)
	r, act := runTool(ctx, t, input)
	switch {
	case r.IsError:
		mod.log.finish(e, "error", r.Output)
	case t.Confirm && !t.Sensitive:
		mod.log.finish(e, "ok", r.Output)
	default:
		mod.log.finish(e, "ok", "")
	}
	return r, act
}

// LogDeclined records a call that was refused instead of run.
func (mod *Module) LogDeclined(source, name string, input json.RawMessage, reason string) {
	t, ok := mod.tool(name)
	if !ok {
		return
	}
	mod.log.finish(mod.log.start(source, t, input), "declined", reason)
}

func (mod *Module) getLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	n, _ := strconv.Atoi(q.Get("limit"))
	if n <= 0 || n > 200 {
		n = 50
	}
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	writeJSON(w, 200, mod.log.list(n, before, q.Get("changes") == "1"))
}
