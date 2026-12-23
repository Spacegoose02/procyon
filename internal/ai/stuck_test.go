package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/store"
)

// fakeClaude answers with reply and fails the test when a request holds a
// tool call without a result in the next message, which the API rejects.
func fakeClaude(t *testing.T, reply string) *Anthropic {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string
				Content []anthBlock
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		for i, m := range body.Messages {
			for _, b := range m.Content {
				if b.Type != "tool_use" {
					continue
				}
				found := false
				if i+1 < len(body.Messages) {
					for _, n := range body.Messages[i+1].Content {
						found = found || n.Type == "tool_result" && n.ToolUseID == b.ID
					}
				}
				if !found {
					t.Errorf("tool call %s was sent without a result", b.ID)
				}
			}
		}
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return &Anthropic{Key: "k", BaseURL: srv.URL}
}

const sayHi = `{"stop_reason":"end_turn","content":[{"type":"text","text":"hi"}]}`

func TestMessageInsteadOfApproval(t *testing.T) {
	mod := newTestModule(t)
	msgs := []Message{
		{Role: "user", Text: "stop sonarr and check radarr"},
		{Role: "assistant", Provider: "anthropic",
			Raw:   json.RawMessage(`[{"type":"tool_use","id":"a","name":"app_action","input":{}},{"type":"tool_use","id":"b","name":"list_apps","input":{}}]`),
			Calls: []Call{{ID: "a", Name: "app_action"}, {ID: "b", Name: "list_apps"}}},
		{Role: "user", Text: "wait, don't"},
	}
	res, err := mod.Run(context.Background(), fakeClaude(t, sayHi), msgs, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The browser gets the repaired conversation back, so it stays valid.
	if len(res.Messages) != 5 || res.Messages[2].Role != "tool" || len(res.Messages[2].Results) != 2 || !res.Messages[2].Results[0].IsError {
		t.Fatalf("messages %+v", res.Messages)
	}
}

func TestSettleKeepsPartialResults(t *testing.T) {
	calls := []Call{{ID: "a"}, {ID: "b"}}
	out := settle([]Message{{Role: "assistant", Calls: calls}, {Role: "tool", Results: []Result{{ID: "a", Output: "done"}}}, {Role: "user", Text: "x"}})
	if len(out) != 3 || len(out[1].Results) != 2 || out[1].Results[0].Output != "done" || out[1].Results[1].ID != "b" {
		t.Fatalf("got %+v", out)
	}
	if out := settle([]Message{{Role: "assistant", Calls: calls}}); len(out) != 1 {
		t.Fatalf("a call still waiting for approval was answered: %+v", out)
	}
}

func TestCutOffReplyDoesNotBlockChat(t *testing.T) {
	for _, stop := range []string{"max_tokens", "refusal"} {
		mod := newTestModule(t)
		cut := fakeClaude(t, `{"stop_reason":"`+stop+`","content":[{"type":"text","text":"x"},{"type":"tool_use","id":"t","name":"list_apps","input":{}}]}`)
		res, err := mod.Run(context.Background(), cut, []Message{{Role: "user", Text: "a"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mod.Run(context.Background(), fakeClaude(t, sayHi), append(res.Messages, Message{Role: "user", Text: "go on"}), nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStepLimitAnswersLastCall(t *testing.T) {
	mod := newTestModule(t)
	p := &script{}
	for i := range maxSteps {
		p.replies = append(p.replies, Message{Role: "assistant", Calls: []Call{{ID: fmt.Sprint(i), Name: "nope"}}})
	}
	res, err := mod.Run(context.Background(), p, []Message{{Role: "user", Text: "a"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := len(res.Messages)
	if res.Messages[n-1].Role != "assistant" || res.Messages[n-2].Role != "tool" || res.Messages[n-2].Results[0].ID != fmt.Sprint(maxSteps-1) {
		t.Fatalf("end of chat %+v", res.Messages[n-3:])
	}
}

func TestStoreSearchCoversEverySource(t *testing.T) {
	mod := newTestModule(t)
	var list []store.Template
	add := func(source, name, title, desc string) {
		list = append(list, store.Template{App: apps.App{Name: name, Title: title, Image: "x/" + name, Description: desc}, Source: source, ID: source + "/" + name})
	}
	for i := range 100 {
		add("casaos", fmt.Sprintf("app%d", i), fmt.Sprintf("App %d", i), "Works with sonarr. "+strings.Repeat("long ", 100))
	}
	add("lsio", "sonarr", "Sonarr", "TV shows")
	mod.Templates = func(context.Context) ([]store.Template, []store.SourceStatus) {
		return list, []store.SourceStatus{{Source: store.Source{Name: "binhex", Enabled: true}, Error: "offline"}}
	}
	search, _ := mod.tool("list_store_templates")
	out, err := search.Run(context.Background(), json.RawMessage(`{"query":"sonarr"}`))
	if err != nil {
		t.Fatal(err)
	}
	res := out.(templateResults)
	if res.Total != 101 || len(res.Templates) != maxTemplates || res.Templates[0].ID != "lsio/sonarr" || !strings.Contains(res.Note, "binhex") {
		t.Fatalf("total %d, first %+v, note %q", res.Total, res.Templates[0], res.Note)
	}
	if b, _ := json.Marshal(res); len(b) > maxOutput {
		t.Fatalf("results are %d bytes and would be cut", len(b))
	}
	form, _ := mod.tool("open_install_form")
	for _, ref := range []string{"lsio/sonarr", "sonarr"} {
		act, err := form.Run(context.Background(), json.RawMessage(`{"template":"`+ref+`"}`))
		if err != nil || act.(UIAction).Data.(apps.App).Image != "x/sonarr" {
			t.Fatalf("%s: %v %+v", ref, err, act)
		}
	}
}

func TestGetAppHidesStackSecrets(t *testing.T) {
	// Written straight to disk: saving through the manager needs Docker.
	dir := t.TempDir()
	b, _ := json.Marshal(apps.App{Name: "db", Compose: "services:\n  db:\n    image: postgres\n    environment:\n      POSTGRES_PASSWORD: hunter22\n"})
	if err := os.MkdirAll(filepath.Join(dir, "db"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "db", "app.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := New(dir, &apps.Manager{Dir: dir}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := mod.runCall(context.Background(), Call{ID: "1", Name: "get_app", Input: json.RawMessage(`{"name":"db"}`)}, nil)
	if r.IsError || strings.Contains(r.Output, "hunter22") || !strings.Contains(r.Output, "postgres") {
		t.Fatalf("got %+v", r)
	}
}
