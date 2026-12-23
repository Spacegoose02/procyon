package mcp

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Spacegoose02/procyon/internal/ai"
)

// controlTools are the only tools that change something a control token may
// use, with the only actions it may ask for. Forcing a VM off isn't one of
// them, because that can damage its disks. A new tool is never added here by
// itself, so a control token doesn't gain rights when Procyon is updated.
var controlTools = map[string][]string{
	"app_action": {"start", "stop", "restart"},
	"vms_action": {"start", "shutdown", "reboot"},
}

// allows reports whether a token with this access may use a tool.
func allows(access string, t ai.Tool) bool {
	switch {
	case !t.Confirm || access == AccessFull:
		return true
	case access == AccessControl:
		_, ok := controlTools[t.Name]
		return ok
	}
	return false
}

// narrow returns the tool as a token sees it: for a control token, the schema
// lists only the actions it may ask for.
func narrow(access string, t ai.Tool) ai.Tool {
	acts, ok := controlTools[t.Name]
	if access != AccessControl || !ok {
		return t
	}
	t.Description = "Run one of these actions: " + strings.Join(acts, ", ") + ". This token can't use any other."
	t.Schema = map[string]any{"type": "object", "required": []string{"name", "action"}, "properties": map[string]any{
		"name":   map[string]any{"type": "string", "description": "The app's or VM's name."},
		"action": map[string]any{"type": "string", "enum": acts},
	}}
	return t
}

// controlInput checks a control token's call and returns the input to run.
// It is written anew from what was checked, so the tool can't read it
// differently.
func controlInput(tool string, input json.RawMessage) (json.RawMessage, error) {
	var in struct{ Name, Action string }
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, fmt.Errorf("name and action must be text")
	}
	if acts := controlTools[tool]; !slices.Contains(acts, in.Action) {
		return nil, fmt.Errorf("this access token can only use %s with these actions: %s", tool, strings.Join(acts, ", "))
	}
	return json.Marshal(map[string]string{"name": in.Name, "action": in.Action})
}

func controlNames() string { return strings.Join(slices.Sorted(maps.Keys(controlTools)), " and ") }
