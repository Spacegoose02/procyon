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
