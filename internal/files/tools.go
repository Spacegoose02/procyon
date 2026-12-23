package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

const (
	toolListMax = 150       // entries files_list returns
	toolReadMax = 10000     // bytes files_read returns
	toolEditMax = 256 << 10 // largest file files_edit and files_write touch
)

// privateFiles hold password hashes and keys the assistant never needs.
var privateFiles = []string{"/etc/shadow", "/etc/gshadow", "/etc/procyon"}

// checkRead keeps Procyon's own state (API keys, password hashes) and the
// system's password files away from the model, also through symlinks and
// when p is a folder that contains them.
func (m *Module) checkRead(p string) error {
	private := privateFiles
	if m.Guard.DataDir != "" {
		private = append([]string{m.Guard.DataDir, real(m.Guard.DataDir)}, private...)
	}
	for _, c := range candidates(p, true) {
		for _, x := range private {
			if under(c, x) {
				return fmt.Errorf("%w: the assistant can't read %s, it holds passwords or keys", ErrProtected, c)
			}
		}
	}
	return nil
}

// checkCopyFrom is checkRead for a whole tree.
func (m *Module) checkCopyFrom(p string) error {
	if err := m.checkRead(p); err != nil {
		return err
	}
	private := append([]string{m.Guard.DataDir, real(m.Guard.DataDir)}, privateFiles...)
	for _, c := range candidates(p, true) {
		for _, x := range private {
			if x != "" && (c == "/" || under(x, c)) {
				return fmt.Errorf("%w: %s contains Procyon's data or password files", ErrProtected, c)
			}
		}
	}
	return nil
}

func dec(in json.RawMessage, v any) error {
	if len(in) == 0 {
		in = []byte("{}")
	}
	if err := json.Unmarshal(in, v); err != nil {
		return fmt.Errorf("bad tool input: %w", err)
	}
	return nil
}

func sch(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any { return map[string]any{"type": typ, "description": desc} }

type editIn struct{ Path, Old, New string }

// planEdit works out files_edit without writing anything.
func (m *Module) planEdit(in json.RawMessage) (path string, content []byte, mod time.Time, e editIn, err error) {
	if err = dec(in, &e); err != nil {
		return
	}
	if path, err = Clean(e.Path); err != nil {
		return
	}
	if err = m.checkRead(path); err != nil {
		return
	}
	if err = m.Guard.CheckWrite(path); err != nil {
		return
	}
	b, mod, err := ReadText(path)
	if err != nil {
		return
	}
	if len(b) > toolEditMax {
		return path, nil, mod, e, fmt.Errorf("the file is larger than %d KB", toolEditMax>>10)
	}
	if e.Old == "" {
		return path, nil, mod, e, errors.New("old is required: the exact text to replace")
	}
	switch n := bytes.Count(b, []byte(e.Old)); n {
	case 1:
	case 0:
		return path, nil, mod, e, errors.New("the text in old is not in the file; read the file and copy it exactly")
	default:
		return path, nil, mod, e, fmt.Errorf("the text in old appears %d times; include more of the surrounding text", n)
	}
	return path, bytes.Replace(b, []byte(e.Old), []byte(e.New), 1), mod, e, nil
}

type writeIn struct {
	Path, Content string
	Overwrite     bool
}

func (m *Module) planWrite(in json.RawMessage) (w writeIn, exists bool, err error) {
	if err = dec(in, &w); err != nil {
		return
	}
	if w.Path, err = Clean(w.Path); err != nil {
		return
	}
	if err = ValidName(filepath.Base(w.Path)); err != nil {
		return
	}
	if err = m.Guard.CheckWrite(w.Path); err != nil {
		return
	}
	if len(w.Content) > toolEditMax {
		return w, false, fmt.Errorf("content is larger than %d KB", toolEditMax>>10)
	}
	e, serr := Stat(w.Path)
	if serr != nil {
		if errors.Is(serr, fs.ErrNotExist) {
			return w, false, nil
		}
		return w, false, serr
	}
	if e.Type == "dir" || e.LinkDir {
		return w, true, fmt.Errorf("%s is a folder", w.Path)
	}
	if !w.Overwrite {
		return w, true, fmt.Errorf("%w: %s (set overwrite to replace it, or use files_edit)", fs.ErrExist, w.Path)
	}
	return w, true, nil
}

func (m *Module) planFromTo(in json.RawMessage, move bool) (fromTo, error) {
	var p fromTo
	err := dec(in, &p)
	if err != nil {
		return p, err
	}
	if p.From, err = Clean(p.From); err != nil {
		return p, err
	}
	if p.To, err = Clean(p.To); err != nil {
		return p, err
	}
	if err = ValidName(filepath.Base(p.To)); err != nil {
		return p, err
	}
	if err = m.Guard.CheckWrite(p.To); err != nil {
		return p, err
	}
	if move {
		if err = m.Guard.CheckDestructive(p.From); err == nil {
			err = CheckNoMounts(p.From)
		}
	} else {
		err = m.checkCopyFrom(p.From)
	}
	if err != nil {
		return p, err
	}
	if _, err = Stat(p.From); err != nil {
		return p, err
	}
	return p, checkInto(p.From, p.To)
}

func cleanAll(raw []string, check func(string) error) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: no paths given", ErrBadPath)
	}
	var out []string
	for _, s := range raw {
		p, err := Clean(s)
		if err != nil {
			return nil, err
		}
		if err := check(p); err != nil {
			return nil, err
		}
		if _, err := Stat(p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (m *Module) planDelete(in json.RawMessage) ([]string, error) {
	var p struct{ Paths []string }
	if err := dec(in, &p); err != nil {
		return nil, err
	}
	return cleanAll(p.Paths, func(p string) error {
		if err := m.Guard.CheckDestructive(p); err != nil {
			return err
		}
		return CheckNoMounts(p)
	})
}

type permsPlan struct {
	paths     []string
	mode      fs.FileMode
	setMode   bool
	uid, gid  int
	recursive bool
	fix       bool
}

func (m *Module) planPerms(in json.RawMessage) (permsPlan, error) {
	var b struct {
		permsBody
		Fix bool
	}
	pl := permsPlan{}
	err := dec(in, &b)
	if err != nil {
		return pl, err
	}
	pl.recursive, pl.fix = b.Recursive, b.Fix
	if pl.paths, err = cleanAll(b.Paths, m.checkPerms); err != nil {
		return pl, err
	}
	if b.Mode != "" {
		if pl.mode, err = ParseMode(b.Mode); err != nil {
			return pl, err
		}
		pl.setMode = true
	}
	if pl.uid, err = LookupUser(b.Owner); err != nil {
		return pl, err
	}
	if pl.gid, err = LookupGroup(b.Group); err != nil {
		return pl, err
	}
	if pl.fix && (pl.uid < 0 || pl.gid < 0) {
		return pl, errors.New("fix needs an owner and a group")
	}
	if !pl.fix && !pl.setMode && pl.uid < 0 && pl.gid < 0 {
		return pl, errors.New("give a mode, an owner or a group")
	}
	return pl, nil
}

func describe(p string) string {
	e, err := Stat(p)
	if err != nil {
		return p
	}
	switch e.Type {
	case "dir":
		if l, err := List(p); err == nil {
			return fmt.Sprintf("%s (folder with %d items and everything inside them)", p, len(l))
		}
		return p + " (folder and everything in it)"
	case "link":
		return p + " (link to " + e.Target + ")"
	}
	return fmt.Sprintf("%s (%d bytes)", p, e.Size)
}

// AITools exposes the file manager to the assistant, with the same guards as
// the Files page. Reading a file asks first too: files hold passwords, and
// with Claude their contents leave the server.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name:        "files_list",
			Description: "List a folder on the server: names, types, sizes, owners, permissions and dates. Use it to find app data, config files, media or logs.",
			Schema: sch(map[string]any{
				"path":  prop("string", "Absolute folder path, e.g. /srv/appdata/jellyfin."),
				"match": prop("string", "Only names containing this text."),
			}, "path"),
			Run: func(_ context.Context, in json.RawMessage) (any, error) {
				var a struct{ Path, Match string }
				if err := dec(in, &a); err != nil {
					return nil, err
				}
				p, err := Clean(a.Path)
				if err != nil {
					return nil, err
				}
				es, err := List(p)
				if err != nil {
					return nil, err
				}
				var b strings.Builder
				n, total := 0, 0
				for _, e := range es {
					if !strings.Contains(strings.ToLower(e.Name), strings.ToLower(a.Match)) {
						continue
					}
					if total++; n >= toolListMax {
						continue
					}
					n++
					name := e.Name
					if e.Type == "dir" {
						name += "/"
					}
					if e.Target != "" {
						name += " -> " + e.Target
					}
					fmt.Fprintf(&b, "%s %s:%s %d %s %s\n", e.Mode, e.Owner, e.Group, e.Size, e.ModTime.Format("2006-01-02 15:04"), name)
				}
				if total == 0 {
					return "Nothing here matches.", nil
				}
				if total > n {
					fmt.Fprintf(&b, "(%d more; use match to narrow it down)\n", total-n)
				}
				return b.String(), nil
			},
		},
		{
			Name: "files_read",
			Description: "Read a text file, such as an app's config file or a log. The user approves each read. Returns up to 10 KB; " +
				"use offset to read on, or tail for the end of a log.",
			Schema: sch(map[string]any{
				"path":   prop("string", "Absolute file path."),
				"offset": prop("integer", "Byte to start at (default 0)."),
				"tail":   prop("boolean", "Read the end of the file instead of the start."),
			}, "path"),
			Confirm:   true,
			Sensitive: true,
			Preview: func(_ context.Context, in json.RawMessage) (string, error) {
				var a struct{ Path string }
				if err := dec(in, &a); err != nil {
					return "", err
				}
				p, err := Clean(a.Path)
				if err != nil {
					return "", err
				}
				if err := m.checkRead(p); err != nil {
					return "", err
				}
				if _, _, err := ReadText(p); err != nil {
					return "", err
				}
				return "Read " + describe(p) + " and show it to the AI model.", nil
			},
			Run: func(_ context.Context, in json.RawMessage) (any, error) {
				var a struct {
					Path   string
					Offset int
					Tail   bool
				}
				if err := dec(in, &a); err != nil {
					return nil, err
				}
				p, err := Clean(a.Path)
				if err != nil {
					return nil, err
				}
				if err := m.checkRead(p); err != nil {
					return nil, err
				}
				b, _, err := ReadText(p)
				if err != nil {
					return nil, err
				}
				start := min(max(a.Offset, 0), len(b))
				if a.Tail {
					start = max(0, len(b)-toolReadMax)
				}
				for start < len(b) && !utf8.RuneStart(b[start]) {
					start++
				}
				end := min(start+toolReadMax, len(b))
				for end < len(b) && !utf8.RuneStart(b[end]) {
					end--
				}
				if start == 0 && end == len(b) {
					return string(b), nil
				}
				return fmt.Sprintf("(bytes %d to %d of %d)\n%s", start, end, len(b), b[start:end]), nil
			},
		},
		{
			Name:        "files_edit",
			Description: "Change part of a text file by replacing one exact piece of text, for example a setting in an app's config file. Prefer this over files_write for existing files. Read the file first.",
			Schema: sch(map[string]any{
				"path": prop("string", "Absolute file path."),
				"old":  prop("string", "The exact text to replace. It must appear once in the file."),
				"new":  prop("string", "The text to put in its place."),
			}, "path", "old", "new"),
			Confirm: true,
			Preview: func(_ context.Context, in json.RawMessage) (string, error) {
				p, _, _, e, err := m.planEdit(in)
				if err != nil {
					return "", err
				}
				return "Edit " + p + "\n" + diffLines(e.Old, e.New), nil
			},
			Run: func(_ context.Context, in json.RawMessage) (any, error) {
				p, content, mod, _, err := m.planEdit(in)
				if err != nil {
					return nil, err
				}
				if err := WriteFile(p, bytes.NewReader(content), true, mod); err != nil {
					return nil, err
				}
				return "Saved " + p, nil
			},
		},
		{
			Name:        "files_write",
			Description: "Create a text file, or replace a whole one with overwrite. Missing folders are created. The file belongs to its folder's owner.",
			Schema: sch(map[string]any{
				"path":      prop("string", "Absolute file path."),
				"content":   prop("string", "The whole file."),
				"overwrite": prop("boolean", "Replace the file if it exists."),
			}, "path", "content"),
			Confirm: true,
			Preview: func(_ context.Context, in json.RawMessage) (string, error) {
				w, exists, err := m.planWrite(in)
				if err != nil {
					return "", err
				}
				verb := "Create "
				if exists {
					verb = "Replace everything in "
				}
				return verb + w.Path + " with:\n" + w.Content, nil
			},
			Run: func(_ context.Context, in json.RawMessage) (any, error) {
				w, _, err := m.planWrite(in)
				if err != nil {
					return nil, err
				}
				if err := WriteFile(w.Path, strings.NewReader(w.Content), w.Overwrite, time.Time{}); err != nil {
					return nil, err
				}
				return "Saved " + w.Path, nil
			},
		},
		{
			Name:        "files_mkdir",
			Description: "Create a folder. Its parent must exist.",
			Schema:      sch(map[string]any{"path": prop("string", "Absolute path of the new folder.")}, "path"),
			Confirm:     true,
			Run: func(_ context.Context, in json.RawMessage) (any, error) {
				var a struct{ Path string }
				if err := dec(in, &a); err != nil {
					return nil, err
				}
				p, err := Clean(a.Path)
				if err != nil {
					return nil, err
				}
				if err := ValidName(filepath.Base(p)); err != nil {
					return nil, err
				}
				if err := m.Guard.CheckWrite(p); err != nil {
					return nil, err
				}
				if err := Mkdir(p); err != nil {
					return nil, err
				}
				return "Created " + p, nil
			},
		},
		m.fromToTool("files_move", "Move or rename a file or folder. The destination must not exist yet.", "Move", true, Move),
		m.fromToTool("files_copy", "Copy a file or folder, for example to keep a config file before editing it. The destination must not exist yet.", "Copy", false, Copy),
		{
			Name:        "files_delete",
			Description: "Permanently delete files or folders. There is no trash. System folders, mount points and Procyon's own data are refused.",
			Schema: sch(map[string]any{
				"paths": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Absolute paths."},
			}, "paths"),
			Confirm: true,
			Preview: func(_ context.Context, in json.RawMessage) (string, error) {
				ps, err := m.planDelete(in)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				b.WriteString("Delete for good (there is no trash):")
				for _, p := range ps {
					b.WriteString("\n" + describe(p))
				}
				return b.String(), nil
			},
			Run: func(_ context.Context, in json.RawMessage) (any, error) {
				ps, err := m.planDelete(in)
				if err != nil {
					return nil, err
				}
				for i, p := range ps {
					if err := Remove(p); err != nil {
						return nil, fmt.Errorf("deleted %d of %d, then: %w", i, len(ps), err)
					}
				}
				return fmt.Sprintf("Deleted %s", strings.Join(ps, ", ")), nil
			},
		},
		{
			Name: "files_set_permissions",
			Description: "Change the owner, group or mode of files and folders. With fix, does what the Files page's Fix permissions does: " +
				"gives everything inside to owner:group with folders 775 and files 664, the usual cure for a container that can't write to its data.",
			Schema: sch(map[string]any{
				"paths":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Absolute paths."},
				"owner":     prop("string", "User name or id, e.g. 1000."),
				"group":     prop("string", "Group name or id, e.g. 1000."),
				"mode":      prop("string", "Octal mode, e.g. 755."),
				"recursive": prop("boolean", "Include everything inside folders."),
				"fix":       prop("boolean", "Reset everything inside to owner:group, 775 and 664."),
			}, "paths"),
			Confirm: true,
			Preview: func(_ context.Context, in json.RawMessage) (string, error) {
				pl, err := m.planPerms(in)
				if err != nil {
					return "", err
				}
				var what []string
				if pl.uid >= 0 {
					what = append(what, fmt.Sprintf("owner %d", pl.uid))
				}
				if pl.gid >= 0 {
					what = append(what, fmt.Sprintf("group %d", pl.gid))
				}
				if pl.fix {
					what = append(what, "folders 775, files 664, including everything inside")
				} else {
					if pl.setMode {
						what = append(what, fmt.Sprintf("mode %o", uint32(pl.mode)))
					}
					if pl.recursive {
						what = append(what, "including everything inside")
					}
				}
				return "Set " + strings.Join(what, ", ") + " on:\n" + strings.Join(pl.paths, "\n"), nil
			},
			Run: func(_ context.Context, in json.RawMessage) (any, error) {
				pl, err := m.planPerms(in)
				if err != nil {
					return nil, err
				}
				for _, p := range pl.paths {
					if pl.fix {
						err = FixPerms(p, pl.uid, pl.gid)
					} else {
						err = Perms(p, pl.mode, pl.setMode, pl.uid, pl.gid, pl.recursive)
					}
					if err != nil {
						return nil, err
					}
				}
				return "Permissions changed.", nil
			},
		},
	}
}

func (m *Module) fromToTool(name, desc, verb string, move bool, op func(context.Context, string, string) error) ai.Tool {
	return ai.Tool{
		Name: name, Description: desc, Confirm: true,
		Schema: sch(map[string]any{
			"from": prop("string", "Absolute path."),
			"to":   prop("string", "Absolute new path, including the name."),
		}, "from", "to"),
		Preview: func(_ context.Context, in json.RawMessage) (string, error) {
			p, err := m.planFromTo(in, move)
			if err != nil {
				return "", err
			}
			return verb + " " + describe(p.From) + "\nto " + p.To, nil
		},
		Run: func(ctx context.Context, in json.RawMessage) (any, error) {
			p, err := m.planFromTo(in, move)
			if err != nil {
				return nil, err
			}
			if err := op(ctx, p.From, p.To); err != nil {
				return nil, err
			}
			return "Done: " + p.To, nil
		},
	}
}

// diffLines shows a replacement as removed and added lines.
func diffLines(old, new string) string {
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimSuffix(old, "\n"), "\n") {
		b.WriteString("- " + l + "\n")
	}
	if new != "" {
		for _, l := range strings.Split(strings.TrimSuffix(new, "\n"), "\n") {
			b.WriteString("+ " + l + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
