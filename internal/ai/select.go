package ai

import (
	"context"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"unicode"
)

// The server has far more tools than a model needs for one question, and
// their descriptions alone overflow a small local model's context. So each
// request carries the everyday tools, the ones that match the conversation,
// and find_tools, with which the model can look up the rest.

// everydayTools go out with every request, in this order of importance.
var everydayTools = []string{
	"list_apps", "get_app", "app_logs", "app_action", "system_info",
	"list_store_templates", "install_app", "open_install_form", "edit_app", "doctor_check",
}

const (
	findToolsName = "find_tools"
	// maxFound is how many tools one find_tools call returns.
	maxFound = 8
	// Tool descriptions per request, in bytes of JSON (about 4 per token).
	claudeToolBudget = 32000
	ollamaToolBudget = 16000
	// claudeExtraBudget is for tools a Claude chat picks up later on.
	claudeExtraBudget = 16000
	// minScore drops tools that only share a common word with the question.
	minScore = 2.0
)

// synonyms maps words people use to the words tool descriptions use.
var synonyms = map[string]string{
	"nas": "network share mount smb nfs netmounts", "samba": "share smb", "folder": "folder files",
	"file": "files", "config": "config files", "directory": "folder files", "delete": "delete remove",
	"uninstall": "remove", "command": "command terminal", "shell": "command terminal", "bash": "command terminal",
	"ssh": "terminal", "run": "run", "vpn": "vpn tailscale wireguard remote", "domain": "proxy hostname",
	"https": "proxy https certificate", "ssl": "proxy certificate", "certificate": "proxy certificate",
	"url": "proxy hostname", "drive": "disk storage", "disk": "disk storage", "hdd": "disk storage",
	"ssd": "disk storage", "raid": "parity pool storage", "space": "disk space storage", "full": "disk space",
	"array": "pool storage", "cpu": "cpu monitor", "ram": "memory monitor", "memory": "memory monitor",
	"slow": "cpu memory monitor", "temperature": "temperature monitor storage", "hot": "temperature monitor",
	"usage": "monitor", "power": "ups power", "battery": "ups battery", "outage": "ups power",
	"email": "email notify", "discord": "discord notify", "alert": "alert monitor notify", "notification": "notify",
	"theme": "theme", "color": "theme", "dark": "theme", "light": "theme", "look": "theme layout",
	"dashboard": "dashboard layout", "widget": "layout widget", "vm": "vms vm virtual", "virtual": "vms virtual",
	"windows": "vms windows", "iso": "vms iso", "passthrough": "vms gpu devices", "upgrade": "update",
	"version": "update", "rollback": "rollback updates", "restore": "restore backups", "snapshot": "snapshots backups",
	"backup": "backup backups", "user": "user users", "account": "user users", "password": "password users",
	"login": "login users registries", "cron": "schedule scripts", "schedule": "schedule", "script": "script scripts",
	"plugin": "plugin plugins", "casaos": "casaos migrate", "migrate": "migrate casaos", "ip": "ip network",
	"dns": "dns network", "port": "port network", "lan": "network", "macvlan": "macvlan network", "hostname": "hostname name",
	"timezone": "timezone", "broken": "problem doctor", "wrong": "problem doctor logs", "error": "errors logs problem",
	"crash": "logs problem", "health": "health doctor", "permission": "permissions owner", "denied": "permissions owner",
	"owner": "owner", "chown": "owner permissions", "chmod": "mode permissions", "mascot": "mascot fun", "baxter": "mascot fun",
	"everything": "all", "media": "media bundle", "bundle": "bundle bundles", "stack": "bundle", "parity": "parity",
	"cache": "cache mover", "smart": "smart storage", "event": "events monitor", "history": "history monitor",
	"docker": "docker", "image": "image", "cleanup": "unused images cleanup", "journal": "logs",
}

var stopWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a an and are as at be been but by can could did do does doing done for from get give go
		going got had has have hello help here hey hi how i if in into is it its just know let like make me my need new
		now of off ok okay on one only or our out please procyon put server set should show so some tell than thank
		thanks that the their them then there these they thing this to too up us use using via want was we were what
		when where which who why will with would yes you your app apps assistant right`) {
		m[w] = true
	}
	return m
}()

// stem folds plurals and common verb endings, enough to match "shares" with
// "share" and "mounting" with "mount".
func stem(w string) string {
	for _, suf := range []string{"ing", "ies", "ed", "es", "s"} {
		if strings.HasSuffix(w, suf) && len(w)-len(suf) >= 3 {
			w = strings.TrimSuffix(w, suf)
			if suf == "ies" {
				w += "y"
			}
			break
		}
	}
	return strings.TrimSuffix(w, "e")
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// twoWords joins verbs that people write as two words.
var twoWords = strings.NewReplacer("back up", "backup", "backing up", "backup", "roll back", "rollback", "clean up", "cleanup", "log in", "login")

// queryTerms returns the stems to search for, with a weight each: words the
// user typed count more than the synonyms added for them.
func queryTerms(q string) map[string]float64 {
	res := map[string]float64{}
	put := func(w string, v float64) {
		if s := stem(w); len(s) > 1 {
			res[s] = max(res[s], v)
		}
	}
	for _, w := range words(twoWords.Replace(strings.ToLower(q))) {
		if stopWords[w] {
			continue
		}
		put(w, 1)
		syn, ok := synonyms[w]
		if !ok {
			syn = synonyms[strings.TrimSuffix(w, "s")]
		}
		for _, s := range strings.Fields(syn) {
			put(s, 0.7)
		}
	}
	return res
}

// group is the feature a tool belongs to: the part before the first "_".
func group(name string) string {
	g, _, ok := strings.Cut(name, "_")
	if !ok {
		return ""
	}
	return g
}

type scored struct {
	t     Tool
	score float64
}

// rankTools orders tools by how well they match a question, best first,
// leaving out those that don't. A word counts more the fewer tools share it,
// and more in a tool's name. Tools of the feature that matches best get a
// lift, because one job often takes several of them (list, then change).
func rankTools(all []Tool, query string) []scored {
	terms := queryTerms(query)
	if len(terms) == 0 {
		return nil
	}
	df := map[string]int{}
	type doc struct{ name, desc map[string]bool }
	docs := make([]doc, len(all))
	for i, t := range all {
		d := doc{map[string]bool{}, map[string]bool{}}
		for _, w := range words(t.Name) {
			d.name[stem(w)] = true
		}
		for _, w := range words(t.Description) {
			d.desc[stem(w)] = true
		}
		docs[i] = d
		for term := range terms {
			if d.name[term] || d.desc[term] {
				df[term]++
			}
		}
	}
	res := make([]scored, len(all))
	best := map[string]float64{}
	top := 0.0
	for i, t := range all {
		s := 0.0
		for term, w := range terms {
			idf := math.Log(1 + float64(len(all))/float64(1+df[term]))
			switch {
			case docs[i].name[term]:
				s += 2 * w * idf
			case docs[i].desc[term]:
				s += w * idf
			}
		}
		res[i] = scored{t, s}
		g := group(t.Name)
		best[g] = max(best[g], s)
		top = max(top, s)
	}
	out := res[:0]
	for _, r := range res {
		if b := best[group(r.t.Name)]; b >= 0.6*top {
			r.score += b / 3
		}
		if r.score >= minScore && r.score >= top/4 {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out
}

// toolSize is what a tool adds to a request, in bytes.
func toolSize(t Tool) int {
	b, _ := json.Marshal(schemaOf(t))
	return len(t.Name) + len(t.Description) + len(b) + 40
}

// picker collects tools by name until its budget (in bytes) is spent.
type picker struct {
	byName map[string]Tool
	budget int
	res    []Tool
}

func newPicker(all []Tool, budget int) *picker {
	p := &picker{byName: make(map[string]Tool, len(all)), budget: budget}
	for _, t := range all {
		p.byName[t.Name] = t
	}
	return p
}

// add picks a tool once; unknown names and tools that don't fit are skipped.
func (p *picker) add(name string) {
	t, ok := p.byName[name]
	if n := toolSize(t); ok && n <= p.budget {
		p.budget -= n
		p.res = append(p.res, t)
		delete(p.byName, name)
	}
}

func (p *picker) addEveryday() {
	p.add(findToolsName)
	for _, n := range everydayTools {
		p.add(n)
	}
}

// addUsed picks the tools the model already used or looked up, newest first.
func (p *picker) addUsed(msgs []Message) {
	for i := len(msgs) - 1; i >= 0; i-- {
		for _, c := range msgs[i].Calls {
			p.add(c.Name)
		}
		for _, r := range msgs[i].Results {
			if r.Name == findToolsName && !r.IsError {
				var found []foundTool
				_ = json.Unmarshal([]byte(r.Output), &found)
				for _, f := range found {
					p.add(f.Name)
				}
			}
		}
	}
}

// sorted returns the picked tools by name, to help prompt caching.
func (p *picker) sorted() []Tool {
	sort.Slice(p.res, func(i, j int) bool { return p.res[i].Name < p.res[j].Name })
	return p.res
}

// rankQuestion ranks the tools for the user message at msgs[i].
func rankQuestion(all []Tool, msgs []Message, i int) []scored {
	q := msgs[i].Text
	// "Yes, do that" says nothing by itself: read what it answers.
	if len(queryTerms(q)) < 3 && i > 0 && msgs[i-1].Role == "assistant" {
		q += " " + msgs[i-1].Text
	}
	return rankTools(all, q)
}

// selectTools picks the tools to send with a conversation, within budget
// bytes: the everyday ones, then those the model already used or looked up,
// then the best matches for the newest question and the ones before it. The
// result only depends on the conversation, so the server keeps no state.
func selectTools(all []Tool, msgs []Message, budget int) []Tool {
	p := newPicker(all, budget)
	p.addEveryday()
	p.addUsed(msgs)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "user" {
			continue
		}
		for _, r := range rankQuestion(all, msgs, i) {
			p.add(r.t.Name)
		}
	}
	return p.sorted()
}

// selectStableTools is selectTools for Claude, whose thinking blocks are only
// valid with the tools they were made with: any change to the list makes
// Claude lose its earlier reasoning (and the prompt cache). So the list is
// chosen by the first question that matches any tool, and later questions
// leave it alone. It only grows when the model looks up a tool it lacks.
func selectStableTools(all []Tool, msgs []Message) []Tool {
	p := newPicker(all, claudeToolBudget)
	p.addEveryday()
	for i, m := range msgs {
		if m.Role != "user" {
			continue
		}
		if ranked := rankQuestion(all, msgs, i); len(ranked) > 0 {
			for _, r := range ranked {
				p.add(r.t.Name)
			}
			break
		}
	}
	// A budget of its own, so that these never push out a tool from above.
	p.budget = claudeExtraBudget
	p.addUsed(msgs)
	return p.sorted()
}

type foundTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// findTools is the assistant's way to the tools it wasn't given. The ones it
// returns are sent in full from the next step on (see selectTools).
func findTools(all func() []Tool) Tool {
	return Tool{
		Name: findToolsName,
		Description: "Look up more of Procyon's tools. You only see the ones that seem relevant; there are many more. " +
			"Call this before saying something can't be done. The tools it returns can be used right after.",
		Schema: obj(map[string]any{"query": str("What you want to do, e.g. 'create a network share' or 'schedule a backup'.")}, "query"),
		Run: func(_ context.Context, in json.RawMessage) (any, error) {
			var p struct{ Query string }
			if err := decode(in, &p); err != nil {
				return nil, err
			}
			res := []foundTool{}
			for _, r := range rankTools(all(), p.Query) {
				if len(res) == maxFound {
					break
				}
				res = append(res, foundTool{r.t.Name, firstSentence(r.t.Description)})
			}
			if len(res) == 0 {
				return "No tool matches. Try other words, or one of these areas: " + strings.Join(areas(all()), ", ") + ".", nil
			}
			return res, nil
		},
	}
}

func firstSentence(s string) string {
	if i := strings.Index(s, ". "); i > 0 {
		return s[:i+1]
	}
	return s
}

// areas lists the features that have tools, for the system prompt.
func areas(all []Tool) []string {
	n := map[string]int{}
	for _, t := range all {
		n[group(t.Name)]++
	}
	var res []string
	for g, c := range n {
		if g != "" && c > 1 && g != "list" && g != "app" && g != "open" {
			res = append(res, g)
		}
	}
	sort.Strings(res)
	return res
}
