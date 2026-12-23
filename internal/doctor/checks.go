package doctor

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Thresholds.
const (
	diskWarnPct   = 85.0
	diskFailPct   = 95.0
	memWarnPct    = 90.0
	memFailPct    = 97.0
	paritySyncAge = 8 * 24 * time.Hour
	certWarnAge   = 14 * 24 * time.Hour
	hddWarnTemp   = 50
	hddFailTemp   = 60
	ssdWarnTemp   = 70
)

// Hosts the network checks use. Docker images come from these.
var (
	dnsHosts    = []string{"github.com", "ghcr.io", "registry-1.docker.io"}
	internetURL = "https://ghcr.io/v2/"
)

func human(n uint64) string {
	f := float64(n)
	u := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for f >= 1024 && i < len(u)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", f)
	}
	return fmt.Sprintf("%.1f %s", f, u[i])
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

// ---------- Docker ----------

func (m *Module) checkDocker(ctx context.Context) []Result {
	if m.Docker == nil {
		return nil
	}
	r := Result{ID: "docker", Group: "Docker", Title: "Docker", Link: "#/logs"}
	if err := m.Docker(); err != nil {
		r.Status, r.Summary, r.Details = Fail, "Docker isn't running, so no app can start.", []string{err.Error()}
		r.Fix = &Fix{Action: "docker_restart", Label: "Restart Docker", Confirm: "Restart the Docker service? Running apps restart with it."}
		return []Result{r}
	}
	r.Status, r.Summary = OK, "Docker is running."
	return []Result{r}
}

// ---------- Apps ----------

var exitedRe = regexp.MustCompile(`Exited \((\d+)\)`)

// stoppedByUser reports whether a docker status text looks like a clean stop:
// exit code 0, or 137/143 (SIGKILL/SIGTERM from docker stop).
func stoppedByUser(status string) bool {
	mm := exitedRe.FindStringSubmatch(status)
	if mm == nil {
		return false
	}
	return mm[1] == "0" || mm[1] == "137" || mm[1] == "143"
}

func (m *Module) checkApps(ctx context.Context) []Result {
	if m.Apps == nil {
		return nil
	}
	if m.Docker != nil && m.Docker() != nil {
		return []Result{{ID: "apps", Group: "Apps", Title: "Apps", Status: Skip, Summary: "Skipped: Docker isn't running."}}
	}
	list, err := m.Apps(ctx)
	if err != nil {
		return []Result{{ID: "apps", Group: "Apps", Title: "Apps", Status: Skip, Summary: "Couldn't list apps.", Details: []string{err.Error()}}}
	}
	var res []Result
	running := 0
	for _, a := range list {
		r := Result{ID: "app:" + a.Name, Group: "Apps", Title: a.Name, Link: "#/"}
		if a.Status != "" {
			r.Details = []string{"Docker says: " + a.Status}
		}
		start := &Fix{Action: "app_start", Target: a.Name, Label: "Start " + a.Name, Confirm: "Start " + a.Name + "?"}
		switch a.State {
		case "running":
			running++
			continue
		case "restarting":
			r.Status, r.Summary = Fail, a.Name+" keeps crashing and restarting."
		case "partial":
			if len(a.Restarting) > 0 {
				r.Status, r.Summary = Fail, a.Name+": "+strings.Join(a.Restarting, ", ")+" keeps crashing and restarting."
			} else {
				r.Status, r.Summary, r.Fix = Warn, "Some of "+a.Name+"'s containers are stopped.", start
			}
		case "missing":
			r.Status, r.Summary, r.Fix = Warn, a.Name+" has no container. Starting it creates one.", start
		case "dead":
			r.Status, r.Summary, r.Fix = Fail, a.Name+"'s container is dead.", start
		case "exited", "created":
			if stoppedByUser(a.Status) || a.State == "created" {
				r.Status, r.Summary, r.Fix = Info, a.Name+" is stopped.", start
			} else {
				r.Status, r.Summary, r.Fix = Fail, a.Name+" stopped with an error.", start
			}
		case "paused":
			r.Status, r.Summary = Info, a.Name+" is paused."
		default:
			r.Status, r.Summary = Warn, fmt.Sprintf("%s is %s.", a.Name, a.State)
		}
		res = append(res, r)
	}
	if len(res) == 0 {
		s := "No apps installed yet."
		if len(list) > 0 {
			s = "All " + plural(len(list), "app is", "apps are") + " running."
			if len(list) == 1 {
				s = "The one app is running."
			}
		}
		return []Result{{ID: "apps", Group: "Apps", Title: "Apps", Status: OK, Summary: s, Link: "#/"}}
	}
	return res
}

// ---------- Ports ----------

func (m *Module) checkPorts(ctx context.Context) []Result {
	var res []Result
	if m.Listeners != nil {
		for _, l := range m.Listeners() {
			if !l.OK {
				res = append(res, Result{ID: "listener:" + l.Addr, Group: "Network", Title: "Procyon port " + l.Addr, Status: Fail,
					Summary: "Procyon can't listen on " + l.Addr + ".", Details: nonEmpty(l.Error), Link: "#/proxy"})
			}
		}
	}
	if m.Apps != nil && (m.Docker == nil || m.Docker() == nil) {
		list, err := m.Apps(ctx)
		if err == nil {
			type key struct {
				port  int
				proto string
			}
			users := map[key][]string{}
			for _, a := range list {
				if a.IsStack() || a.Network == "host" {
					continue
				}
				seen := map[key]bool{}
				for _, p := range a.Ports {
					k := key{p.Host, p.Protocol}
					if k.proto == "" {
						k.proto = "tcp"
					}
					if p.Host <= 0 || seen[k] {
						continue
					}
					seen[k] = true
					users[k] = append(users[k], a.Name)
				}
			}
			var keys []key
			for k := range users {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool { return keys[i].port < keys[j].port })
			for _, k := range keys {
				if names := users[k]; len(names) > 1 {
					res = append(res, Result{ID: fmt.Sprintf("port:%d/%s", k.port, k.proto), Group: "Network", Title: fmt.Sprintf("Port %d/%s", k.port, k.proto),
						Status: Fail, Summary: fmt.Sprintf("Port %d is set for %s. Only one can use it at a time.", k.port, strings.Join(names, " and ")),
						Details: []string{"Edit one of the apps and pick another host port."}, Link: "#/"})
				}
			}
			// A stopped app whose host port is already taken can't start.
			if m.ListenPorts != nil {
				if listening, err := m.ListenPorts(); err == nil {
					for _, a := range list {
						if a.State == "running" || a.IsStack() || a.Network == "host" {
							continue
						}
						for _, p := range a.Ports {
							if (p.Protocol == "" || p.Protocol == "tcp") && listening[p.Host] && len(users[key{p.Host, "tcp"}]) < 2 {
								res = append(res, Result{ID: fmt.Sprintf("port-taken:%s:%d", a.Name, p.Host), Group: "Network", Title: fmt.Sprintf("Port %d", p.Host),
									Status: Fail, Summary: fmt.Sprintf("Another program is using port %d, so %s can't start.", p.Host, a.Name),
									Details: []string{"Stop the other program, or edit " + a.Name + " to use another host port."}, Link: "#/"})
							}
						}
					}
				}
			}
		}
	}
	if len(res) == 0 && (m.Listeners != nil || m.Apps != nil) {
		return []Result{{ID: "ports", Group: "Network", Title: "Ports", Status: OK, Summary: "No port conflicts."}}
	}
	return res
}

func nonEmpty(s ...string) []string {
	var res []string
	for _, x := range s {
		if x != "" {
			res = append(res, x)
		}
	}
	return res
}

// ---------- Storage ----------

func (m *Module) checkDiskSpace(ctx context.Context) []Result {
	if m.Filesystems == nil {
		return nil
	}
	fss := m.Filesystems()
	if len(fss) == 0 {
		return []Result{{ID: "disk-space", Group: "Storage", Title: "Disk space", Status: Skip, Summary: "No disk usage yet. Monitoring reads it a few seconds after Procyon starts."}}
	}
	dockerRoot := ""
	if m.DockerRoot != nil {
		dockerRoot = m.DockerRoot(ctx)
	}
	// The filesystem holding Docker's images: the longest mount path that
	// contains the Docker root.
	dockerFS := ""
	for _, f := range fss {
		if dockerRoot != "" && within(dockerRoot, f.Path) && len(f.Path) > len(dockerFS) {
			dockerFS = f.Path
		}
	}
	var res []Result
	for _, f := range fss {
		if f.Used+f.Avail == 0 {
			continue
		}
		pct := float64(f.Used) * 100 / float64(f.Used+f.Avail)
		if pct < diskWarnPct {
			continue
		}
		r := Result{ID: "disk-space:" + f.Path, Group: "Storage", Title: "Disk space on " + f.Path, Status: Warn, Link: "#/files",
			Summary: fmt.Sprintf("%s is %.0f%% full: %s free of %s.", f.Path, pct, human(f.Avail), human(f.Total))}
		if pct >= diskFailPct {
			r.Status = Fail
			r.Details = append(r.Details, "Apps and databases can break when a disk fills up.")
		}
		if f.Path == dockerFS {
			r.Details = append(r.Details, "Docker keeps its images here ("+dockerRoot+").")
			r.Fix = &Fix{Action: "docker_prune", Label: "Remove unused image layers",
				Confirm: "Remove Docker image layers that no image uses any more (docker image prune)? Apps and their data are not touched."}
		}
		res = append(res, r)
	}
	if len(res) == 0 {
		return []Result{{ID: "disk-space", Group: "Storage", Title: "Disk space", Status: OK,
			Summary: fmt.Sprintf("Every filesystem has room (%s checked).", plural(len(fss), "filesystem", "filesystems")), Link: "#/monitor"}}
	}
	return res
}

func within(p, dir string) bool {
	return p == dir || dir == "/" || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func (m *Module) checkSmart(ctx context.Context) []Result {
	if m.Disks == nil {
		return nil
	}
	disks, err := m.Disks(ctx)
	if err != nil {
		return []Result{{ID: "smart", Group: "Storage", Title: "Disk health", Status: Skip, Summary: "Couldn't list disks.", Details: []string{err.Error()}, Link: "#/storage"}}
	}
	var res []Result
	unknown := 0
	for _, d := range disks {
		name := d.Name
		if d.Model != "" {
			name += " (" + d.Model + ")"
		}
		r := Result{ID: "smart:" + d.Name, Group: "Storage", Title: "Disk " + name, Link: "#/storage", Details: append([]string{}, d.Warnings...)}
		switch d.Status {
		case "failing":
			r.Status, r.Summary = Fail, "S.M.A.R.T. says "+d.Name+" is failing. Back up what's on it and plan to replace it."
		case "warning":
			r.Status, r.Summary = Warn, "S.M.A.R.T. reports problems on "+d.Name+"."
		case "unknown", "":
			unknown++
		}
		if d.Temp > 0 {
			hot, veryHot := hddWarnTemp, hddFailTemp
			if d.Kind == "ssd" || d.Kind == "nvme" {
				hot, veryHot = ssdWarnTemp, ssdWarnTemp+10
			}
			if d.Temp >= hot {
				r.Details = append(r.Details, fmt.Sprintf("Temperature %d°C. Check the fans and airflow.", d.Temp))
				st := Warn
				if d.Temp >= veryHot {
					st = Fail
				}
				if severity[st] > severity[r.Status] {
					r.Status = st
					r.Summary = fmt.Sprintf("%s is running hot (%d°C).", d.Name, d.Temp)
				}
			}
		}
		if r.Status != "" {
			res = append(res, r)
		}
	}
	if len(res) == 0 && unknown == len(disks) {
		return []Result{{ID: "smart", Group: "Storage", Title: "Disk health", Status: Info, Link: "#/storage",
			Summary: "No disk reports S.M.A.R.T. health, so Procyon can't warn before one fails.",
			Details: []string{"Install smartmontools (apt install smartmontools). Virtual disks and some USB enclosures never report it."}}}
	}
	if len(res) == 0 {
		s := fmt.Sprintf("%s report healthy.", plural(len(disks)-unknown, "disk", "disks"))
		if len(disks)-unknown == 1 {
			s = "1 disk reports healthy."
		}
		if unknown > 0 {
			s += fmt.Sprintf(" %d can't report S.M.A.R.T. (spun down, USB, or smartctl missing).", unknown)
		}
		return []Result{{ID: "smart", Group: "Storage", Title: "Disk health", Status: OK, Summary: s, Link: "#/storage"}}
	}
	return res
}

func (m *Module) checkPool(ctx context.Context) []Result {
	if m.Pool == nil {
		return nil
	}
	p, err := m.Pool(ctx)
	if err != nil {
		return []Result{{ID: "pool", Group: "Storage", Title: "Storage pool", Status: Skip, Summary: "Couldn't read the pool.", Details: []string{err.Error()}, Link: "#/storage"}}
	}
	if p == nil || !p.Configured {
		return nil
	}
	var res []Result
	if !p.Mounted {
		res = append(res, Result{ID: "pool", Group: "Storage", Title: "Storage pool", Status: Fail, Link: "#/storage",
			Summary: "The pool isn't mounted at " + p.Path + ". Apps and shares that use it see an empty folder.",
			Details: []string{"Open Storage → Pool to see which disk is missing."}})
	} else {
		res = append(res, Result{ID: "pool", Group: "Storage", Title: "Storage pool", Status: OK, Summary: "The pool is mounted at " + p.Path + ".", Link: "#/storage"})
	}
	if len(p.Missing) > 0 {
		names := strings.Join(p.Missing, " and ")
		r := Result{ID: "pool-disks", Group: "Storage", Title: "Pool disks", Status: Fail, Link: "#/storage/pool",
			Summary: names + " can't be used: not connected or not mounted.",
			Details: []string{"Check the cables and restart the server first."}}
		if p.Parity {
			r.Details = append(r.Details, "If the disk is dead, connect a new one, format it and press Rebuild under Storage → Pool. Parity syncs wait until then.")
		} else {
			r.Details = append(r.Details, "The pool has no parity disk, so a dead disk can't be rebuilt. Restore its files from a backup.")
		}
		res = append(res, r)
	}
	if p.Rebuild != "" && !p.Running {
		res = append(res, Result{ID: "pool-rebuild", Group: "Storage", Title: "Disk rebuild", Status: Fail, Link: "#/storage/pool",
			Summary: "The rebuild of " + p.Rebuild + " isn't finished, so it isn't in the pool and parity syncs wait.",
			Details: append(nonEmpty(p.RebuildNote), "Press Resume under Storage → Pool.")})
	}
	if !p.Parity {
		return res
	}
	r := Result{ID: "parity", Group: "Storage", Title: "Parity", Link: "#/storage"}
	sync := &Fix{Action: "parity_sync", Label: "Sync parity now", Confirm: "Start a parity sync now? It reads every data disk and can take hours."}
	now := m.now()
	switch {
	case p.Running:
		r.Status, r.Summary = OK, "A parity job is running."
	case p.Rebuild != "" || len(p.Missing) > 0:
		r.Status, r.Summary = Warn, "Parity syncs wait until every pool disk is back."
	case p.LastSync == nil:
		r.Status, r.Summary, r.Fix = Warn, "Parity has never been synced, so a failed disk can't be rebuilt yet.", sync
	case !p.LastSync.OK:
		r.Status, r.Summary, r.Fix = Fail, "The last parity sync failed ("+ago(now, p.LastSync.Time)+").", sync
		r.Details = nonEmpty(p.LastSync.Summary)
	case now.Sub(p.LastSync.Time) > paritySyncAge:
		r.Status, r.Summary, r.Fix = Warn, "Parity was last synced "+ago(now, p.LastSync.Time)+". Files changed since then aren't protected.", sync
	default:
		r.Status, r.Summary = OK, "Parity was synced "+ago(now, p.LastSync.Time)+"."
	}
	return append(res, r)
}

// ---------- Backups ----------

func (m *Module) checkBackups(ctx context.Context) []Result {
	if m.Backups == nil {
		return nil
	}
	b, err := m.Backups(ctx)
	if err != nil {
		return []Result{{ID: "backups", Group: "Backups", Title: "Backups", Status: Skip, Summary: "Couldn't read backups.", Details: []string{err.Error()}, Link: "#/backups"}}
	}
	if len(b.Jobs) == 0 {
		return []Result{{ID: "backups", Group: "Backups", Title: "Backups", Status: Warn, Link: "#/backups",
			Summary: "No backups are set up. A failed disk or a bad update could lose your app data.",
			Details: []string{"Open Backups to back up app data to another disk, a NAS or the cloud."}}}
	}
	var res []Result
	if !b.Restic {
		res = append(res, Result{ID: "backups-restic", Group: "Backups", Title: "restic", Status: Fail, Link: "#/backups",
			Summary: "restic isn't installed, so backups can't run.", Details: []string{"Re-run the Procyon installer, or: apt install restic"}})
	}
	now := m.now()
	for _, j := range b.Jobs {
		r := Result{ID: "backup:" + j.ID, Group: "Backups", Title: "Backup " + j.Name, Link: "#/backups"}
		run := &Fix{Action: "backup_run", Target: j.ID, Label: "Run backup now", Confirm: "Run the backup " + j.Name + " now?"}
		switch {
		case j.Running:
			continue
		case j.Paused:
			r.Status, r.Summary = Info, j.Name+" is paused."
		case j.Last == nil && j.Scheduled:
			continue // waiting for its first run
		case j.Last == nil:
			r.Status, r.Summary, r.Fix = Info, j.Name+" has never run. It only runs by hand.", run
		case j.Last.Status == "failed":
			r.Status, r.Summary, r.Fix = Fail, j.Name+" failed "+ago(now, j.Last.Time)+".", run
			r.Details = nonEmpty(j.Last.Summary)
		case j.Last.Status == "warning":
			r.Status, r.Summary, r.Fix = Warn, j.Name+" finished with warnings "+ago(now, j.Last.Time)+": some files couldn't be read.", run
			r.Details = nonEmpty(j.Last.Summary)
		case j.Last.Status == "canceled":
			r.Status, r.Summary, r.Fix = Warn, j.Name+" was canceled "+ago(now, j.Last.Time)+".", run
		default:
			continue
		}
		res = append(res, r)
	}
	if len(res) == 0 {
		return []Result{{ID: "backups", Group: "Backups", Title: "Backups", Status: OK, Link: "#/backups",
			Summary: plural(len(b.Jobs), "backup job", "backup jobs") + ", no failures."}}
	}
	return res
}

// ---------- Network ----------

func (m *Module) checkDNS(ctx context.Context) []Result {
	if m.Resolve == nil {
		return nil
	}
	var bad []string
	for _, h := range dnsHosts {
		if err := m.Resolve(ctx, h); err != nil {
			bad = append(bad, h+": "+err.Error())
		}
	}
	r := Result{ID: "dns", Group: "Network", Title: "DNS", Link: "#/network"}
	if len(bad) == 0 {
		r.Status, r.Summary = OK, "Names resolve ("+strings.Join(dnsHosts, ", ")+")."
		return []Result{r}
	}
	r.Status = Fail
	if len(bad) < len(dnsHosts) {
		r.Status = Warn
	}
	r.Summary = "Some names don't resolve, so app downloads and updates fail."
	if r.Status == Fail {
		r.Summary = "No names resolve. App downloads, updates and the store don't work."
	}
	r.Details = bad
	if m.Nameservers != nil {
		if ns := m.Nameservers(); len(ns) > 0 {
			r.Details = append(r.Details, "DNS servers in /etc/resolv.conf: "+strings.Join(ns, ", "))
		} else {
			r.Details = append(r.Details, "/etc/resolv.conf lists no DNS server.")
		}
	}
	return []Result{r}
}

func (m *Module) checkInternet(ctx context.Context) []Result {
	if m.Reach == nil {
		return nil
	}
	r := Result{ID: "internet", Group: "Network", Title: "Internet", Link: "#/network"}
	if err := m.Reach(ctx, internetURL); err != nil {
		r.Status, r.Summary, r.Details = Fail, "Can't reach the container registry (ghcr.io), so apps can't be installed or updated.", []string{err.Error()}
		return []Result{r}
	}
	r.Status, r.Summary = OK, "The container registry (ghcr.io) is reachable."
	return []Result{r}
}

func (m *Module) checkCerts(ctx context.Context) []Result {
	if m.Certs == nil {
		return nil
	}
	var res []Result
	now := m.now()
	n := 0
	for _, c := range m.Certs(ctx) {
		if !c.Managed {
			continue
		}
		n++
		r := Result{ID: "cert:" + c.Host, Group: "Network", Title: "Certificate for " + c.Host, Link: "#/proxy"}
		renew := &Fix{Action: "cert_renew", Target: c.Host, Label: "Try again now", Confirm: "Ask for a new certificate for " + c.Host + " now?"}
		left := c.NotAfter.Sub(now)
		switch {
		case !c.NotAfter.IsZero() && left <= 0:
			r.Status, r.Summary, r.Fix = Fail, "The certificate for "+c.Host+" has expired. Browsers show a warning.", renew
			r.Details = nonEmpty(c.Error)
		case c.State == "error":
			r.Status, r.Summary, r.Fix = Warn, "Getting a certificate for "+c.Host+" failed.", renew
			r.Details = nonEmpty(c.Error)
			if c.NotAfter.IsZero() {
				r.Status = Fail
			}
		case !c.NotAfter.IsZero() && left < certWarnAge:
			r.Status, r.Summary, r.Fix = Warn, fmt.Sprintf("The certificate for %s expires in %d days and hasn't renewed.", c.Host, int(left.Hours()/24)), renew
		default:
			continue
		}
		res = append(res, r)
	}
	if len(res) == 0 && n > 0 {
		return []Result{{ID: "certs", Group: "Network", Title: "Certificates", Status: OK, Summary: plural(n, "certificate is", "certificates are") + " valid.", Link: "#/proxy"}}
	}
	return res
}

// ---------- System ----------

func (m *Module) checkTime(ctx context.Context) []Result {
	if m.TimeSynced == nil {
		return nil
	}
	synced, known := m.TimeSynced(ctx)
	if !known {
		return nil
	}
	r := Result{ID: "time", Group: "System", Title: "Clock"}
	if synced {
		r.Status, r.Summary = OK, "The clock is synchronized."
		return []Result{r}
	}
	r.Status, r.Summary = Warn, "The clock isn't synchronized. Certificates, two-factor codes and schedules need the right time."
	r.Fix = &Fix{Action: "ntp_on", Label: "Turn on time sync", Confirm: "Turn on network time synchronization (timedatectl set-ntp true)?"}
	return []Result{r}
}

func (m *Module) checkMemory(ctx context.Context) []Result {
	if m.Memory == nil {
		return nil
	}
	used, total, ok := m.Memory()
	if !ok || total == 0 {
		return nil
	}
	pct := float64(used) * 100 / float64(total)
	r := Result{ID: "memory", Group: "System", Title: "Memory", Link: "#/monitor",
		Summary: fmt.Sprintf("%.0f%% of memory in use (%s of %s).", pct, human(used), human(total))}
	switch {
	case pct >= memFailPct:
		r.Status = Fail
		r.Details = []string{"The kernel kills programs when memory runs out. Monitoring shows which apps use the most."}
	case pct >= memWarnPct:
		r.Status = Warn
	default:
		r.Status = OK
	}
	return []Result{r}
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:\\-]{0,200}\.(service|mount|socket|timer|path)$`)

func (m *Module) checkUnits(ctx context.Context) []Result {
	if m.FailedUnits == nil {
		return nil
	}
	units, err := m.FailedUnits(ctx)
	if err != nil {
		return nil // no systemd (containers, development)
	}
	var res []Result
	for _, u := range units {
		r := Result{ID: "unit:" + u.Name, Group: "System", Title: "Service " + u.Name, Status: Fail, Link: "#/logs",
			Summary: u.Name + " has failed.", Details: nonEmpty(u.Description)}
		if unitRe.MatchString(u.Name) {
			r.Fix = &Fix{Action: "unit_restart", Target: u.Name, Label: "Restart service", Confirm: "Restart " + u.Name + "?"}
		}
		res = append(res, r)
	}
	if len(res) == 0 {
		return []Result{{ID: "units", Group: "System", Title: "Services", Status: OK, Summary: "No failed system services.", Link: "#/logs"}}
	}
	return res
}

func (m *Module) checkUpdate(ctx context.Context) []Result {
	if m.Update == nil {
		return nil
	}
	latest, avail, err := m.Update(ctx)
	r := Result{ID: "update", Group: "System", Title: "Procyon updates", Link: "#/settings"}
	switch {
	case err != nil:
		r.Status, r.Summary, r.Details = Skip, "Couldn't check for updates.", []string{err.Error()}
	case avail:
		r.Status, r.Summary = Info, "Procyon "+latest+" is available. Update in Settings."
	default:
		r.Status, r.Summary = OK, "Procyon is up to date."
	}
	return []Result{r}
}

// ---------- App data ----------

// OwnerProblem is an app data folder its app can't write to.
type OwnerProblem struct {
	App, Path, Owner, Want string
}

func (m *Module) checkAppData(ctx context.Context) []Result {
	var res []Result
	if m.AppDataOwners != nil {
		ps, err := m.AppDataOwners(ctx)
		if err == nil {
			for _, p := range ps {
				r := Result{ID: "appdata-owner:" + p.Path, Group: "Apps", Title: p.App + " data folder", Status: Warn, Link: "#/settings",
					Summary: p.App + " runs as " + p.Want + " but root owns " + p.Path + ", so it can't save its data.",
					Details: []string{"Owner now: " + p.Owner + ". Fixing gives the folder and everything in it to " + p.Want + " and restarts " + p.App + "."}}
				if m.FixAppDataOwner != nil {
					r.Fix = &Fix{Action: "appdata_owner", Target: p.Path, Label: "Fix owner", Confirm: "Give " + p.Path + " to " + p.Want + " and restart " + p.App + "?"}
				}
				res = append(res, r)
			}
		}
	}
	if m.AppDataSplit != nil {
		if others, cur := m.AppDataSplit(ctx); len(others) > 0 {
			res = append(res, Result{ID: "appdata-split", Group: "Storage", Title: "App data folders", Status: Info, Link: "#/settings",
				Summary: "Some apps keep their data outside " + cur + ". Settings → App data can gather it in one place.",
				Details: others})
		}
	}
	return res
}

// ---------- Power ----------

func (m *Module) checkUPS(ctx context.Context) []Result {
	if m.UPS == nil {
		return nil
	}
	u := m.UPS()
	if !u.Configured {
		return nil
	}
	r := Result{ID: "ups", Group: "Power", Title: "UPS", Link: "#/ups"}
	switch {
	case u.Error != "":
		r.Status, r.Summary, r.Details = Fail, "Procyon can't read the UPS, so it can't shut down safely in an outage.", []string{u.Error}
	case u.OnBattery:
		r.Status, r.Summary = Warn, "Running on battery: "+u.Summary
	default:
		r.Status, r.Summary = OK, "The UPS is online."
		if u.Summary != "" {
			r.Summary = "The UPS is online: " + u.Summary
		}
	}
	return []Result{r}
}

// ---------- fixes ----------

type fixFunc func(ctx context.Context, target string) (string, error)

func (m *Module) fixes() map[string]fixFunc {
	run := func(name string, args ...string) fixFunc {
		return func(ctx context.Context, _ string) (string, error) {
			if m.Exec == nil {
				return "", fmt.Errorf("not available")
			}
			out, err := m.Exec(ctx, name, args...)
			return string(out), err
		}
	}
	fx := map[string]fixFunc{
		"docker_restart": run("systemctl", "restart", "docker"),
		"docker_prune":   run("docker", "image", "prune", "--force"),
		"ntp_on":         run("timedatectl", "set-ntp", "true"),
		"unit_restart": func(ctx context.Context, unit string) (string, error) {
			if !unitRe.MatchString(unit) {
				return "", fmt.Errorf("bad unit name %q", unit)
			}
			return run("systemctl", "restart", "--", unit)(ctx, "")
		},
	}
	if m.AppAction != nil {
		fx["app_start"] = func(ctx context.Context, name string) (string, error) { return m.AppAction(ctx, name, "start") }
	}
	if m.ParitySync != nil {
		fx["parity_sync"] = func(context.Context, string) (string, error) {
			return "Parity sync started. Follow it under Storage → Pool.", m.ParitySync()
		}
	}
	if m.RunBackup != nil {
		fx["backup_run"] = func(_ context.Context, id string) (string, error) {
			return "Backup started. Follow it on the Backups page.", m.RunBackup(id)
		}
	}
	if m.FixAppDataOwner != nil {
		fx["appdata_owner"] = func(ctx context.Context, path string) (string, error) { return m.FixAppDataOwner(ctx, path) }
	}
	if m.RenewCert != nil {
		fx["cert_renew"] = func(ctx context.Context, host string) (string, error) {
			return "Asked for a new certificate.", m.RenewCert(ctx, host)
		}
	}
	return fx
}
