package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/docker"
	"github.com/Spacegoose02/procyon/internal/gpu"
	"github.com/Spacegoose02/procyon/internal/store"
)

// maxOutput caps what one tool result sends to the model.
const maxOutput = 12000

func decode(in json.RawMessage, v any) error {
	if len(in) == 0 {
		return nil
	}
	if err := json.Unmarshal(in, v); err != nil {
		return fmt.Errorf("bad tool input: %w", err)
	}
	return nil
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…(earlier output cut)\n" + s[len(s)-n:]
}

// coreTools are the tools for Procyon's built-in features: apps, the store
// and system info.
func coreTools(m *apps.Manager, cfg *config.Store, templates func(context.Context) ([]store.Template, []store.SourceStatus)) []Tool {
	nameIn := obj(map[string]any{"name": str("The app's name (lowercase id, as listed by list_apps).")}, "name")
	return []Tool{
		setLimitsTool(m),
		{
			Name:        "system_info",
			Description: "Host facts: hostname, CPU count, GPUs usable by containers, whether Docker works, the default app data folder and timezone.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				host, _ := os.Hostname()
				set := cfg.Get()
				dockerErr := ""
				if err := docker.Available(); err != nil {
					dockerErr = err.Error()
				}
				return map[string]any{"hostname": host, "cpus": runtime.NumCPU(), "gpu": gpu.Detect(), "dockerError": dockerErr,
					"appDataRoot": set.AppDataRoot, "timezone": set.Timezone}, nil
			},
		},
		{
			Name:        "list_apps",
			Description: "List installed apps with their image, state (running, partial, restarting, exited, ...), status text, and any crash-looping containers.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				list, err := m.List(ctx)
				if err != nil {
					return nil, err
				}
				type row struct {
					Name, Title, Image, State, Status string
					CrashLooping                      []string `json:",omitempty"`
				}
				res := []row{}
				for _, a := range list {
					res = append(res, row{a.Name, a.Title, a.Image, a.State, a.Status, a.Restarting})
				}
				return res, nil
			},
		},
		{
			Name:        "get_app",
			Description: "Full settings of one installed app: image, ports, folders, environment variables, GPU, network and CPU/memory limits. Passwords, keys and tokens are shown as (hidden).",
			Schema:      nameIn,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				a, err := m.Get(p.Name)
				if err != nil {
					return nil, err
				}
				return a.Redacted(), nil
			},
		},
		{
			Name:        "app_logs",
			Description: "The latest container log lines of an app. Use this to diagnose crashes or errors.",
			Schema:      nameIn,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				out, err := m.Logs(ctx, p.Name)
				if err != nil && out == "" {
					return nil, err
				}
				if a, err := m.Get(p.Name); err == nil {
					out = a.RedactText(out)
				}
				return tail(out, maxOutput), nil
			},
		},
		{
			Name:        "list_store_templates",
			Description: "Search the App Store: the built-in apps and every store source. Returns the best matches with id, title, category, image, source and description. Empty query lists the first apps and the total.",
			Schema:      obj(map[string]any{"query": str("Words to match, e.g. 'media' or 'jellyfin'.")}),
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Query string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				ctx, cancel := context.WithTimeout(ctx, storeTimeout)
				defer cancel()
				list, sources := templates(ctx)
				return searchTemplates(list, sources, p.Query), nil
			},
		},
		{
			Name: "open_install_form",
			Description: "Open the install form in the user's browser, prefilled, for them to review and click Install. " +
				"Pass `template` to start from an App Store template, and/or `app` with fields to set or override " +
				"(name, title, image, ports [{host,container,protocol}], volumes [{host,container,readOnly}], env [{key,value}], " +
				"devices, gpu: nvidia|intel|amd, network, webuiPort, limits {cpus,memoryMiB}). Host folders should live under the app data folder from system_info. " +
				"This does not install anything by itself.",
			Schema: obj(map[string]any{
				"template": str("App Store template id, from list_store_templates."),
				"app":      map[string]any{"type": "object", "description": "App fields to set or override."},
			}),
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct {
					Template string
					App      json.RawMessage
				}
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				var a apps.App
				if p.Template != "" {
					ctx, cancel := context.WithTimeout(ctx, storeTimeout)
					defer cancel()
					list, _ := templates(ctx)
					t := findTemplate(list, p.Template)
					if t == nil {
						return nil, fmt.Errorf("no store template %q; search with list_store_templates", p.Template)
					}
					a = t.App
				}
				if len(p.App) > 0 && string(p.App) != "null" {
					if err := json.Unmarshal(p.App, &a); err != nil {
						return nil, fmt.Errorf("bad app: %w", err)
					}
				}
				if a.Image == "" && !a.IsStack() {
					return nil, errors.New("an image or a template is required")
				}
				set := cfg.Get()
				store.Fill(&a, set.AppDataRoot, set.Timezone)
				a.Normalize()
				note := "Opened the install form. The user will review it and click Install."
				if err := a.Validate(); err != nil {
					note += " The form has problems to fix first: " + err.Error()
				}
				return UIAction{Kind: "install_form", Data: a, Note: note}, nil
			},
		},
		{
			Name:        "open_app_editor",
			Description: "Open an installed app's settings form in the user's browser so they can change ports, folders, variables or GPU.",
			Schema:      nameIn,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				if _, err := m.Get(p.Name); err != nil {
					return nil, err
				}
				return UIAction{Kind: "navigate", Data: "#/edit/" + p.Name, Note: "Opened the app's settings form for the user."}, nil
			},
		},
		{
			Name:        "app_action",
			Description: "Start, stop, restart or update an installed app. Update pulls the latest images, recreates the containers, and goes back to the previous version if the app does not come up healthy.",
			Confirm:     true,
			Schema: obj(map[string]any{
				"name":   str("The app's name."),
				"action": str("What to do.", "start", "stop", "restart", "update"),
			}, "name", "action"),
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name, Action string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				out, err := m.Action(ctx, p.Name, p.Action)
				if err != nil {
					return nil, fmt.Errorf("%v\n%s", err, tail(out, 4000))
				}
				return "Done.\n" + tail(out, 4000), nil
			},
		},
		{
			Name:        "remove_app",
			Description: "Remove an installed app's container and definition. Its data folders on the host are kept.",
			Confirm:     true,
			Schema:      nameIn,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				out, err := m.Remove(ctx, p.Name)
				if err != nil {
					return nil, fmt.Errorf("%v\n%s", err, tail(out, 4000))
				}
				return "Removed. Data folders were kept.", nil
			},
		},
	}
}

// storeTimeout bounds a store search; the first one downloads the sources.
const storeTimeout = 90 * time.Second

// maxTemplates is how many search results the model gets.
const maxTemplates = 30

type templateRow struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Category    string `json:"category,omitempty"`
	Image       string `json:"image,omitempty"`
	Source      string `json:"source"`
	Description string `json:"description,omitempty"`
}

type templateResults struct {
	Total     int           `json:"total"` // matches, of which the best are listed
	Templates []templateRow `json:"templates"`
	Note      string        `json:"note,omitempty"`
}

// searchTemplates finds the templates matching any word of query, best
// matches first. Ties keep the store's order (Procyon Community first).
func searchTemplates(list []store.Template, sources []store.SourceStatus, query string) templateResults {
	words := strings.Fields(strings.ToLower(query))
	type hit struct{ i, score int }
	var hits []hit
	for i, t := range list {
		if score := matchScore(t, words); score > 0 || len(words) == 0 {
			hits = append(hits, hit{i, score})
		}
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].score > hits[b].score })
	res := templateResults{Total: len(hits), Templates: []templateRow{}}
	for _, h := range hits[:min(len(hits), maxTemplates)] {
		t := list[h.i]
		image := t.Image
		if t.IsStack() {
			image = strings.Join(t.Images(), ", ")
		}
		res.Templates = append(res.Templates, templateRow{t.ID, t.Title, t.Category, clip(image, 120), t.Source, clip(t.Description, 160)})
	}
	var notes []string
	if len(hits) > maxTemplates {
		notes = append(notes, fmt.Sprintf("Only the first %d are listed; search with more specific words for the rest.", maxTemplates))
	}
	for _, s := range sources {
		if s.Enabled && s.Error != "" {
			notes = append(notes, "The source "+s.Name+" could not be loaded, so its apps may be missing.")
		}
	}
	res.Note = strings.Join(notes, " ")
	return res
}

// matchScore rates a template for the search words: a word in the name or
// title counts most, then the category, then the image and description.
func matchScore(t store.Template, words []string) int {
	name, title := strings.ToLower(t.Name), strings.ToLower(t.Title)
	category, rest := strings.ToLower(t.Category), strings.ToLower(t.Image+" "+t.Description)
	score := 0
	for _, w := range words {
		switch {
		case name == w || title == w:
			score += 20
		case strings.Contains(name, w) || strings.Contains(title, w):
			score += 8
		case strings.Contains(category, w):
			score += 3
		case strings.Contains(rest, w):
			score++
		}
	}
	return score
}

// findTemplate looks a template up by id, or by name (the first in store
// order, so Procyon Community wins).
func findTemplate(list []store.Template, ref string) *store.Template {
	for i := range list {
		if list[i].ID == ref {
			return &list[i]
		}
	}
	for i := range list {
		if list[i].Name == ref {
			return &list[i]
		}
	}
	return nil
}

// clip shortens s to n characters.
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
