package ai_test

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/ai"
)

// fakeClaude checks thinking blocks like the Claude API does: a block's
// signature stands for the system prompt and tools it was made with, and a
// request that changed them fails unless it asks to drop such blocks.
type fakeClaude struct {
	t        *testing.T
	replies  []string // content after the thinking block, one per answer
	requests int
	dropped  int
}

func (f *fakeClaude) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.requests++
	var body struct {
		System   string
		Tools    json.RawMessage
		Thinking struct {
			Type         string
			BlockBinding *struct {
				Mode string `json:"prefix_mismatch_behavior"`
			} `json:"block_binding"`
		}
		Messages []struct {
			Role    string
			Content []struct{ Type, Signature string }
		}
	}
	b, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(b, &body); err != nil {
		f.t.Errorf("request: %v", err)
	}
	fail := func(msg string) {
		w.WriteHeader(400)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": "invalid_request_error", "message": msg}})
	}
	drop := false
	if bb := body.Thinking.BlockBinding; bb != nil {
		if !strings.Contains(r.Header.Get("anthropic-beta"), "thinking-binding-controls-2026-08-01") {
			fail("thinking.adaptive.block_binding: Extra inputs are not permitted")
			return
		}
		drop = bb.Mode == "drop_block" && body.Thinking.Type == "adaptive"
	}
	h := fnv.New64()
	io.WriteString(h, body.System)
	h.Write(body.Tools)
	sig := fmt.Sprint(h.Sum64())
	for i, m := range body.Messages {
		for j, c := range m.Content {
			if c.Type != "thinking" || c.Signature == sig {
				continue
			}
			if !drop {
				fail(fmt.Sprintf("messages.%d.content.%d: Invalid `signature` in `thinking` block. The block is bound to a different conversation.", i, j))
				return
			}
			f.dropped++
		}
	}
	reply, stop := f.replies[0], "end_turn"
	f.replies = f.replies[1:]
	if strings.Contains(reply, "tool_use") {
		stop = "tool_use"
	}
	fmt.Fprintf(w, `{"stop_reason":%q,"content":[{"type":"thinking","thinking":"","signature":%q},%s]}`, stop, sig, reply)
}

const done = `{"type":"text","text":"Done."}`

// ask adds a question to the chat and returns the chat with the answer.
func ask(t *testing.T, mod *ai.Module, url, model string, msgs []ai.Message, q string) []ai.Message {
	t.Helper()
	res, err := mod.Run(context.Background(), &ai.Anthropic{Key: "k", BaseURL: url, Model: model}, append(msgs, ai.Message{Role: "user", Text: q}), nil)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	return res.Messages
}

func TestClaudeKeepsThinkingBetweenQuestions(t *testing.T) {
	f := &fakeClaude{t: t, replies: []string{done, done, done}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	mod := full(t)
	var msgs []ai.Message
	for _, q := range []string{"Create a share called photos", "Is my UPS battery ok?", "Set up a WireGuard VPN"} {
		msgs = ask(t, mod, srv.URL, "", msgs, q)
	}
	if f.dropped != 0 || f.requests != 3 {
		t.Fatalf("%d thinking blocks lost in %d requests, want 0 in 3", f.dropped, f.requests)
	}
}

func TestClaudeSurvivesChangedTools(t *testing.T) {
	// A model that isn't in the list of checking models takes the retry.
	for model, requests := range map[string]int{"": 2, "claude-next": 3} {
		f := &fakeClaude{t: t, replies: []string{`{"type":"tool_use","id":"1","name":"find_tools","input":{"query":"ups battery rules"}}`, done}}
		srv := httptest.NewServer(f)
		ask(t, full(t), srv.URL, model, nil, "Create a share called photos")
		if f.dropped != 1 || f.requests != requests {
			t.Errorf("model %q: %d blocks dropped in %d requests, want 1 in %d", model, f.dropped, f.requests, requests)
		}

		// A chat saved before an update, with other tools and prompt.
		f.replies, f.dropped = []string{done}, 0
		ask(t, full(t), srv.URL, model, []ai.Message{
			{Role: "user", Text: "hello"},
			{Role: "assistant", Provider: "anthropic", Raw: json.RawMessage(`[{"type":"thinking","thinking":"","signature":"old"},{"type":"text","text":"Hi!"}]`)},
		}, "what's running?")
		if f.dropped != 1 {
			t.Errorf("model %q: saved chat dropped %d blocks, want 1", model, f.dropped)
		}
		srv.Close()
	}
}

func TestStableToolsOnlyGrow(t *testing.T) {
	all := full(t).Tools()
	names := func(msgs []ai.Message) []string {
		var r []string
		for _, tl := range ai.SelectStable(all, msgs) {
			r = append(r, tl.Name)
		}
		return r
	}
	msgs := []ai.Message{{Role: "user", Text: "hello"}, {Role: "assistant", Text: "Hi!"}, {Role: "user", Text: "Create a share called photos"}}
	first := names(msgs)
	if !strings.Contains(strings.Join(first, " "), "shares_create") {
		t.Fatalf("a greeting settled the list: %v", first)
	}
	// Using a tool from the list changes nothing.
	msgs = append(msgs, ai.Message{Role: "assistant", Calls: []ai.Call{{ID: "1", Name: "shares_list"}}},
		ai.Message{Role: "tool", Results: []ai.Result{{ID: "1", Name: "shares_list"}}}, ai.Message{Role: "user", Text: "Is my UPS battery ok?"})
	if got := names(msgs); !reflect.DeepEqual(got, first) {
		t.Fatalf("list changed: %v, then %v", first, got)
	}
	// One that was looked up is added, and nothing goes.
	found, _ := json.Marshal([]map[string]string{{"name": "ups_set_rules"}})
	msgs = append(msgs, ai.Message{Role: "assistant", Calls: []ai.Call{{ID: "2", Name: "find_tools"}}},
		ai.Message{Role: "tool", Results: []ai.Result{{ID: "2", Name: "find_tools", Output: string(found)}}})
	if got := names(msgs); len(got) != len(first)+1 || !strings.Contains(strings.Join(got, " "), "ups_set_rules") {
		t.Fatalf("after a lookup: %v, then %v", first, got)
	}
}
