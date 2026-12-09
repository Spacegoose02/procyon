# User Scripts

The **User Scripts** page runs your own shell scripts on the server: by hand, on a schedule, once when the
server starts, or when the storage pool starts. It works like the Unraid User Scripts plugin, built in.

![User Scripts](screenshots/40-user-scripts.png)

## Writing a script

Click **New script**, give it a name, choose when it runs and write the script in the editor. Tab indents;
press Esc then Tab to move out of the editor.

![Script editor](screenshots/41-script-editor.png)

- Scripts run **as root**, in bash. To use another interpreter, start the script with a `#!` line, for example
  `#!/usr/bin/env python3`.
- The working folder is the script's own folder (`/var/lib/procyon/scripts/<id>/`).
- `PROCYON_SCRIPT_NAME`, `PROCYON_SCRIPT_ID` and `PROCYON_TRIGGER` (`manual`, `schedule`, `boot`, `pool` or
  `assistant`) are set.
- Exit with a non-zero code to mark the run as failed. The exit code shows on the page.
- **Stop after (minutes)** ends a run that takes too long. Leave it empty for no limit.
- Windows line endings are converted when you save, so pasted scripts work.
- `procyon notify -level warn -title "Title" "Message"` sends a notification through your channels
  (see [NOTIFICATIONS](NOTIFICATIONS.md#from-scripts)).

## When scripts run

| Choice | Runs |
|---|---|
| Manual | Only when you press **Run** (or the assistant runs it). |
| Hourly, Daily, Weekly, Monthly | At the time you pick, in the server's time zone. |
| Custom | A cron expression: `minute hour day month weekday`, or `@hourly`, `@daily`, `@weekly`, `@monthly`. |
| At server start | Once after each boot. Restarting or upgrading Procyon does not run it again. |
| At pool start | When the storage pool (`/mnt/user`) is mounted: at boot, and again whenever it is mounted after being stopped. Checked once a minute. |

A scheduled script can be paused from the **⋯** menu. Paused scripts still run with **Run**.
A script runs once at a time: if it is still running when its next time comes, that run is skipped.

## Output and logs

**Run** opens the output window, which shows the output live as the script writes it. **Stop** ends the
script and everything it started (the whole process group gets SIGTERM, then SIGKILL after 5 seconds).
Pick an earlier run from the list to read its output.

![Script output](screenshots/42-script-output.png)

Each script keeps its **last 10 runs**. A run that writes more than 20 MB of output is stopped and marked failed.

A run ends when the script exits. To start something that keeps running (a small daemon, a `watch` loop), put it
in the background with `&`: the run finishes and the process keeps going, still writing to that run's log.
**Stop** only reaches processes of a run that is still going.

## Where things live

| Path | What |
|---|---|
| `/var/lib/procyon/scripts.json` | Script names, schedules and recent run results |
| `/var/lib/procyon/scripts/<id>/script` | The script itself |
| `/var/lib/procyon/scripts/logs/<id>/<run>.log` | Run output. Left out of configuration backups |

Scripts and their settings are included in configuration backups (Settings → Backup), so they move to new
hardware with the rest of Procyon.

## Assistant tools

| Tool | Asks first | What it does |
|---|---|---|
| `scripts_list` | no | Scripts with schedule, next run and last result |
| `scripts_get` | no | One script's settings and full text |
| `scripts_output` | no | The last 8 KB of the current or latest run |
| `scripts_save` | yes | Create a script or change one |
| `scripts_run` | yes | Run now and return the output (waits up to 60 seconds) |
| `scripts_stop` | yes | Stop a running script |
| `scripts_delete` | yes | Delete a script and its logs |

## API

All under `/api/scripts`, logged in, writes with `X-Procyon: 1`.

| Method and path | Does |
|---|---|
| `GET /api/scripts` | List scripts (`scripts`, plus `defaultBody` and `poolPath`) |
| `POST /api/scripts` | Create: `{name, description, schedule, paused, timeout, body}` |
| `GET /api/scripts/{id}` | One script with `body` and `runs` |
| `PUT /api/scripts/{id}` | Change a script. Leave out `body` to keep it |
| `DELETE /api/scripts/{id}` | Delete a script and its logs |
| `POST /api/scripts/{id}/run` | Start a run. 409 if it is already running |
| `POST /api/scripts/{id}/cancel` | Stop the current run |
| `POST /api/scripts/{id}/pause` | `{paused: true}` or `false` |
| `GET /api/scripts/{id}/output?run=&offset=` | Live output: the text after `offset`, and the next `offset`. Without `offset`, the last 256 KB |

`{id}` also accepts the script's name.
