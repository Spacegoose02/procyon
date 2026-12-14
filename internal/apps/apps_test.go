package apps

import (
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	good := App{Name: "jellyfin", Image: "jellyfin/jellyfin:latest",
		Ports:   []Port{{Host: 8096, Container: 8096}},
		Volumes: []Volume{{Host: "/srv/appdata/jellyfin", Container: "/config"}},
		Env:     []Env{{Key: "TZ", Value: "America/New_York"}}}
	good.Normalize()
	if err := good.Validate(); err != nil {
		t.Fatalf("expected valid, got %v", err)
	}
	bad := []App{
		{Name: "Bad Name", Image: "x"},
		{Name: "a", Image: "img; rm -rf /"},
		{Name: "a", Image: "x", Volumes: []Volume{{Host: "relative", Container: "/c"}}},
		{Name: "a", Image: "x", Volumes: []Volume{{Host: "/a/../etc", Container: "/c"}}},
		{Name: "a", Image: "x", Env: []Env{{Key: "1BAD"}}},
		{Name: "a", Image: "x", GPU: "voodoo"},
		{Name: "a", Image: "x", Ports: []Port{{Host: 80, Container: 80}, {Host: 80, Container: 81}}},
		{Name: "a", Image: "x", Devices: []string{"/etc/passwd"}},
	}
	for i, b := range bad {
		b.Normalize()
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
}

func TestComposeGPU(t *testing.T) {
	a := App{Name: "plex", Image: "plexinc/pms-docker", GPU: GPUNvidia, Network: "host",
		Ports: []Port{{Host: 32400, Container: 32400}}}
	a.Normalize()
	b, err := a.RenderCompose(false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"driver: nvidia", "network_mode: host", "NVIDIA_VISIBLE_DEVICES: all", "io.procyon.app: plex", "name: procyon-plex"} {
		if !strings.Contains(s, want) {
			t.Errorf("compose missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "32400:32400") {
		t.Errorf("host network should not publish ports:\n%s", s)
	}

	a = App{Name: "jf", Image: "jellyfin/jellyfin", GPU: GPUAMD, Ports: []Port{{Host: 8096, Container: 8096}}}
	a.Normalize()
	b, _ = a.RenderCompose(true)
	s = string(b)
	for _, want := range []string{"/dev/dri:/dev/dri", "/dev/kfd:/dev/kfd", "8096:8096/tcp", "restart: unless-stopped"} {
		if !strings.Contains(s, want) {
			t.Errorf("compose missing %q:\n%s", want, s)
		}
	}
}

func TestValidateNetworking(t *testing.T) {
	ok := []App{
		{Name: "a", Image: "x", Network: "br0", IPv4: "192.168.1.200", MAC: "02:42:C0:A8:01:C8"},
		{Name: "a", Image: "x", Network: "bridge"},
		{Name: "a", Image: "x", ExtraNetworks: []string{"proxy"}},
		{Name: "a", Image: "x", Network: "apps", ExtraNetworks: []string{"proxy", "apps", " proxy "}},
	}
	for i, a := range ok {
		a.Normalize()
		if err := a.Validate(); err != nil {
			t.Errorf("ok case %d: %v", i, err)
		}
	}
	bad := []App{
		{Name: "a", Image: "x", IPv4: "192.168.1.5"},                      // static IP on default bridge
		{Name: "a", Image: "x", Network: "host", IPv4: "192.168.1.5"},     // static IP on host
		{Name: "a", Image: "x", Network: "br0", IPv4: "192.168.1"},        // malformed
		{Name: "a", Image: "x", Network: "br0", IPv4: "fe80::1"},          // IPv6
		{Name: "a", Image: "x", Network: "br0", IPv4: "1.2.3.4 --rm"},     // injection
		{Name: "a", Image: "x", Network: "br0", MAC: "zz:42:c0:a8:01:c8"}, // bad MAC
		{Name: "a", Image: "x", Network: "br0", MAC: "01:00:5e:00:00:01"}, // multicast
		{Name: "a", Image: "x", Network: "host", MAC: "02:42:c0:a8:01:c8"},
		{Name: "a", Image: "x", Network: "host", ExtraNetworks: []string{"proxy"}},
		{Name: "a", Image: "x", ExtraNetworks: []string{"host"}},
		{Name: "a", Image: "x", ExtraNetworks: []string{"-bad"}},
		{Name: "a", Image: "x", Network: "-o=evil"},
	}
	for i, a := range bad {
		a.Normalize()
		if err := a.Validate(); err == nil {
			t.Errorf("bad case %d: expected error", i)
		}
	}
}

func TestComposeNetworks(t *testing.T) {
	render := func(a App) string {
		t.Helper()
		a.Normalize()
		if err := a.Validate(); err != nil {
			t.Fatal(err)
		}
		b, err := a.RenderCompose(false)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Default bridge: no networks section at all (compose's own default).
	s := render(App{Name: "a", Image: "x", Network: "bridge", Ports: []Port{{Host: 80, Container: 80}}})
	if strings.Contains(s, "networks:") || !strings.Contains(s, "80:80/tcp") {
		t.Errorf("bridge app:\n%s", s)
	}

	// Macvlan-style network with static IP and MAC.
	s = render(App{Name: "pihole", Image: "pihole/pihole", Network: "br0", IPv4: "192.168.1.53", MAC: "02:42:c0:a8:01:35"})
	for _, want := range []string{"ipv4_address: 192.168.1.53", "mac_address: 02:42:c0:a8:01:35", "br0:\n        external: true"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "gw_priority") {
		t.Errorf("single network should not set priority:\n%s", s)
	}

	// Default bridge plus a shared proxy network.
	s = render(App{Name: "npm", Image: "jc21/nginx-proxy-manager", ExtraNetworks: []string{"proxy"}})
	for _, want := range []string{"default:\n                gw_priority: 100", "proxy: {}", "proxy:\n        external: true"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "default:\n        external") {
		t.Errorf("default network must not be external:\n%s", s)
	}
}

func TestWidgetValidate(t *testing.T) {
	var none *Widget
	if err := none.Validate(); err != nil {
		t.Error(err)
	}
	if err := (&Widget{Path: "/procyon-widget.json?x=1", Refresh: 30}).Validate(); err != nil {
		t.Error(err)
	}
	for _, w := range []Widget{{Path: "widget.json"}, {Path: "/a b"}, {Path: "/w", Port: 70000}, {Path: "/w", Refresh: -1}} {
		if err := w.Validate(); err == nil {
			t.Errorf("%+v: expected error", w)
		}
	}
	a := App{WebUIPort: 8080, Widget: &Widget{Path: "/w"}}
	if a.WidgetPort() != 8080 {
		t.Error("default widget port")
	}
	a.Widget.Port = 9000
	if a.WidgetPort() != 9000 {
		t.Error("widget port override")
	}
}

func TestImages(t *testing.T) {
	a := App{Name: "x", Image: "nginx:1"}
	if got := a.Images(); len(got) != 1 || got[0] != "nginx:1" {
		t.Fatalf("%v", got)
	}
	s := App{Name: "s", Compose: "services:\n  db:\n    image: postgres:16\n  web:\n    image: ghcr.io/a/b\n  worker:\n    image: ghcr.io/a/b\n"}
	if got := s.Images(); len(got) != 2 || got[0] != "ghcr.io/a/b" || got[1] != "postgres:16" {
		t.Fatalf("%v", got)
	}
}

func TestHostPathsAndRepoint(t *testing.T) {
	a := App{Name: "x", Image: "x", Volumes: []Volume{{Host: "/DATA/AppData/x/config", Container: "/config"}, {Host: "/DATA/AppData/x2", Container: "/b"}, {Host: "/mnt/media", Container: "/media"}}}
	if got := a.HostPaths(); strings.Join(got, ",") != "/DATA/AppData/x/config,/DATA/AppData/x2,/mnt/media" {
		t.Fatalf("paths %v", got)
	}
	b := a.Repoint("/DATA/AppData/x", "/srv/appdata/x")
	if b.Volumes[0].Host != "/srv/appdata/x/config" || b.Volumes[1].Host != "/DATA/AppData/x2" || a.Volumes[0].Host != "/DATA/AppData/x/config" {
		t.Fatalf("repoint %+v (orig %+v)", b.Volumes, a.Volumes)
	}

	s := App{Name: "s", Compose: "services:\n  db:\n    image: postgres\n    volumes:\n      - /DATA/AppData/imm/pg:/var/lib/postgresql/data\n      - type: bind\n        source: \"/DATA/AppData/imm\"\n        target: /x\n      - /DATA/AppData/immich2:/y\n      - named:/z\n    environment:\n      UPLOAD: /DATA/AppData/imm/up\n"}
	if got := s.HostPaths(); strings.Join(got, ",") != "/DATA/AppData/imm,/DATA/AppData/imm/pg,/DATA/AppData/immich2" {
		t.Fatalf("stack paths %v", got)
	}
	r := s.Repoint("/DATA/AppData/imm", "/srv/appdata/imm")
	for _, want := range []string{"- /srv/appdata/imm/pg:/var", `source: "/srv/appdata/imm"`, "/DATA/AppData/immich2:/y", "UPLOAD: /srv/appdata/imm/up"} {
		if !strings.Contains(r.Compose, want) {
			t.Fatalf("missing %q in\n%s", want, r.Compose)
		}
	}
}
