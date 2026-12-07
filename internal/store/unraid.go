package store

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Unraid Docker template (Community Applications) XML.
type unraidXML struct {
	Name       string `xml:"Name"`
	Repository string `xml:"Repository"`
	Network    string `xml:"Network"`
	Privileged string `xml:"Privileged"`
	Project    string `xml:"Project"`
	Support    string `xml:"Support"`
	Overview   string `xml:"Overview"`
	Category   string `xml:"Category"`
	WebUI      string `xml:"WebUI"`
	Icon       string `xml:"Icon"`
	Configs    []struct {
		Name        string `xml:"Name,attr"`
		Target      string `xml:"Target,attr"`
		Default     string `xml:"Default,attr"`
		Mode        string `xml:"Mode,attr"`
		Description string `xml:"Description,attr"`
		Type        string `xml:"Type,attr"`
		Required    string `xml:"Required,attr"`
		Mask        string `xml:"Mask,attr"`
		Value       string `xml:",chardata"`
	} `xml:"Config"`
}

var (
	webuiRe   = regexp.MustCompile(`\[PORT:(\d+)\]([^\s]*)`)
	unraidTag = regexp.MustCompile(`\[/?[a-zA-Z]+\]`)
	appdataRe = regexp.MustCompile(`^/mnt/(user|cache|[a-z0-9_-]+)/appdata(/|$)`)
	nonName   = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// SafeName turns a display name into a valid app name.
func SafeName(s string) string {
	n := strings.Trim(nonName.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-"), "-_")
	if len(n) > 63 {
		n = n[:63]
	}
	return n
}

// mapHostPath rewrites Unraid share paths to Procyon placeholders.
func mapHostPath(p string) string {
	if appdataRe.MatchString(p) {
		return appdataRe.ReplaceAllString(p, "{{APPDATA}}$2")
	}
	return p
}

// unraidRetired reports whether a template is marked deprecated or
// blacklisted, which Unraid hides from its store.
func unraidRetired(data []byte) bool {
	var x struct {
		Deprecated string `xml:"Deprecated"`
		Blacklist  string `xml:"Blacklist"`
	}
	if xml.Unmarshal(data, &x) != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(x.Deprecated), "true") || strings.EqualFold(strings.TrimSpace(x.Blacklist), "true")
}

// ParseUnraid converts an Unraid XML template into a Procyon template.
func ParseUnraid(data []byte) (*Template, error) {
	var x unraidXML
	if err := xml.Unmarshal(data, &x); err != nil {
		return nil, fmt.Errorf("unraid template: %v", err)
	}
	if x.Repository == "" {
		return nil, fmt.Errorf("unraid template has no <Repository>")
	}
	t := &Template{}
	t.Title = strings.TrimSpace(x.Name)
	t.Name = SafeName(x.Name)
	t.Image = strings.TrimSpace(x.Repository)
	t.Icon = strings.TrimSpace(x.Icon)
	t.Project = strings.TrimSpace(x.Project)
	t.Description = strings.TrimSpace(unraidTag.ReplaceAllString(x.Overview, " "))
	t.Category = unraidCategory(x.Category)
	t.Privileged = strings.EqualFold(x.Privileged, "true")
	switch n := strings.ToLower(strings.TrimSpace(x.Network)); n {
	case "", "bridge":
	case "host", "none":
		t.Network = n
	default:
		t.Network = strings.TrimSpace(x.Network)
	}

	webContainerPort, webPath := 0, ""
	if m := webuiRe.FindStringSubmatch(x.WebUI); m != nil {
		webContainerPort, _ = strconv.Atoi(m[1])
		webPath = m[2]
		if webPath == "/" {
			webPath = ""
		}
	}

	for _, c := range x.Configs {
		val := strings.TrimSpace(c.Value)
		if val == "" {
			val = strings.TrimSpace(c.Default)
		}
		required := strings.EqualFold(c.Required, "true")
		desc := strings.TrimSpace(unraidTag.ReplaceAllString(c.Description, " "))
		switch strings.ToLower(c.Type) {
		case "port":
			cp, err := strconv.Atoi(strings.TrimSpace(c.Target))
			if err != nil {
				continue
			}
			hp, _ := strconv.Atoi(val)
			proto := strings.ToLower(c.Mode)
			if proto != "udp" {
				proto = "tcp"
			}
			t.Ports = append(t.Ports, apps.Port{Host: hp, Container: cp, Protocol: proto, Label: c.Name, Desc: desc})
			if cp == webContainerPort {
				t.WebUIPort = hp
			}
		case "path":
			if val == "" && !required {
				// Optional path left empty: keep it visible but unset.
				t.Volumes = append(t.Volumes, apps.Volume{Container: c.Target, Label: c.Name, Desc: desc})
				continue
			}
			t.Volumes = append(t.Volumes, apps.Volume{Host: mapHostPath(val), Container: c.Target,
				ReadOnly: strings.HasPrefix(strings.ToLower(c.Mode), "ro"), Label: c.Name, Desc: desc})
		case "variable":
			v := val
			if strings.EqualFold(c.Target, "TZ") || v == "America/New_York" && strings.EqualFold(c.Target, "TZ") {
				v = "{{TZ}}"
			}
			t.Env = append(t.Env, apps.Env{Key: c.Target, Value: v, Label: c.Name, Desc: desc, Secret: strings.EqualFold(c.Mask, "true")})
		case "device":
			dev := val
			if dev == "" {
				dev = strings.TrimSpace(c.Target)
			}
			// GPUs are offered through Procyon's GPU picker instead.
			if strings.HasPrefix(dev, "/dev/dri") || strings.HasPrefix(c.Target, "/dev/dri") {
				continue
			}
			if val == "" && !required {
				continue
			}
			t.Devices = append(t.Devices, dev)
		}
	}
	if t.WebUIPort == 0 && t.Network == "host" {
		t.WebUIPort = webContainerPort
	}
	t.WebUIPath = webPath
	return t, nil
}

func unraidCategory(c string) string {
	f := strings.Fields(c)
	if len(f) == 0 {
		return ""
	}
	cat := strings.TrimSuffix(strings.SplitN(f[0], ":", 2)[0], ":")
	switch cat {
	case "MediaServer", "MediaApp":
		return "Media"
	case "HomeAutomation":
		return "Home"
	case "Productivity", "Tools", "Network", "Security", "Backup", "Cloud", "Downloaders", "GameServers", "Other":
		return strings.TrimSuffix(cat, "s")
	}
	return cat
}
