package ai

import (
	"encoding/json"
	"strings"
)

// Ollama reserves memory for a fixed context and silently cuts a longer
// prompt. Its own default is 4,096 tokens on GPUs under 24 GB, less than the
// tools and a few log lines take, so Procyon always asks for a size.
const (
	defaultContext = 16384
	minContext     = 4096
	maxContext     = 262144
	// bytesPerToken is a cautious average for English, JSON and logs.
	bytesPerToken = 3.5
)

// fit shortens a conversation to about budget bytes, dropping the least
// useful parts first: old tool output, then the oldest questions with their
// answers, then the middle of long output in the current turn. The last
// question always stays, and msgs is not changed.
func fit(msgs []Message, budget int) []Message {
	out := append([]Message(nil), msgs...)
	size := func() int {
		n := 0
		for _, m := range out {
			n += messageSize(m)
		}
		return n
	}
	lastUser := 0
	for i, m := range out {
		if m.Role == "user" {
			lastUser = i
		}
	}
	shorten := func(from, to, keep int) {
		for i := from; i < to && size() > budget; i++ {
			if len(out[i].Results) == 0 {
				continue
			}
			rs := append([]Result(nil), out[i].Results...)
			for j := range rs {
				rs[j].Output = middle(rs[j].Output, keep)
			}
			out[i].Results = rs
		}
	}
	shorten(0, lastUser, 300)
	for size() > budget && lastUser > 0 {
		next := 1
		for out[next].Role != "user" {
			next++
		}
		out = out[next:]
		lastUser -= next
	}
	for _, keep := range []int{4000, 1500, 500} {
		shorten(lastUser, len(out), keep)
	}
	return out
}

func messageSize(m Message) int {
	n := len(m.Text) + 20
	for _, c := range m.Calls {
		n += len(c.Name) + len(c.Input) + 40
	}
	for _, r := range m.Results {
		n += len(r.Name) + len(r.Output) + 20
	}
	return n
}

// middle cuts the middle out of s, leaving about n bytes: the start says
// what it is, and the end of a log is the newest part.
func middle(s string, n int) string {
	if len(s) <= n+40 {
		return s
	}
	b := []byte(s)
	return validUTF8(b[:n/3]) + "\n…(shortened to fit)…\n" + validUTF8(b[len(b)-(n-n/3):])
}

func validUTF8(b []byte) string { return strings.ToValidUTF8(string(b), "") }

func (o *Ollama) context() int {
	if o.Context == 0 {
		return defaultContext
	}
	return o.Context
}

// promptBytes is what fits in the context, leaving a quarter for the reply
// (and for thinking, which many local models do first).
func (o *Ollama) promptBytes() int { return int(float64(o.context()) * 0.75 * bytesPerToken) }

func (o *Ollama) toolBudget() int { return min(ollamaToolBudget, o.promptBytes()*2/5) }

func defsSize(defs []map[string]any) int {
	if len(defs) == 0 {
		return 0
	}
	b, _ := json.Marshal(defs)
	return len(b)
}
