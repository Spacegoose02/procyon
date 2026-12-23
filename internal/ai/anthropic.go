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
)

// Anthropic calls the Claude Messages API over plain HTTP (no SDK, to keep
// Procyon's dependency list short).
type Anthropic struct {
	Key     string
	Model   string
	BaseURL string // default https://api.anthropic.com
	Client  *http.Client
}

// DefaultClaudeModel is used when the user has not picked one.
const DefaultClaudeModel = "claude-opus-5-5"

// Models that accept server-side refusal fallbacks.
var fallbackModels = map[string]bool{
	"claude-opus-5-5": true, "claude-opus-5": true, "claude-sonnet-5-5": true,
	"claude-fable-5-2": true, "claude-fable-5-1": true,
}

func (a *Anthropic) Name() string { return "anthropic" }

type anthBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   string          `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type anthMsg struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

func (a *Anthropic) messages(msgs []Message) []anthMsg {
	var out []anthMsg
	addUser := func(blocks ...anthBlock) {
		// Merge consecutive user turns (tool results followed by new text).
		if n := len(out); n > 0 && out[n-1].Role == "user" {
			out[n-1].Content = append(out[n-1].Content.([]anthBlock), blocks...)
			return
		}
		out = append(out, anthMsg{Role: "user", Content: blocks})
	}
	for _, m := range msgs {
		switch m.Role {
		case "user":
			addUser(anthBlock{Type: "text", Text: m.Text})
		case "tool":
			var bs []anthBlock
			for _, r := range m.Results {
				bs = append(bs, anthBlock{Type: "tool_result", ToolUseID: r.ID, Content: r.Output, IsError: r.IsError})
			}
			addUser(bs...)
		case "assistant":
			if m.Provider == "anthropic" && len(m.Raw) > 0 {
				out = append(out, anthMsg{Role: "assistant", Content: m.Raw})
				continue
			}
			var bs []anthBlock
			if m.Text != "" {
				bs = append(bs, anthBlock{Type: "text", Text: m.Text})
			}
			for _, c := range m.Calls {
				bs = append(bs, anthBlock{Type: "tool_use", ID: c.ID, Name: c.Name, Input: nonEmpty(c.Input)})
			}
			if len(bs) > 0 {
				out = append(out, anthMsg{Role: "assistant", Content: bs})
			}
		}
	}
	return out
}

func nonEmpty(b json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(b)) == 0 {
		return json.RawMessage("{}")
	}
	return b
}

// Chat implements Provider.
func (a *Anthropic) Chat(ctx context.Context, system string, tools []Tool, msgs []Message) (Message, error) {
	if a.Key == "" {
		return Message{}, errors.New("no Claude API key set; add one in the assistant settings")
	}
	model := a.Model
	if model == "" {
		model = DefaultClaudeModel
	}
	var defs []map[string]any
	for _, t := range tools {
		defs = append(defs, map[string]any{"name": t.Name, "description": t.Description, "input_schema": schemaOf(t)})
	}
	body := map[string]any{
		"model":         model,
		"max_tokens":    16000,
		"system":        system,
		"messages":      a.messages(msgs),
		"cache_control": map[string]string{"type": "ephemeral"},
	}
	if len(defs) > 0 {
		body["tools"] = defs
	}
	if fallbackModels[model] {
		body["fallbacks"] = "default"
	}
	b, _ := json.Marshal(body)
	base := strings.TrimRight(a.BaseURL, "/")
	if base == "" {
		base = "https://api.anthropic.com"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/v1/messages", bytes.NewReader(b))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", a.Key)
	req.Header.Set("anthropic-version", "2026-10-21")
	if fallbackModels[model] {
		req.Header.Set("anthropic-beta", "server-side-fallback-2026-07-01")
	}
	res, err := client(a.Client).Do(req)
	if err != nil {
		return Message{}, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return Message{}, err
	}
	if res.StatusCode != 200 {
		var e struct {
			Error struct{ Type, Message string }
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error.Message == "" {
			e.Error.Message = res.Status
		}
		return Message{}, fmt.Errorf("Claude API: %s", e.Error.Message)
	}
	var out struct {
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Message{}, fmt.Errorf("Claude API: %w", err)
	}
	var blocks []anthBlock
	if err := json.Unmarshal(out.Content, &blocks); err != nil {
		return Message{}, fmt.Errorf("Claude API: %w", err)
	}
	m := Message{Role: "assistant", Provider: "anthropic", Raw: out.Content}
	var text []string
	for _, bl := range blocks {
		switch bl.Type {
		case "text":
			text = append(text, bl.Text)
		case "tool_use":
			m.Calls = append(m.Calls, Call{ID: bl.ID, Name: bl.Name, Input: nonEmpty(bl.Input)})
		}
	}
	m.Text = strings.Join(text, "\n\n")
	switch out.StopReason {
	case "refusal":
		m.Text = strings.TrimSpace(m.Text + "\n\nClaude declined this request.")
		// Send only the text back next time: the raw content can hold tool
		// calls that will never get the result the API requires.
		m.Calls, m.Raw = nil, nil
	case "max_tokens":
		m.Text = strings.TrimSpace(m.Text + "\n\n(The reply was cut off.)")
		m.Calls, m.Raw = nil, nil // as above
	}
	if m.Calls == nil && m.Text == "" {
		m.Text = "(no reply)"
	}
	return m, nil
}
