package ups

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// LocalName is the name of a USB UPS in the local NUT server. Synology and
// most NUT clients expect "ups".
const LocalName = "ups"

const marker = "# Written by SGIU Procyon (UPS page). Edits here are overwritten when UPS settings are saved."

// nutFiles renders the NUT configuration for a USB UPS. Procyon reads the
// UPS and decides when to shut down itself, so upsmon isn't configured.
func nutFiles(s Settings) map[string]string {
	mode := "standalone"
	if s.Share {
		mode = "netserver"
	}
	ups := fmt.Sprintf("%s\nmaxretry = 3\n\n[%s]\n  driver = %s\n  port = auto\n  desc = \"Procyon UPS\"\n", marker, LocalName, s.Driver)
	if s.VendorID != "" {
		ups += "  vendorid = " + s.VendorID + "\n"
	}
	if s.ProductID != "" {
		ups += "  productid = " + s.ProductID + "\n"
	}
	upsd := marker + "\nLISTEN 127.0.0.1 3493\n"
	if s.Share {
		upsd = marker + "\nLISTEN 0.0.0.0 3493\n"
	}
	// Reading needs no login. Other machines log in as a secondary;
	// "upsmon slave" is understood by NUT 2.7 and 2.8 (2.8 also says secondary).
	users := marker + "\n"
	if s.Share {
		users += fmt.Sprintf("\n[%s]\n  password = %s\n  upsmon slave\n", s.ShareUser, s.SharePassword)
	}
	return map[string]string{
		"nut.conf":    marker + "\nMODE=" + mode + "\n",
		"ups.conf":    ups,
		"upsd.conf":   upsd,
		"upsd.users":  users,
		"upsmon.conf": marker + "\n# Procyon watches the UPS and shuts the server down itself, so upsmon has nothing to do.\n",
	}
}

// configureNUT writes /etc/nut for a USB UPS and (re)starts the driver and
// upsd. It installs NUT first if it's missing.
func (m *Module) configureNUT(ctx context.Context, s Settings) error {
	if _, err := m.LookPath("upsd"); err != nil {
		if _, err := os.Stat("/usr/sbin/upsd"); err != nil {
			if out, err := m.Run(ctx, "apt-get", "install", "-y", "-q", "--no-install-recommends", "nut-server", "nut-client"); err != nil {
				return fmt.Errorf("couldn't install NUT (sudo apt install nut-server): %v %s", err, tail(out))
			}
		}
	}
	if err := os.MkdirAll(m.NutDir, 0o755); err != nil {
		return err
	}
	gid := -1
	if g, err := user.LookupGroup("nut"); err == nil {
		gid, _ = strconv.Atoi(g.Gid)
	}
	for name, body := range nutFiles(s) {
		p := filepath.Join(m.NutDir, name)
		if old, err := os.ReadFile(p); err == nil && !strings.HasPrefix(string(old), marker) {
			if _, err := os.Stat(p + ".procyon-bak"); os.IsNotExist(err) {
				_ = os.WriteFile(p+".procyon-bak", old, 0o640)
			}
		}
		if err := os.WriteFile(p, []byte(body), 0o640); err != nil {
			return err
		}
		_ = os.Chmod(p, 0o640) // WriteFile keeps the mode of an existing file
		if gid >= 0 {
			_ = os.Chown(p, 0, gid)
		}
	}
	// Our own shutdown logic replaces upsmon; a stray upsmon would only fail.
	_, _ = m.Run(ctx, "systemctl", "disable", "--now", "nut-monitor.service")
	_, _ = m.Run(ctx, "systemctl", "daemon-reload")
	_, _ = m.Run(ctx, "systemctl", "restart", "nut-driver-enumerator.service") // NUT 2.8 makes nut-driver@ups from ups.conf
	if _, err := m.Run(ctx, "systemctl", "restart", "nut-driver.target"); err != nil {
		if out, err := m.Run(ctx, "systemctl", "restart", "nut-driver.service"); err != nil { // NUT 2.7
			return fmt.Errorf("the NUT driver didn't start. Is the UPS plugged in and is %s the right driver? %v %s", s.Driver, err, tail(out))
		}
	}
	if _, err := m.Run(ctx, "systemctl", "enable", "nut-server.service"); err != nil {
		return err
	}
	if out, err := m.Run(ctx, "systemctl", "restart", "nut-server.service"); err != nil {
		return fmt.Errorf("upsd didn't start: %v %s", err, tail(out))
	}
	return nil
}

// unconfigureNUT stops the local NUT server when the UPS is no longer USB.
// Only files Procyon wrote are touched.
func (m *Module) unconfigureNUT(ctx context.Context) {
	p := filepath.Join(m.NutDir, "nut.conf")
	old, err := os.ReadFile(p)
	if err != nil || !strings.HasPrefix(string(old), marker) {
		return
	}
	_ = os.WriteFile(p, []byte(marker+"\nMODE=none\n"), 0o640)
	_, _ = m.Run(ctx, "systemctl", "disable", "--now", "nut-server.service")
	_, _ = m.Run(ctx, "systemctl", "stop", "nut-driver.target")
	_, _ = m.Run(ctx, "systemctl", "stop", "nut-driver.service")
}

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 600 {
		s = "…" + s[len(s)-600:]
	}
	return s
}

// nutConfigured reports whether nut.conf is one Procyon wrote.
func (m *Module) nutConfigured() bool {
	b, err := os.ReadFile(filepath.Join(m.NutDir, "nut.conf"))
	return err == nil && strings.HasPrefix(string(b), marker) && !strings.Contains(string(b), "MODE=none")
}
