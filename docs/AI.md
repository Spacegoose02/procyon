# AI assistant

The **Assistant** page (and the "Ask AI" button on app cards and the dashboard ask bar) lets the owner manage
Procyon in plain English: "install Jellyfin with my NVIDIA GPU", "why is Sonarr crashing?", "what's running?".

## In the chat

The assistant's replies come from **Baxter**, Procyon's raccoon mascot (renameable in Settings → Fun touches). A small
Baxter sits beside each reply and shows what is going on: thinking while the model works, happy with a reply,
worried when a tool failed, curious when asking for approval, dizzy on an error. Only the newest one moves, and it
stays still when the device asks for reduced motion. With the mascot turned off the chat shows plain bubbles. See
[FUN](FUN.md#in-the-assistant-chat).

![Baxter thinking, asking, worried and dizzy in the chat](screenshots/113-assistant-baxter-moods.png)

## Models

Set up in **Settings → AI assistant** (provider, Ollama URL and model or Claude API key and model, and a
**Test connection** button that sends one short message without saving). The Assistant page links there until the
assistant is set up. Saved to `/var/lib/procyon/ai.json` (mode 0600):

- **Local (Ollama):** private, runs on the server. Install **Ollama** from the App Store (category AI, NVIDIA GPU
  preselected), pull a model that supports tool calling (for example `qwen3` or `llama3.1`), then pick it in
  settings. The default URL is `http://127.0.0.1:11434`.
- **Claude:** uses the owner's own API key from console.anthropic.com. Default model `claude-opus-5-5`.
  Requests use the Messages API over plain HTTP (no SDK, to keep dependencies minimal). The key is never sent back
  to the browser.

**Open WebUI** is also in the store as a ChatGPT-style chat for the local models (host networking, port 3000).

## How it works

```
browser (web/ai.js)  --POST /api/ai/chat {messages, decisions}-->  internal/ai  --> Ollama or Claude
                     <-- {messages, pending, actions} ----------         |
                                                                         +--> tool registry --> apps, store, modules...
```

- The system prompt gets one extra paragraph with the mascot's name when the mascot is on (`Module.Persona`, set in
  `main.go` from the fun module's settings), so the assistant answers to that name.
- The browser keeps the conversation (sessionStorage) and sends it each time, so the server holds no chat state.
- **Read-only tools** (list apps, read logs, search the store, system info) run straight away.
- **Tools with `Confirm: true`** (start/stop/restart/update/remove, CPU and memory limits) stop the loop and come back as `pending`.
  The UI shows an Approve/Decline card; the answer is sent as `decisions` and only then does the tool run. The card
  is still there after visiting another page or reloading. Typing a message instead declines the waiting calls.
- **Every tool call gets a result.** Models reject a conversation with an unanswered call, so `settle` in `module.go`
  fills in a "no result" for calls the chat moved past. If the page closes while an approved tool runs, the card does
  not come back (it would run twice); the assistant is told to check instead.
- **Store search covers every enabled source** (`list_store_templates`, best matches first, 30 at most).
  `open_install_form` takes a result's `id`, or a name (Procyon Community wins when several sources have it).
- **App passwords stay on the server.** `get_app` shows `(hidden)` for variables marked secret, settings whose name
  suggests a secret (`*_PASSWORD`, `*_TOKEN`, `*_KEY`, ...), passwords in URLs and command lines, and all of that in a
  multi-container app's compose text. `app_logs` hides the same values. This goes by names, so a password in a
  variable called `FOO` is not recognized unless it is marked secret. Use `App.Redacted()`, `App.RedactText()` or
  `apps.RedactJSON()` when a new tool returns app settings.
- **UI actions** let a tool hand something to the browser instead of acting on the server. `open_install_form`
  opens the normal install form, prefilled from a store template or from scratch; the owner reviews it and clicks
  Install. This is how the assistant installs apps and drafts templates for images that aren't in the store.

Procyon Doctor's `doctor_check` gives the assistant a quick view of everything that looks wrong, and the Doctor page's
Diagnose button starts a chat with one problem (see [DOCTOR](DOCTOR.md)).

## Adding tools (required for new features)

Every module should expose what it can do. Implement `ai.ToolProvider` on your module:

```go
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{{
		Name:        "files_list",                 // snake_case, prefixed with your feature
		Description: "List a folder on the host.", // tells the model when to use it
		Schema: map[string]any{"type": "object",
			"properties": map[string]any{"path": map[string]any{"type": "string"}},
			"required":   []string{"path"}},
		Confirm: false, // true for anything that changes state
		Run: func(ctx context.Context, in json.RawMessage) (any, error) {
			var p struct{ Path string }
			if err := json.Unmarshal(in, &p); err != nil { return nil, err }
			// validate p.Path exactly like the HTTP handler does
			return listFolder(p.Path)
		},
	}}
}
```

`cmd/procyon/main.go` passes every entry of `srv.Modules` to the assistant, so no extra wiring is needed. Code that
is not a module can call `ai.Register(...)` at startup. Return a string, any JSON value, or an `ai.UIAction`.
Outputs over 12 KB are cut, so tail logs yourself.

Agents outside Procyon get the same tools through the [MCP server](MCP.md). `Confirm` also decides what a read-only
access token can use, so set it on every tool that changes something.

Tools that come and go while Procyon runs (installed plugins) use `ai.DynamicToolProvider` instead: its
`AIDynamicTools()` is called whenever the assistant lists or looks up tools. A dynamic tool whose name clashes with
a registered one is ignored. See [PLUGINS](PLUGINS.md).

## Endpoints

| Method | Path | |
|---|---|---|
| GET/PUT | `/api/ai/settings` | provider, Ollama URL and model, Claude model; PUT with an empty key keeps the saved key, `clearKey: true` removes it |
| GET | `/api/ai/tools` | every registered tool and whether it needs approval |
| GET | `/api/ai/ollama/models?url=` | models pulled into Ollama |
| POST | `/api/ai/test` | send one short message with the given (unsaved) settings; an empty key means the saved key |
| POST | `/api/ai/chat` | run the conversation; see above |

## Next steps

- Background log and health watcher that explains problems on the dashboard.
- Template helper that drafts a store template from a GitHub repo URL.

![Assistant asking for approval](screenshots/12-assistant.png)

![AI settings in Settings](screenshots/14-settings.png)
