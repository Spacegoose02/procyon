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
  settings. The default URL is `http://127.0.0.1:11434`. **Context size** is how much the model can read at once.
  Automatic asks for 16K tokens; Ollama's own default on GPUs under 24 GB is 4K, too little for a chat with tools. More
  needs more GPU memory. Procyon keeps each request within the size: it shortens old tool output first, then drops the
  oldest questions, and never the newest one.

  ![Ollama settings with the context size](screenshots/133-ai-ollama-settings.png)

- **Claude:** uses the owner's own API key from console.anthropic.com. Default model `claude-opus-5-5`.
  Requests use the Messages API over plain HTTP (no SDK, to keep dependencies minimal). The key is never sent back
  to the browser.
- **"Invalid signature in thinking block" in v0.6.0:** with Claude, a chat could stop at its second question or after
  the model looked up a tool. Earlier versions could do it too, when a plugin or an update changed the tools during a
  chat. Later versions fix it, also for the chat that is stuck. Until you update, set the Claude model to
  `claude-opus-5`, which doesn't check this.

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
- **Only the relevant tools go to the model.** All of them together are about 75 KB, more than a small local model can
  hold. `selectTools` (`select.go`) sends the everyday ones (apps, logs, store, Doctor), the ones whose name or
  description matches the conversation, and the ones already used, up to 16 KB for Ollama and 32 KB for Claude. With
  **`find_tools`** the model looks up any others. Matching goes by words, so write tool descriptions with the words
  people use, and add a line to `synonyms` when they say something else. `select_test.go` checks real questions
  against the real tools; add one for a new feature.
- **A Claude chat keeps its tool list** (`selectStableTools`). Claude's thinking blocks go back with each request and
  are only valid with the system prompt and tools they were made with
  ([prefix checks](https://platform.claude.com/docs/en/build-with-claude/preserved-thinking/prefix-checks)). So the
  first question that matches a tool picks the list, and it only grows when the model finds another tool with
  `find_tools`. When the list or prompt does change (that lookup, a plugin, an update of Procyon), the request asks
  Claude to drop the old blocks (`drop_block`) instead of failing: the chat goes on without that earlier reasoning.
  `thinking_test.go` runs chats against a stand-in for the API that does the same check.
- **Tools with `Confirm: true`** (anything that changes something, runs a command or reads a file) stop the loop and
  come back as `pending`. The card shows what each call would do: an app's full settings, the lines that change, the
  command. **Each action has its own Approve and Decline**; approving one runs it, and the others keep waiting. With
  several there is also Approve all and Decline all. Lookups the model asked for after a waiting action wait with it.
  The card is still there after visiting another page or reloading. Typing a message instead declines the waiting calls.
- A call that can't work (an app name that is taken, a protected folder) goes straight back to the model with the
  reason, without asking you.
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
- **Installing and changing apps:** `install_app` and `edit_app` do it on the server after you approve the settings or
  the difference. Changes are merged: a port, folder or variable replaces the one with the same container port, path or
  name, and the rest stays (`App.Patch`). In a multi-container app, `composeEdits` sets single values and keeps
  comments and hidden passwords (`App.EditCompose`). A failed install is removed, and a failed change is rolled back.
- **UI actions** let a tool hand something to the browser instead of acting on the server. `open_install_form`
  opens the normal install form, prefilled, when you want to look things over or have to enter something yourself.
- **Files and commands:** `files_*` tools follow the Files page's rules (see [FILES](FILES.md)), and `terminal_run` runs
  one command as root or in an app's container (see [TERMINAL](TERMINAL.md)). Listing a folder is the only one that
  doesn't ask.

## Action log

**Assistant → Open the log** (`#/ai-log`) lists every tool call: when, who asked (the assistant or another AI client),
the input, and whether it was done, failed, declined or interrupted by a restart. It shows changes; tick **Show
lookups too** for the rest. Passwords are hidden by the same rules as above, and file contents are not kept. The newest
1,000 changes and 1,000 lookups stay in `/var/lib/procyon/ai-log.jsonl` (mode 0600), which configuration backups leave out.

Code that runs tools for another AI client calls `Module.CallTool(ctx, source, name, input)`, which logs the call under
that source, and `Module.LogDeclined` for one it refuses. Neither asks for approval: check `Tool.Confirm` first.

![Action log](screenshots/132-ai-action-log.png)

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
		Confirm: false, // true for anything that changes state or reads something private
		// Preview: what the call would do, for the approval card. An error goes back to the model without asking.
		// Sensitive: true keeps the output out of the action log.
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
| GET/PUT | `/api/ai/settings` | provider, Ollama URL, model and context size (`ollamaContext`, 0 for automatic), Claude model; PUT with an empty key keeps the saved key, `clearKey: true` removes it |
| GET | `/api/ai/log?limit=&before=&changes=1` | the action log, newest first; `before` is an entry's id |
| GET | `/api/ai/tools` | every registered tool and whether it needs approval |
| GET | `/api/ai/ollama/models?url=` | models pulled into Ollama |
| POST | `/api/ai/test` | send one short message with the given (unsaved) settings; an empty key means the saved key |
| POST | `/api/ai/chat` | run the conversation; see above |

## Next steps

- Background log and health watcher that explains problems on the dashboard.
- Template helper that drafts a store template from a GitHub repo URL.

![Assistant asking for approval, one action at a time](screenshots/12-assistant.png)

![AI settings in Settings](screenshots/14-settings.png)
