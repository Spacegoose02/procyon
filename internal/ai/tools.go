// Package ai is Procyon's assistant. It talks to a model (a local Ollama
// model or Claude with the user's own API key) and lets it act on the server
// through a registry of tools.
//
// Every Procyon feature should expose what it can do as tools, so the
// assistant can use new features as soon as they land. A module does that by
// implementing ToolProvider; other packages can call Register.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

// Tool is one action the assistant can take.
type Tool struct {
	// Name is snake_case and unique, prefixed by the feature for module
	// tools (files_list, terminal_run, ...).
	Name string
	// Description tells the model what the tool does and when to use it.
	Description string
	// Schema is the JSON Schema of the input object. Nil means no input.
	Schema map[string]any
	// Confirm marks tools that change something. The user must approve each
	// call in the UI before it runs. Read-only tools run without asking.
	Confirm bool
	// Preview, when set on a Confirm tool, describes what a call would do in
	// plain text, shown on the approval card (the app's full settings, the
	// files a delete removes, ...). It must not change anything. An error
	// goes back to the model as the call's result without asking the user,
	// so use it to check the input too.
	Preview func(ctx context.Context, input json.RawMessage) (string, error)
	// Sensitive keeps the tool's output (file contents, say) out of the
	// action log. The call itself is still logged.
	Sensitive bool
	// Run executes the tool. Return a string, any JSON-able value, or a
	// UIAction to drive the web UI. Validate the input: it comes from a model.
	Run func(ctx context.Context, input json.RawMessage) (any, error)
}

// UIAction is returned by tools that hand something to the web UI instead of
// acting on the server, such as opening a prefilled install form that the
// user reviews and submits themselves.
type UIAction struct {
	Kind string `json:"kind"` // install_form, navigate
	Data any    `json:"data,omitempty"`
	// Note is what the model is told happened.
	Note string `json:"-"`
}

// ToolProvider is implemented by modules that expose AI tools. The ai
// module collects them from every module wired in cmd/procyon/main.go.
type ToolProvider interface {
	AITools() []Tool
}

// DynamicToolProvider is implemented by modules whose tools change while
// Procyon runs, such as installed plugins. AIDynamicTools is called each
// time the assistant lists or looks up tools, so keep it cheap. Names must
// not clash with registered tools; a clashing dynamic tool is ignored.
type DynamicToolProvider interface {
	AIDynamicTools() []Tool
}

// Registry holds tools by name.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }

// Register adds tools. It panics on a duplicate or malformed tool, since
// that is a programming error caught at startup.
func (r *Registry) Register(tools ...Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range tools {
		if t.Name == "" || t.Run == nil || t.Description == "" {
			panic(fmt.Sprintf("ai: tool %q needs a name, description and Run", t.Name))
		}
		if _, dup := r.tools[t.Name]; dup {
			panic(fmt.Sprintf("ai: tool %q registered twice", t.Name))
		}
		r.tools[t.Name] = t
	}
}

// Get looks up a tool.
func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// List returns all tools sorted by name (a stable order keeps prompt caching
// effective).
func (r *Registry) List() []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	res := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		res = append(res, t)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res
}

// global collects tools from packages that are not modules.
var global = NewRegistry()

// Register adds tools to the default registry, which every assistant uses.
// Call it from an init function or at startup.
func Register(tools ...Tool) { global.Register(tools...) }

func schemaOf(t Tool) map[string]any {
	if t.Schema != nil {
		return t.Schema
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

// obj builds a JSON Schema object with the given properties; names listed in
// required must be present.
func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string, enum ...string) map[string]any {
	s := map[string]any{"type": "string", "description": desc}
	if len(enum) > 0 {
		s["enum"] = enum
	}
	return s
}
