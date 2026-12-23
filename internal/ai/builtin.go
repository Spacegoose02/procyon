package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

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
func coreTools(m *apps.Manager, cfg *config.Store) []Tool {
	nameIn := obj(map[string]any{"name": str("The app's name (lowercase id, as listed by list_apps).")}, "name")
	fill := func(a *apps.App) {
		set := cfg.Get()
		r := strings.NewReplacer("{{APPDATA}}", set.AppDataRoot, "{{TZ}}", set.Timezone)
		for i := range a.Volumes {
			a.Volumes[i].Host = r.Replace(a.Volumes[i].Host)
		}
		for i := range a.Env {
			a.Env[i].Value = r.Replace(a.Env[i].Value)
		}
	}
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
				type row struct{ Name, Title, Image, State, Status string }
				res := []row{}
				for _, a := range list {
					res = append(res, row{a.Name, a.Title, a.Image, a.State, a.Status})
				}
				return res, nil
			},
		},
		{
			Name:        "get_app",
			Description: "Full settings of one installed app: image, ports, folders, environment variables, GPU, network and CPU/memory limits.",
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
				for i := range a.Env {
					if a.Env[i].Secret {
						a.Env[i].Value = "(hidden)"
					}
				}
				return a, nil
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
				return tail(out, maxOutput), nil
			},
		},
		{
			Name:        "list_store_templates",
			Description: "Search the App Store templates. Returns name, title, category, image and description. Empty query lists all.",
			Schema:      obj(map[string]any{"query": str("Words to match, e.g. 'media' or 'jellyfin'.")}),
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Query string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				list, err := store.List()
				if err != nil {
					return nil, err
				}
				q := strings.ToLower(p.Query)
				type row struct{ Name, Title, Category, Image, Description string }
				res := []row{}
				for _, t := range list {
					hay := strings.ToLower(t.Name + " " + t.Title + " " + t.Category + " " + t.Description + " " + t.Image)
					if q == "" || anyWord(hay, q) {
						res = append(res, row{t.Name, t.Title, t.Category, t.Image, t.Description})
					}
				}
				return res, nil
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
				"template": str("App Store template name, from list_store_templates."),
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
					list, err := store.List()
					if err != nil {
						return nil, err
					}
					found := false
					for _, t := range list {
						if t.Name == p.Template {
							a, found = t.App, true
						}
					}
					if !found {
						return nil, fmt.Errorf("no store template named %q", p.Template)
					}
				}
				if len(p.App) > 0 && string(p.App) != "null" {
					if err := json.Unmarshal(p.App, &a); err != nil {
						return nil, fmt.Errorf("bad app: %w", err)
					}
				}
				if a.Image == "" && !a.IsStack() {
					return nil, errors.New("an image or a template is required")
				}
				fill(&a)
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

func anyWord(hay, q string) bool {
	for _, w := range strings.Fields(q) {
		if strings.Contains(hay, w) {
			return true
		}
	}
	return false
}
