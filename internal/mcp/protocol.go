package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

// Protocol versions. The modern one is stateless: every request says which
// version it speaks. Legacy clients start with an initialize handshake; it
// needs no session here, because nothing is kept between requests.
// https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning
const modern = "2026-07-28"

var (
	legacy    = []string{"2025-11-25", "2025-06-18"} // newest first
	supported = append([]string{modern}, legacy...)
)

// JSON-RPC and MCP error codes.
const (
	codeParse          = -32700
	codeInvalid        = -32600
	codeNoMethod       = -32601
	codeParams         = -32602
	codeHeaderMismatch = -32020
	codeVersion        = -32022
)

const (
	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServerInfo   = "io.modelcontextprotocol/serverInfo"
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
	status  int    // HTTP status
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  map[string]any  `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  params          `json:"params"`
}

type params struct {
	Name            string                     `json:"name"`
	Arguments       json.RawMessage            `json:"arguments"`
	ProtocolVersion string                     `json:"protocolVersion"` // initialize
	Meta            map[string]json.RawMessage `json:"_meta"`
}

func (p params) version() string {
	var s string
	_ = json.Unmarshal(p.Meta[metaVersion], &s)
	return s
}

func rpcErr(status, code int, format string, a ...any) *rpcError {
	return &rpcError{Code: code, Message: fmt.Sprintf(format, a...), status: status}
}

func fail(w http.ResponseWriter, id json.RawMessage, e *rpcError) {
	writeJSON(w, e.status, response{JSONRPC: "2.0", ID: id, Error: e})
}

// serve is the MCP endpoint.
func (m *Module) serve(w http.ResponseWriter, r *http.Request) {
	// Agents aren't browsers. A page from another site has no token to send,
	// but the protocol asks for this check too.
	if o := r.Header.Get("Origin"); o != "" {
		if u, err := url.Parse(o); err != nil || u.Host != r.Host {
			fail(w, nil, rpcErr(http.StatusForbidden, codeInvalid, "requests from this origin are not allowed"))
			return
		}
	}
	scheme, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	tok, ok := Token{}, false
	if strings.EqualFold(scheme, "Bearer") {
		tok, ok = m.tokens.check(strings.TrimSpace(secret))
	}
	if !ok {
		w.Header().Set("WWW-Authenticate", `Bearer realm="procyon"`)
		fail(w, nil, rpcErr(http.StatusUnauthorized, codeInvalid,
			"a valid access token is required; make one in Procyon under Settings, AI agents"))
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		fail(w, nil, rpcErr(http.StatusMethodNotAllowed, codeInvalid, "use POST"))
		return
	}
	var req request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		var typ *json.UnmarshalTypeError
		if errors.As(err, &typ) {
			fail(w, nil, rpcErr(400, codeInvalid, "not a single JSON-RPC request"))
			return
		}
		fail(w, nil, rpcErr(400, codeParse, "the body is not valid JSON"))
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		fail(w, nil, rpcErr(400, codeInvalid, "not a JSON-RPC 2.0 request"))
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted) // a notification; none need work
		return
	}
	if !validID(req.ID) {
		fail(w, nil, rpcErr(400, codeInvalid, "id must be a string or an integer"))
		return
	}
	isModern, e := checkVersion(r.Header, req)
	if e != nil {
		fail(w, req.ID, e)
		return
	}
	var res map[string]any
	switch {
	case req.Method == "tools/call":
		m.call(w, r, req, tok, isModern)
		return
	case req.Method == "tools/list":
		res = map[string]any{"tools": m.describe(tok.Access)}
		if isModern {
			res["ttlMs"], res["cacheScope"] = 60000, "private"
		}
	case req.Method == "server/discover" && isModern:
		res = map[string]any{"supportedVersions": supported, "capabilities": map[string]any{"tools": map[string]any{}},
			"instructions": instructions(tok.Access), "ttlMs": 60000, "cacheScope": "private"}
	case req.Method == "initialize" && !isModern:
		v := req.Params.ProtocolVersion
		if !slices.Contains(legacy, v) {
			v = legacy[0]
		}
		res = map[string]any{"protocolVersion": v, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": m.serverInfo(), "instructions": instructions(tok.Access)}
	case req.Method == "ping" && !isModern:
		res = map[string]any{}
	default:
		status := 200
		if isModern {
			status = 404
		}
		fail(w, req.ID, rpcErr(status, codeNoMethod, "method not found: %s", req.Method))
		return
	}
	writeJSON(w, 200, m.reply(req.ID, res, isModern))
}

func validID(id json.RawMessage) bool {
	var v any
	d := json.NewDecoder(bytes.NewReader(id))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return false
	}
	switch n := v.(type) {
	case string:
		return true
	case json.Number:
		return !strings.ContainsAny(n.String(), ".eE")
	}
	return false
}

// checkVersion decides between the modern and the legacy protocol, and for
// modern requests checks the headers that must repeat what the body says.
func checkVersion(h http.Header, req request) (isModern bool, e *rpcError) {
	head, meta := h.Get("Mcp-Protocol-Version"), req.Params.version()
	if req.Method == "initialize" {
		return false, nil
	}
	if meta == "" && head != modern {
		if head != "" && !slices.Contains(supported, head) {
			return false, unsupported(head)
		}
		return false, nil
	}
	mismatch := func(name, got, want string) *rpcError {
		return rpcErr(400, codeHeaderMismatch, "header mismatch: %s is %q but the body says %q", name, got, want)
	}
	switch {
	case meta == "":
		return true, rpcErr(400, codeParams, "_meta is missing %s", metaVersion)
	case head != meta:
		return true, mismatch("MCP-Protocol-Version", head, meta)
	case meta != modern:
		return true, unsupported(meta)
	case h.Get("Mcp-Method") != req.Method:
		return true, mismatch("Mcp-Method", h.Get("Mcp-Method"), req.Method)
	}
	if req.Method == "tools/call" {
		if n, ok := headerValue(h.Get("Mcp-Name")); !ok || n != req.Params.Name {
			return true, mismatch("Mcp-Name", h.Get("Mcp-Name"), req.Params.Name)
		}
	}
	var caps map[string]any
	if json.Unmarshal(req.Params.Meta[metaCapabilities], &caps) != nil || caps == nil {
		return true, rpcErr(400, codeParams, "_meta is missing %s", metaCapabilities)
	}
	return true, nil
}

func unsupported(v string) *rpcError {
	e := rpcErr(400, codeVersion, "Unsupported protocol version")
	e.Data = map[string]any{"supported": supported, "requested": v}
	return e
}

// headerValue undoes the =?base64?...?= form used for names that don't fit
// in a header.
func headerValue(s string) (string, bool) {
	enc, ok := strings.CutPrefix(s, "=?base64?")
	if !ok {
		return s, true
	}
	enc, ok = strings.CutSuffix(enc, "?=")
	if !ok {
		return s, true
	}
	b, err := base64.StdEncoding.DecodeString(enc)
	return string(b), err == nil
}

func (m *Module) serverInfo() map[string]any {
	return map[string]any{"name": "procyon", "title": "SGIU Procyon", "version": m.version}
}

func (m *Module) reply(id json.RawMessage, res map[string]any, isModern bool) response {
	if isModern {
		res["resultType"] = "complete"
		res["_meta"] = map[string]any{metaServerInfo: m.serverInfo()}
	}
	return response{JSONRPC: "2.0", ID: id, Result: res}
}

func (m *Module) describe(access string) []map[string]any {
	res := []map[string]any{}
	for _, t := range m.toolsFor(access) {
		ann := map[string]any{"readOnlyHint": !t.Confirm}
		if t.Confirm {
			ann["destructiveHint"] = true
		}
		res = append(res, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": schema(t), "annotations": ann})
	}
	return res
}

// schema returns a tool's input schema; MCP needs an object schema even for
// tools without input.
func schema(t ai.Tool) map[string]any {
	if t.Schema["type"] == "object" {
		return t.Schema
	}
	s := map[string]any{"type": "object"}
	for k, v := range t.Schema {
		if k != "type" {
			s[k] = v
		}
	}
	return s
}

// call runs a tool. A quick call is answered with plain JSON. A slow one,
// such as an app update, becomes an event stream with progress messages, so
// that the client doesn't give up on it.
func (m *Module) call(w http.ResponseWriter, r *http.Request, req request, tok Token, isModern bool) {
	name := req.Params.Name
	tools := m.toolsFor(AccessFull)
	i := slices.IndexFunc(tools, func(t ai.Tool) bool { return t.Name == name })
	if i < 0 {
		fail(w, req.ID, rpcErr(200, codeParams, "unknown tool: %s", name))
		return
	}
	t := tools[i]
	input := req.Params.Arguments
	if len(input) == 0 || string(input) == "null" {
		input = json.RawMessage("{}")
	}
	if input[0] != '{' {
		fail(w, req.ID, rpcErr(200, codeParams, "arguments must be an object"))
		return
	}
	result := func(text string, failed bool) response {
		return m.reply(req.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": failed}, isModern)
	}
	if !m.limit.allow(tok.ID) {
		writeJSON(w, 200, result(fmt.Sprintf("Too many calls: the limit is %d a minute. Wait a minute.", perMinute), true))
		return
	}
	if !allows(tok.Access, t) {
		can := "is read-only"
		if tok.Access == AccessControl {
			can = "can only start, stop and restart apps and VMs"
		}
		m.Assistant.LogDeclined(tok.Name, name, input, "The access token "+can+".")
		writeJSON(w, 200, result("This access token "+can+", so it can't use "+name+
			". The user can do this in Procyon, or make a token with more access in Settings, AI agents.", true))
		return
	}
	if t.Confirm && tok.Access != AccessFull {
		checked, err := controlInput(name, input)
		if err != nil {
			m.Assistant.LogDeclined(tok.Name, name, input, "The access token can't use this action.")
			writeJSON(w, 200, result(err.Error(), true))
			return
		}
		input = checked
	}
	// A client that hangs up cancels a lookup. A change runs to its end, like
	// one made in the web UI: stopping halfway could leave an app without
	// its container.
	ctx := r.Context()
	if t.Confirm {
		ctx = context.WithoutCancel(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	done := make(chan response, 1)
	go func() {
		defer cancel()
		text, failed := m.run(ctx, tok.Name, name, input)
		done <- result(text, failed)
	}()

	var wait <-chan time.Time
	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		timer := time.NewTimer(m.jsonWait)
		defer timer.Stop()
		wait = timer.C
	}
	select {
	case res := <-done:
		writeJSON(w, 200, res)
		return
	case <-r.Context().Done():
		return
	case <-wait:
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	flush := http.NewResponseController(w)
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
		_ = flush.Flush()
	}
	start := time.Now()
	tick := time.NewTicker(m.keepAlive)
	defer tick.Stop()
	progress := req.Params.Meta["progressToken"]
	for n := 1; ; n++ {
		if len(progress) > 0 {
			send(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{
				"progressToken": progress, "progress": n,
				"message": fmt.Sprintf("%s is still running (%s)", name, time.Since(start).Round(time.Second))}})
		} else {
			fmt.Fprint(w, ": still running\n\n")
			_ = flush.Flush()
		}
		select {
		case res := <-done:
			send(res)
			return
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
	}
}
