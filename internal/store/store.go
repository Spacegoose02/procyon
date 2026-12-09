// Package store serves app templates. Step 1 ships a small built-in set;
// Step 2 adds the community store repo and CasaOS store import.
package store

import (
	"embed"
	"encoding/json"
	"sort"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
)

//go:embed templates/*.json
var builtin embed.FS

// Template is an app definition with store metadata. Host paths may contain
// {{APPDATA}} and env values {{TZ}}, filled in when the form opens.
type Template struct {
	apps.App
	Category string `json:"category,omitempty"`
	Project  string `json:"project,omitempty"`  // upstream project URL
	Source   string `json:"source,omitempty"`   // set when loaded: catalog name
	ID       string `json:"id,omitempty"`       // set when loaded: unique across sources
	License  string `json:"license,omitempty"`  // set when loaded: the source's license
	Featured bool   `json:"featured,omitempty"` // set when loaded: Procyon catalogs, shown first
}

// List returns the built-in templates sorted by title.
func List() ([]Template, error) {
	entries, err := builtin.ReadDir("templates")
	if err != nil {
		return nil, err
	}
	var res []Template
	for _, e := range entries {
		b, err := builtin.ReadFile("templates/" + e.Name())
		if err != nil {
			return nil, err
		}
		var t Template
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, err
		}
		res = append(res, t)
	}
	sort.Slice(res, func(i, j int) bool { return strings.ToLower(res[i].Title) < strings.ToLower(res[j].Title) })
	return res, nil
}

// SafeLink returns u if it is an http(s) URL, otherwise "". Template links
// come from third-party catalogs; a javascript: link would run in Procyon's
// page when clicked.
func SafeLink(u string) string {
	u = strings.TrimSpace(u)
	l := strings.ToLower(u)
	if strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") {
		return u
	}
	return ""
}

// Fill replaces the {{APPDATA}} and {{TZ}} placeholders in a template's
// volume paths, environment values and stack compose.
func Fill(a *apps.App, appData, tz string) {
	repl := strings.NewReplacer("{{APPDATA}}", strings.TrimRight(appData, "/"), "{{TZ}}", tz)
	for i := range a.Volumes {
		a.Volumes[i].Host = repl.Replace(a.Volumes[i].Host)
	}
	for i := range a.Env {
		a.Env[i].Value = repl.Replace(a.Env[i].Value)
	}
	a.Compose = repl.Replace(a.Compose)
}
