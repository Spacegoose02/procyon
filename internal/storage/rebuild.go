package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Rebuilding a failed disk. The replacement takes over the failed disk's
// slot (disk2 stays disk2, so SnapRAID's d2 and every path stay the same),
// then a data disk is recomputed with `snapraid -d d2 fix`, and a parity
// disk with `snapraid sync -F`.
//
// PoolState.Rebuild is saved before anything changes and cleared only when
// the rebuild finishes. While it is set, no sync may run: a sync would record
// the files that aren't back yet as deleted, and the parity that can bring
// them back would be gone. See docs/STORAGE.md.

// RebuildState is a rebuild that hasn't finished.
type RebuildState struct {
	Disk    string    `json:"disk"` // disk2, parity1
	Role    string    `json:"role"`
	Started time.Time `json:"started"`
	// ReadOnly keeps new files, deletes and renames off the other data disks
	// meanwhile: their contents are what the lost files are computed from.
	ReadOnly bool `json:"readOnly"`
	// SetAside are folders holding files that were written to the empty mount
	// folder while the disk was missing.
	SetAside []string `json:"setAside,omitempty"`
	// Last is the last attempt that ended without finishing the job.
	Last *ParityRun `json:"last,omitempty"`
}

// pendingErr refuses pool changes while a rebuild is unfinished.
func (st PoolState) pendingErr() error {
	if st.Rebuild == nil {
		return nil
	}
	return fmt.Errorf("%s is being rebuilt; finish that first (Storage → Pool)", st.Rebuild.Disk)
}

// notMounted lists members whose folder has no disk mounted on it.
func (m *Module) notMounted(st PoolState) []Member {
	var out []Member
	for _, mb := range st.Members {
		if _, ok := m.mountedAt(m.memberPath(mb)); !ok {
			out = append(out, mb)
		}
	}
	return out
}

// syncBlocked says why parity must not be touched now. With a disk missing,
// a sync could give up the parity that would rebuild it, or write parity
// into an empty folder on the system disk.
func (m *Module) syncBlocked(st PoolState) error {
	if err := st.pendingErr(); err != nil {
		return err
	}
	if off := m.notMounted(st); len(off) > 0 {
		var names []string
		for _, mb := range off {
			names = append(names, mb.Name())
		}
		is := "isn't"
		if len(names) > 1 {
			is = "aren't"
		}
		return fmt.Errorf("%s %s mounted, so parity was left alone: it's what can rebuild a lost disk. Reconnect the disk, or rebuild it on the Pool tab", strings.Join(names, " and "), is)
	}
	return nil
}

func (m *Module) memberIndex(st PoolState, name string) (int, error) {
	i := slices.IndexFunc(st.Members, func(mb Member) bool { return mb.Name() == name })
	if i < 0 {
		return -1, fmt.Errorf("pool disk %q: %w", name, ErrNotFound)
	}
	return i, nil
}

// StartRebuild puts partition in the place of pool disk name and rebuilds
// its contents from parity in the background. The old disk, if it is still
// connected, is unmounted and otherwise left alone.
func (m *Module) StartRebuild(ctx context.Context, name, partition string, readOnly bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadPool()
	if err != nil {
		return err
	}
	i, err := m.memberIndex(st, name)
	if err != nil {
		return err
	}
	old := st.Members[i]
	p, err := m.checkReplacement(ctx, st, old, partition)
	if err != nil {
		return err
	}
	if !m.claimJob("rebuild", false) {
		return errors.New("a parity or mover job is running; wait for it to finish")
	}
	started := false
	defer func() {
		if !started {
			m.releaseJob()
		}
	}()
	if err := m.checkEmpty(ctx, p); err != nil {
		return err
	}
	if len(p.Mounts) == 1 {
		if _, err := m.run(ctx, "", "umount", p.Mounts[0]); err != nil {
			return fmt.Errorf("unmounting %s: %w", p.Mounts[0], err)
		}
		_ = m.setFstab(p.Mounts[0], "")
		_ = os.Remove(p.Mounts[0])
	}

	next := st
	next.Members = slices.Clone(st.Members)
	next.Members[i] = Member{UUID: p.UUID, Role: old.Role, Index: old.Index, Label: p.Label, Size: p.Size}
	next.Rebuild = &RebuildState{Disk: name, Role: old.Role, Started: m.now(), ReadOnly: readOnly && old.Role == "data"}
	if st.Rebuild != nil {
		next.Rebuild.SetAside = st.Rebuild.SetAside
	}
	if err := m.savePool(next); err != nil {
		return err
	}
	target := m.memberPath(old)
	_, wasMounted := m.mountedAt(target)
	if err := m.placeRebuildDisk(ctx, &next); err != nil {
		// Put things back the way they were.
		_ = m.savePool(st)
		_ = m.setFstab(target, old.UUID)
		if _, mounted := m.mountedAt(target); wasMounted && !mounted {
			_, _ = m.run(ctx, "", "mount", target)
		}
		_ = m.applyPool(ctx, st)
		return err
	}
	started = true
	m.launchRebuild(next)
	return nil
}

// ResumeRebuild continues a rebuild that failed or was cut short by a
// restart. SnapRAID checks what is already there and only redoes the rest.
func (m *Module) ResumeRebuild(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadPool()
	if err != nil {
		return err
	}
	if st.Rebuild == nil {
		return errors.New("there is no unfinished rebuild")
	}
	if !m.has("snapraid") {
		return errNoSnapraid
	}
	i, err := m.memberIndex(st, st.Rebuild.Disk)
	if err != nil {
		return err
	}
	if err := m.checkSurvivors(st, st.Members[i]); err != nil {
		return err
	}
	if !m.claimJob("rebuild", false) {
		return errors.New("a parity or mover job is already running")
	}
	if err := m.placeRebuildDisk(ctx, &st); err != nil {
		m.releaseJob()
		return err
	}
	m.launchRebuild(st)
	return nil
}

// AcceptRebuild ends a rebuild that couldn't recover everything and puts the
// disk in the pool with what it has. The next sync then gives up the rest.
func (m *Module) AcceptRebuild(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadPool()
	if err != nil {
		return err
	}
	switch {
	case st.Rebuild == nil:
		return errors.New("there is no unfinished rebuild")
	case m.currentJob() != nil:
		return errors.New("the rebuild is still running")
	case st.Rebuild.Role != "data":
		return errors.New("a parity disk has nothing to keep; resume the rebuild, or remove the disk")
	case st.Rebuild.Last == nil || st.Rebuild.Last.Lost == 0:
		return errors.New("the rebuild didn't get to the end, so more files can still come back; resume it first")
	}
	i, err := m.memberIndex(st, st.Rebuild.Disk)
	if err != nil {
		return err
	}
	if _, ok := m.mountedAt(m.memberPath(st.Members[i])); !ok {
		return fmt.Errorf("%s isn't mounted; resume the rebuild first", st.Rebuild.Disk)
	}
	st.Rebuild = nil
	if err := m.savePool(st); err != nil {
		return err
	}
	return m.applyPool(ctx, st)
}

var errNoSnapraid = errors.New("SnapRAID isn't installed. Install it from the Pool tab, or: sudo apt install snapraid")

// checkReplacement makes sure a rebuild of old onto partition can work.
func (m *Module) checkReplacement(ctx context.Context, st PoolState, old Member, partition string) (Partition, error) {
	var none Partition
	if !m.has("snapraid") {
		return none, errNoSnapraid
	}
	if len(st.members("parity")) == 0 {
		return none, errors.New("the pool has no parity disk, so there is nothing to rebuild from")
	}
	if st.Rebuild != nil && st.Rebuild.Disk != old.Name() {
		return none, st.pendingErr()
	}
	if _, err := os.Stat(m.contentFile()); err != nil {
		return none, errors.New("parity was never synced, so there is nothing to rebuild from")
	}
	if err := m.checkSurvivors(st, old); err != nil {
		return none, err
	}
	if !reDevName.MatchString(partition) {
		return none, fmt.Errorf("partition %q: %w", partition, ErrNotFound)
	}
	disks, err := m.lsblk(ctx)
	if err != nil {
		return none, err
	}
	p, d, ok := findPartition(disks, partition)
	if !ok {
		return none, fmt.Errorf("partition %q: %w", partition, ErrNotFound)
	}
	if d.System {
		return none, errors.New("that partition is on the system disk; use a separate disk")
	}
	if err := m.candidateErr(p); err != nil {
		return none, err
	}
	if role := m.poolRoles()[p.UUID]; role != "" {
		return none, fmt.Errorf("%s is already in the pool as %s", p.Name, role)
	}
	if old.Role == "parity" {
		for _, dm := range st.members("data") {
			if dm.Size > p.Size {
				return none, fmt.Errorf("a parity disk must be at least as big as the biggest data disk (%s is bigger)", dm.Name())
			}
		}
		if st.UseSystem && m.systemSize() > p.Size {
			return none, errors.New("a parity disk must be at least as big as the system disk while the system disk is in the pool")
		}
		return p, nil
	}
	// Disks sold as the same size differ a little between brands.
	if p.Size < old.Size-old.Size/100 {
		return none, fmt.Errorf("%s is smaller than %s was; use a disk at least as big", p.Name, old.Name())
	}
	for _, pm := range st.members("parity") {
		if p.Size > pm.Size {
			return none, fmt.Errorf("%s is bigger than parity disk %s, so parity couldn't protect it", p.Name, pm.Name())
		}
	}
	return p, nil
}

// checkSurvivors makes sure enough of the other disks are there.
func (m *Module) checkSurvivors(st PoolState, failed Member) error {
	var off []string
	for _, mb := range m.notMounted(st) {
		if mb.Role != failed.Role || mb.Index != failed.Index {
			off = append(off, mb.Name())
		}
	}
	parity := len(st.members("parity"))
	switch {
	case len(off) == 0:
		return nil
	case failed.Role == "parity":
		return fmt.Errorf("%s isn't mounted. Parity is computed from every data disk, so reconnect or rebuild that first", strings.Join(off, " and "))
	case len(off)+1 > parity:
		return fmt.Errorf("%s isn't mounted either. %d parity disk%s can rebuild %d missing disk%s at a time, so reconnect it first",
			strings.Join(off, " and "), parity, plural(parity), parity, plural(parity))
	}
	return nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// checkEmpty refuses a replacement disk that has files on it.
func (m *Module) checkEmpty(ctx context.Context, p Partition) error {
	dir := ""
	if len(p.Mounts) == 1 {
		dir = p.Mounts[0]
	} else {
		tmp, err := os.MkdirTemp(m.Dir, "rebuild-check-")
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		if _, err := m.run(ctx, "", "mount", "-o", "ro", p.Path, tmp); err != nil {
			return err
		}
		defer func() { _, _ = m.run(context.WithoutCancel(ctx), "", "umount", tmp) }()
		dir = tmp
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() != "lost+found" }) {
		return fmt.Errorf("%s isn't empty. The replacement must be empty: format it on the Disks tab first", p.Name)
	}
	return nil
}

// placeRebuildDisk takes the disk being rebuilt out of the mergerfs pool and
// mounts the replacement in its place. It can be repeated: a step that is
// already done is skipped.
func (m *Module) placeRebuildDisk(ctx context.Context, st *PoolState) error {
	i, err := m.memberIndex(*st, st.Rebuild.Disk)
	if err != nil {
		return err
	}
	mb := st.Members[i]
	target := m.memberPath(mb)
	disks, err := m.lsblk(ctx)
	if err != nil {
		return err
	}
	var part *Partition
	oldPresent := false
	for _, d := range disks {
		for _, p := range d.Partitions {
			if p.UUID == mb.UUID {
				part = &p
			} else if slices.Contains(p.Mounts, target) {
				oldPresent = true
			}
		}
	}
	if part == nil {
		return fmt.Errorf("the replacement for %s isn't connected", mb.Name())
	}
	if err := m.applyPool(ctx, *st); err != nil {
		return err
	}
	if slices.Contains(part.Mounts, target) {
		return m.setFstab(target, mb.UUID)
	}
	if _, mounted := m.mountedAt(target); mounted {
		if _, err := m.run(ctx, "", "umount", target); err != nil {
			if oldPresent {
				return fmt.Errorf("the old %s is still in use at %s. Stop the apps and shares using it, then try again", mb.Name(), target)
			}
			// The disk is gone, but programs still hold files that were on it.
			if _, err := m.run(ctx, "", "umount", "-l", target); err != nil {
				return fmt.Errorf("unmounting the old %s: %w", mb.Name(), err)
			}
		}
	}
	// With the disk missing, mergerfs may have written new files into the
	// empty mount folder on the system disk. Mounting over them would hide
	// them, so keep them next to it.
	if entries, _ := os.ReadDir(target); len(entries) > 0 {
		aside := target + ".before-rebuild"
		for n := 2; ; n++ {
			if _, err := os.Lstat(aside); errors.Is(err, os.ErrNotExist) {
				break
			}
			aside = fmt.Sprintf("%s.before-rebuild-%d", target, n)
		}
		if err := os.Rename(target, aside); err != nil {
			return fmt.Errorf("keeping the files found in %s: %w", target, err)
		}
		r := *st.Rebuild
		r.SetAside = append(slices.Clone(r.SetAside), aside)
		st.Rebuild = &r
		if err := m.savePool(*st); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	if _, err := m.run(ctx, "", "mount", part.Path, target); err != nil {
		return err
	}
	return m.setFstab(target, mb.UUID)
}

func (m *Module) releaseJob() {
	m.jmu.Lock()
	m.job = nil
	m.jmu.Unlock()
}

func (m *Module) launchRebuild(st PoolState) {
	m.jmu.Lock()
	if m.job != nil {
		m.job.Disk = st.Rebuild.Disk
	}
	m.jmu.Unlock()
	go m.runRebuild(context.Background(), st)
}

// runRebuild runs a claimed rebuild to the end and records it.
func (m *Module) runRebuild(ctx context.Context, st PoolState) {
	ctx, cancel := context.WithTimeout(ctx, 21*24*time.Hour) // big disks take days
	defer cancel()
	r := *st.Rebuild
	run := ParityRun{Kind: "rebuild", Disk: r.Disk, Started: m.now()}
	var mb Member
	if i, err := m.memberIndex(st, r.Disk); err == nil {
		mb = st.Members[i]
	}

	var args []string
	if r.Role == "parity" {
		// A full sync recomputes every parity block, whatever is on the disk.
		args = []string{"sync", "-F"}
		if st.ForceEmpty {
			args = append(args, "-E")
		}
	} else {
		args = []string{"-d", fmt.Sprintf("d%d", mb.Index), "fix"}
		if len(m.notMounted(st)) > 0 {
			// Another disk is missing too (two parity disks): its empty folder
			// is on the system disk, which SnapRAID refuses without -D.
			args = append([]string{"-D"}, args...)
		}
	}
	log := &fixLog{progress: func(pct int, eta string) {
		m.jmu.Lock()
		if m.job != nil {
			m.job.Percent, m.job.ETA = pct, eta
		}
		m.jmu.Unlock()
	}}
	err := m.stream(ctx, log, "snapraid", args...)

	var notes []string
	if r.Role == "data" {
		var siblings []string
		for _, d := range st.members("data") {
			if d.Index != mb.Index {
				siblings = append(siblings, m.memberPath(d))
			}
		}
		if st.UseSystem {
			siblings = append(siblings, m.systemPath())
		}
		if st.Cache != nil {
			siblings = append(siblings, m.cachePath())
		}
		rep, oerr := restoreOwners(m.memberPath(mb), m.ownersFile(mb.Index), siblings)
		if rep.Guessed > 0 {
			notes = append(notes, fmt.Sprintf("%d had no recorded owner and got their folder's.", rep.Guessed))
		}
		if rep.Unknown > 0 {
			notes = append(notes, fmt.Sprintf("%d had no recorded owner and belong to root now, so apps may not be able to read them.", rep.Unknown))
		}
		if oerr != nil {
			notes = append(notes, "Some file owners couldn't be restored: "+strings.ReplaceAll(oerr.Error(), "\n", "; "))
		}
	} else if err == nil {
		if oerr := m.saveOwners(st); oerr != nil {
			notes = append(notes, "File owners couldn't be recorded: "+oerr.Error())
		}
	}
	if len(r.SetAside) > 0 {
		notes = append(notes, "Files written while the disk was missing are in "+strings.Join(r.SetAside, ", ")+".")
	}

	run.Lost = log.lost
	run.Output = log.output()
	run.OK = err == nil && log.lost == 0
	switch {
	case run.OK && r.Role == "parity":
		run.Summary = r.Disk + " is rebuilt and parity is up to date."
	case run.OK:
		run.Summary = fmt.Sprintf("%s is back in the pool with %d files and folders recovered.", r.Disk, log.recovered)
	case log.lost > 0:
		run.Summary = fmt.Sprintf("%d files and folders were recovered, but %d couldn't be.", log.recovered, log.lost)
	default:
		run.Summary = strings.TrimSpace(err.Error())
	}
	run.Summary = strings.Join(append([]string{run.Summary}, notes...), " ")
	m.recordRebuild(run)
}

// recordRebuild saves the result and, when it worked, puts the disk back in
// the pool.
func (m *Module) recordRebuild(run ParityRun) {
	m.mu.Lock()
	t := m.now()
	run.Finished = &t
	if st, err := m.loadPool(); err == nil {
		parity := st.Rebuild != nil && st.Rebuild.Role == "parity"
		if run.OK {
			st.Rebuild = nil
			if parity {
				sync := run
				sync.Kind = "sync"
				st.LastSync, st.SyncedAt, st.ForceEmpty, st.ForceFull = &sync, &t, false, false
			}
			// The disk is complete whatever happens next, so save that first.
			err = m.savePool(st)
			if err == nil {
				err = m.applyPool(context.Background(), st)
			}
			if err != nil {
				run.Summary += " Updating the running pool failed (" + err.Error() + "); restarting the server applies it."
			}
		} else if st.Rebuild != nil {
			st.Rebuild.Last = &run
		}
		st.LastRebuild = &run
		_ = m.savePool(st)
	}
	m.mu.Unlock()
	m.releaseJob()
	m.logRun(run)
}

// fixLog follows SnapRAID's output as it runs. A rebuild prints a line per
// file (and one per block to stderr), so only the useful part is kept.
type fixLog struct {
	mu        sync.Mutex
	recovered int
	lost      int
	lostNames []string // the first ones
	lines     []string // the last ones
	progress  func(pct int, eta string)
}

const (
	maxLostNames = 200
	maxLogLines  = 60
)

// 42%, 1234567 MB, 180 MB/s, 700 stripe/s, CPU 5%, 3:12 ETA
var (
	reProgress = regexp.MustCompile(`^\s*(\d{1,3})%, \d+ MB`)
	reETA      = regexp.MustCompile(`(\d+:\d\d) ETA`)
)

// fixNoise matches what SnapRAID prints for each file that isn't there yet,
// which on a new disk is all of them.
func fixNoise(s string) bool {
	return strings.HasPrefix(s, "Reading data from missing file") || strings.HasPrefix(s, "Missing file") ||
		strings.HasSuffix(s, "No such file or directory.") && (strings.HasPrefix(s, "Error stat") || strings.HasPrefix(s, "Error reading symlink"))
}

func (l *fixLog) line(s string) {
	s = strings.TrimSpace(s)
	l.mu.Lock()
	defer l.mu.Unlock()
	if mm := reProgress.FindStringSubmatch(s); mm != nil {
		pct, _ := strconv.Atoi(mm[1])
		eta := ""
		if e := reETA.FindStringSubmatch(s); e != nil {
			eta = e[1]
		}
		if l.progress != nil {
			l.progress(min(pct, 100), eta)
		}
		return
	}
	switch {
	case s == "", fixNoise(s):
		return
	case strings.HasPrefix(s, "recovered "):
		l.recovered++
		return
	case strings.HasPrefix(s, "unrecoverable "):
		l.lost++
		if len(l.lostNames) < maxLostNames {
			l.lostNames = append(l.lostNames, strings.TrimPrefix(s, "unrecoverable "))
		}
		return
	}
	l.lines = append(l.lines, s)
	if len(l.lines) > maxLogLines {
		l.lines = l.lines[1:]
	}
}

func (l *fixLog) output() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var b strings.Builder
	if l.lost > 0 {
		b.WriteString("Couldn't be recovered:\n")
		for _, n := range l.lostNames {
			b.WriteString("  " + n + "\n")
		}
		if l.lost > len(l.lostNames) {
			fmt.Fprintf(&b, "  and %d more\n", l.lost-len(l.lostNames))
		}
		b.WriteString("\n")
	}
	b.WriteString(strings.Join(l.lines, "\n"))
	return b.String()
}

// lineWriter calls fn for each line; SnapRAID ends progress with \r.
type lineWriter struct {
	buf []byte
	fn  func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	for _, c := range p {
		if c == '\n' || c == '\r' {
			w.fn(string(w.buf))
			w.buf = w.buf[:0]
		} else if len(w.buf) < 8192 {
			w.buf = append(w.buf, c)
		}
	}
	return len(p), nil
}

// stream runs a command and feeds its output to log line by line.
func (m *Module) stream(ctx context.Context, log *fixLog, name string, args ...string) error {
	stdout, stderr := &lineWriter{fn: log.line}, &lineWriter{}
	last := ""
	stderr.fn = func(s string) {
		if t := strings.TrimSpace(s); t != "" && !fixNoise(t) {
			last = t
		}
		log.line(s)
	}
	var err error
	if m.Run != nil {
		var out []byte
		out, err = m.Run(ctx, "", name, args...)
		_, _ = stdout.Write(out)
	} else {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Stdout, cmd.Stderr = stdout, stderr
		err = cmd.Run()
	}
	stdout.fn(string(stdout.buf))
	stderr.fn(string(stderr.buf))
	if err != nil && ctx.Err() == nil && last != "" {
		return fmt.Errorf("%s: %s", name, last)
	}
	return err
}
