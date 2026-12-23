package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
)

func demoTools(ran *[]string) provider {
	run := func(name string) func(context.Context, json.RawMessage) (any, error) {
		return func(context.Context, json.RawMessage) (any, error) {
			*ran = append(*ran, name)
			return name + " done", nil
		}
	}
	return provider{[]Tool{
		{Name: "demo_stop", Description: "stop", Confirm: true, Run: run("stop"),
			Preview: func(_ context.Context, in json.RawMessage) (string, error) {
				if strings.Contains(string(in), "bad") {
					return "", errors.New("no such app")
				}
				return "Stop it", nil
			}},
		{Name: "demo_wipe", Description: "wipe", Confirm: true, Sensitive: true, Run: run("wipe")},
		{Name: "demo_look", Description: "look", Run: run("look")},
	}}
}

func TestApproveOneAtATime(t *testing.T) {
	mod := newTestModule(t)
	var ran []string
	mod.Collect(demoTools(&ran))
	p := &script{replies: []Message{{Role: "assistant", Calls: []Call{
		{ID: "a", Name: "demo_stop", Input: json.RawMessage(`{"name":"bad"}`)},
		{ID: "b", Name: "demo_stop", Input: json.RawMessage(`{"name":"db","password":"hunter22"}`)},
		{ID: "c", Name: "demo_look"},
		{ID: "d", Name: "demo_wipe"},
	}}}}
	step := func(msgs []Message, d map[string]bool) ChatResponse {
		t.Helper()
		res, err := mod.Run(context.Background(), p, msgs, d)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := step([]Message{{Role: "user", Text: "go"}}, nil)
	// The impossible call isn't put to the user, and the lookup waits.
	if len(res.Pending) != 2 || res.Pending[0].ID != "b" || res.Pending[0].Preview != "Stop it" || len(ran) != 0 {
		t.Fatalf("pending %+v ran %v", res.Pending, ran)
	}
	// Asking again without an answer changes nothing.
	res = step(res.Messages, nil)
	if len(res.Pending) != 2 || len(res.Messages) != 3 || len(ran) != 0 {
		t.Fatalf("repeat: %+v", res)
	}
	res = step(res.Messages, map[string]bool{"b": true})
	if len(res.Pending) != 1 || res.Pending[0].ID != "d" || strings.Join(ran, ",") != "stop,look" || len(res.Messages) != 3 {
		t.Fatalf("after one approval: pending %+v ran %v", res.Pending, ran)
	}
	// The same decision again must not run it twice.
	res = step(res.Messages, map[string]bool{"b": true})
	if strings.Join(ran, ",") != "stop,look" {
		t.Fatalf("ran twice: %v", ran)
	}
	p.replies = []Message{{Role: "assistant", Text: "Stopped, not wiped."}}
	res = step(res.Messages, map[string]bool{"d": false})
	if len(res.Pending) != 0 || len(ran) != 2 || len(res.Messages) != 4 {
		t.Fatalf("at the end: %+v ran %v", res, ran)
	}
	var ids []string
	for _, r := range res.Messages[2].Results {
		ids = append(ids, r.ID)
	}
	if strings.Join(ids, "") != "abcd" {
		t.Errorf("results in order %v", ids)
	}

	// A message in place of the second approval settles what's left.
	p.replies = []Message{{Role: "assistant", Text: "OK."}}
	partial := []Message{res.Messages[0], res.Messages[1], {Role: "tool", Results: res.Messages[2].Results[:3]}, {Role: "user", Text: "never mind"}}
	if res = step(partial, nil); len(res.Messages[2].Results) != 4 || len(ran) != 2 {
		t.Errorf("abandoned: %+v", res.Messages[2])
	}

	// The log has it all, newest first, without the password.
	log := mod.log.list(10, 0, false)
	var got []string
	for _, e := range log {
		got = append(got, e.Tool+":"+e.Status)
		if strings.Contains(string(e.Input), "hunter22") {
			t.Errorf("password in the log: %s", e.Input)
		}
	}
	if s := strings.Join(got, " "); s != "demo_wipe:declined demo_look:ok demo_stop:ok demo_stop:error" {
		t.Errorf("log: %s", s)
	}
	if ch := mod.log.list(10, 0, true); len(ch) != 3 || ch[1].Output != "stop done" || ch[1].Source != "assistant" {
		t.Errorf("changes: %+v", ch)
	}
}

func TestLogSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	l := openLog(dir)
	e := l.start("assistant", Tool{Name: "a", Confirm: true}, nil)
	l.finish(e, "ok", "--password hunter22 done")
	l.start("My laptop", Tool{Name: "network_web_port_set", Confirm: true}, json.RawMessage(`{"port":80}`))
	f, _ := os.OpenFile(filepath.Join(dir, logFile), os.O_APPEND|os.O_WRONLY, 0)
	io.WriteString(f, `{"id":3,"to`) // cut short
	f.Close()

	l = openLog(dir)
	got := l.list(10, 0, false)
	if len(got) != 2 || got[0].Status != "interrupted" || got[0].Source != "My laptop" || got[1].Status != "ok" || strings.Contains(got[1].Output, "hunter22") {
		t.Fatalf("got %+v", got)
	}
	if fi, _ := os.Stat(filepath.Join(dir, logFile)); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// Lookups don't push out changes, and the file stays bounded.
	for i := 0; i < 2*logKeep+500; i++ {
		l.finish(l.start("assistant", Tool{Name: "look"}, nil), "ok", "")
	}
	if ch := l.list(10, 0, true); len(ch) != 2 {
		t.Errorf("changes lost: %d", len(ch))
	}
	if n := len(openLog(dir).entries); n != logKeep+2 {
		t.Errorf("%d entries kept", n)
	}
}

func TestCallToolForOtherClients(t *testing.T) {
	mod := newTestModule(t)
	var ran []string
	mod.Collect(demoTools(&ran))
	r, _ := mod.CallTool(context.Background(), "My laptop", "demo_wipe", nil)
	mod.LogDeclined("My laptop", "demo_stop", nil, "read-only token")
	log := mod.log.list(5, 0, false)
	if r.Output != "wipe done" || len(log) != 2 || log[0].Output != "read-only token" || log[1].Output != "" {
		t.Errorf("result %+v log %+v", r, log) // demo_wipe is Sensitive: no output kept
	}
	if r, _ := mod.CallTool(context.Background(), "x", "nope", nil); !r.IsError {
		t.Error("unknown tool ran")
	}
}

// fakeDocker puts a docker command on PATH that accepts everything.
func fakeDocker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestInstallAndEditApp(t *testing.T) {
	fakeDocker(t)
	mod := newTestModule(t)
	root := t.TempDir()
	use := func(name, in string) (string, string, error) {
		tl, _ := mod.tool(name)
		if !tl.Confirm {
			t.Fatalf("%s must ask first", name)
		}
		pv, err := tl.Preview(context.Background(), json.RawMessage(in))
		if err != nil {
			return "", "", err
		}
		r, _ := mod.CallTool(context.Background(), "assistant", name, json.RawMessage(in))
		if r.IsError {
			return pv, "", errors.New(r.Output)
		}
		return pv, r.Output, nil
	}
	in := `{"app":{"name":"db","image":"postgres:16","ports":[{"host":5432,"container":5432}],"volumes":[{"host":"` + root + `/db","container":"/data"}],"env":[{"key":"POSTGRES_PASSWORD","value":"hunter22"}]}}`
	pv, _, err := use("install_app", in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pv, "Port: 5432 → 5432/tcp") || strings.Contains(pv, "hunter22") {
		t.Errorf("preview:\n%s", pv)
	}
	if _, _, err := use("install_app", in); err == nil {
		t.Error("installed over an existing app")
	}
	for _, bad := range []string{`{}`, `{"template":"no-such-app"}`, `{"app":{"name":"x","image":"y","env":[{"key":"A_TOKEN","value":"(hidden)"}]}}`} {
		if _, _, err := use("install_app", bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	pv, _, err = use("edit_app", `{"name":"db","changes":{"ports":[{"host":5433,"container":5432}]}}`)
	if err != nil || pv != "Change db and restart it:\n- Port: 5432 → 5432/tcp\n+ Port: 5433 → 5432/tcp" {
		t.Errorf("edit: %v\n%s", err, pv)
	}
	tl, _ := mod.tool("get_app")
	out, _ := tl.Run(context.Background(), json.RawMessage(`{"name":"db"}`))
	if a := out.(apps.App); a.Ports[0].Host != 5433 || a.Env[0].Value != apps.Hidden {
		t.Errorf("app now %+v", a)
	}
	for _, bad := range []string{`{"name":"nope","changes":{}}`, `{"name":"db"}`, `{"name":"db","changes":{"name":"other"}}`, `{"name":"db","changes":{"compose":"services: {a: {image: b}}"}}`} {
		if _, _, err := use("edit_app", bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	for _, e := range mod.log.list(50, 0, false) {
		if strings.Contains(string(e.Input)+e.Output, "hunter22") {
			t.Errorf("password in the log: %+v", e)
		}
	}
}

func TestOllamaContext(t *testing.T) {
	var got struct {
		Options  struct{ Num_ctx int }
		Messages []struct{ Role, Content string }
	}
	size := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		size = len(b)
		got.Messages = nil
		_ = json.Unmarshal(b, &got)
		io.WriteString(w, `{"message":{"role":"assistant","content":"ok"}}`)
	}))
	defer srv.Close()
	long := strings.Repeat("log line\n", 1300)
	var msgs []Message
	for i := 0; i < 20; i++ {
		msgs = append(msgs, Message{Role: "user", Text: "old question"}, Message{Role: "assistant", Calls: []Call{{ID: "x", Name: "app_logs"}}},
			Message{Role: "tool", Results: []Result{{ID: "x", Name: "app_logs", Output: long}}}, Message{Role: "assistant", Text: "old answer"})
	}
	msgs = append(msgs, Message{Role: "user", Text: "the new question"}, Message{Role: "assistant", Calls: []Call{{ID: "y", Name: "app_logs"}}},
		Message{Role: "tool", Results: []Result{{ID: "y", Name: "app_logs", Output: long + "THE END"}}})
	for ctx, want := range map[int]int{0: defaultContext, minContext: minContext, 65536: 65536} {
		o := &Ollama{URL: srv.URL, Model: "m", Context: ctx}
		if _, err := o.Chat(context.Background(), "sys", nil, msgs); err != nil {
			t.Fatal(err)
		}
		if got.Options.Num_ctx != want {
			t.Errorf("num_ctx %d, want %d", got.Options.Num_ctx, want)
		}
		if size > int(float64(want)*bytesPerToken) {
			t.Errorf("%d bytes sent for %d tokens", size, want)
		}
		last := got.Messages[len(got.Messages)-1]
		if got.Messages[0].Role != "system" || got.Messages[1].Role != "user" || !strings.HasSuffix(last.Content, "THE END") {
			t.Errorf("context %d: wrong messages kept", want)
		}
	}
	if len(msgs[2].Results[0].Output) != len(long) {
		t.Error("fit changed the caller's messages")
	}
	st, _ := loadSettings(t.TempDir())
	if st.update(Settings{Provider: "ollama", OllamaContext: 100}, false) == nil {
		t.Error("tiny context accepted")
	}
}
