package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Spacegoose02/procyon/internal/config"
)

// setupCodeCmd prints the one-time setup code. The installer, the ISO's
// first boot and scripts/proxmox.sh read it from standard output.
func setupCodeCmd() int {
	data := flag.String("data", env("PROCYON_DATA", "/var/lib/procyon"), "Procyon state folder")
	flag.Parse()
	code, err := config.ReadSetupCode(*data)
	if os.IsPermission(err) {
		err = fmt.Errorf("%w (run it as root: sudo procyon setup-code)", err)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(code)
	return 0
}

// issueFile is shown above the login prompt on the server's own screen
// (agetty reads /etc/issue.d; it skips /run/issue.d when /etc/issue exists).
// The underscore sorts it after the ISO's procyon.issue, which has the web
// address. PROCYON_ISSUE_FILE overrides it (for development).
func issueFile() string { return env("PROCYON_ISSUE_FILE", "/etc/issue.d/procyon_setup.issue") }

// showCodeOnConsole puts the setup code on the console login screen, or
// takes it away when code is empty. Best effort: the code can always be read
// with "procyon setup-code".
func showCodeOnConsole(p, code string) {
	if code == "" {
		if os.Remove(p) != nil {
			return // wasn't there
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return
		}
		text := "Procyon setup code: " + code + "\nEnter it in the browser to create the admin password.\n\n"
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil { // root only, like the code itself
			log.Printf("showing the setup code on the console: %v", err)
			return
		}
	}
	if strings.HasPrefix(p, "/etc/") { // not a development copy
		_ = exec.Command("agetty", "--reload").Run() // redraw waiting login prompts
	}
}
