package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/config"
)

// script is a fake provider that replays canned replies and records requests.
type script struct {
	replies []Message
	seen    [][]Message
}

func (s *script) Name() string { return "fake" }
func (s *script) Chat(_ context.Context, _ string, _ []Tool, msgs []Message) (Message, error) {
	s.seen = append(s.seen, append([]Message(nil), msgs...))
	r := s.replies[0]
	s.replies = s.replies[1:]
	return r, nil
}

func newTestModule(t *testing.T) *Module {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := New(dir, &apps.Manager{Dir: dir + "/apps"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return mod
}

type provider struct{ tools []Tool }

func (p provider) AITools() []Tool { return p.tools }

func TestReadOnlyToolsRunWithoutApproval(t *testing.T) {
	mod := newTestModule(t)
	p := &script{replies: []Message{
		{Role: "assistant", Calls: []Call{{ID: "1", Name: "list_apps", Input: json.RawMessage(`{}`)}}},
		{Role: "assistant", Text: "You have no apps yet."},
	}}
	res, err := mod.Run(context.Background(), p, []Message{{Role: "user", Text: "what's installed?"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pending) != 0 || len(res.Messages) != 4 {
		t.Fatalf("got %+v", res)
	}
	if r := res.Messages[2].Results[0]; r.IsError || r.Output != "[]" {
		t.Fatalf("tool result %+v", r)
	}
}

func TestConfirmToolWaitsForApproval(t *testing.T) {
	mod := newTestModule(t)
	ran := 0
	mod.Collect(provider{[]Tool{{Name: "demo_reboot", Description: "reboot", Confirm: true,
		Run: func(context.Context, json.RawMessage) (any, error) { ran++; return "ok", nil }}}})
	call := Message{Role: "assistant", Calls: []Call{{ID: "c1", Name: "demo_reboot"}}}
	p := &script{replies: []Message{call}}
	res, err := mod.Run(context.Background(), p, []Message{{Role: "user", Text: "reboot"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pending) != 1 || res.Pending[0].ID != "c1" || ran != 0 {
		t.Fatalf("expected pending approval, got %+v ran=%d", res, ran)
	}
	// Declined: the tool must not run, and the model is told.
	p.replies = []Message{{Role: "assistant", Text: "OK, I won't."}}
	res2, err := mod.Run(context.Background(), p, res.Messages, map[string]bool{"c1": false})
	if err != nil {
		t.Fatal(err)
	}
	if ran != 0 || !strings.Contains(res2.Messages[2].Results[0].Output, "declined") {
		t.Fatalf("declined call ran or wrong result: %+v", res2.Messages)
	}
	// Approved: it runs.
	p.replies = []Message{{Role: "assistant", Text: "Done."}}
	if _, err := mod.Run(context.Background(), p, res.Messages, map[string]bool{"c1": true}); err != nil {
		t.Fatal(err)
	}
	if ran != 1 {
		t.Fatalf("approved call ran %d times", ran)
	}
}

func TestOpenInstallFormFromTemplate(t *testing.T) {
	mod := newTestModule(t)
	tool, _ := mod.tool("open_install_form")
	out, err := tool.Run(context.Background(), json.RawMessage(`{"template":"ollama","app":{"name":"llm"}}`))
	if err != nil {
		t.Fatal(err)
	}
	act, ok := out.(UIAction)
	if !ok || act.Kind != "install_form" {
		t.Fatalf("got %#v", out)
	}
	a := act.Data.(apps.App)
	if a.Name != "llm" || a.Image != "ollama/ollama:latest" || a.Volumes[0].Host != "/srv/appdata/ollama" {
		t.Fatalf("app not filled: %+v", a)
	}
}

func TestDuplicateToolPanics(t *testing.T) {
	mod := newTestModule(t)
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	mod.Collect(provider{[]Tool{{Name: "list_apps", Description: "x", Run: func(context.Context, json.RawMessage) (any, error) { return nil, nil }}}})
}

func TestAnthropicRoundTrip(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") == "" {
			t.Errorf("headers: %v", r.Header)
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		io.WriteString(w, `{"stop_reason":"tool_use","content":[{"type":"thinking","thinking":"","signature":"s"},{"type":"text","text":"Checking"},{"type":"tool_use","id":"tu1","name":"list_apps","input":{}}]}`)
	}))
	defer srv.Close()
	a := &Anthropic{Key: "k", BaseURL: srv.URL}
	msgs := []Message{
		{Role: "user", Text: "hi"},
		{Role: "assistant", Provider: "anthropic", Raw: json.RawMessage(`[{"type":"tool_use","id":"x","name":"list_apps","input":{}}]`)},
		{Role: "tool", Results: []Result{{ID: "x", Name: "list_apps", Output: "[]"}}},
		{Role: "user", Text: "and now?"},
	}
	m, err := a.Chat(context.Background(), "sys", mod(t).Tools(), msgs)
	if err != nil {
		t.Fatal(err)
	}
	if m.Text != "Checking" || len(m.Calls) != 1 || m.Calls[0].ID != "tu1" || !strings.Contains(string(m.Raw), "thinking") {
		t.Fatalf("parsed %+v", m)
	}
	sent := got["messages"].([]any)
	if len(sent) != 3 { // tool results and the next user text merge into one user turn
		t.Fatalf("sent %d messages: %v", len(sent), sent)
	}
	if got["model"] != DefaultClaudeModel || got["fallbacks"] != "default" {
		t.Fatalf("body %v", got)
	}
}

func mod(t *testing.T) *Module { return newTestModule(t) }

func TestOllamaRoundTrip(t *testing.T) {
	var got struct{ Messages []map[string]any }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		io.WriteString(w, `{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"app_logs","arguments":{"name":"sonarr"}}}]}}`)
	}))
	defer srv.Close()
	o := &Ollama{URL: srv.URL, Model: "qwen3"}
	m, err := o.Chat(context.Background(), "sys", nil, []Message{
		{Role: "user", Text: "why is sonarr down"},
		{Role: "assistant", Calls: []Call{{ID: "a", Name: "list_apps"}}},
		{Role: "tool", Results: []Result{{ID: "a", Name: "list_apps", Output: "[]"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Calls) != 1 || m.Calls[0].Name != "app_logs" || string(m.Calls[0].Input) != `{"name":"sonarr"}` {
		t.Fatalf("parsed %+v", m)
	}
	if len(got.Messages) != 4 || got.Messages[0]["role"] != "system" || got.Messages[3]["role"] != "tool" {
		t.Fatalf("sent %v", got.Messages)
	}
}

func TestSettingsHideKey(t *testing.T) {
	st, _ := loadSettings(t.TempDir())
	if err := st.update(Settings{Provider: "anthropic", AnthropicKey: "secret"}, false); err != nil {
		t.Fatal(err)
	}
	if err := st.update(Settings{Provider: "anthropic"}, false); err != nil {
		t.Fatal(err)
	}
	if st.get().AnthropicKey != "secret" {
		t.Fatal("empty key should keep the stored key")
	}
	if p := st.public(); p.AnthropicKey != "" || !p.HasKey {
		t.Fatalf("public leaks key: %+v", p)
	}
	if err := st.update(Settings{Provider: "bogus"}, false); err == nil {
		t.Fatal("bad provider accepted")
	}
	if err := st.update(Settings{Provider: "ollama", OllamaURL: "file:///etc"}, false); err == nil {
		t.Fatal("bad URL accepted")
	}
}

func TestTestEndpointUsesSavedKey(t *testing.T) {
	mod := newTestModule(t)
	if err := mod.settings.update(Settings{Provider: "anthropic", AnthropicKey: "saved"}, false); err != nil {
		t.Fatal(err)
	}
	var gotKey string
	mod.newProvider = func(s Settings) Provider {
		gotKey = s.AnthropicKey
		return &script{replies: []Message{{Role: "assistant", Text: "Hello from the test model."}}}
	}
	mux := http.NewServeMux()
	mod.Routes(mux, func(f http.HandlerFunc) http.Handler { return f })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/ai/test", strings.NewReader(`{"provider":"anthropic"}`)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Hello from the test model") || gotKey != "saved" {
		t.Fatalf("code %d body %s key %q", rec.Code, rec.Body.String(), gotKey)
	}
}

type dynTools []Tool

func (d dynTools) AIDynamicTools() []Tool { return d }

func TestDynamicTools(t *testing.T) {
	mod := &Module{reg: NewRegistry()}
	run := func(context.Context, json.RawMessage) (any, error) { return "ok", nil }
	mod.reg.Register(Tool{Name: "taken", Description: "x", Run: run})
	mod.Collect(dynTools{{Name: "plugin_x_go", Description: "x", Run: run}, {Name: "taken", Description: "clash", Run: run}})
	if _, ok := mod.tool("plugin_x_go"); !ok {
		t.Fatal("dynamic tool not found")
	}
	if tl, _ := mod.tool("taken"); tl.Description != "x" {
		t.Fatal("dynamic tool replaced a registered one")
	}
	n := 0
	for _, tl := range mod.Tools() {
		if tl.Name == "taken" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("taken listed %d times", n)
	}
}

func TestSystemPromptPersona(t *testing.T) {
	if p := systemPrompt("", nil); strings.Contains(p, "mascot") {
		t.Fatal("persona without a name")
	}
	if p := systemPrompt("Baxter", nil); !strings.Contains(p, "you appear as Baxter") {
		t.Fatalf("no persona: %s", p)
	}
	mod := &Module{}
	if mod.persona() != "" {
		t.Fatal("nil Persona should give no name")
	}
	mod.Persona = func() string { return "Rocket" }
	if mod.persona() != "Rocket" {
		t.Fatal("Persona not used")
	}
}
