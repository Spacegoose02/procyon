package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/store"
)

// maxSteps bounds model round trips per request.
const maxSteps = 12

// Module serves /api/ai/ and runs the assistant.
type Module struct {
	reg      *Registry
	dynamic  []DynamicToolProvider
	settings *settingsStore
	log      *actionLog
	// Persona returns the mascot's name when the mascot is on (the chat
	// shows it beside the assistant's replies), or "". Set by main.go.
	Persona func() string
	// Templates loads the App Store: the built-in apps and every enabled
	// source. Set by main.go; nil means the built-in apps only.
	Templates func(ctx context.Context) ([]store.Template, []store.SourceStatus)
	// newProvider is swapped in tests.
	newProvider func(Settings) Provider
}

// New creates the assistant with Procyon's core tools.
func New(dataDir string, m *apps.Manager, cfg *config.Store) (*Module, error) {
	st, err := loadSettings(dataDir)
	if err != nil {
		return nil, fmt.Errorf("loading ai settings: %w", err)
	}
	mod := &Module{reg: NewRegistry(), settings: st, log: openLog(dataDir), newProvider: Settings.provider}
	mod.reg.Register(coreTools(m, cfg, mod.templates)...)
	mod.reg.Register(saveTools(m, cfg, mod.templates)...)
	return mod, nil
}

// Collect registers the tools of every module that implements ToolProvider.
func (mod *Module) Collect(modules ...any) {
	for _, m := range modules {
		if tp, ok := m.(ToolProvider); ok {
			mod.reg.Register(tp.AITools()...)
		}
		if dp, ok := m.(DynamicToolProvider); ok {
			mod.dynamic = append(mod.dynamic, dp)
		}
	}
}

// Tools returns every tool there is. A request to a model only carries some
// of them, see selectTools.
func (mod *Module) Tools() []Tool {
	return append(append(mod.reg.List(), global.List()...), mod.dynamicTools()...)
}

// dynamicTools returns the tools of dynamic providers, without names that
// clash with registered tools or each other.
func (mod *Module) dynamicTools() []Tool {
	var res []Tool
	seen := map[string]bool{}
	for _, dp := range mod.dynamic {
		for _, t := range dp.AIDynamicTools() {
			if _, taken := mod.reg.Get(t.Name); taken || seen[t.Name] || t.Name == "" || t.Run == nil {
				continue
			}
			if _, taken := global.Get(t.Name); taken {
				continue
			}
			seen[t.Name] = true
			res = append(res, t)
		}
	}
	return res
}

func (mod *Module) tool(name string) (Tool, bool) {
	if name == findToolsName {
		return findTools(mod.Tools), true
	}
	if t, ok := mod.reg.Get(name); ok {
		return t, true
	}
	if t, ok := global.Get(name); ok {
		return t, true
	}
	for _, t := range mod.dynamicTools() {
		if t.Name == name {
			return t, true
		}
	}
	return Tool{}, false
}

// Routes implements server.Module.
func (mod *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/ai/settings", authed(mod.getSettings))
	mux.Handle("PUT /api/ai/settings", authed(mod.putSettings))
	mux.Handle("GET /api/ai/tools", authed(mod.listTools))
	mux.Handle("GET /api/ai/log", authed(mod.getLog))
	mux.Handle("GET /api/ai/ollama/models", authed(mod.ollamaModels))
	mux.Handle("POST /api/ai/chat", authed(mod.chat))
	mux.Handle("POST /api/ai/test", authed(mod.test))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8<<20)).Decode(v)
}

func (mod *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, mod.settings.public())
}

func (mod *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Settings
		ClearKey bool `json:"clearKey"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := mod.settings.update(body.Settings, body.ClearKey); err != nil {
		writeErr(w, 400, err)
		return
	}
	mod.getSettings(w, r)
}

func (mod *Module) listTools(w http.ResponseWriter, r *http.Request) {
	type row struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Confirm     bool   `json:"confirm"`
	}
	res := []row{}
	for _, t := range mod.Tools() {
		res = append(res, row{t.Name, t.Description, t.Confirm})
	}
	writeJSON(w, 200, res)
}

func (mod *Module) ollamaModels(w http.ResponseWriter, r *http.Request) {
	s := mod.settings.get()
	url := r.URL.Query().Get("url")
	if url == "" {
		url = s.OllamaURL
	}
	if url != "" {
		if err := (&settingsStore{}).validateURL(url); err != nil {
			writeErr(w, 400, err)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	names, err := (&Ollama{URL: url}).Models(ctx)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	writeJSON(w, 200, names)
}

// test checks a provider setup without saving it. An empty key means the
// saved key.
func (mod *Module) test(w http.ResponseWriter, r *http.Request) {
	var s Settings
	if err := readJSON(r, &s); err != nil {
		writeErr(w, 400, err)
		return
	}
	if s.AnthropicKey == "" {
		s.AnthropicKey = mod.settings.get().AnthropicKey
	}
	if s.OllamaURL != "" {
		if err := mod.settings.validateURL(s.OllamaURL); err != nil {
			writeErr(w, 400, err)
			return
		}
	}
	if err := s.validateContext(); err != nil {
		writeErr(w, 400, err)
		return
	}
	p := mod.newProvider(s)
	if p == nil {
		writeErr(w, 400, errors.New("choose Ollama or Claude first"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	start := time.Now()
	reply, err := p.Chat(ctx, "You are a connection test. Reply with one short sentence.", nil,
		[]Message{{Role: "user", Text: "Say hello and name the model you are."}})
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	writeJSON(w, 200, map[string]any{"reply": reply.Text, "seconds": time.Since(start).Round(100 * time.Millisecond).Seconds()})
}

// ChatResponse is what POST /api/ai/chat returns.
type ChatResponse struct {
	// Messages is the whole conversation so far; the browser sends it back
	// with the next request.
	Messages []Message `json:"messages"`
	// Pending lists tool calls waiting for the user's approval.
	Pending []PendingCall `json:"pending,omitempty"`
	// Actions are UI actions for the browser to perform (open a form, ...).
	Actions []UIAction `json:"actions,omitempty"`
}

// PendingCall is a tool call that needs approval.
type PendingCall struct {
	Call
	Description string `json:"description"`
	// Preview says what this call would do (see Tool.Preview).
	Preview string `json:"preview,omitempty"`
}

func (mod *Module) chat(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Messages []Message `json:"messages"`
		// Decisions answers pending calls by call id: true runs it.
		Decisions map[string]bool `json:"decisions"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	p := mod.newProvider(mod.settings.get())
	if p == nil {
		writeErr(w, 400, errors.New("the assistant is off; choose Ollama or Claude in the assistant settings"))
		return
	}
	// Tool runs (image pulls) can be slow; don't tie them to the browser.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Minute)
	defer cancel()
	res, err := mod.Run(ctx, p, body.Messages, body.Decisions)
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error(), "messages": res.Messages})
		return
	}
	writeJSON(w, 200, res)
}

// Run continues a conversation: it resolves tool calls left open by the
// last assistant message (using decisions for calls that need approval),
// then asks the model until it answers without tools or needs approval.
//
// Calls are approved one at a time. A decided call runs right away; while
// others still wait, the conversation ends in a tool message that holds the
// results so far, and the next request picks up from there.
func (mod *Module) Run(ctx context.Context, p Provider, msgs []Message, decisions map[string]bool) (ChatResponse, error) {
	res := ChatResponse{Messages: msgs}
	if len(msgs) == 0 {
		return res, errors.New("no message")
	}
	res.Messages = settle(msgs)
	all := append(mod.Tools(), findTools(mod.Tools))
	pick := func(msgs []Message) []Tool { return selectStableTools(all, msgs) }
	if b, ok := p.(interface{ toolBudget() int }); ok {
		pick = func(msgs []Message) []Tool { return selectTools(all, msgs, b.toolBudget()) }
	}
	for step := 0; step < maxSteps; step++ {
		calls, have := openCalls(res.Messages)
		if len(calls) == 0 && res.Messages[len(res.Messages)-1].Role == "assistant" {
			return res, nil
		}
		if len(calls) > 0 {
			var acts []UIAction
			tm := Message{Role: "tool"}
			tm.Results, res.Pending, acts = mod.resolve(ctx, calls, have, decisions)
			res.Actions = append(res.Actions, acts...)
			if have != nil {
				res.Messages = res.Messages[:len(res.Messages)-1]
			}
			if len(tm.Results) > 0 {
				res.Messages = append(res.Messages, tm)
			}
			if len(res.Pending) > 0 {
				return res, nil
			}
			decisions = nil // a decision applies to one call only
		}
		reply, err := p.Chat(ctx, systemPrompt(mod.persona(), areas(all)), pick(res.Messages), res.Messages)
		if err != nil {
			return res, err
		}
		res.Messages = append(res.Messages, reply)
	}
	if last := res.Messages[len(res.Messages)-1]; len(last.Calls) > 0 {
		res.Messages = append(res.Messages, unanswered(last.Calls, nil, "Not run: the assistant reached its step limit."))
	}
	res.Messages = append(res.Messages, Message{Role: "assistant", Text: "I stopped after too many steps. Ask me to continue if needed."})
	return res, nil
}

// openCalls returns the tool calls at the end of the conversation that still
// miss a result, as all calls of that message plus the results so far (nil
// when there is no tool message yet).
func openCalls(msgs []Message) ([]Call, []Result) {
	last := msgs[len(msgs)-1]
	if last.Role == "assistant" {
		return last.Calls, nil
	}
	if last.Role != "tool" || len(msgs) < 2 {
		return nil, nil
	}
	calls := msgs[len(msgs)-2].Calls
	for _, c := range calls {
		if !hasResult(last.Results, c.ID) {
			return calls, last.Results
		}
	}
	return nil, nil
}

func hasResult(rs []Result, id string) bool {
	return slices.ContainsFunc(rs, func(r Result) bool { return r.ID == id })
}

// resolve runs the calls that can run now and returns the results in order,
// with those in have, and the calls that wait for approval. Lookups after a
// waiting call wait with it, since they may be there to check on it.
func (mod *Module) resolve(ctx context.Context, calls []Call, have []Result, decisions map[string]bool) ([]Result, []PendingCall, []UIAction) {
	done := append([]Result(nil), have...)
	var pend []PendingCall
	var acts []UIAction
	for _, c := range calls {
		if hasResult(done, c.ID) {
			continue
		}
		r := Result{ID: c.ID, Name: c.Name}
		t, ok := mod.tool(c.Name)
		approved, answered := decisions[c.ID]
		switch {
		case ok && t.Confirm && !answered:
			pc := PendingCall{Call: c, Description: t.Description}
			if t.Preview != nil {
				text, err := t.Preview(ctx, c.Input)
				if err != nil { // can't work, so don't ask
					mod.log.finish(mod.log.start(assistantSource, t, c.Input), "error", err.Error())
					r.Output, r.IsError = err.Error(), true
					done = append(done, r)
					continue
				}
				pc.Preview = text
			}
			pend = append(pend, pc)
			continue
		case ok && t.Confirm && !approved:
			mod.LogDeclined(assistantSource, c.Name, c.Input, "")
			r.Output, r.IsError = "The user declined this action.", true
		case ok && !t.Confirm && len(pend) > 0:
			continue
		default:
			res, act := mod.CallTool(ctx, assistantSource, c.Name, c.Input)
			r.Output, r.IsError = res.Output, res.IsError
			if act != nil {
				acts = append(acts, *act)
			}
		}
		done = append(done, r)
	}
	sorted := make([]Result, 0, len(done))
	for _, c := range calls {
		for _, r := range done {
			if r.ID == c.ID {
				sorted = append(sorted, r)
				break
			}
		}
	}
	return sorted, pend, acts
}

// assistantSource names the chat in the action log.
const assistantSource = "assistant"

// noResult is what the model is told about a call whose result is missing.
const noResult = "No result. Either the user wrote a new message instead of approving this, or the page was closed before the result came back. Don't assume it ran or didn't: check the current state if it matters, and don't repeat it unless the user asks."

// settle gives every tool call that the conversation has moved past a
// result. Models reject a conversation with an unanswered call, so without
// this a chat where the user typed instead of approving would be stuck. Calls
// at the end of the conversation are left alone: Run handles those.
func settle(msgs []Message) []Message {
	out := make([]Message, 0, len(msgs)+1)
	for i := 0; i < len(msgs); i++ {
		m := msgs[i]
		out = append(out, m)
		if m.Role != "assistant" || len(m.Calls) == 0 || i == len(msgs)-1 {
			continue
		}
		var have []Result
		if msgs[i+1].Role == "tool" {
			if i+1 == len(msgs)-1 { // some calls may still wait for approval
				continue
			}
			have = msgs[i+1].Results
			i++
		}
		out = append(out, unanswered(m.Calls, have, noResult))
	}
	return out
}

// unanswered returns the tool message for calls: the results in have, and
// text as the result of every other call.
func unanswered(calls []Call, have []Result, text string) Message {
	tm := Message{Role: "tool", Results: append([]Result(nil), have...)}
	for _, c := range calls {
		if !hasResult(have, c.ID) {
			tm.Results = append(tm.Results, Result{ID: c.ID, Name: c.Name, Output: text, IsError: true})
		}
	}
	return tm
}

func (mod *Module) templates(ctx context.Context) ([]store.Template, []store.SourceStatus) {
	if mod.Templates != nil {
		return mod.Templates(ctx)
	}
	return (&store.Catalog{}).Load(ctx, nil, false)
}

// runTool runs t and turns whatever it returns into a result.
func runTool(ctx context.Context, t Tool, input json.RawMessage) (Result, *UIAction) {
	r := Result{Name: t.Name}
	out, err := t.Run(ctx, input)
	if err != nil {
		r.Output, r.IsError = err.Error(), true
		return r, nil
	}
	switch v := out.(type) {
	case string:
		r.Output = v
	case UIAction:
		r.Output = v.Note
		return r, &v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			r.Output, r.IsError = err.Error(), true
			return r, nil
		}
		r.Output = string(b)
	}
	if len(r.Output) > maxOutput {
		r.Output = strings.ToValidUTF8(r.Output[:maxOutput], "") + "…(cut)"
	}
	return r, nil
}

func (mod *Module) persona() string {
	if mod.Persona == nil {
		return ""
	}
	return mod.Persona()
}

// systemPrompt is the assistant's instructions. name is the mascot's name
// when the chat shows the mascot beside the replies.
func systemPrompt(name string, areas []string) string {
	p := strings.TrimSpace(`
You are the assistant built into SGIU Procyon, a home server OS that runs apps as Docker containers on Debian or Ubuntu (similar to Unraid or CasaOS). You help the owner install, configure and troubleshoot apps and the server.

How to work:
- Use your tools to look things up instead of guessing. Check system_info before choosing a GPU or folders.
- You only see the tools that seem relevant to the conversation. For anything else, call find_tools first; Procyon can do much more than the tools you see.
- To install an app, find it with list_store_templates and call install_app with that template and what should differ. For an image that is not in the store, fill in the app yourself: image, ports, folders under the app data folder, and environment variables. When the user wants to look things over, or has to choose or enter something themselves, call open_install_form instead.
- To change an app, read get_app and call edit_app with only what differs.
- To diagnose a problem, read app_logs and get_app, then explain the cause in plain English and suggest a concrete fix.
- Tools that change things (start, stop, update, remove, ...) ask the user to approve each call, with a card that shows what will happen. Call the tool instead of asking for permission in text first. If they decline, don't retry; ask what they'd prefer.
- App data folders on the host are never deleted by Procyon. Don't promise anything else.
- Be brief and friendly. Use short paragraphs or lists. Don't paste whole logs back; quote the important lines.`)
	if len(areas) > 0 {
		p += "\n\nfind_tools covers: " + strings.Join(areas, ", ") + "."
	}
	if name != "" {
		p += "\n\nIn the chat you appear as " + name + ", Procyon's raccoon mascot. If asked your name, you are " + name +
			". Keep the friendly tone, but stay practical and don't overdo the character."
	}
	return p
}
