// Package backups runs scheduled, encrypted, deduplicated backups with
// restic, Unraid/Backrest style.
//
// Procyon keeps its own state in <data>/backups.json (mode 0600), which is the
// source of truth: repositories (where backups go, with their encryption
// password) and jobs (what to back up, when, and how long to keep it). Every
// restic call gets the repository and password through the environment, never
// on the command line, and paths are passed after "--".
package backups

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Repository types.
const (
	Local  = "local"
	SFTP   = "sftp"
	SMB    = "smb"
	S3     = "s3"
	B2     = "b2"
	REST   = "rest"
	Rclone = "rclone"
)

// RepoType describes one repository type for the UI and the assistant.
type RepoType struct {
	Type        string   `json:"type"`
	Label       string   `json:"label"`
	Placeholder string   `json:"placeholder"`
	Hint        string   `json:"hint"`
	Env         []EnvKey `json:"env,omitempty"` // credentials this type accepts
}

// EnvKey is a credential passed to restic as an environment variable.
type EnvKey struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Secret bool   `json:"secret,omitempty"`
	// Optional keys may be left blank.
	Optional bool `json:"optional,omitempty"`
}

// RepoTypes lists the supported repository types, in UI order.
var RepoTypes = []RepoType{
	{Type: Local, Label: "Local folder or disk", Placeholder: "/mnt/backup/procyon",
		Hint: "A folder on this server, such as a USB or second disk. Created if missing."},
	{Type: SMB, Label: "SMB / NAS share", Placeholder: "backups/procyon",
		Hint: "Share name, then the folder inside it. Uses rclone.",
		Env: []EnvKey{{Key: "RCLONE_SMB_HOST", Label: "Server (host or IP)"}, {Key: "RCLONE_SMB_USER", Label: "User", Optional: true},
			{Key: "RCLONE_SMB_PASS", Label: "Password", Secret: true, Optional: true}, {Key: "RCLONE_SMB_DOMAIN", Label: "Domain", Optional: true}}},
	{Type: Rclone, Label: "Cloud via rclone (Dropbox, Google Drive, OneDrive, ...)", Placeholder: "dropbox:procyon",
		Hint: "An rclone remote and path, remote:path. Set remotes up once in the Terminal with: rclone config"},
	{Type: SFTP, Label: "SFTP (another server over SSH)", Placeholder: "user@host:/srv/backup/procyon",
		Hint: "Uses root's SSH key on this server. The host must already be in known_hosts."},
	{Type: S3, Label: "S3 compatible (AWS, MinIO, Wasabi, ...)", Placeholder: "s3.amazonaws.com/bucket/procyon",
		Hint: "Endpoint host, bucket and path. For MinIO: https://minio.lan:9000/bucket",
		Env: []EnvKey{{Key: "AWS_ACCESS_KEY_ID", Label: "Access key ID"}, {Key: "AWS_SECRET_ACCESS_KEY", Label: "Secret access key", Secret: true},
			{Key: "AWS_DEFAULT_REGION", Label: "Region", Optional: true}}},
	{Type: B2, Label: "Backblaze B2", Placeholder: "bucket:procyon",
		Hint: "Bucket name, a colon, then the path.",
		Env:  []EnvKey{{Key: "B2_ACCOUNT_ID", Label: "Key ID"}, {Key: "B2_ACCOUNT_KEY", Label: "Application key", Secret: true}}},
	{Type: REST, Label: "restic REST server", Placeholder: "https://backup.lan:8000/procyon",
		Hint: "URL of a rest-server.",
		Env:  []EnvKey{{Key: "RESTIC_REST_USERNAME", Label: "User", Optional: true}, {Key: "RESTIC_REST_PASSWORD", Label: "Password", Secret: true, Optional: true}}},
}

func repoType(t string) (RepoType, bool) {
	i := slices.IndexFunc(RepoTypes, func(r RepoType) bool { return r.Type == t })
	if i < 0 {
		return RepoType{}, false
	}
	return RepoTypes[i], true
}

// Repository is where backups are stored.
type Repository struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// Path is the type-specific location (see RepoTypes placeholders).
	Path string `json:"path"`
	// Password encrypts the repository. Without it, backups can't be read.
	Password string            `json:"password,omitempty"`
	Env      map[string]string `json:"env,omitempty"`
}

// Location is the restic repository string (RESTIC_REPOSITORY).
func (r Repository) Location() string {
	switch r.Type {
	case Local:
		return r.Path
	case SMB:
		return "rclone::smb:" + r.Path
	}
	return r.Type + ":" + r.Path
}

// Display is the location shown to people, e.g. rclone:dropbox:procyon.
func (r Repository) Display() string {
	if r.Type == SMB {
		return `\\` + r.Env["RCLONE_SMB_HOST"] + `\` + strings.ReplaceAll(r.Path, "/", `\`)
	}
	return r.Location()
}

// Redacted returns a copy without the password or secret credentials.
func (r Repository) Redacted() Repository {
	r.Password = ""
	t, _ := repoType(r.Type)
	env := map[string]string{}
	for _, k := range t.Env {
		if v, ok := r.Env[k.Key]; ok {
			if k.Secret && v != "" {
				v = "********"
			}
			env[k.Key] = v
		}
	}
	r.Env = env
	return r
}

// Retention is how many snapshots restic keeps (restic forget --keep-*).
// All zero keeps every snapshot.
type Retention struct {
	Last    int `json:"last,omitempty"`
	Hourly  int `json:"hourly,omitempty"`
	Daily   int `json:"daily,omitempty"`
	Weekly  int `json:"weekly,omitempty"`
	Monthly int `json:"monthly,omitempty"`
	Yearly  int `json:"yearly,omitempty"`
}

// Any reports whether any keep rule is set.
func (r Retention) Any() bool { return r != Retention{} }

func (r Retention) args() []string {
	var a []string
	for _, kv := range []struct {
		flag string
		n    int
	}{{"--keep-last", r.Last}, {"--keep-hourly", r.Hourly}, {"--keep-daily", r.Daily},
		{"--keep-weekly", r.Weekly}, {"--keep-monthly", r.Monthly}, {"--keep-yearly", r.Yearly}} {
		if kv.n > 0 {
			a = append(a, fmt.Sprintf("%s=%d", kv.flag, kv.n))
		}
	}
	return a
}

// Job is one backup: folders to save into a repository on a schedule.
type Job struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Repository string   `json:"repository"` // Repository.ID
	Sources    []string `json:"sources"`
	Excludes   []string `json:"excludes,omitempty"`
	// Apps are stopped while the backup runs, so databases are consistent,
	// and started again afterwards (only those that were running).
	Apps []string `json:"apps,omitempty"`
	// Schedule is a cron expression. Empty means run by hand only.
	Schedule  string    `json:"schedule,omitempty"`
	Paused    bool      `json:"paused,omitempty"`
	Retention Retention `json:"retention"`
	// History holds the latest runs, newest first.
	History []Run `json:"history,omitempty"`
}

// Tag marks every snapshot of this job, so renaming a job keeps its history.
func (j Job) Tag() string { return "procyon:" + j.ID }

// Run is the outcome of one backup, prune, check or restore.
type Run struct {
	Kind     string    `json:"kind"` // backup, restore, check
	Trigger  string    `json:"trigger,omitempty"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Status   string    `json:"status"` // ok, warning, failed, canceled
	Error    string    `json:"error,omitempty"`
	Snapshot string    `json:"snapshot,omitempty"`
	// Files and bytes from restic's summary.
	FilesNew     int   `json:"filesNew,omitempty"`
	FilesChanged int   `json:"filesChanged,omitempty"`
	Files        int   `json:"files,omitempty"`
	DataAdded    int64 `json:"dataAdded,omitempty"`
	TotalBytes   int64 `json:"totalBytes,omitempty"`
}

// State is what backups.json holds.
type State struct {
	Repositories []Repository `json:"repositories"`
	Jobs         []Job        `json:"jobs"`
}

const (
	maxSources  = 64
	maxExcludes = 200
	historySize = 20
)

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.()-]{0,63}$`)
	idRe     = regexp.MustCompile(`^[a-f0-9]{8,32}$`)
	appRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	remoteRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]*:`)
	// Folders that make no sense to back up (kernel pseudo filesystems).
	forbiddenSources = []string{"/proc", "/sys", "/dev", "/run"}
	// Folders a local repository must never be placed in.
	forbiddenRepos = []string{"/proc", "/sys", "/dev", "/run", "/etc", "/boot", "/usr", "/bin", "/sbin", "/lib", "/var/lib/procyon"}
)

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// GeneratePassword returns a random 24 character repository password.
func GeneratePassword() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func isAbsClean(p string) bool { return filepath.IsAbs(p) && filepath.Clean(p) == p }

func under(p string, roots []string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// oneLine rejects control characters, which would break logs, env vars and
// rclone/restic argument parsing.
func oneLine(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// Validate checks a repository. Secret env values left as "********" are
// filled from prev by the caller before this runs.
func (r *Repository) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	r.Path = strings.TrimSpace(r.Path)
	if !nameRe.MatchString(r.Name) {
		return errors.New("name must be 1-64 letters, digits, spaces or _ . ( ) -")
	}
	t, ok := repoType(r.Type)
	if !ok {
		return fmt.Errorf("unknown repository type %q", r.Type)
	}
	if r.Path == "" || len(r.Path) > 512 || !oneLine(r.Path) || strings.HasPrefix(r.Path, "-") {
		return errors.New("location is required, one line, up to 512 characters")
	}
	switch r.Type {
	case Local:
		if !isAbsClean(r.Path) || r.Path == "/" {
			return errors.New("local location must be an absolute folder, e.g. /mnt/backup/procyon")
		}
		if under(r.Path, forbiddenRepos) {
			return fmt.Errorf("%s is a system folder; pick a folder on a data disk", r.Path)
		}
	case SMB:
		if strings.HasPrefix(r.Path, "/") || strings.HasPrefix(r.Path, `\`) || strings.Contains(r.Path, "..") {
			return errors.New("SMB location is share/folder, e.g. backups/procyon (the server goes in its own field)")
		}
	case Rclone:
		if !remoteRe.MatchString(r.Path) {
			return errors.New("rclone location must be remote:path, e.g. dropbox:procyon")
		}
	case SFTP:
		if !strings.Contains(r.Path, ":") {
			return errors.New("SFTP location must be user@host:/path")
		}
	case REST:
		if !strings.HasPrefix(r.Path, "http://") && !strings.HasPrefix(r.Path, "https://") {
			return errors.New("REST server location must start with http:// or https://")
		}
	case B2:
		if !strings.Contains(r.Path, ":") {
			return errors.New("B2 location must be bucket:path")
		}
	}
	if len(r.Password) < 8 || len(r.Password) > 256 || !oneLine(r.Password) {
		return errors.New("encryption password must be 8-256 characters on one line")
	}
	env := map[string]string{}
	for _, k := range t.Env {
		v := strings.TrimSpace(r.Env[k.Key])
		if !oneLine(v) || len(v) > 1024 {
			return fmt.Errorf("%s must be one line", k.Label)
		}
		if v == "" && !k.Optional {
			return fmt.Errorf("%s is required", k.Label)
		}
		if v != "" {
			env[k.Key] = v
		}
	}
	for k := range r.Env {
		if !slices.ContainsFunc(t.Env, func(e EnvKey) bool { return e.Key == k }) {
			return fmt.Errorf("%s isn't a setting of %s repositories", k, t.Label)
		}
	}
	r.Env = env
	return nil
}

// Validate checks a job against the known repositories and apps (apps nil
// skips the app check).
func (j *Job) Validate(st State, appExists func(string) bool) error {
	j.Name = strings.TrimSpace(j.Name)
	if !nameRe.MatchString(j.Name) {
		return errors.New("name must be 1-64 letters, digits, spaces or _ . ( ) -")
	}
	if !slices.ContainsFunc(st.Repositories, func(r Repository) bool { return r.ID == j.Repository }) {
		return errors.New("pick a repository (add one on the Repositories tab first)")
	}
	var src []string
	for _, s := range j.Sources {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !isAbsClean(strings.TrimSuffix(s, "/")) && s != "/" {
			return fmt.Errorf("folder %q must be an absolute path", s)
		}
		s = filepath.Clean(s)
		if under(s, forbiddenSources) {
			return fmt.Errorf("%s can't be backed up (system pseudo folder)", s)
		}
		if !slices.Contains(src, s) {
			src = append(src, s)
		}
	}
	if len(src) == 0 {
		return errors.New("add at least one folder to back up")
	}
	if len(src) > maxSources {
		return fmt.Errorf("at most %d folders per backup", maxSources)
	}
	j.Sources = src
	var ex []string
	for _, e := range j.Excludes {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !oneLine(e) || len(e) > 512 {
			return fmt.Errorf("exclude pattern %q must be one line", e)
		}
		ex = append(ex, e)
	}
	if len(ex) > maxExcludes {
		return fmt.Errorf("at most %d exclude patterns", maxExcludes)
	}
	j.Excludes = ex
	for _, a := range j.Apps {
		if !appRe.MatchString(a) {
			return fmt.Errorf("app name %q is not valid", a)
		}
		if appExists != nil && !appExists(a) {
			return fmt.Errorf("app %q is not installed", a)
		}
	}
	j.Schedule = strings.Join(strings.Fields(j.Schedule), " ")
	if j.Schedule != "" {
		if _, err := ParseSchedule(j.Schedule); err != nil {
			return err
		}
	}
	for _, n := range []int{j.Retention.Last, j.Retention.Hourly, j.Retention.Daily, j.Retention.Weekly, j.Retention.Monthly, j.Retention.Yearly} {
		if n < 0 || n > 10000 {
			return errors.New("keep counts must be between 0 and 10000")
		}
	}
	return nil
}
