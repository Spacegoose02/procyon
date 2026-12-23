package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Ollama talks to a local Ollama server's /api/chat endpoint.
type Ollama struct {
	URL   string // default http://127.0.0.1:11434
	Model string
	// Context is the context size in tokens to ask for; 0 means the default.
	Context int
	Client  *http.Client
}

// DefaultOllamaURL is where the Ollama store app listens on the host.
const DefaultOllamaURL = "http://127.0.0.1:11434"

func (o *Ollama) Name() string { return "ollama" }

func (o *Ollama) base() string {
	if o.URL == "" {
		return DefaultOllamaURL
	}
	return strings.TrimRight(o.URL, "/")
}

type ollamaCall struct {
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type ollamaMsg struct {
	Role      string       `json:"role"`
	Content   string       `json:"content"`
	ToolCalls []ollamaCall `json:"tool_calls,omitempty"`
	ToolName  string       `json:"tool_name,omitempty"`
}

// Chat implements Provider.
func (o *Ollama) Chat(ctx context.Context, system string, tools []Tool, msgs []Message) (Message, error) {
	if o.Model == "" {
		return Message{}, errors.New("no Ollama model chosen; pick one in the assistant settings")
	}
	var defs []map[string]any
	for _, t := range tools {
		defs = append(defs, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": schemaOf(t)}})
	}
	om := []ollamaMsg{{Role: "system", Content: system}}
	for _, m := range fit(msgs, o.promptBytes()-len(system)-defsSize(defs)) {
		switch m.Role {
		case "user":
			om = append(om, ollamaMsg{Role: "user", Content: m.Text})
		case "assistant":
			x := ollamaMsg{Role: "assistant", Content: m.Text}
			for _, c := range m.Calls {
				var oc ollamaCall
				oc.Function.Name, oc.Function.Arguments = c.Name, nonEmpty(c.Input)
				x.ToolCalls = append(x.ToolCalls, oc)
			}
			om = append(om, x)
		case "tool":
			for _, r := range m.Results {
				om = append(om, ollamaMsg{Role: "tool", Content: r.Output, ToolName: r.Name})
			}
		}
	}
	body := map[string]any{"model": o.Model, "messages": om, "stream": false,
		"options": map[string]any{"num_ctx": o.context()}}
	if len(defs) > 0 {
		body["tools"] = defs
	}
	var out struct {
		Message ollamaMsg `json:"message"`
		Error   string    `json:"error"`
	}
	if err := o.do(ctx, "POST", "/api/chat", body, &out); err != nil {
		return Message{}, err
	}
	m := Message{Role: "assistant", Provider: "ollama", Text: strings.TrimSpace(out.Message.Content)}
	for i, c := range out.Message.ToolCalls {
		m.Calls = append(m.Calls, Call{ID: fmt.Sprintf("call_%d_%d", time.Now().UnixNano(), i), Name: c.Function.Name, Input: nonEmpty(c.Function.Arguments)})
	}
	if m.Calls == nil && m.Text == "" {
		m.Text = "(no reply)"
	}
	return m, nil
}

// Models lists the models pulled into Ollama.
func (o *Ollama) Models(ctx context.Context) ([]string, error) {
	var out struct {
		Models []struct{ Name string } `json:"models"`
	}
	if err := o.do(ctx, "GET", "/api/tags", nil, &out); err != nil {
		return nil, err
	}
	names := []string{}
	for _, m := range out.Models {
		names = append(names, m.Name)
	}
	return names, nil
}

func (o *Ollama) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, o.base()+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client(o.Client).Do(req)
	if err != nil {
		return fmt.Errorf("can't reach Ollama at %s (is the Ollama app installed and running?): %w", o.base(), err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		var e struct{ Error string }
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return fmt.Errorf("Ollama: %s", e.Error)
	}
	return json.Unmarshal(raw, out)
}

var defaultClient = &http.Client{Timeout: 10 * time.Minute}

func client(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return defaultClient
}
