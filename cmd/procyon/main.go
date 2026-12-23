// Command procyon is the SGIU Procyon server.
//
//	procyon serve      run the web UI and API (default)
//	procyon upgrade    update to the latest release and exit
//	procyon version    print the version
//	procyon setup-code print the one-time code for the first-run screen
//	procyon reset-2fa  turn off two-factor sign-in for root (lost phone)
//	procyon notify     send a notification (for scripts): procyon notify [-level warn] [-title T] message
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
	appdatamod "github.com/Spacegoose02/procyon/internal/appdata"
	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/backups"
	"github.com/Spacegoose02/procyon/internal/bulk"
	"github.com/Spacegoose02/procyon/internal/bundles"
	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/configbackup"
	"github.com/Spacegoose02/procyon/internal/docker"
	"github.com/Spacegoose02/procyon/internal/files"
	"github.com/Spacegoose02/procyon/internal/firstrun"
	"github.com/Spacegoose02/procyon/internal/fun"
	"github.com/Spacegoose02/procyon/internal/gpu"
	"github.com/Spacegoose02/procyon/internal/layout"
	"github.com/Spacegoose02/procyon/internal/logs"
	"github.com/Spacegoose02/procyon/internal/mcp"
	"github.com/Spacegoose02/procyon/internal/migrate"
	"github.com/Spacegoose02/procyon/internal/monitor"
	"github.com/Spacegoose02/procyon/internal/netmounts"
	"github.com/Spacegoose02/procyon/internal/network"
	"github.com/Spacegoose02/procyon/internal/notify"
	"github.com/Spacegoose02/procyon/internal/plugins"
	"github.com/Spacegoose02/procyon/internal/proxy"
	"github.com/Spacegoose02/procyon/internal/registries"
	"github.com/Spacegoose02/procyon/internal/remote"
	"github.com/Spacegoose02/procyon/internal/scripts"
	"github.com/Spacegoose02/procyon/internal/server"
	"github.com/Spacegoose02/procyon/internal/shares"
	"github.com/Spacegoose02/procyon/internal/storage"
	"github.com/Spacegoose02/procyon/internal/store"
	"github.com/Spacegoose02/procyon/internal/terminal"
	"github.com/Spacegoose02/procyon/internal/themes"
	"github.com/Spacegoose02/procyon/internal/updates"
	"github.com/Spacegoose02/procyon/internal/upgrade"
	"github.com/Spacegoose02/procyon/internal/ups"
	"github.com/Spacegoose02/procyon/internal/users"
	"github.com/Spacegoose02/procyon/internal/vms"
	"github.com/Spacegoose02/procyon/internal/widgets"
	"github.com/Spacegoose02/procyon/web"
)

var version = "dev" // set by -ldflags at release time

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	cmd := "serve"
	if len(os.Args) > 1 && os.Args[1][0] != '-' {
		// Two statements: in one, Go may run the append (which overwrites
		// os.Args[1]) before reading os.Args[1].
		cmd = os.Args[1]
		os.Args = append(os.Args[:1], os.Args[2:]...)
	}
	switch cmd {
	case "version":
		fmt.Println(version)
	case "upgrade":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		tag, err := upgrade.Apply(ctx, version)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("Upgraded to %s. Restart with: systemctl restart procyon\n", tag)
	case "serve":
		serve()
	case "notify":
		os.Exit(notifyCmd())
	case "setup-code":
		os.Exit(setupCodeCmd())
	case "reset-2fa":
		data := flag.String("data", env("PROCYON_DATA", "/var/lib/procyon"), "Procyon state folder")
		flag.Parse()
		if err := config.ResetTwoFactor(*data); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Two-factor sign-in is off for root. Restart with: systemctl restart procyon")
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (try serve, upgrade, version, notify, setup-code, reset-2fa)\n", cmd)
		os.Exit(2)
	}
}

func serve() {
	listen := flag.String("listen", env("PROCYON_LISTEN", ":80"), "address to listen on")
	data := flag.String("data", env("PROCYON_DATA", "/var/lib/procyon"), "Procyon state folder")
	appdata := flag.String("appdata", env("PROCYON_APPDATA", "/srv/appdata"), "default folder for app data")
	flag.Parse()

	cfg, err := config.Load(*data, *appdata)
	if err != nil {
		log.Fatalf("loading config: %v", err)
	}
	showCodeOnConsole(issueFile(), cfg.SetupCode())
	if cfg.NeedsSetup() {
		log.Print("no admin password yet; the first-run screen asks for the setup code (sudo procyon setup-code)")
	}
	mgr := &apps.Manager{Dir: filepath.Join(*data, "apps")}
	mgr.TightenPermissions()
	netMod := &network.Module{Apps: mgr, Dir: *data}
	go netMod.RestoreAtBoot() // rebuild macvlan host access after a reboot
	sharesMod := sharesModule(*data)
	logsMod := logs.New()
	envFile := env("PROCYON_ENV_FILE", "/etc/procyon/procyon.env")
	backup := &configbackup.Module{
		Dir: *data, EnvFile: envFile, Version: version,
		Apps: mgr, Networks: netMod, Shares: sharesMod, NeedsSetup: cfg.NeedsSetup, DockerReady: docker.Available,
	}
	go backup.ResumeAtBoot(context.Background()) // finish a restore after the restart
	srv := &server.Server{
		Modules: []server.Module{&widgets.Module{Dir: *data, Apps: mgr}, terminal.New(*data), netMod, logsMod, sharesMod,
			&users.Module{Config: cfg, Shares: sharesMod}, backup},
		Version:   version,
		Apps:      mgr,
		Config:    cfg,
		Catalog:   &store.Catalog{CacheDir: filepath.Join(*data, "store-cache")},
		Web:       web.Files,
		SetupDone: func() { showCodeOnConsole(issueFile(), "") },
	}
	backup.SetupAllowed = srv.SetupAllowed
	srv.Modules = append(srv.Modules, &migrate.Module{Apps: srv.Apps, StateDir: filepath.Join(*data, "migrate")})
	srv.Modules = append(srv.Modules, registries.New(), layout.New(*data))
	// Monitoring's event log is the event bus: modules log events there, and
	// each new event is offered to the notification channels.
	mon := monitor.New(*data, func() string { return cfg.Get().AppDataRoot })
	notifier := notify.New(*data, version)
	go notifier.Run(context.Background())
	mon.Events.OnAdd = func(e monitor.Event) {
		if e.Kind == "container" && e.Level == "info" {
			return // containers starting and stopping cleanly
		}
		subject := e.Subject
		if subject == "host" {
			subject = "" // "Alert" reads better than "Alert: host"
		}
		notifier.Send(notify.Message{Level: e.Level, Kind: e.Kind, Subject: subject, Text: e.Text, Time: e.T})
	}
	funMod := funModule(*data, mon) // before anything logs events
	go upgrade.Watch(context.Background(), version, filepath.Join(*data, "notify", "update.json"), nil, func(c *upgrade.Check) {
		mon.Notify("info", "update", "Procyon", "Procyon "+c.Latest+" is available (this server runs "+c.Current+"). Update in Settings, Updates.")
	})
	backupsMod := backups.New(*data, mgr)
	backupsMod.Events = mon
	backupsMod.Recover(context.Background()) // finish what a restart interrupted
	go backupsMod.Scheduler(context.Background())
	srv.Modules = append(srv.Modules, backupsMod)
	stor := storageModule(*data)
	stor.AppData = func() string { return cfg.Get().AppDataRoot }
	stor.Events = mon
	go stor.RunSchedule(context.Background()) // SnapRAID sync and scrub
	srv.Modules = append(srv.Modules, stor)
	netMounts := netmounts.New(*data) // SMB and NFS shares from other machines
	netMounts.Events = mon
	go netMounts.Watch(context.Background())
	srv.Modules = append(srv.Modules, netMounts)
	userScripts := scripts.New(*data)
	userScripts.PoolPath, userScripts.MountsFile = stor.PoolPath, stor.MountsFile
	go userScripts.Start(context.Background()) // schedules, at boot, at pool start
	srv.Modules = append(srv.Modules, userScripts)
	srv.Modules = append(srv.Modules, bundlesModule(*data, mgr, sharesMod, netMod, stor, cfg, srv.Catalog))
	srv.Modules = append(srv.Modules, themesModule(*data, cfg, srv.Catalog))
	srv.Modules = append(srv.Modules, files.New(*data, func() string { return cfg.Get().AppDataRoot }))
	go mon.Run(context.Background())
	srv.Modules = append(srv.Modules, mon)
	upd := updates.New(*data, mgr)
	if version != "dev" {
		upd.Self = func(ctx context.Context) (*upgrade.Check, error) { return upgrade.CheckFor(ctx, version) }
	}
	upd.Notify = mon            // update and rollback events go to Monitoring
	mgr.Updater = upd.UpdateApp // the app card's Update button rolls back too
	go upd.Run(context.Background())
	srv.Modules = append(srv.Modules, upd)
	// Start all and Stop all on the dashboard skip apps that are updating.
	bulkMod := bulk.New(mgr)
	bulkMod.Notify = mon
	bulkMod.Busy = func(name string) bool { p := upd.GetProgress(name); return p != nil && !p.Done }
	srv.Modules = append(srv.Modules, bulkMod)
	// App data: one folder for all app data (tidy-up), folder owners that
	// match the container's user, and users who can open all app data.
	appData := appdatamod.New(*data, mgr)
	appData.Root = func() string { return cfg.Get().AppDataRoot }
	appData.SetRoot = func(p string) error { return cfg.Update(p, "") }
	appData.Healthy = upd.WaitHealthy
	appData.Busy = bulkMod.Busy
	appData.Notify = mon
	mgr.NewFolders = appData.NewFolders
	appData.Recover(context.Background()) // finish what a restart interrupted
	go appData.Run(context.Background())
	srv.Modules = append(srv.Modules, appData)
	// Open Procyon's port before anything else uses it. If it's taken (CasaOS
	// came back, say), use the first free port from 8080 up like the
	// installer does, instead of failing and restarting forever.
	ln, addr, err := listenOrFallback(*listen)
	if err != nil {
		log.Fatal(err)
	}
	if addr != *listen {
		mon.Notify("warn", "procyon", "Procyon", fmt.Sprintf("Port %s was in use by another program, so Procyon's web UI is on port %s for now. Free the port and restart Procyon, or pick another port on the Networks page.", portStr(*listen), portStr(addr)))
	}
	netMod.WebPort = &network.WebPort{EnvFile: envFile, Addr: addr, Wanted: *listen, Restart: func() {
		log.Print("web UI port changed, restarting")
		os.Exit(0) // systemd starts Procyon again on the new port
	}}
	prx, err := proxy.New(*data, mgr, addr)
	if err != nil {
		log.Fatalf("loading proxy config: %v", err)
	}
	srv.Modules = append(srv.Modules, prx)
	netMod.WebPort.Check = prx.PortUse
	remoteMod := remoteModule(*data)
	go remoteMod.RunLoop(context.Background()) // WireGuard back up after a reboot or a restore
	srv.Modules = append(srv.Modules, remoteMod)
	vmMod := vmsModule(*data)
	go vmMod.RestoreAtBoot(context.Background()) // vfio-pci boot list, and VMs missing from libvirt
	srv.Modules = append(srv.Modules, vmMod)
	upsMod := upsModule(*data, stor.PoolPath, mon)
	upsMod.Flush = func() { mon.Flush(); notifier.Drain(10 * time.Second) } // "shutting down" goes out first
	go upsMod.Resume(context.Background())                                  // apps a UPS shutdown stopped
	go upsMod.RunLoop(context.Background())
	srv.Modules = append(srv.Modules, upsMod, notifier)
	plug := plugins.New(*data, func() string { return cfg.Get().AppDataRoot })
	go plug.StartServices(context.Background()) // e.g. after a configuration restore
	srv.Modules = append(srv.Modules, plug)
	doc := doctorModule(doctorDeps{appData: appData, apps: mgr, mon: mon, stor: stor, backups: backupsMod, proxy: prx, logs: logsMod, ups: upsMod, version: version, dir: *data})
	go doc.Loop(context.Background(), 3*time.Minute, 6*time.Hour) // checks in the background; problems go to Monitoring → Events
	srv.Modules = append(srv.Modules, doc)
	funMod.Health = func() (int, int, bool) {
		rep := doc.Last()
		if rep == nil {
			return 0, 0, false
		}
		return rep.Counts["fail"], rep.Counts["warn"], true
	}
	srv.Modules = append(srv.Modules, funMod)
	// The AI assistant goes last: it collects AI tools from every module
	// above (modules implement ai.ToolProvider), see AGENTS.md.
	srv.Modules = append(srv.Modules, firstrun.New(*data, settingsAdapter{cfg}, cfg.NeedsSetup, func() time.Time {
		var last time.Time
		for _, f := range configbackup.RestoreFiles {
			if fi, err := os.Stat(filepath.Join(*data, f)); err == nil && fi.ModTime().After(last) {
				last = fi.ModTime()
			}
		}
		return last
	}))
	// Outside AI agents use the assistant's tools with an access token.
	agents, err := mcp.New(*data, version)
	if err != nil {
		log.Fatal(err)
	}
	agents.Notify = mon
	srv.Modules = append(srv.Modules, agents)
	assistant, err := ai.New(*data, srv.Apps, cfg)
	if err != nil {
		log.Fatal(err)
	}
	assistant.Templates = func(ctx context.Context) ([]store.Template, []store.SourceStatus) {
		return srv.Catalog.Load(ctx, cfg.Get().StoreSources, false)
	}
	assistant.Collect(toAny(srv.Modules)...)
	agents.Assistant = assistant
	assistant.Persona = func() string {
		if s := funMod.Settings(); s.Mascot {
			return s.Name
		}
		return ""
	}
	srv.Modules = append(srv.Modules, assistant)

	log.Printf("SGIU Procyon %s listening on %s (data %s)", version, addr, *data)
	// The reverse proxy sits in front of everything: requests for a routed
	// hostname go to that app, the rest to Procyon. It also opens the HTTPS
	// port (and port 80, if Procyon itself is on another port).
	hs := &http.Server{Addr: addr, Handler: prx.Wrap(srv.Handler()), ReadHeaderTimeout: 10 * time.Second}
	prx.Start(context.Background())
	log.Fatal(hs.Serve(ln))
}

// listenOrFallback opens addr. If its port is in use, it opens the first free
// port of 8080, 8081-8099 and 18080-18099 instead (the installer's list).
func listenOrFallback(addr string) (net.Listener, string, error) {
	ln, err := net.Listen("tcp", addr)
	if err == nil || !errors.Is(err, syscall.EADDRINUSE) {
		return ln, addr, err
	}
	host, _, _ := net.SplitHostPort(addr)
	var ports []int
	for p := 8080; p <= 8099; p++ {
		ports = append(ports, p)
	}
	for p := 18080; p <= 18099; p++ {
		ports = append(ports, p)
	}
	for _, p := range ports {
		a := net.JoinHostPort(host, strconv.Itoa(p))
		if a == addr {
			continue
		}
		if l, e := net.Listen("tcp", a); e == nil {
			log.Printf("%s is in use; listening on %s instead", addr, a)
			return l, a, nil
		}
	}
	return nil, "", fmt.Errorf("listening on %s: %w (and no free port from 8080 up)", addr, err)
}

func portStr(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return p
}

// funModule wires Baxter the mascot, celebrations and badges: Monitoring's
// events feed the streak and celebrations. Set its Health (Doctor) before
// serving. Call it before anything logs events.
func funModule(data string, mon *monitor.Module) *fun.Module {
	m := fun.New(data)
	conv := func(e monitor.Event) fun.Event {
		return fun.Event{T: e.T, Level: e.Level, Kind: e.Kind, Subject: e.Subject, Text: e.Text}
	}
	var evs []fun.Event
	for _, e := range mon.Events.List(mon.Events.Max, "info", 0) {
		evs = append(evs, conv(e))
	}
	m.Seed(evs)
	prev := mon.Events.OnAdd
	mon.Events.OnAdd = func(e monitor.Event) {
		if prev != nil {
			prev(e)
		}
		m.Observe(conv(e))
	}
	return m
}

// settingsAdapter gives the welcome wizard Procyon's settings.
type settingsAdapter struct{ c *config.Store }

func (a settingsAdapter) AppDataRoot() string             { return a.c.Get().AppDataRoot }
func (a settingsAdapter) Timezone() string                { return a.c.Get().Timezone }
func (a settingsAdapter) Update(appData, tz string) error { return a.c.Update(appData, tz) }

func toAny(ms []server.Module) []any {
	res := make([]any, len(ms))
	for i, m := range ms {
		res[i] = m
	}
	return res
}

// sharesModule wires SMB shares. PROCYON_SMB_CONF and PROCYON_SMB_INCLUDE
// override the Samba file locations (for development).
func sharesModule(data string) *shares.Module {
	return &shares.Module{Dir: data, Samba: &shares.Samba{
		SmbConf: env("PROCYON_SMB_CONF", "/etc/samba/smb.conf"),
		Conf:    env("PROCYON_SMB_INCLUDE", "/etc/samba/procyon.conf"),
	}}
}

// storageModule wires the Storage page. PROCYON_FSTAB, PROCYON_MOUNT_ROOT,
// PROCYON_DISK_ROOT, PROCYON_POOL_PATH, PROCYON_SNAPRAID_CONF and
// PROCYON_MOUNTS_FILE override the
// system locations (for development).
func storageModule(data string) *storage.Module {
	m := storage.New(data)
	m.Fstab = env("PROCYON_FSTAB", m.Fstab)
	m.MountRoot = env("PROCYON_MOUNT_ROOT", m.MountRoot)
	m.DiskRoot = env("PROCYON_DISK_ROOT", m.DiskRoot)
	m.PoolPath = env("PROCYON_POOL_PATH", m.PoolPath)
	m.ArrayPath = env("PROCYON_ARRAY_PATH", m.ArrayPath)
	m.SnapraidConf = env("PROCYON_SNAPRAID_CONF", m.SnapraidConf)
	m.MountsFile = env("PROCYON_MOUNTS_FILE", m.MountsFile)
	return m
}

// vmsModule wires the VMs page. PROCYON_VM_SYS, PROCYON_VM_ETC and
// PROCYON_VM_DEV override /sys, /etc and /dev (for development and
// screenshots with a fixture tree).
func vmsModule(data string) *vms.Module {
	m := vms.New(data)
	m.Sys = env("PROCYON_VM_SYS", m.Sys)
	m.Etc = env("PROCYON_VM_ETC", m.Etc)
	m.Dev = env("PROCYON_VM_DEV", m.Dev)
	return m
}

// upsModule wires the UPS page. Its events and alerts go to Monitoring.
// PROCYON_NUT_DIR and PROCYON_USB_ROOT override /etc/nut and
// /sys/bus/usb/devices (for development).
func upsModule(data, pool string, mon *monitor.Module) *ups.Module {
	m := ups.New(data)
	m.NutDir = env("PROCYON_NUT_DIR", m.NutDir)
	m.USBRoot = env("PROCYON_USB_ROOT", m.USBRoot)
	m.MountsFile = env("PROCYON_MOUNTS_FILE", m.MountsFile)
	m.PoolPath = pool
	m.Alerts, m.Flush = mon, mon.Flush
	return m
}

// notifyCmd sends a notification to the configured channels, for User
// Scripts and cron jobs. It reads the settings itself, so it works while
// the service is stopped.
func notifyCmd() int {
	data := flag.String("data", env("PROCYON_DATA", "/var/lib/procyon"), "Procyon state folder")
	level := flag.String("level", "info", "info, warn or err")
	title := flag.String("title", "", "headline (default: Script)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: procyon notify [-level info|warn|err] [-title TEXT] MESSAGE")
		flag.PrintDefaults()
	}
	flag.Parse()
	text := strings.TrimSpace(strings.Join(flag.Args(), " "))
	if text == "" || len(text) > 4000 || len(*title) > 200 {
		flag.Usage()
		return 2
	}
	if *level != "info" && *level != "warn" && *level != "err" {
		fmt.Fprintln(os.Stderr, "level must be info, warn or err")
		return 2
	}
	if _, err := notify.Load(*data); err != nil {
		fmt.Fprintln(os.Stderr, "no notification channels are set up (Settings, Notifications):", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	n, err := notify.New(*data, version).SendNow(ctx, notify.Message{Level: *level, Kind: "script", Title: *title, Text: text})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if n == 0 {
		fmt.Fprintln(os.Stderr, "no channel accepts this level and kind; nothing was sent")
	}
	return 0
}

// bundlesModule wires app bundles: apps, an SMB share, a bridge network and
// the storage pool as the default home for the bundle's data folder.
func bundlesModule(data string, mgr *apps.Manager, sh *shares.Module, nm *network.Module, stor *storage.Module, cfg *config.Store, cat *store.Catalog) *bundles.Module {
	m := bundles.New(data, mgr)
	m.Shares = sh
	m.AppData = func() string { return cfg.Get().AppDataRoot }
	m.Timezone = func() string { return cfg.Get().Timezone }
	m.PoolPath = func() string {
		// The pool counts once something is mounted there (mergerfs, or a
		// single disk while the pool is being set up).
		b, _ := os.ReadFile(stor.MountsFile)
		for _, line := range strings.Split(string(b), "\n") {
			if f := strings.Fields(line); len(f) > 2 && f[1] == stor.PoolPath {
				return stor.PoolPath
			}
		}
		return ""
	}
	m.NetworkExists = func(ctx context.Context, name string) bool { _, err := nm.Get(ctx, name); return err == nil }
	m.CreateNetwork = func(ctx context.Context, name string) error {
		_, err := nm.Create(ctx, network.Spec{Name: name, Driver: "bridge"})
		return err
	}
	m.NvidiaReady = func() bool { return gpu.Detect().NvidiaRuntime }
	// Community bundles come from the App Store sources (Procyon index.json
	// files), through the same download cache as the store.
	m.Community = func(ctx context.Context) []bundles.Remote {
		var res []bundles.Remote
		for _, b := range cat.Bundles(ctx, cfg.Get().StoreSources) {
			res = append(res, bundles.Remote{Source: b.Source, Data: b.Data})
		}
		return res
	}
	return m
}

// themesModule wires the theme picker. Community themes come from the App
// Store sources, through the same download cache as the store.
func themesModule(data string, cfg *config.Store, cat *store.Catalog) *themes.Module {
	return &themes.Module{Dir: data, Community: func(ctx context.Context) []themes.Remote {
		var res []themes.Remote
		for _, t := range cat.Themes(ctx, cfg.Get().StoreSources) {
			res = append(res, themes.Remote{Source: t.Source, Data: t.Data})
		}
		return res
	}}
}

// remoteModule wires the Remote access page. PROCYON_IP_FORWARD and
// PROCYON_SYSCTL_FILE override /proc/sys/net/ipv4/ip_forward and its
// sysctl.d file (for development).
func remoteModule(data string) *remote.Module {
	m := remote.New(data)
	m.ProcForward = env("PROCYON_IP_FORWARD", m.ProcForward)
	m.SysctlFile = env("PROCYON_SYSCTL_FILE", m.SysctlFile)
	return m
}
