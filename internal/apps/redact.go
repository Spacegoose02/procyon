package apps

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Hidden replaces a secret value in a redacted app.
const Hidden = "(hidden)"

// sensitiveRe matches names of settings that usually hold a secret:
// POSTGRES_PASSWORD, API_KEY, --requirepass, jwtSecret, ...
var sensitiveRe = regexp.MustCompile(`(?i)passw|passphrase|requirepass|pwd|secret|token|credential|salt|dsn|webhook|apikey|(^|[^a-z])pass($|[^a-z])|(^|[^a-z])key$|(private|access|encryption|signing|master|auth|license)key$`)

// SensitiveName reports whether a setting's name suggests that its value is
// a secret. NAME_FILE settings hold a path, not the secret itself.
func SensitiveName(name string) bool {
	return sensitiveRe.MatchString(name) && !strings.HasSuffix(strings.ToLower(name), "_file")
}

var (
	// assignRe finds NAME=value, as in list-style environments, command
	// lines (--db-password=x) and connection strings.
	assignRe = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.-]*)=("[^"]*"|'[^']*'|[^\s"'&;]+)`)
	// flagRe finds "--password value" and "--requirepass value".
	flagRe = regexp.MustCompile(`(--?[A-Za-z][A-Za-z0-9_-]*)[ \t]+("[^"]*"|'[^']*'|[^\s"'-][^\s"']*)`)
	// userinfoRe finds the password in scheme://user:password@host.
	userinfoRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s/:@]*:)([^\s/@]+)@`)
)

// redactor hides secrets and remembers them, so a value that also shows up
// somewhere unexpected (a health check, a log line) can be hidden there too.
type redactor struct{ found map[string]bool }

func (r *redactor) hide(v string) string {
	v = strings.Trim(v, `"'`)
	if v == "" {
		return v
	}
	r.found[v] = true
	return Hidden
}

// text hides the secrets inside a longer string.
func (r *redactor) text(s string) string {
	s = userinfoRe.ReplaceAllStringFunc(s, func(m string) string {
		p := userinfoRe.FindStringSubmatch(m)
		if dec, err := url.PathUnescape(p[2]); err == nil {
			r.hide(dec)
		}
		return p[1] + r.hide(p[2]) + "@"
	})
	s = assignRe.ReplaceAllStringFunc(s, func(m string) string {
		p := assignRe.FindStringSubmatch(m)
		if !SensitiveName(p[1]) {
			return m
		}
		return p[1] + "=" + r.hide(p[2])
	})
	return flagRe.ReplaceAllStringFunc(s, func(m string) string {
		p := flagRe.FindStringSubmatch(m)
		if !SensitiveName(p[1]) {
			return m
		}
		return p[1] + " " + r.hide(p[2])
	})
}

// value hides v if its name says it is a secret, or the secrets inside it.
func (r *redactor) value(name, v string) string {
	if SensitiveName(name) {
		return r.hide(v)
	}
	return r.text(v)
}

// envItem is value for a NAME=value list entry, whose value may have spaces.
func (r *redactor) envItem(s string) string {
	if k, v, ok := strings.Cut(s, "="); ok && envRe.MatchString(k) {
		return k + "=" + r.value(k, v)
	}
	return r.text(s)
}

func (r *redactor) node(n *yaml.Node, name string) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", "" // comments can hold old passwords
	set := func(v string) {
		if v != n.Value {
			n.Value, n.Tag, n.Style = v, "!!str", 0
		}
	}
	switch n.Kind {
	case yaml.ScalarNode:
		set(r.value(name, n.Value))
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			k.HeadComment, k.LineComment, k.FootComment = "", "", ""
			if k.Value == "content" && v.Kind == yaml.ScalarNode { // an inline config file
				v.Value, v.Tag, v.Style = r.hide(v.Value), "!!str", 0
			}
			r.node(v, k.Value)
		}
	case yaml.SequenceNode:
		prev := ""
		for _, c := range n.Content {
			switch {
			case c.Kind != yaml.ScalarNode:
				r.node(c, "")
			case strings.HasPrefix(prev, "-") && !strings.Contains(prev, "=") && SensitiveName(prev):
				r.node(c, prev) // ["--requirepass", "x"]
			default:
				c.HeadComment, c.LineComment, c.FootComment = "", "", ""
				if v := r.envItem(c.Value); v != c.Value {
					c.Value, c.Tag, c.Style = v, "!!str", 0
				}
			}
			prev = c.Value
		}
	default:
		for _, c := range n.Content {
			r.node(c, name)
		}
	}
}

func (r *redactor) compose(src string) string {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return "# hidden: this compose file could not be read, so its secrets can't be told apart"
	}
	r.node(&doc, "")
	b, err := yaml.Marshal(&doc)
	if err != nil {
		return "# hidden: this compose file could not be read, so its secrets can't be told apart"
	}
	return string(b)
}

// scrub hides the found secrets anywhere in s, longest first. Short values
// ("root", "true") are left alone: they would match ordinary text.
func (r *redactor) scrub(s string) string {
	vals := make([]string, 0, len(r.found))
	for v := range r.found {
		if len(v) >= 6 && v != Hidden {
			vals = append(vals, v)
		}
	}
	sort.Slice(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	for _, v := range vals {
		s = strings.ReplaceAll(s, v, Hidden)
	}
	return s
}

func (a *App) redact() (App, *redactor) {
	r := &redactor{found: map[string]bool{}}
	c := *a
	c.Env = append([]Env(nil), a.Env...)
	for i, e := range c.Env {
		if e.Secret {
			c.Env[i].Value = r.hide(e.Value)
		} else {
			c.Env[i].Value = r.value(e.Key, e.Value)
		}
	}
	if a.IsStack() {
		c.Compose = r.scrub(r.compose(a.Compose))
	}
	return c, r
}

// Redacted returns a copy of the app without its passwords, keys and
// tokens, for handing to an AI model. It covers variables marked secret,
// settings whose name suggests a secret, passwords inside URLs and command
// lines, and all of that inside a stack's compose text.
func (a *App) Redacted() App {
	c, _ := a.redact()
	return c
}

// RedactText hides the app's secrets in other text, such as its logs.
func (a *App) RedactText(s string) string {
	_, r := a.redact()
	return r.scrub(s)
}

// RedactJSON hides secrets in any JSON value, such as an AI tool's input:
// fields whose name suggests a secret, {"key": ..., "value": ...} pairs like
// Env, compose text, and passwords inside other strings.
func RedactJSON(raw json.RawMessage) json.RawMessage {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	r := &redactor{found: map[string]bool{}}
	b, err := json.Marshal(r.json(v, ""))
	if err != nil {
		return nil
	}
	return b
}

func (r *redactor) json(v any, name string) any {
	switch v := v.(type) {
	case string:
		if strings.EqualFold(name, "compose") {
			return r.scrub(r.compose(v))
		}
		return r.value(name, v)
	case float64:
		if SensitiveName(name) {
			return Hidden
		}
	case []any:
		for i := range v {
			v[i] = r.json(v[i], name)
		}
	case map[string]any:
		key, _ := v["key"].(string)
		secret, _ := v["secret"].(bool)
		for k, x := range v {
			switch s, isText := x.(string); {
			case k == "key" && isText && v["value"] != nil:
				// The variable's name, not a key.
			case k == "value" && isText && secret:
				v[k] = r.hide(s)
			case k == "value" && key != "":
				v[k] = r.json(x, key)
			default:
				v[k] = r.json(x, k)
			}
		}
	}
	return v
}
