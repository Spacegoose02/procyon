package network

import (
	"bytes"
	"fmt"
	"net"
	"os/exec"
	"strings"
)

// Host access for macvlan networks.
//
// The Linux kernel never lets a macvlan child talk to its own parent
// interface, so by default the server can't reach apps on a macvlan network
// (and those apps can't reach the server). This is the classic "my app on
// br0 can't talk to Procyon / other bridge apps" problem. The fix, which
// Unraid calls "Host access to custom networks", is a macvlan interface on
// the host itself ("shim") with an address reserved in the network, plus a
// route to the container range through it.

// shimName is the host interface for a network: pcy- plus 8 ID characters
// (Linux interface names max out at 15).
func shimName(id string) string {
	if len(id) > 8 {
		id = id[:8]
	}
	return "pcy-" + id
}

func shimUp(id string) bool {
	ifc, err := net.InterfaceByName(shimName(id))
	return err == nil && ifc.Flags&net.FlagUp != 0
}

// shimCommands lists the `ip` commands that build the shim for n.
func shimCommands(n Network) ([][]string, error) {
	if n.Parent == "" || n.IPRange == "" || n.HostAccess == "" {
		return nil, fmt.Errorf("network %s has no parent, IP range or host address", n.Name)
	}
	if !ifnameRe.MatchString(n.Parent) {
		return nil, fmt.Errorf("parent interface %q is not valid", n.Parent)
	}
	if parseIP4(n.HostAccess) == nil {
		return nil, fmt.Errorf("host access address %q is not valid", n.HostAccess)
	}
	if _, err := parseCIDR4(n.IPRange); err != nil {
		return nil, err
	}
	shim := shimName(n.ID)
	return [][]string{
		{"link", "add", shim, "link", n.Parent, "type", "macvlan", "mode", "bridge"},
		{"addr", "add", n.HostAccess + "/32", "dev", shim},
		{"link", "set", shim, "up"},
		{"route", "replace", n.IPRange, "dev", shim},
	}, nil
}

// setupShim (re)creates the host shim for n. It is idempotent.
func setupShim(n Network) error {
	cmds, err := shimCommands(n)
	if err != nil {
		return err
	}
	_ = removeShim(n.ID)
	for _, c := range cmds {
		if out, err := runIP(c...); err != nil {
			_ = removeShim(n.ID)
			return fmt.Errorf("ip %s: %s", strings.Join(c, " "), out)
		}
	}
	return nil
}

func removeShim(id string) error {
	if _, err := net.InterfaceByName(shimName(id)); err != nil {
		return nil
	}
	out, err := runIP("link", "del", shimName(id))
	if err != nil {
		return fmt.Errorf("ip link del: %s", out)
	}
	return nil
}

var runIP = func(args ...string) (string, error) {
	cmd := exec.Command("ip", args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	s := strings.TrimSpace(out.String())
	if err != nil && s == "" {
		s = err.Error()
	}
	return s, err
}
