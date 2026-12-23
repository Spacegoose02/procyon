package apps

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Remove lists entries to take out of an app: container ports, container
// paths and variable names.
type Remove struct {
	Ports   []int    `json:"ports,omitempty"`
	Volumes []string `json:"volumes,omitempty"`
	Env     []string `json:"env,omitempty"`
}

// ComposeEdit sets one value in a stack's compose text, or removes it.
type ComposeEdit struct {
	// Path leads to the value, e.g. ["services", "db", "image"].
	Path   []string `json:"path"`
	Value  any      `json:"value,omitempty"`
	Remove bool     `json:"remove,omitempty"`
}

// Clone returns a copy that shares nothing with a.
func (a *App) Clone() *App {
	var c App
	b, err := json.Marshal(a)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil {
		panic(err) // App is plain data
	}
	return &c
}

// Patch merges changes, written as partial App JSON, into the app. Unlike
// decoding JSON over an App, it matches list entries: a port by its container
// port and protocol, a folder by its container path, a variable by its name.
// Matching entries keep the fields the change leaves out (label, description,
// secret), others are added, and only rm takes entries away. The value
// "(hidden)", which Redacted shows, keeps the current one.
func (a *App) Patch(changes json.RawMessage, rm Remove) error {
	if len(bytes.TrimSpace(changes)) > 0 && string(bytes.TrimSpace(changes)) != "null" {
		var lists struct {
			Ports   []json.RawMessage `json:"ports"`
			Volumes []json.RawMessage `json:"volumes"`
			Env     []json.RawMessage `json:"env"`
		}
		if err := json.Unmarshal(changes, &lists); err != nil {
			return fmt.Errorf("bad app settings: %w", err)
		}
		next := *a.Clone()
		// Decode into empty slices: decoding over the old ones would write
		// into the entries they share with a.
		next.Ports, next.Volumes, next.Env, next.Devices, next.ExtraNetworks = nil, nil, nil, nil, nil
		dec := json.NewDecoder(bytes.NewReader(changes))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&next); err != nil {
			return fmt.Errorf("bad app settings: %w", err)
		}
		var err error
		if next.Ports, err = mergeList(a.Ports, lists.Ports, func(p Port) string {
			proto := strings.ToLower(p.Protocol)
			if proto == "" {
				proto = "tcp"
			}
			return fmt.Sprintf("%d/%s", p.Container, proto)
		}); err != nil {
			return err
		}
		if next.Volumes, err = mergeList(a.Volumes, lists.Volumes, func(v Volume) string { return strings.TrimSpace(v.Container) }); err != nil {
			return err
		}
		if next.Env, err = mergeList(a.Env, lists.Env, func(e Env) string { return strings.TrimSpace(e.Key) }); err != nil {
			return err
		}
		shown := a.Redacted()
		old := map[string]string{}
		for _, e := range a.Env {
			old[e.Key] = e.Value
		}
		for i, e := range next.Env {
			cur, had := old[e.Key]
			if !strings.Contains(e.Value, Hidden) || had && e.Value == cur {
				continue
			}
			if !had || e.Value != shown.envValue(e.Key) {
				return fmt.Errorf("the value of %s contains %s, which stands for a password you can't see; leave the variable out to keep it, or give the whole new value", e.Key, Hidden)
			}
			next.Env[i].Value = cur
		}
		var given map[string]json.RawMessage
		_ = json.Unmarshal(changes, &given)
		if _, ok := given["devices"]; !ok {
			next.Devices = a.Devices
		}
		if _, ok := given["extraNetworks"]; !ok {
			next.ExtraNetworks = a.ExtraNetworks
		}
		if next.Compose != a.Compose && strings.Contains(next.Compose, Hidden) {
			return fmt.Errorf("the compose text contains %s, which stands for a password you can't see; change single values with composeEdits instead", Hidden)
		}
		*a = next
	}
	a.Ports = without(a.Ports, rm.Ports, func(p Port) int { return p.Container })
	a.Volumes = without(a.Volumes, rm.Volumes, func(v Volume) string { return v.Container })
	a.Env = without(a.Env, rm.Env, func(e Env) string { return e.Key })
	return nil
}

func mergeList[T any](old []T, changes []json.RawMessage, key func(T) string) ([]T, error) {
	res := append([]T(nil), old...)
	for _, raw := range changes {
		var probe T
		if err := json.Unmarshal(raw, &probe); err != nil {
			return nil, fmt.Errorf("bad app settings: %w", err)
		}
		at := -1
		for i := range res {
			if key(res[i]) == key(probe) {
				at = i
			}
		}
		if at < 0 {
			res = append(res, probe)
			continue
		}
		if err := json.Unmarshal(raw, &res[at]); err != nil {
			return nil, fmt.Errorf("bad app settings: %w", err)
		}
	}
	return res, nil
}

func without[T any, K comparable](list []T, drop []K, key func(T) K) []T {
	if len(drop) == 0 {
		return list
	}
	var res []T
	for _, x := range list {
		gone := false
		for _, d := range drop {
			gone = gone || key(x) == d
		}
		if !gone {
			res = append(res, x)
		}
	}
	return res
}

// EditCompose changes single values in a stack's compose text and keeps the
// rest, comments included. A value may repeat text that Redacted shows with
// "(hidden)" in it: the secret is put back.
func (a *App) EditCompose(edits []ComposeEdit) error {
	if !a.IsStack() {
		return errors.New("this app has no compose text; change its settings instead")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(a.Compose), &doc); err != nil {
		return fmt.Errorf("compose YAML: %v", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return errors.New("compose YAML is not a mapping")
	}
	secrets, err := a.hiddenText()
	if err != nil {
		return err
	}
	for _, e := range edits {
		if len(e.Path) < 2 {
			return errors.New(`path needs at least two parts, e.g. ["services", "db", "image"]`)
		}
		name := strings.Join(e.Path, " → ")
		n := doc.Content[0]
		for i, k := range e.Path {
			at := -1
			for j := 0; j+1 < len(n.Content); j += 2 {
				if n.Content[j].Value == k {
					at = j
				}
			}
			last := i == len(e.Path)-1
			switch {
			case last && e.Remove:
				if at < 0 {
					return fmt.Errorf("%s is not in the compose text", name)
				}
				n.Content = append(n.Content[:at:at], n.Content[at+2:]...)
			case last:
				v, err := restoreHidden(e.Value, e.Path, secrets)
				if err != nil {
					return err
				}
				var val yaml.Node
				if err := val.Encode(v); err != nil {
					return err
				}
				if at < 0 {
					n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, &val)
				} else {
					old := n.Content[at+1]
					val.HeadComment, val.LineComment, val.FootComment = old.HeadComment, old.LineComment, old.FootComment
					n.Content[at+1] = &val
				}
			default:
				if at < 0 {
					if e.Remove {
						return fmt.Errorf("%s is not in the compose text", name)
					}
					n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
					at = len(n.Content) - 2
				}
				n = n.Content[at+1]
				if n.Kind != yaml.MappingNode {
					return fmt.Errorf("%s: %q is a list, a plain value or shared with an anchor; set it as a whole instead", name, k)
				}
			}
		}
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	a.Compose = b.String()
	return nil
}

// hiddenText maps where Redacted shows a secret, by path and shown text, to
// the text it stands for ("" when two different ones look the same).
func (a *App) hiddenText() (map[string]string, error) {
	var real, shown yaml.Node
	c := a.Redacted()
	if err := yaml.Unmarshal([]byte(a.Compose), &real); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal([]byte(c.Compose), &shown); err != nil {
		return nil, err
	}
	res := map[string]string{}
	var walk func(r, s *yaml.Node, path string)
	walk = func(r, s *yaml.Node, path string) {
		if r.Kind != s.Kind || len(r.Content) != len(s.Content) {
			return
		}
		switch r.Kind {
		case yaml.ScalarNode:
			if r.Value != s.Value {
				k := path + "\x00" + s.Value
				if old, ok := res[k]; ok && old != r.Value {
					res[k] = ""
				} else {
					res[k] = r.Value
				}
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(r.Content); i += 2 {
				walk(r.Content[i+1], s.Content[i+1], path+"\x00"+r.Content[i].Value)
			}
		default:
			for i := range r.Content {
				walk(r.Content[i], s.Content[i], path)
			}
		}
	}
	walk(&real, &shown, "")
	return res, nil
}

func restoreHidden(v any, path []string, secrets map[string]string) (any, error) {
	switch v := v.(type) {
	case string:
		if !strings.Contains(v, Hidden) {
			return v, nil
		}
		if real := secrets["\x00"+strings.Join(path, "\x00")+"\x00"+v]; real != "" {
			return real, nil
		}
		return nil, fmt.Errorf("%s: %q stands for a password you can't see, and it doesn't match the current text; change only the values that need it, or give the whole new value", strings.Join(path, " → "), v)
	case []any:
		res := make([]any, len(v))
		for i := range v {
			x, err := restoreHidden(v[i], path, secrets)
			if err != nil {
				return nil, err
			}
			res[i] = x
		}
		return res, nil
	case map[string]any:
		res := map[string]any{}
		for k := range v {
			x, err := restoreHidden(v[k], append(path[:len(path):len(path)], k), secrets)
			if err != nil {
				return nil, err
			}
			res[k] = x
		}
		return res, nil
	case float64:
		if v == float64(int64(v)) {
			return int64(v), nil // 8080, not 8.08e+03
		}
	}
	return v, nil
}

// Summary lists the app's settings one per line, for people to read, with
// secrets hidden.
func (a *App) Summary() []string {
	c := a.Redacted()
	var l []string
	add := func(name, v string) {
		if v != "" {
			l = append(l, name+": "+v)
		}
	}
	add("Name", c.Name)
	add("Title", c.Title)
	add("Icon", c.Icon)
	add("Description", c.Description)
	if c.Widget != nil {
		b, _ := json.Marshal(c.Widget)
		add("Widget", string(RedactJSON(b)))
	}
	if c.WebUIPort != 0 || c.WebUIPath != "" {
		add("Web UI", fmt.Sprintf("port %d%s", c.WebUIPort, c.WebUIPath))
	}
	limits := func(l Limits) string {
		cpu, mem := "any CPU", "any memory"
		if l.CPUs != 0 {
			cpu = fmt.Sprintf("%v CPUs", l.CPUs)
		}
		if l.MemoryMiB != 0 {
			mem = fmt.Sprintf("%d MB memory", l.MemoryMiB)
		}
		return cpu + ", " + mem
	}
	if c.IsStack() {
		for _, n := range slices.Sorted(maps.Keys(c.ServiceLimits)) {
			add("Limits for "+n, limits(c.ServiceLimits[n]))
		}
		add("Restart", c.Restart)
		l = append(l, "Compose:")
		return append(l, strings.Split(strings.TrimRight(c.Compose, "\n"), "\n")...)
	}
	add("Image", c.Image)
	if c.Privileged {
		l = append(l, "Privileged: full access to the server")
	}
	add("Network", c.Network)
	add("IP address", c.IPv4)
	add("MAC address", c.MAC)
	add("Extra networks", strings.Join(c.ExtraNetworks, ", "))
	add("GPU", c.GPU)
	for _, p := range c.Ports {
		add("Port", fmt.Sprintf("%d → %d/%s", p.Host, p.Container, p.Protocol))
	}
	for _, v := range c.Volumes {
		ro := ""
		if v.ReadOnly {
			ro = " (read-only)"
		}
		add("Folder", v.Host+" → "+v.Container+ro)
	}
	for _, e := range c.Env {
		l = append(l, "Variable: "+e.Key+"="+e.Value)
	}
	for _, d := range c.Devices {
		add("Device", d)
	}
	if c.Limits != nil {
		add("Limits", limits(*c.Limits))
	}
	add("Restart", c.Restart)
	return l
}

// Diff shows what changes from a to b: "- " lines go, "+ " lines come. A
// secret whose value changes is named without showing it. It is empty when
// nothing changes.
func Diff(a, b *App) string {
	old, now := a.Summary(), b.Summary()
	keep := lcs(old, now)
	var out []string
	i, j := 0, 0
	for _, k := range append(keep, [2]int{len(old), len(now)}) {
		for ; i < k[0]; i++ {
			out = append(out, "- "+old[i])
		}
		for ; j < k[1]; j++ {
			out = append(out, "+ "+now[j])
		}
		i, j = k[0]+1, k[1]+1
	}
	was := map[string]string{}
	for _, e := range a.Env {
		was[e.Key] = e.Value
	}
	ra, rb := a.Redacted(), b.Redacted()
	for i, e := range b.Env {
		if v, had := was[e.Key]; had && v != e.Value && strings.Contains(rb.Env[i].Value, Hidden) && rb.Env[i].Value == ra.envValue(e.Key) {
			out = append(out, "+ Variable: "+e.Key+" gets a new hidden value")
		}
	}
	if len(out) == 0 {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		if !bytes.Equal(x, y) {
			out = append(out, "+ A hidden value, a label or a comment changes")
		}
	}
	return strings.Join(out, "\n")
}

func (a *App) envValue(key string) string {
	for _, e := range a.Env {
		if e.Key == key {
			return e.Value
		}
	}
	return ""
}

// lcs returns the index pairs of a longest common subsequence of a and b.
func lcs(a, b []string) [][2]int {
	n := make([][]int, len(a)+1)
	for i := range n {
		n[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				n[i][j] = n[i+1][j+1] + 1
			} else {
				n[i][j] = max(n[i+1][j], n[i][j+1])
			}
		}
	}
	var res [][2]int
	for i, j := 0, 0; i < len(a) && j < len(b); {
		switch {
		case a[i] == b[j]:
			res = append(res, [2]int{i, j})
			i, j = i+1, j+1
		case n[i+1][j] >= n[i][j+1]:
			i++
		default:
			j++
		}
	}
	return res
}
