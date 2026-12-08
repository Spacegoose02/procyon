// Package ups watches an uninterruptible power supply and shuts the server
// down safely when the battery runs low, like Unraid's UPS settings.
//
// It reads a UPS three ways: a USB UPS through a local NUT server that
// Procyon configures (usbhid-ups and friends), a network NUT server
// (Synology, another Procyon or Unraid box, a NAS), or an apcupsd network
// information server. Both protocols are spoken directly over TCP, so no
// client tools are needed to read a network UPS. See docs/UPS.md.
package ups

import (
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Modes.
const (
	ModeOff     = ""        // no UPS
	ModeUSB     = "usb"     // a USB UPS on this server, through a local NUT server
	ModeNUT     = "nut"     // a NUT server on the network
	ModeApcupsd = "apcupsd" // an apcupsd network information server (NIS)
)

// Settings is <data>/ups/settings.json.
type Settings struct {
	Mode string `json:"mode"`

	// ModeNUT and ModeApcupsd: where the server is. ModeUSB always uses
	// 127.0.0.1 and the UPS name "procyon".
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"` // 0 = 3493 (NUT) or 3551 (apcupsd)
	// NUT only: the UPS name on the server (upsc <name>@host). Blank picks
	// the first UPS the server lists.
	Name     string `json:"name,omitempty"`
	User     string `json:"user,omitempty"`     // NUT login, optional for reading
	Password string `json:"password,omitempty"` // NUT login, optional for reading

	// ModeUSB: the NUT driver and, when several UPSes are plugged in, which
	// one (USB vendor and product id, hex).
	Driver    string `json:"driver,omitempty"`
	VendorID  string `json:"vendorId,omitempty"`
	ProductID string `json:"productId,omitempty"`
	// ModeUSB: let other machines on the network read this UPS (upsd listens
	// on every address, and ShareUser logs in as a secondary).
	Share         bool   `json:"share,omitempty"`
	ShareUser     string `json:"shareUser,omitempty"`
	SharePassword string `json:"sharePassword,omitempty"`

	Shutdown Rules `json:"shutdown"`
}

// Rules decide when the server shuts down. Each limit applies only while
// the UPS is on battery. 0 turns a limit off. The UPS's own low-battery and
// forced-shutdown signals always count while Enabled.
type Rules struct {
	Enabled      bool `json:"enabled"`
	BatteryBelow int  `json:"batteryBelow"` // percent charge
	RuntimeBelow int  `json:"runtimeBelow"` // minutes of runtime left
	OnBatteryFor int  `json:"onBatteryFor"` // minutes on battery
	// How long to wait for VMs and containers to stop before forcing them.
	VMTimeout        int `json:"vmTimeout"`        // seconds
	ContainerTimeout int `json:"containerTimeout"` // seconds
}

// DefaultSettings is used until the user saves their own: no UPS, and
// Unraid-like rules ready for when one is added.
func DefaultSettings() Settings {
	return Settings{Shutdown: Rules{Enabled: true, BatteryBelow: 10, RuntimeBelow: 5, VMTimeout: 90, ContainerTimeout: 30}}
}

// USB drivers Procyon offers. usbhid-ups covers APC, CyberPower, Eaton,
// Tripp Lite and most HID UPSes; the others cover the common Megatec/Q1
// serial-over-USB units and APC's older protocol.
var Drivers = []string{"usbhid-ups", "nutdrv_qx", "blazer_usb", "apcsmart", "bcmxcp_usb", "tripplite_usb", "riello_usb"}

var (
	upsName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	usbID    = regexp.MustCompile(`^[0-9a-fA-F]{4}$`)
	loginRe  = regexp.MustCompile(`^[A-Za-z0-9_.@-]{1,64}$`)
	secretRe = regexp.MustCompile(`^[\x21-\x7e]{1,64}$`) // printable, no spaces
)

// Validate checks settings from the API. They end up in NUT config files
// and protocol lines, so every field is restricted to safe characters.
func (s *Settings) Validate() error {
	switch s.Mode {
	case ModeOff, ModeUSB, ModeNUT, ModeApcupsd:
	default:
		return fmt.Errorf("unknown mode %q (use usb, nut or apcupsd)", s.Mode)
	}
	if s.Mode == ModeNUT || s.Mode == ModeApcupsd {
		if s.Host == "" {
			return fmt.Errorf("enter the UPS server's address")
		}
		if net.ParseIP(s.Host) == nil && !hostRe.MatchString(s.Host) {
			return fmt.Errorf("bad host %q", s.Host)
		}
	}
	if s.Port < 0 || s.Port > 65535 {
		return fmt.Errorf("bad port %d", s.Port)
	}
	if s.Name != "" && !upsName.MatchString(s.Name) {
		return fmt.Errorf("bad UPS name %q (letters, digits, . _ -)", s.Name)
	}
	if s.User != "" && !loginRe.MatchString(s.User) {
		return fmt.Errorf("bad user name %q", s.User)
	}
	if s.Password != "" && !secretRe.MatchString(s.Password) || strings.ContainsAny(s.Password, `"\`) {
		return fmt.Errorf("the password can't have spaces, quotes or backslashes")
	}
	if s.Mode == ModeUSB {
		if s.Driver == "" {
			s.Driver = "usbhid-ups"
		}
		if !slices.Contains(Drivers, s.Driver) {
			return fmt.Errorf("unknown driver %q", s.Driver)
		}
		if (s.VendorID != "" && !usbID.MatchString(s.VendorID)) || (s.ProductID != "" && !usbID.MatchString(s.ProductID)) {
			return fmt.Errorf("USB ids are 4 hex digits")
		}
		if s.Share {
			if !loginRe.MatchString(s.ShareUser) {
				return fmt.Errorf("enter a user name for other machines (Synology uses monuser)")
			}
			if !secretRe.MatchString(s.SharePassword) || strings.ContainsAny(s.SharePassword, `"\`) {
				return fmt.Errorf("enter a password for other machines, without spaces, quotes or backslashes")
			}
		}
	} else {
		s.Driver, s.VendorID, s.ProductID, s.Share, s.ShareUser, s.SharePassword = "", "", "", false, "", ""
	}
	r := s.Shutdown
	if r.BatteryBelow < 0 || r.BatteryBelow > 95 {
		return fmt.Errorf("battery level must be 0 to 95%%")
	}
	if r.RuntimeBelow < 0 || r.RuntimeBelow > 240 {
		return fmt.Errorf("runtime must be 0 to 240 minutes")
	}
	if r.OnBatteryFor < 0 || r.OnBatteryFor > 1440 {
		return fmt.Errorf("time on battery must be 0 to 1440 minutes")
	}
	if r.VMTimeout < 0 || r.VMTimeout > 600 || r.ContainerTimeout < 0 || r.ContainerTimeout > 600 {
		return fmt.Errorf("stop timeouts must be 0 to 600 seconds")
	}
	return nil
}

// addr is host:port of the UPS server for the mode.
func (s Settings) addr() string {
	host, port := s.Host, s.Port
	if s.Mode == ModeUSB {
		host = "127.0.0.1"
	}
	if port == 0 {
		port = 3493
		if s.Mode == ModeApcupsd {
			port = 3551
		}
	}
	return net.JoinHostPort(host, fmt.Sprint(port))
}

// Status is one reading of the UPS, normalized from NUT or apcupsd.
type Status struct {
	T         time.Time         `json:"t"`
	Name      string            `json:"name,omitempty"` // NUT UPS name
	Model     string            `json:"model,omitempty"`
	Maker     string            `json:"maker,omitempty"`
	Serial    string            `json:"serial,omitempty"`
	Flags     []string          `json:"flags"`          // NUT status words: OL OB LB CHRG DISCHRG RB OVER FSD BYPASS ...
	OnBattery bool              `json:"onBattery"`      // OB
	LowBatt   bool              `json:"lowBattery"`     // LB
	Charge    float64           `json:"charge"`         // battery %, -1 unknown
	Runtime   int               `json:"runtime"`        // seconds left, -1 unknown
	Load      float64           `json:"load"`           // percent of capacity, -1 unknown
	InputV    float64           `json:"inputVoltage"`   // 0 unknown
	OutputV   float64           `json:"outputVoltage"`  // 0 unknown
	BatteryV  float64           `json:"batteryVoltage"` // 0 unknown
	Nominal   float64           `json:"nominalPower"`   // watts, 0 unknown
	Power     float64           `json:"power"`          // watts drawn (reported, or load x nominal), 0 unknown
	Raw       map[string]string `json:"raw,omitempty"`  // every variable the server sent
}

// Has reports whether a NUT status word is set.
func (s Status) Has(flag string) bool { return slices.Contains(s.Flags, flag) }

// Summary is a one-line description: "On battery, 64%, 12 min left, load 31%".
func (s Status) Summary() string {
	parts := []string{"Online"}
	switch {
	case s.Has("FSD"):
		parts[0] = "Forced shutdown"
	case s.OnBattery:
		parts[0] = "On battery"
	case s.Has("BYPASS"):
		parts[0] = "On bypass"
	case !s.Has("OL"):
		parts[0] = strings.Join(s.Flags, " ")
	}
	if s.Charge >= 0 {
		parts = append(parts, fmt.Sprintf("battery %.0f%%", s.Charge))
	}
	if s.Runtime >= 0 {
		parts = append(parts, fmtDur(time.Duration(s.Runtime)*time.Second)+" left")
	}
	if s.Load >= 0 {
		parts = append(parts, fmt.Sprintf("load %.0f%%", s.Load))
	}
	if s.LowBatt {
		parts = append(parts, "low battery")
	}
	if s.Has("RB") {
		parts = append(parts, "replace battery")
	}
	if s.Has("OVER") {
		parts = append(parts, "overloaded")
	}
	return strings.Join(parts, ", ")
}

func fmtDur(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	default:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
}
