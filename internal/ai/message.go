package ai

import (
	"context"
	"encoding/json"
)

// Message is one turn of a conversation in a provider-neutral form. The
// browser keeps the conversation and sends it back each time, so the server
// holds no chat state.
type Message struct {
	Role    string   `json:"role"` // user, assistant or tool
	Text    string   `json:"text,omitempty"`
	Calls   []Call   `json:"calls,omitempty"`   // assistant tool calls
	Results []Result `json:"results,omitempty"` // tool results
	// Provider and Raw keep the provider's native assistant content (Claude
	// returns thinking blocks that must be sent back unchanged).
	Provider string          `json:"provider,omitempty"`
	Raw      json.RawMessage `json:"raw,omitempty"`
}

// Call is a tool call requested by the model.
type Call struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// Result is the outcome of a tool call.
type Result struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Output  string `json:"output"`
	IsError bool   `json:"isError,omitempty"`
}

// Provider sends a conversation to a model and returns its reply.
type Provider interface {
	Name() string
	Chat(ctx context.Context, system string, tools []Tool, msgs []Message) (Message, error)
}
