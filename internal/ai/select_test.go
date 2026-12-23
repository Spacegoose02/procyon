package ai_test

import (
	"encoding/json"
	"testing"

	"github.com/Spacegoose02/procyon/internal/ai"
	"github.com/Spacegoose02/procyon/internal/appdata"
	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/backups"
	"github.com/Spacegoose02/procyon/internal/bulk"
	"github.com/Spacegoose02/procyon/internal/bundles"
	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/configbackup"
	"github.com/Spacegoose02/procyon/internal/doctor"
	"github.com/Spacegoose02/procyon/internal/files"
	"github.com/Spacegoose02/procyon/internal/firstrun"
	"github.com/Spacegoose02/procyon/internal/fun"
	"github.com/Spacegoose02/procyon/internal/layout"
	"github.com/Spacegoose02/procyon/internal/logs"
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
	"github.com/Spacegoose02/procyon/internal/shares"
	"github.com/Spacegoose02/procyon/internal/storage"
	"github.com/Spacegoose02/procyon/internal/terminal"
	"github.com/Spacegoose02/procyon/internal/themes"
	"github.com/Spacegoose02/procyon/internal/updates"
	"github.com/Spacegoose02/procyon/internal/ups"
	"github.com/Spacegoose02/procyon/internal/users"
	"github.com/Spacegoose02/procyon/internal/vms"
)

// full is an assistant with every feature's real tools. The modules are
// empty: only names, descriptions and schemas are looked at.
func full(t *testing.T) *ai.Module {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := ai.New(dir, &apps.Manager{Dir: dir + "/apps"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	mod.Collect(&appdata.Module{}, &backups.Module{}, &bulk.Module{}, &bundles.Module{}, &configbackup.Module{}, &doctor.Module{},
		&files.Module{}, &firstrun.Module{}, &fun.Module{}, &layout.Module{}, &logs.Module{}, &migrate.Module{}, &monitor.Module{},
		&netmounts.Module{}, &network.Module{}, &notify.Module{}, &plugins.Module{}, &proxy.Module{}, &registries.Module{},
		&remote.Module{}, &scripts.Module{}, &shares.Module{}, &storage.Module{}, &terminal.Module{}, &themes.Module{},
		&updates.Module{}, &ups.Module{}, &users.Module{}, &vms.Module{})
	return mod
}

func TestSelectRealTools(t *testing.T) {
	mod := full(t)
	all := mod.Tools()
	sum := 0
	for _, tl := range all {
		sum += ai.ToolSize(tl)
	}
	t.Logf("all: %d tools, %d bytes", len(all), sum)
	for q, want := range map[string][]string{
		"What's running right now?":                                   {"list_apps"},
		"Install Jellyfin with my GPU":                                {"list_store_templates", "open_install_form"},
		"Why is Sonarr crashing?":                                     {"app_logs"},
		"Create a share called photos for my family":                  {"shares_create", "shares_list"},
		"Mount a folder from my NAS":                                  {"netmounts_add", "netmounts_list"},
		"back up my appdata every night":                              {"backups_save", "backups_list"},
		"restore yesterday's backup of immich":                        {"backups_restore", "backups_snapshots"},
		"How much disk space is left?":                                {"storage_disks"},
		"add my new drive to the pool":                                {"storage_pool_add_disk", "storage_pool", "storage_format"},
		"run a parity sync":                                           {"storage_parity_run"},
		"make jellyfin reachable at movies.example.com":               {"proxy_route_set"},
		"connect to my server from my phone when I'm away with a VPN": {"remote_status", "remote_wireguard_add_peer"},
		"change the port in sonarr's config file":                     {"files_read", "files_edit"},
		"delete the folder /srv/old":                                  {"files_delete"},
		"permission denied when nextcloud writes to its data":         {"files_set_permissions", "appdata_fix_owner"},
		"run df -h in the terminal":                                   {"terminal_run"},
		"are there any updates?":                                      {"updates_check", "updates_list"},
		"roll back immich to the previous version":                    {"updates_rollback"},
		"add a user for my daughter":                                  {"users_create"},
		"send me a Discord message when a disk fails":                 {"notify_channels"},
		"create a Windows VM":                                         {"vms_create", "vms_isos"},
		"what happens when the power goes out?":                       {"ups_status", "ups_set_rules"},
		"why is the server so slow today?":                            {"monitor_now", "monitor_history"},
		"switch to a dark theme":                                      {"themes_apply", "themes_list"},
		"stop all apps":                                               {"apps_stop_all"},
		"move my apps over from CasaOS":                               {"migrate_casaos_scan", "migrate_casaos_app"},
		"set a static IP address for the server":                      {"network_host_set_ipv4"},
		"install a media server with sonarr and radarr":               {"bundles_install", "bundles_list"},
		"write a script that runs every sunday":                       {"scripts_save"},
	} {
		for prov, budget := range map[string]int{"ollama": ai.OllamaToolBudget, "claude": ai.ClaudeToolBudget} {
			msgs := []ai.Message{{Role: "user", Text: q}}
			got := ai.SelectTools(all, msgs, budget)
			if prov == "claude" {
				got = ai.SelectStable(all, msgs)
			}
			has, size := map[string]bool{}, 0
			for _, tl := range got {
				has[tl.Name] = true
				size += ai.ToolSize(tl)
			}
			if size > budget {
				t.Errorf("%q: %d bytes, over the %s budget", q, size, prov)
			}
			for _, w := range want {
				if !has[w] {
					t.Errorf("%s: %q lacks %s; got %d tools, %d bytes: %v", prov, q, w, len(got), size, keys(has))
				}
			}
			if testing.Verbose() {
				t.Logf("%s %q: %d tools, %d bytes", prov, q, len(got), size)
			}
		}
	}
}

func keys(m map[string]bool) []string {
	var r []string
	for k := range m {
		r = append(r, k)
	}
	return r
}

func TestSelectFollowsTheConversation(t *testing.T) {
	all := full(t).Tools()
	has := func(msgs []ai.Message, name string) bool {
		for _, tl := range ai.SelectTools(all, msgs, ai.OllamaToolBudget) {
			if tl.Name == name {
				return true
			}
		}
		return false
	}
	// "Yes" keeps what the assistant offered in reach.
	msgs := []ai.Message{{Role: "user", Text: "hello"}, {Role: "assistant", Text: "Hi! Shall I set up a WireGuard VPN?"}, {Role: "user", Text: "yes please"}}
	if !has(msgs, "remote_wireguard_add_peer") {
		t.Error("follow-up lost the WireGuard tools")
	}
	// Tools the model looked up or used stay.
	found, _ := json.Marshal([]map[string]string{{"name": "ups_set_rules"}})
	msgs = []ai.Message{{Role: "user", Text: "hello"}, {Role: "assistant", Calls: []ai.Call{{ID: "1", Name: "find_tools"}, {ID: "2", Name: "themes_list"}}},
		{Role: "tool", Results: []ai.Result{{ID: "1", Name: "find_tools", Output: string(found)}, {ID: "2", Name: "themes_list"}}}}
	if !has(msgs, "ups_set_rules") || !has(msgs, "themes_list") {
		t.Error("found or used tools were dropped")
	}
}
