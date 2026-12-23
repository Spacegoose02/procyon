package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/appdata"
	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/backups"
	"github.com/Spacegoose02/procyon/internal/docker"
	"github.com/Spacegoose02/procyon/internal/doctor"
	"github.com/Spacegoose02/procyon/internal/logs"
	"github.com/Spacegoose02/procyon/internal/monitor"
	"github.com/Spacegoose02/procyon/internal/proxy"
	"github.com/Spacegoose02/procyon/internal/storage"
	"github.com/Spacegoose02/procyon/internal/upgrade"
	"github.com/Spacegoose02/procyon/internal/ups"
)

// doctorDeps are the modules Procyon Doctor checks.
type doctorDeps struct {
	appData *appdata.Module
	apps    *apps.Manager
	mon     *monitor.Module
	stor    *storage.Module
	backups *backups.Module
	proxy   *proxy.Module
	logs    *logs.Module
	ups     *ups.Module
	version string
	dir     string // state folder
}

// doctorModule wires Procyon Doctor's checks to the other modules.
func doctorModule(d doctorDeps) *doctor.Module {
	m := &doctor.Module{
		Dir:         d.dir,
		Docker:      docker.Available,
		Apps:        d.apps.List,
		AppAction:   d.apps.Action,
		Exec:        doctor.ExecRunner,
		Resolve:     doctor.Resolve,
		Reach:       doctor.Reach,
		Nameservers: func() []string { return doctor.Nameservers("/etc/resolv.conf") },
		ListenPorts: func() (map[int]bool, error) { return doctor.ListenPorts("/proc") },
	}
	m.TimeSynced = m.TimeSyncedFromTimedatectl
	if d.appData != nil {
		m.AppDataOwners = func(ctx context.Context) ([]doctor.OwnerProblem, error) {
			ps, err := d.appData.Problems(ctx)
			var res []doctor.OwnerProblem
			for _, p := range ps {
				res = append(res, doctor.OwnerProblem{App: p.App, Path: p.Path, Owner: p.Owner, Want: p.Want})
			}
			return res, err
		}
		m.FixAppDataOwner = d.appData.FixOwner
		m.AppDataSplit = func(ctx context.Context) ([]string, string) {
			ov, err := d.appData.Overview(ctx)
			if err != nil {
				return nil, ""
			}
			var others []string
			for _, r := range ov.Roots {
				if !r.Current && len(r.Apps) > 0 {
					others = append(others, r.Path+": "+strings.Join(r.Apps, ", "))
				}
			}
			return others, ov.Current
		}
	}
	m.DockerRoot = func(ctx context.Context) string {
		out, err := docker.Run(ctx, "info", "--format", "{{.DockerRootDir}}")
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	m.Filesystems = func() []doctor.Filesystem {
		var res []doctor.Filesystem
		for _, x := range d.mon.Disks() {
			res = append(res, doctor.Filesystem{Path: x.Path, Total: x.Total, Used: x.Used, Avail: x.Free})
		}
		return res
	}
	m.Memory = func() (uint64, uint64, bool) {
		s, ok := d.mon.Hist.Latest()
		return s.Mem, s.MemTotal, ok
	}
	m.Notify = func(level, subject, text string) { d.mon.Notify(level, "doctor", subject, text) }
	m.Disks = func(ctx context.Context) ([]doctor.DiskHealth, error) {
		ov, err := d.stor.Disks(ctx)
		if err != nil {
			return nil, err
		}
		var res []doctor.DiskHealth
		for _, x := range ov.Disks {
			h := doctor.DiskHealth{Name: x.Name, Model: x.Model, Kind: x.Kind, Status: "unknown"}
			if x.Smart != nil {
				h.Status, h.Temp, h.Warnings, h.Error = x.Smart.Status, x.Smart.Temp, x.Smart.Warnings, x.Smart.Error
			}
			res = append(res, h)
		}
		return res, nil
	}
	m.Pool = func(ctx context.Context) (*doctor.PoolHealth, error) {
		p, err := d.stor.GetPool(ctx)
		if err != nil {
			return nil, err
		}
		h := &doctor.PoolHealth{Configured: len(p.Data) > 0, Mounted: p.Mounted, Path: p.Path, Parity: len(p.Parity) > 0, Running: p.Job != nil}
		for _, d := range slices.Concat(p.Data, p.Parity) {
			if d.Missing || !d.Mounted {
				h.Missing = append(h.Missing, d.Name)
			}
		}
		if p.Rebuild != nil {
			h.Rebuild = p.Rebuild.Disk
			if p.Rebuild.Last != nil {
				h.RebuildNote = p.Rebuild.Last.Summary
			}
		}
		if s := p.LastSync; s != nil && !s.Skipped {
			t := s.Started
			if s.Finished != nil {
				t = *s.Finished
			}
			h.LastSync = &doctor.Run{Time: t, OK: s.OK, Summary: s.Summary}
		}
		return h, nil
	}
	m.ParitySync = func() error { return d.stor.StartParity("sync") }
	m.Backups = func(ctx context.Context) (doctor.BackupHealth, error) {
		ov, err := d.backups.List(ctx)
		if err != nil {
			return doctor.BackupHealth{}, err
		}
		h := doctor.BackupHealth{Restic: ov.Tools.Restic}
		for _, j := range ov.Jobs {
			bj := doctor.BackupJob{ID: j.ID, Name: j.Name, Paused: j.Paused, Scheduled: j.Schedule != "", Running: j.Running != nil}
			if l := j.Last; l != nil {
				bj.Last = &doctor.Run{Time: l.End, OK: l.Status == "ok", Status: l.Status, Summary: l.Error}
			}
			h.Jobs = append(h.Jobs, bj)
		}
		return h, nil
	}
	m.RunBackup = func(id string) error { _, err := d.backups.RunNow(id, "manual"); return err }
	m.Certs = func(ctx context.Context) []doctor.Cert {
		st := d.proxy.Status(ctx)
		if !st.Settings.HTTPS {
			return nil
		}
		rs := st.Routes
		if st.Procyon != nil {
			rs = append([]proxy.RouteStatus{*st.Procyon}, rs...)
		}
		var res []doctor.Cert
		for _, r := range rs {
			c := doctor.Cert{Host: r.Hostname, Managed: r.EffectiveTLS != proxy.TLSOff}
			if r.CertStatus != nil {
				c.State, c.Error = r.CertStatus.State, r.CertStatus.Error
			}
			if r.Cert != nil {
				c.NotAfter = r.Cert.NotAfter
			}
			res = append(res, c)
		}
		return res
	}
	m.RenewCert = d.proxy.Renew
	m.Listeners = func() []doctor.Listener {
		var res []doctor.Listener
		for _, l := range d.proxy.Listeners() {
			res = append(res, doctor.Listener{Addr: l.Addr, OK: l.OK, Error: l.Error})
		}
		return res
	}
	m.FailedUnits = func(ctx context.Context) ([]doctor.Unit, error) {
		us, err := d.logs.R.Units(ctx)
		if err != nil {
			return nil, err
		}
		var res []doctor.Unit
		for _, u := range us {
			if u.Active == "failed" {
				res = append(res, doctor.Unit{Name: u.Name, Description: u.Description})
			}
		}
		return res, nil
	}
	m.UPS = func() doctor.UPSHealth {
		s := d.ups.Snapshot()
		h := doctor.UPSHealth{Configured: s.Settings.Mode != "", Error: s.Error, Summary: s.Summary}
		if s.Status != nil {
			h.OnBattery = s.Status.OnBattery
		}
		return h
	}
	// The update check asks GitHub, so keep its answer for an hour.
	var upMu sync.Mutex
	var upAt time.Time
	var upCheck *upgrade.Check
	m.Update = func(ctx context.Context) (string, bool, error) {
		upMu.Lock()
		defer upMu.Unlock()
		if upCheck == nil || time.Since(upAt) > time.Hour {
			c, err := upgrade.CheckFor(ctx, d.version)
			if err != nil {
				return "", false, err
			}
			upCheck, upAt = c, time.Now()
		}
		return upCheck.Latest, upCheck.Available, nil
	}
	return m
}
