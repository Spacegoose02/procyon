# Baxter and fun touches

Procyon has a mascot: **Baxter**, a friendly raccoon (you can rename him in Settings, see [below](#settings)) drawn in Procyon's indigo and mint palette
(Procyon is the raccoon genus). Baxter keeps an eye on the server, cheers when a backup or parity check finishes, and
keeps a streak of days without an app crash. Every part can be turned off in **Settings → Fun touches**.

![Baxter on the dashboard](screenshots/91-pip-dashboard.png)

## Baxter's moods

Baxter's mood follows the latest [Doctor](DOCTOR.md) report, which Doctor refreshes every 6 hours (or when you press
**Run checks**). Findings you snoozed or ignored on the Doctor page don't count:

| Mood | When |
|---|---|
| Happy | Doctor found nothing wrong |
| Worried | Doctor found warnings |
| Alarmed | Doctor found problems |
| Sleepy | Doctor hasn't checked the server yet (just after a start) |

Baxter also has moods for other places: waving in the welcome wizard, a party hat when something finishes, looking
around on empty pages, and dizzy on error pages.

![Baxter's moods](screenshots/99-pip-moods.png)

Where Baxter shows up:

- **Dashboard:** a card with Baxter, a speech bubble that says what Doctor found (with a link to Doctor), the streak
  and badges. Click Baxter to open Doctor.
- **Menu:** a small Baxter above the server name, with a word on the mood ("All good", "A few warnings", "Needs
  attention"). It links to Doctor.
- **Empty pages:** any "nothing here yet" block (no apps, no widgets, no backups...) gets Baxter looking around, or a
  happy Baxter when the message is good news, like "No problems found".
- **Error pages:** a page that fails to load, or an address that doesn't exist, gets a dizzy Baxter.
- **Welcome wizard:** Baxter waves on the first step and celebrates on the last one.
- **Assistant chat:** Baxter sits beside the assistant's replies (see [below](#in-the-assistant-chat)).

![Baxter alarmed when an app crashed](screenshots/98-pip-alarmed.png)

## In the assistant chat

On the [Assistant](AI.md) page, Baxter is the face of the assistant: a small Baxter sits beside each reply, and the
first reply carries his name. Only the newest Baxter moves, and his mood follows the chat:

| Mood | When |
|---|---|
| Wave | An empty chat ("Hi, I'm Baxter!") |
| Thinking | Waiting for the model (eyes up, thought dots) |
| Happy | A reply came back |
| Worried | A tool used for that reply failed |
| Curious | Asking you to approve a change ("Can I go ahead with this?") |
| Dizzy | The request failed (the error shows in a red bubble) |

Older replies keep a still Baxter so a long chat doesn't fill up with moving raccoons. When the mascot is turned
off, replies are plain bubbles as before. The assistant also knows the name: when the mascot is on, its instructions
say it appears as Baxter (or whatever you named him).

![Baxter thinking, asking, worried and dizzy in the chat](screenshots/107-assistant-baxter-moods.png)

![The assistant chat on a phone](screenshots/108-phone-assistant.png)

## Celebrations

When a backup or a parity check (or sync) finishes, the next time a browser has Procyon open it gets a burst of
confetti and a note from Baxter, once. Celebrations stay new for 24 hours, so a backup that finished at night is still
celebrated the next morning. A browser opening Procyon for the first time doesn't replay old ones.

Only clean runs count: a backup with warnings, a failed or canceled one, a restore and the mover are not celebrated.

![A finished backup](screenshots/92-celebration.png)

Settings has a **Preview a celebration** button.

## Streak and badges

The streak counts days without an **app crash**: a container that exits with an error code, or is killed for running
out of memory. Stopping, restarting or updating an app doesn't count (exit codes 0, 130, 137 and 143 are stops). The
dashboard shows the current streak, the best one, and how long the server has been up.

The first time Procyon runs with this feature, the streak starts from the oldest event in Monitoring's event log (or
the last crash in it), so a server that has been calm for weeks doesn't start at day 0.

Badges:

| Track | Badges |
|---|---|
| Days without an app crash | Steady paws (1), One calm week (7), Month of calm (30), 100 days, no crashes (100), Year of the raccoon (365) |
| Server uptime | Up all week (7), Night owl (30), Never sleeps (100) |
| Backups finished | First stash (1), Squirrel mode (10), Hoarder (100) |
| Parity checks and syncs finished | Double-checked (1), Bit perfect (10) |

The dashboard shows the newest earned badges and, for each track, the next one with a progress bar. Backup and parity
counts start when this feature arrives on a server.

## Settings

**Settings → Fun touches** has three switches, all on by default, and the mascot's name. They are saved on the
server, so they apply to every browser.

- **Baxter the raccoon:** Baxter on the dashboard, in the menu, beside the assistant's replies, on empty and error
  pages, and in the welcome wizard.
- **Name:** what the raccoon is called everywhere: the switch above, labels and tooltips, the welcome wizard, the
  chat and the assistant's own instructions. Up to 24 characters; spaces are tidied up, and an empty name goes back
  to Baxter (so does **Back to Baxter**). The assistant can rename him too, with your approval (`fun_settings`).
- **Celebrations:** confetti and a note when a backup or parity check finishes.
- **Streak and badges:** the streak and badges on the dashboard.

![Settings, Fun touches](screenshots/93-fun-settings.png)

**Reduced motion:** when the device asks for reduced motion (an operating system setting), Baxter stays still and there
is no confetti; the note still shows.

## Themes

Baxter is an SVG drawn by `web/fun.js` and colored with CSS variables, so a theme can recolor Baxter:

| Variable | Default | Used for |
|---|---|---|
| `--pip-a` | `var(--indigo)` | fur undertone, collar, irises |
| `--pip-b` | `var(--mint)` | collar tag, sweat drop, sleepy Z, muzzle tint |
| `--pip-light` | `#f4f5f7` | brows, muzzle, eyes |
| `--pip-dark` | `#1d222b` | mask, nose, pupils |
| `--pip-accent` | `var(--amber)` | party hat, confetti |
| `--pip-alarm` | `var(--red)` | alarm marks |

Confetti uses the same variables.

## For modules and plugins

- `Procyon.pip(mood, {size, label})` returns Baxter as an `<svg>`. Moods: `idle`, `happy`, `worried`, `alarmed`,
  `sleepy`, `party`, `wave`, `curious`, `oops`, `thinking`. Pass `label: ""` when text next to Baxter says the same thing.
- `Procyon.pipFor(mood, opts)` is the same but returns `null` when the mascot is turned off. Use this one in pages.
- `Procyon.mascotName()` is the mascot's name (Baxter until settings load), and `Procyon.mascotOn()` says whether
  the mascot is turned on. Use the name instead of writing "Baxter" in UI text.
- `Procyon.celebrate(title, text)` shows confetti and a note, if celebrations are on.
- An element with the class `empty` gets Baxter automatically; so does one with `page-error`.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/fun` | settings, mood, Doctor counts, streak, uptime, counts, badges, celebrations from the last 24 hours |
| PUT | `/api/fun/settings` | `{mascot, celebrations, badges, name}`; returns the saved settings with the cleaned name |

State lives in `<state folder>/fun/` (`settings.json` and `state.json`) and is part of configuration backups.

## AI tools

- `fun_status` (read-only): mood, streak, uptime, counts, badges and settings.
- `fun_settings` (asks first): turn the mascot, celebrations or badges on or off.
