package backups

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

func decode(input json.RawMessage, v any) error {
	if len(input) == 0 {
		input = []byte("{}")
	}
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("bad input: %v", err)
	}
	return nil
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 0, "description": desc}
}
func strList(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": desc}
}

// aiJob is a job summary for the model: small, no secrets.
type aiJob struct {
	ID, Name, Repository, Location, Schedule string
	Sources                                  []string
	Apps                                     []string `json:",omitempty"`
	Paused                                   bool     `json:",omitempty"`
	Next                                     string   `json:",omitempty"`
	Retention                                Retention
	Last                                     *Run      `json:",omitempty"`
	Running                                  *Progress `json:",omitempty"`
}

// AITools exposes backups to the assistant. Passwords are never returned.
// Everything that changes state needs the user's approval (Confirm).
func (m *Module) AITools() []ai.Tool {
	jobRef := str("The backup's name or id (from backups_list).")
	return []ai.Tool{
		{
			Name: "backups_list",
			Description: "List backup jobs (folders, repository, schedule, retention, last run result, whether running) " +
				"and backup repositories, plus whether restic and rclone are installed and which rclone remotes exist.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				ov, err := m.List(ctx)
				if err != nil {
					return nil, err
				}
				jobs := []aiJob{}
				for _, j := range ov.Jobs {
					a := aiJob{ID: j.ID, Name: j.Name, Repository: j.RepositoryName, Location: j.Location, Schedule: j.ScheduleText,
						Sources: j.Sources, Apps: j.Apps, Paused: j.Paused, Retention: j.Retention, Last: j.Last, Running: j.Running}
					if !j.Next.IsZero() {
						a.Next = j.Next.Format("2006-01-02 15:04")
					}
					jobs = append(jobs, a)
				}
				repos := []map[string]any{}
				for _, r := range ov.Repositories {
					repos = append(repos, map[string]any{"id": r.ID, "name": r.Name, "type": r.Type, "location": r.Location, "jobs": r.Jobs})
				}
				return map[string]any{"tools": ov.Tools, "jobs": jobs, "repositories": repos}, nil
			},
		},
		{
			Name:        "backups_snapshots",
			Description: "List the snapshots (restore points) of a backup job, newest first (at most 30).",
			Schema:      obj(map[string]any{"backup": jobRef}, "backup"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Backup string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				s, err := m.Snapshots(ctx, "", in.Backup)
				if len(s) > 30 {
					s = s[:30]
				}
				return s, err
			},
		},
		{
			Name:        "backups_log",
			Description: "Show the end of a backup job's last run log (to explain a failure).",
			Schema:      obj(map[string]any{"backup": jobRef}, "backup"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Backup string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				s, err := m.Log(in.Backup, 64<<10)
				if err != nil {
					return nil, err
				}
				lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
				if len(lines) > 80 {
					lines = lines[len(lines)-80:]
				}
				return strings.Join(lines, "\n"), nil
			},
		},
		{
			Name:        "backups_run",
			Description: "Start a backup job now. It runs in the background; check progress with backups_list.",
			Schema:      obj(map[string]any{"backup": jobRef}, "backup"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Backup string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if _, err := m.RunNow(in.Backup, "assistant"); err != nil {
					return nil, err
				}
				return "Backup started.", nil
			},
		},
		{
			Name: "backups_save",
			Description: "Create a backup job, or replace an existing one's settings when id is given (send every field). " +
				"Use backups_list for repository ids and app names. Schedule is a 5-field cron expression in server time " +
				"(e.g. \"0 3 * * *\" = every day at 03:00) or empty for manual only.",
			Schema: obj(map[string]any{
				"id":         str("Existing job id to update. Omit to create."),
				"name":       str("Display name."),
				"repository": str("Repository id."),
				"sources":    strList("Absolute folders to back up, e.g. /srv/appdata/jellyfin."),
				"excludes":   strList("Optional restic exclude patterns, e.g. *.tmp or /srv/appdata/jellyfin/cache."),
				"apps":       strList("Optional installed app names to stop during the backup and start again afterwards."),
				"schedule":   str("Cron expression, or empty for manual only."),
				"retention": obj(map[string]any{
					"last": integer("Keep the last N snapshots."), "daily": integer("Keep N daily."),
					"weekly": integer("Keep N weekly."), "monthly": integer("Keep N monthly."), "yearly": integer("Keep N yearly."),
				}),
			}, "name", "repository", "sources"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					ID string `json:"id"`
					Job
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				in.Job.Paused = false
				v, err := m.SaveJob(ctx, in.ID, in.Job)
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("Saved backup %q (%s).", v.Name, v.ScheduleText), nil
			},
		},
		{
			Name:        "backups_pause",
			Description: "Pause or resume a backup job's schedule.",
			Schema:      obj(map[string]any{"backup": jobRef, "paused": map[string]any{"type": "boolean"}}, "backup", "paused"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Backup string
					Paused bool
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return "Done.", m.SetPaused(in.Backup, in.Paused)
			},
		},
		{
			Name:        "backups_delete",
			Description: "Delete a backup job. Its snapshots stay in the repository and can still be restored.",
			Schema:      obj(map[string]any{"backup": jobRef}, "backup"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Backup string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return "Deleted. Snapshots were kept.", m.DeleteJob(in.Backup)
			},
		},
		{
			Name: "backups_add_repository",
			Description: "Add a backup repository (where backups are stored) and initialize it. Types: local (absolute folder), " +
				"smb (path share/folder, env RCLONE_SMB_HOST, RCLONE_SMB_USER, RCLONE_SMB_PASS), rclone (remote:path of a " +
				"configured rclone remote), sftp (user@host:/path), s3, b2, rest. A random encryption password is generated; " +
				"tell the user to copy it from the Repositories tab and keep it safe.",
			Schema: obj(map[string]any{
				"name": str("Display name."),
				"type": map[string]any{"type": "string", "enum": []string{Local, SMB, Rclone, SFTP, S3, B2, REST}},
				"path": str("Location for the type."),
				"env":  map[string]any{"type": "object", "additionalProperties": map[string]string{"type": "string"}, "description": "Credentials for the type, if any."},
			}, "name", "type", "path"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var r Repository
				if err := decode(input, &r); err != nil {
					return nil, err
				}
				r.Password = ""
				v, created, err := m.SaveRepository(ctx, "", r)
				if err != nil {
					return nil, err
				}
				if created {
					return fmt.Sprintf("Created repository %q (id %s).", v.Name, v.ID), nil
				}
				return fmt.Sprintf("Added existing repository %q (id %s).", v.Name, v.ID), nil
			},
		},
		{
			Name: "backups_restore",
			Description: "Restore files from a snapshot into a folder. The snapshot's full paths are recreated inside target, " +
				"e.g. target /srv/restore puts /srv/appdata/x at /srv/restore/srv/appdata/x. Use target \"/\" only if the user " +
				"explicitly wants files put back in place (that overwrites current files; the job's apps are stopped meanwhile).",
			Schema: obj(map[string]any{
				"backup":   jobRef,
				"snapshot": str("Snapshot id from backups_snapshots, or \"latest\"."),
				"paths":    strList("Optional files or folders inside the snapshot. Empty restores everything."),
				"target":   str("Absolute folder to restore into, or / for the original location."),
			}, "backup", "snapshot", "target"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Backup, Snapshot, Target string
					Paths                    []string
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				err := m.Restore("", RestoreRequest{Job: in.Backup, Snapshot: in.Snapshot, Target: in.Target, Paths: in.Paths})
				if err != nil {
					return nil, err
				}
				return "Restore started. Check progress with backups_list.", nil
			},
		},
	}
}
