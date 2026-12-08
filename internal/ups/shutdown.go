package ups

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
)

// Decide says why the server must shut down now, or "" if it needn't.
// onBattSince is when the UPS went on battery (zero if it isn't).
func Decide(r Rules, st Status, onBattSince, now time.Time) string {
	if !r.Enabled {
		return ""
	}
	if st.Has("FSD") {
		return "the UPS server ordered a forced shutdown"
	}
	if !st.OnBattery {
		return ""
	}
	if st.LowBatt {
		return "the UPS reports a low battery"
	}
	if r.BatteryBelow > 0 && st.Charge >= 0 && st.Charge < float64(r.BatteryBelow) {
		return fmt.Sprintf("the battery is at %.0f%%, below %d%%", st.Charge, r.BatteryBelow)
	}
	if r.RuntimeBelow > 0 && st.Runtime >= 0 && st.Runtime < r.RuntimeBelow*60 {
		return fmt.Sprintf("%s of runtime left, below %d min", fmtDur(time.Duration(st.Runtime)*time.Second), r.RuntimeBelow)
	}
	if r.OnBatteryFor > 0 && !onBattSince.IsZero() && now.Sub(onBattSince) >= time.Duration(r.OnBatteryFor)*time.Minute {
		return fmt.Sprintf("on battery for %d min", r.OnBatteryFor)
	}
	return ""
}

// ShutdownState is shown in the UI while a shutdown runs.
type ShutdownState struct {
	Reason  string    `json:"reason"`
	Started time.Time `json:"started"`
	Step    string    `json:"step"`
}

func (m *Module) setStep(step string) {
	m.mu.Lock()
	if m.shutdown != nil {
		m.shutdown.Step = step
	}
	m.mu.Unlock()
}

// shutdownServer stops VMs, containers, file sharing and the storage pool,
// then powers the server off. It runs once; power coming back while it
// runs doesn't stop it, because apps are already going down.
func (m *Module) shutdownServer(reason string, r Rules) {
	m.mu.Lock()
	if m.shutdown != nil {
		m.mu.Unlock()
		return
	}
	m.shutdown = &ShutdownState{Reason: reason, Started: m.Now(), Step: "Starting"}
	m.mu.Unlock()
	m.notify("err", "Power: shutting the server down because "+reason)
	ctx := context.Background()

	if _, err := m.LookPath("virsh"); err == nil {
		m.setStep("Stopping virtual machines")
		m.stopVMs(ctx, time.Duration(r.VMTimeout)*time.Second)
	}

	m.setStep("Stopping containers")
	if out, err := m.Run(ctx, "docker", "ps", "-q"); err == nil {
		if ids := strings.Fields(string(out)); len(ids) > 0 {
			args := append([]string{"stop", "-t", fmt.Sprint(r.ContainerTimeout)}, ids...)
			sctx, cancel := context.WithTimeout(ctx, time.Duration(r.ContainerTimeout+60)*time.Second)
			if _, err := m.Run(sctx, "docker", args...); err != nil {
				m.notify("warn", "Power: some containers didn't stop cleanly: "+err.Error())
			}
			cancel()
		}
	}

	m.setStep("Stopping file sharing and the storage pool")
	for _, svc := range []string{"smbd.service", "nmbd.service"} {
		_, _ = m.Run(ctx, "systemctl", "stop", svc)
	}
	if m.PoolPath != "" && mounted(m.MountsFile, m.PoolPath) {
		if _, err := m.Run(ctx, "umount", m.PoolPath); err != nil {
			m.notify("warn", "Power: couldn't unmount the pool at "+m.PoolPath+"; the system unmounts it while powering off")
		}
	}
	_, _ = m.Run(ctx, "sync")

	m.setStep("Powering off")
	m.notify("err", "Power: everything is stopped, powering off")
	if m.Flush != nil {
		m.Flush()
	}
	if _, err := m.Run(ctx, "systemctl", "poweroff"); err != nil {
		m.notify("err", "Power: poweroff failed: "+err.Error())
		m.setStep("Poweroff failed: " + err.Error())
	}
}

// stopVMs asks every running libvirt VM to shut down, waits, then forces
// the ones still running.
func (m *Module) stopVMs(ctx context.Context, wait time.Duration) {
	running := func() []string {
		out, err := m.Run(ctx, "virsh", "list", "--name", "--state-running")
		if err != nil {
			return nil
		}
		return lines(string(out))
	}
	vms := running()
	if len(vms) == 0 {
		return
	}
	for _, vm := range vms {
		_, _ = m.Run(ctx, "virsh", "shutdown", vm)
	}
	deadline := m.Now().Add(wait)
	for m.Now().Before(deadline) {
		if len(running()) == 0 {
			return
		}
		m.Sleep(3 * time.Second)
	}
	for _, vm := range running() {
		m.notify("warn", "Power: VM "+vm+" didn't shut down in time, forcing it off")
		_, _ = m.Run(ctx, "virsh", "destroy", vm)
	}
}

func mounted(mountsFile, path string) bool {
	b, err := os.ReadFile(mountsFile)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[1] == path {
			return true
		}
	}
	return false
}

func lines(s string) []string {
	var res []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			res = append(res, l)
		}
	}
	return res
}
