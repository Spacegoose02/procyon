package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/store"
)

type templatesFunc func(context.Context) ([]store.Template, []store.SourceStatus)

type installIn struct {
	Template string          `json:"template"`
	App      json.RawMessage `json:"app"`
	Remove   apps.Remove     `json:"remove"`
}

// newApp builds the app that open_install_form and install_app describe: a
// template's settings, if one is named, with the given fields on top.
func newApp(ctx context.Context, cfg *config.Store, templates templatesFunc, in json.RawMessage) (*apps.App, error) {
	var p installIn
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
	if err := a.Patch(p.App, p.Remove); err != nil {
		return nil, err
	}
	if a.Image == "" && !a.IsStack() {
		return nil, errors.New("an image or a template is required")
	}
	set := cfg.Get()
	store.Fill(&a, set.AppDataRoot, set.Timezone)
	a.Normalize()
	return &a, nil
}

var removeSchema = map[string]any{"type": "object", "additionalProperties": false, "description": "Entries to take out.", "properties": map[string]any{
	"ports":   map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Container ports."},
	"volumes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Container paths."},
	"env":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Variable names."},
}}

const appFields = "name, title, image, ports [{host,container,protocol}], volumes [{host,container,readOnly}], env [{key,value,secret}], " +
	"devices, gpu: nvidia|intel|amd, network, webuiPort, webuiPath, restart, limits {cpus,memoryMiB}, or compose for a multi-container app"

func installSchema() map[string]any {
	return obj(map[string]any{
		"template": str("App Store template id, from list_store_templates."),
		"app": map[string]any{"type": "object", "description": "App fields to set or override: " + appFields +
			". A port, folder or variable replaces the template's one with the same container port, container path or key."},
		"remove": removeSchema,
	})
}

type editIn struct {
	Name         string             `json:"name"`
	Changes      json.RawMessage    `json:"changes"`
	Remove       apps.Remove        `json:"remove"`
	ComposeEdits []apps.ComposeEdit `json:"composeEdits"`
}

// editedApp returns an installed app before and after the changes in in.
func editedApp(m *apps.Manager, in json.RawMessage) (old, now *apps.App, err error) {
	var p editIn
	if err := decode(in, &p); err != nil {
		return nil, nil, err
	}
	if old, err = m.Get(p.Name); err != nil {
		return nil, nil, err
	}
	a := old.Clone()
	if err := a.Patch(p.Changes, p.Remove); err != nil {
		return nil, nil, err
	}
	if a.Name != old.Name {
		return nil, nil, errors.New("an app can't be renamed")
	}
	if a.IsStack() != old.IsStack() {
		return nil, nil, errors.New("an app can't switch between a single container and a compose file")
	}
	if len(p.ComposeEdits) > 0 {
		if err := a.EditCompose(p.ComposeEdits); err != nil {
			return nil, nil, err
		}
	}
	a.Normalize()
	if err := a.Validate(); err != nil {
		return nil, nil, err
	}
	if apps.Diff(old, a) == "" {
		return nil, nil, errors.New("nothing would change")
	}
	return old, a, nil
}

// saveTools install and edit apps on the server, after the user approved the
// full settings or the difference shown on the approval card.
func saveTools(m *apps.Manager, cfg *config.Store, templates templatesFunc) []Tool {
	save := func(ctx context.Context, a *apps.App, create bool) (string, error) {
		out, err := m.Save(ctx, a, create)
		out = tail(a.RedactText(out), 4000)
		if err != nil {
			return "", fmt.Errorf("%s\n%s", a.RedactText(err.Error()), out)
		}
		return out, nil
	}
	planInstall := func(ctx context.Context, in json.RawMessage) (*apps.App, error) {
		a, err := newApp(ctx, cfg, templates, in)
		if err != nil {
			return nil, err
		}
		if err := a.Validate(); err != nil {
			return nil, err
		}
		if _, err := m.Get(a.Name); err == nil {
			return nil, fmt.Errorf("an app named %q is already installed; use edit_app, or pick another name", a.Name)
		}
		for _, e := range a.Env {
			if strings.Contains(e.Value, apps.Hidden) {
				return nil, fmt.Errorf("give %s a real value", e.Key)
			}
		}
		return a, nil
	}
	return []Tool{
		{
			Name: "install_app",
			Description: "Install an app and start it. The user sees all its settings and approves first. Start from an App Store template when one fits, " +
				"with `app` for what should differ. Host folders should live under the app data folder from system_info. " +
				"If it needs a password or a choice only the user can make, ask, or use open_install_form so they can fill it in.",
			Schema:  installSchema(),
			Confirm: true,
			Preview: func(ctx context.Context, in json.RawMessage) (string, error) {
				a, err := planInstall(ctx, in)
				if err != nil {
					return "", err
				}
				return "Install with these settings:\n" + strings.Join(a.Summary(), "\n"), nil
			},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				a, err := planInstall(ctx, in)
				if err != nil {
					return nil, err
				}
				out, err := save(ctx, a, true)
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("Installed %s and started it. Check with list_apps that it stays up.\n%s", a.Name, out), nil
			},
		},
		{
			Name: "edit_app",
			Description: "Change an installed app's settings and recreate its container. The user sees what changes and approves first. " +
				"Read get_app first and pass only what differs. If the app doesn't start, the old settings come back.",
			Schema: obj(map[string]any{
				"name": str("The app's name."),
				"changes": map[string]any{"type": "object", "description": "Fields to change: " + appFields +
					". A port, folder or variable replaces the one with the same container port, container path or key; others stay."},
				"remove": removeSchema,
				"composeEdits": map[string]any{"type": "array", "description": "For multi-container apps: values to change in the compose text.",
					"items": obj(map[string]any{
						"path":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": `Keys leading to the value, e.g. ["services","db","image"].`},
						"value":  map[string]any{"description": "The new value: text, a number, a list or an object. Repeat (hidden) parts as shown to keep them."},
						"remove": map[string]any{"type": "boolean", "description": "Remove the key instead."},
					}, "path")},
			}, "name"),
			Confirm: true,
			Preview: func(_ context.Context, in json.RawMessage) (string, error) {
				old, now, err := editedApp(m, in)
				if err != nil {
					return "", err
				}
				return "Change " + old.Name + " and restart it:\n" + apps.Diff(old, now), nil
			},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				_, now, err := editedApp(m, in)
				if err != nil {
					return nil, err
				}
				out, err := save(ctx, now, false)
				if err != nil {
					return nil, err
				}
				return "Saved and restarted " + now.Name + ".\n" + out, nil
			},
		},
	}
}
