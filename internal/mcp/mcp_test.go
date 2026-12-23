package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/config"
)

type events struct{ texts []string }

func (e *events) Notify(_, _, _, text string) { e.texts = append(e.texts, text) }

// newAssistant is a real assistant module with extra tools, so the action
// log is tested too.
func newAssistant(t *testing.T, tools []ai.Tool) *ai.Module {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(dir, dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := ai.New(dir, &apps.Manager{Dir: dir + "/apps"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Collect(provider(tools))
	return a
}

type provider []ai.Tool

func (p provider) AITools() []ai.Tool { return p }

type fixture struct {
	*Module
	url        string
	ev         *events
	assistant  *ai.Module
	read, full string
	changed    int
	release    chan struct{} // slow tools wait for this
	finished   chan error    // how a slow tool ended
}

func setup(t *testing.T) *fixture {
	t.Helper()
	m, err := New(t.TempDir(), "v1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{Module: m, ev: &events{}, release: make(chan struct{}), finished: make(chan error, 1)}
	m.Notify = f.ev
	slow := func(ctx context.Context, _ json.RawMessage) (any, error) {
		select {
		case <-f.release:
		case <-ctx.Done():
		}
		f.finished <- ctx.Err()
		return "slept", ctx.Err()
	}
	f.assistant = newAssistant(t, append([]ai.Tool{
		{Name: "demo_list", Description: "list", Run: func(context.Context, json.RawMessage) (any, error) { return []string{"a"}, nil }},
		{Name: "demo_change", Description: "change", Confirm: true, Schema: map[string]any{"type": "object"},
			Run: func(context.Context, json.RawMessage) (any, error) { f.changed++; return "ok", nil }},
		{Name: "demo_fail", Description: "fail", Run: func(context.Context, json.RawMessage) (any, error) { return nil, errors.New("no disk") }},
		{Name: "demo_panic", Description: "panic", Run: func(context.Context, json.RawMessage) (any, error) { panic("boom") }},
		{Name: "demo_slow", Description: "slow", Run: slow},
		{Name: "demo_slow_change", Description: "slow", Confirm: true, Run: slow},
	}, m.AITools()...))
	m.Assistant = f.assistant
	f.read, _, err = m.tokens.create("reader", AccessRead, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.full, _, err = m.tokens.create("admin", AccessFull, 30)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Routes(mux, func(h http.HandlerFunc) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Cookie") != "owner" {
				w.WriteHeader(401)
				return
			}
			h(w, r)
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fixture) post(t *testing.T, ctx context.Context, tok, body string, headers ...string) *http.Response {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "POST", f.url+"/api/mcp", strings.NewReader(body))
	req.Header.Set("Accept", "application/json, text/event-stream")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

type rpcReply struct {
	ID     any
	Result struct {
		ResultType        string
		ProtocolVersion   string
		SupportedVersions []string
		IsError           bool
		Content           []struct{ Text string }
		Tools             []struct {
			Name        string
			InputSchema map[string]any
			Annotations map[string]bool
		}
	}
	Error *struct {
		Code int
		Data struct{ Supported []string }
	}
}

func decode(t *testing.T, res *http.Response) rpcReply {
	t.Helper()
	var r rpcReply
	b, _ := io.ReadAll(res.Body)
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("%v in %s", err, b)
	}
	return r
}

// modernReq sends a well-formed 2026-07-28 request.
func (f *fixture) modernReq(t *testing.T, tok, method, tool string) (*http.Response, rpcReply) {
	t.Helper()
	name := ""
	hs := []string{"MCP-Protocol-Version", modern, "Mcp-Method", method}
	if tool != "" {
		name = `"name":"` + tool + `","arguments":{},`
		hs = append(hs, "Mcp-Name", tool)
	}
	res := f.post(t, context.Background(), tok, `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":{`+name+
		`"_meta":{"`+metaVersion+`":"`+modern+`","`+metaCapabilities+`":{}}}}`, hs...)
	return res, decode(t, res)
}

func legacyCall(tool string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + tool + `"}}`
}

func TestAuth(t *testing.T) {
	f := setup(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for _, tok := range []string{"", "procyon_wrong", f.read + "0"} {
		if res := f.post(t, context.Background(), tok, body, "Cookie", "owner"); res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") == "" {
			t.Errorf("token %q: %d", tok, res.StatusCode)
		}
	}
	if res := f.post(t, context.Background(), f.read, body, "Origin", "http://evil.example"); res.StatusCode != 403 {
		t.Errorf("foreign origin: %d", res.StatusCode)
	}
	if res := f.post(t, context.Background(), f.read, body, "Origin", f.url); res.StatusCode != 200 {
		t.Errorf("own origin: %d", res.StatusCode)
	}
	// Expired and revoked tokens stop working.
	now := time.Now()
	f.tokens.now = func() time.Time { return now.AddDate(0, 0, 31) }
	if res := f.post(t, context.Background(), f.full, body); res.StatusCode != 401 {
		t.Errorf("expired: %d", res.StatusCode)
	}
	if err := f.revoke(f.tokens.list()[0].ID); err != nil {
		t.Fatal(err)
	}
	if res := f.post(t, context.Background(), f.read, body); res.StatusCode != 401 {
		t.Errorf("revoked: %d", res.StatusCode)
	}
	// A token is no login: it can't manage tokens.
	for _, method := range []string{"GET", "POST"} {
		req, _ := http.NewRequest(method, f.url+"/api/mcp/tokens", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+f.full)
		if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
			t.Errorf("%s tokens with a token: %v %v", method, res, err)
		}
	}
}

func TestReadOnlyTokens(t *testing.T) {
	f := setup(t)
	names := func(tok string) string { // the demo tools only
		_, r := f.modernReq(t, tok, "tools/list", "")
		var s []string
		for _, tool := range r.Result.Tools {
			if tool.InputSchema["type"] != "object" {
				t.Errorf("%s has no object schema", tool.Name)
			}
			if strings.HasPrefix(tool.Name, "demo_") && tool.Annotations["readOnlyHint"] == strings.Contains(tool.Name, "change") {
				t.Errorf("%s annotations: %v", tool.Name, tool.Annotations)
			}
			if browserOnly[tool.Name] || strings.HasPrefix(tool.Name, ownTools) {
				t.Errorf("%s is listed", tool.Name)
			}
			if strings.HasPrefix(tool.Name, "demo_") {
				s = append(s, tool.Name)
			}
		}
		return strings.Join(s, " ")
	}
	if got := names(f.read); got != "demo_fail demo_list demo_panic demo_slow" {
		t.Errorf("read-only tools: %s", got)
	}
	if got := names(f.full); got != "demo_change demo_fail demo_list demo_panic demo_slow demo_slow_change" {
		t.Errorf("full tools: %s", got)
	}
	_, r := f.modernReq(t, f.read, "tools/call", "demo_change")
	if !r.Result.IsError || !strings.Contains(r.Result.Content[0].Text, "read-only") || f.changed != 0 {
		t.Fatalf("read-only token changed something: %+v ran=%d", r, f.changed)
	}
	// Not listed, so not callable either, even with full access.
	for _, tool := range []string{"mcp_tokens_revoke", "mcp_tokens_list", "open_install_form", "nope"} {
		if _, r := f.modernReq(t, f.full, "tools/call", tool); r.Error == nil || r.Error.Code != codeParams {
			t.Errorf("%s: %+v", tool, r)
		}
	}
	if _, r = f.modernReq(t, f.full, "tools/call", "demo_change"); r.Result.IsError || f.changed != 1 {
		t.Fatalf("full token: %+v ran=%d", r, f.changed)
	}
	// Both calls are in the action log under the token's name.
	mux := http.NewServeMux()
	f.assistant.Routes(mux, func(h http.HandlerFunc) http.Handler { return h })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ai/log?changes=1", nil))
	for _, want := range []string{`"source":"admin"`, `"source":"reader"`, "declined"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("action log has no %s: %s", want, rec.Body)
		}
	}
}

func TestToolErrors(t *testing.T) {
	f := setup(t)
	for tool, want := range map[string]string{"demo_fail": "no disk", "demo_panic": "internal error"} {
		if _, r := f.modernReq(t, f.read, "tools/call", tool); !r.Result.IsError || !strings.Contains(r.Result.Content[0].Text, want) {
			t.Errorf("%s: %+v", tool, r)
		}
	}
	for i := 0; i < perMinute; i++ {
		f.limit.allow(f.tokens.list()[0].ID)
	}
	if _, r := f.modernReq(t, f.read, "tools/call", "demo_list"); !r.Result.IsError || !strings.Contains(r.Result.Content[0].Text, "Too many") {
		t.Errorf("limit: %+v", r)
	}
}

func TestModernProtocol(t *testing.T) {
	f := setup(t)
	res, r := f.modernReq(t, f.read, "server/discover", "")
	if res.StatusCode != 200 || r.Result.ResultType != "complete" || r.Result.SupportedVersions[0] != modern {
		t.Fatalf("discover: %d %+v", res.StatusCode, r)
	}
	if res, r := f.modernReq(t, f.read, "initialize2", ""); res.StatusCode != 404 || r.Error.Code != codeNoMethod {
		t.Errorf("unknown method: %d %+v", res.StatusCode, r)
	}
	meta := func(v string) string {
		return `"_meta":{"` + metaVersion + `":"` + v + `","` + metaCapabilities + `":{}}`
	}
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"demo_list",` + meta(modern) + `}}`
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{` + meta("2099-01-01") + `}}`
	for name, c := range map[string]struct {
		body    string
		headers []string
		code    int
	}{
		"no headers":      {call, nil, codeHeaderMismatch},
		"wrong name":      {call, []string{"MCP-Protocol-Version", modern, "Mcp-Method", "tools/call", "Mcp-Name", "demo_change"}, codeHeaderMismatch},
		"wrong method":    {call, []string{"MCP-Protocol-Version", modern, "Mcp-Method", "tools/list", "Mcp-Name", "demo_list"}, codeHeaderMismatch},
		"unknown version": {list, []string{"MCP-Protocol-Version", "2099-01-01", "Mcp-Method", "tools/list"}, codeVersion},
		"no meta":         {`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, []string{"MCP-Protocol-Version", modern, "Mcp-Method", "tools/list"}, codeParams},
		"null id":         {`{"jsonrpc":"2.0","id":null,"method":"tools/list"}`, nil, codeInvalid},
		"batch":           {`[]`, nil, codeInvalid},
		"not json":        {`{`, nil, codeParse},
	} {
		res := f.post(t, context.Background(), f.read, c.body, c.headers...)
		if r := decode(t, res); res.StatusCode != 400 || r.Error == nil || r.Error.Code != c.code {
			t.Errorf("%s: %d %+v", name, res.StatusCode, r.Error)
		}
	}
	res = f.post(t, context.Background(), f.read, call, "MCP-Protocol-Version", modern, "Mcp-Method", "tools/call", "Mcp-Name", "=?base64?ZGVtb19saXN0?=")
	if r := decode(t, res); r.Error != nil || r.Result.Content[0].Text != `["a"]` {
		t.Errorf("base64 name: %+v", r)
	}
}

func TestLegacyProtocol(t *testing.T) {
	f := setup(t)
	for asked, want := range map[string]string{"2025-06-18": "2025-06-18", "2025-11-25": "2025-11-25", "2024-11-05": "2025-11-25"} {
		r := decode(t, f.post(t, context.Background(), f.read,
			`{"jsonrpc":"2.0","id":"x","method":"initialize","params":{"protocolVersion":"`+asked+`","capabilities":{}}}`))
		if r.Result.ProtocolVersion != want || r.ID != "x" {
			t.Errorf("initialize %s: %+v", asked, r)
		}
	}
	if res := f.post(t, context.Background(), f.read, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); res.StatusCode != 202 {
		t.Errorf("notification: %d", res.StatusCode)
	}
	if r := decode(t, f.post(t, context.Background(), f.read, legacyCall("demo_list"), "MCP-Protocol-Version", "2025-11-25")); r.Result.Content[0].Text != `["a"]` {
		t.Errorf("call: %+v", r)
	}
	req, _ := http.NewRequest("GET", f.url+"/api/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+f.read)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 405 {
		t.Errorf("GET: %v %v", res, err)
	}
}

func TestSlowCallStreams(t *testing.T) {
	f := setup(t)
	f.jsonWait, f.keepAlive = 10*time.Millisecond, 10*time.Millisecond
	res := f.post(t, context.Background(), f.read,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"demo_slow","_meta":{"progressToken":"p"}}}`)
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	progress, last := 0, ""
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok {
			continue
		}
		if strings.Contains(data, "notifications/progress") {
			if progress++; progress == 2 {
				close(f.release)
			}
		}
		last = data
	}
	var r rpcReply
	if err := json.Unmarshal([]byte(last), &r); err != nil || progress < 2 || r.Result.Content[0].Text != "slept" {
		t.Fatalf("progress=%d last=%s err=%v", progress, last, err)
	}
}

// Hanging up stops a lookup, but a change runs to its end.
func TestHangUp(t *testing.T) {
	for _, tool := range []string{"demo_slow", "demo_slow_change"} {
		f := setup(t)
		f.jsonWait = 10 * time.Millisecond
		ctx, cancel := context.WithCancel(context.Background())
		f.post(t, ctx, f.full, legacyCall(tool)) // returns once the stream starts
		cancel()
		if tool == "demo_slow_change" {
			select {
			case err := <-f.finished:
				t.Fatalf("the change was stopped: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			close(f.release)
		}
		select {
		case err := <-f.finished:
			if (err != nil) != (tool == "demo_slow") {
				t.Errorf("%s ended with %v", tool, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s kept running", tool)
		}
	}
}

func TestTokenStore(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	st := m.tokens
	secret, tok, err := st.create("  Laptop ", AccessRead, 90)
	if err != nil || tok.Name != "Laptop" || tok.Expires == nil {
		t.Fatalf("%+v %v", tok, err)
	}
	for i, c := range []struct {
		name, access string
		days         int
	}{{"", AccessRead, 0}, {"laptop", AccessRead, 0}, {"Assistant", AccessRead, 0}, {"a\nb", AccessRead, 0}, {strings.Repeat("x", 61), AccessRead, 0}, {"b", "admin", 0}, {"b", AccessRead, -1}} {
		if _, _, err := st.create(c.name, c.access, c.days); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	path := filepath.Join(dir, "mcp.json")
	b, _ := os.ReadFile(path)
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 || strings.Contains(string(b), secret) {
		t.Fatalf("token file: %v %s", err, b)
	}
	again, err := loadTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := again.check(secret); !ok || got.ID != tok.ID || again.list()[0].LastUsed == nil {
		t.Fatalf("after reload: %+v %v", got, ok)
	}
	for i := 1; i < maxTokens; i++ {
		if _, _, err := again.create(fmt.Sprint("t", i), AccessRead, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := again.create("one more", AccessRead, 0); err == nil {
		t.Error("no limit on tokens")
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir, ""); err == nil {
		t.Error("a damaged token file was ignored")
	}
}

// toolList is an assistant with exactly these tools.
type toolList struct {
	tools    []ai.Tool
	declined []string
}

func (l *toolList) Tools() []ai.Tool { return l.tools }
func (l *toolList) CallTool(ctx context.Context, _, name string, in json.RawMessage) (ai.Result, *ai.UIAction) {
	i := slices.IndexFunc(l.tools, func(t ai.Tool) bool { return t.Name == name })
	_, err := l.tools[i].Run(ctx, in)
	return ai.Result{Output: "ok", IsError: err != nil}, nil
}
func (l *toolList) LogDeclined(source, name string, _ json.RawMessage, _ string) {
	l.declined = append(l.declined, source+" "+name)
}

func TestControlTokens(t *testing.T) {
	f := setup(t)
	var ran []string
	record := func(tool string) func(context.Context, json.RawMessage) (any, error) {
		return func(_ context.Context, in json.RawMessage) (any, error) {
			ran = append(ran, tool+string(in))
			return "ok", nil
		}
	}
	log := &toolList{tools: []ai.Tool{
		{Name: "demo_list", Description: "list", Run: record("demo_list")},
		{Name: "app_action", Description: "all", Confirm: true, Run: record("app_action"),
			Schema: map[string]any{"type": "object", "properties": map[string]any{"action": map[string]any{"enum": []string{"start", "update"}}}}},
		{Name: "vms_action", Description: "all", Confirm: true, Run: record("vms_action")},
		{Name: "remove_app", Description: "remove", Confirm: true, Run: record("remove_app")},
		{Name: "terminal_run", Description: "run", Confirm: true, Run: record("terminal_run")},
	}}
	f.Assistant = log
	tok, _, err := f.tokens.create("controller", AccessControl, 0)
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, x := range f.describe(AccessControl) {
		names = append(names, x["name"].(string))
		if x["name"] == "app_action" {
			b, _ := json.Marshal(x)
			if strings.Contains(string(b), "update") || !strings.Contains(string(b), `"enum":["start","stop","restart"]`) {
				t.Errorf("app_action as a control token sees it: %s", b)
			}
		}
	}
	slices.Sort(names)
	if got := strings.Join(names, " "); got != "app_action demo_list vms_action" {
		t.Errorf("control tools: %s", got)
	}
	// Other tokens still see the tool as it is.
	if b, _ := json.Marshal(f.describe(AccessFull)); !strings.Contains(string(b), `"update"`) {
		t.Errorf("the full tool list was narrowed: %s", b)
	}

	call := func(tool, args string) bool {
		t.Helper()
		var r rpcReply
		res := f.post(t, context.Background(), tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`}}`)
		if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
			t.Fatal(err)
		}
		return !r.Result.IsError && len(r.Result.Content) == 1
	}
	for _, c := range []struct {
		tool, args string
		ok         bool
	}{
		{"demo_list", `{}`, true},
		{"app_action", `{"name":"a","action":"start"}`, true},
		{"app_action", `{"name":"a","action":"stop"}`, true},
		{"app_action", `{"name":"a","action":"restart"}`, true},
		{"app_action", `{"name":"a","action":"update"}`, false},
		{"app_action", `{"name":"a"}`, false},
		{"app_action", `{"name":"a","action":["start"]}`, false},
		// Go's decoder ignores case and keeps the last one.
		{"app_action", `{"name":"a","action":"start","ACTION":"update"}`, false},
		{"vms_action", `{"name":"v","action":"start"}`, true},
		{"vms_action", `{"name":"v","action":"shutdown"}`, true},
		{"vms_action", `{"name":"v","action":"reboot"}`, true},
		{"vms_action", `{"name":"v","action":"stop"}`, false}, // forces it off
		{"remove_app", `{"name":"a","action":"start"}`, false},
		{"terminal_run", `{"command":"id","action":"start"}`, false},
	} {
		before := len(ran)
		if ok := call(c.tool, c.args); ok != c.ok || (len(ran) > before) != c.ok {
			t.Errorf("%s %s: allowed %v, ran %v, want %v", c.tool, c.args, ok, ran[before:], c.ok)
		}
	}
	if len(log.declined) != 7 || log.declined[0] != "controller app_action" {
		t.Errorf("refused calls in the action log: %v", log.declined)
	}
	// Only the checked fields reach the tool.
	if !call("app_action", `{"name":"a","action":"start","extra":1}`) || ran[len(ran)-1] != `app_action{"action":"start","name":"a"}` {
		t.Errorf("the tool got %s", ran[len(ran)-1])
	}
}

func TestUpdateTokens(t *testing.T) {
	f := setup(t)
	var ran []string
	record := func(tool string) func(context.Context, json.RawMessage) (any, error) {
		return func(_ context.Context, in json.RawMessage) (any, error) {
			ran = append(ran, tool+string(in))
			return "ok", nil
		}
	}
	log := &toolList{}
	for _, n := range []string{"app_action", "vms_action", "updates_update", "updates_rollback", "updates_settings", "remove_app"} {
		log.tools = append(log.tools, ai.Tool{Name: n, Description: n, Confirm: true, Run: record(n)})
	}
	f.Assistant = log
	tok, _, err := f.tokens.create("controller", AccessUpdate, 0)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := f.tokens.create("old controller", AccessControl, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ tok, tool, args, want string }{
		{tok, "updates_update", `{"app":"a","extra":1}`, `updates_update{"app":"a"}`},
		{tok, "updates_update", `{"app":["a"]}`, ""},
		{tok, "app_action", `{"name":"a","action":"stop"}`, `app_action{"action":"stop","name":"a"}`},
		{tok, "app_action", `{"name":"a","action":"update"}`, ""},
		{tok, "vms_action", `{"name":"v","action":"stop"}`, ""},
		{tok, "updates_rollback", `{"app":"a"}`, ""},
		{tok, "updates_settings", `{"autoAll":true}`, ""},
		{tok, "remove_app", `{"name":"a"}`, ""},
		// A start and stop token never gains the right to update.
		{control, "updates_update", `{"app":"a"}`, ""},
	} {
		ran = nil
		f.post(t, context.Background(), c.tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+c.tool+`","arguments":`+c.args+`}}`)
		if got := strings.Join(ran, " "); got != c.want {
			t.Errorf("%s %s ran %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}
