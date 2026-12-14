package network

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Module serves /api/network/*.
type Module struct {
	Apps *apps.Manager
	// Dir holds network-pending.json (an unconfirmed server IP change).
	Dir string
	// WebPort moves Procyon's web UI to another port (nil: not offered).
	WebPort *WebPort
	mu      sync.Mutex

	env        *hostEnv // nil = the real system
	hmu        sync.Mutex
	pending    *pendingFile
	pendingErr string
	lastRevert string
	timer      *time.Timer
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/network/networks", authed(m.list))
	mux.Handle("POST /api/network/networks", authed(m.create))
	mux.Handle("GET /api/network/networks/{name}", authed(m.get))
	mux.Handle("DELETE /api/network/networks/{name}", authed(m.remove))
	mux.Handle("GET /api/network/interfaces", authed(m.interfaces))
	mux.Handle("POST /api/network/restore", authed(m.restore))
	m.hostRoutes(mux, authed)
	mux.Handle("GET /api/network/webport", authed(m.getWebPort))
	mux.Handle("PUT /api/network/webport", authed(m.putWebPort))
}

// RestoreAtBoot rebuilds host access shims once Docker answers. Run it in a
// goroutine from main.
func (m *Module) RestoreAtBoot() {
	m.resumePending() // revert an unconfirmed server IP change
	for i := 0; i < 30; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := m.Restore(ctx)
		cancel()
		if err == nil {
			return
		}
		if strings.HasPrefix(err.Error(), "host access:") {
			log.Printf("network: %v", err)
			return
		}
		time.Sleep(10 * time.Second) // Docker not up yet
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	nets, err := m.List(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, nets)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	n, err := m.Get(r.Context(), r.PathValue("name"))
	if errors.Is(err, ErrNotFound) {
		writeErr(w, 404, err)
		return
	}
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, n)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	var s Spec
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&s); err != nil {
		writeErr(w, 400, err)
		return
	}
	n, err := m.Create(r.Context(), s)
	if err != nil {
		if n != nil { // created, host access failed
			writeJSON(w, 200, map[string]any{"network": n, "warning": err.Error()})
			return
		}
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"network": n})
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	err := m.Remove(r.Context(), r.PathValue("name"))
	switch {
	case errors.Is(err, ErrNotFound):
		writeErr(w, 404, err)
	case err != nil:
		writeErr(w, 409, err)
	default:
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

func (m *Module) restore(w http.ResponseWriter, r *http.Request) {
	if err := m.Restore(r.Context()); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// Interface is a host NIC that can parent a macvlan/ipvlan network, with
// suggested settings for the form.
type Interface struct {
	Name    string   `json:"name"`
	MAC     string   `json:"mac,omitempty"`
	Addrs   []string `json:"addrs"`
	Default bool     `json:"default,omitempty"` // carries the default route
	// Suggestions for a LAN network on this interface.
	Subnet  string `json:"subnet,omitempty"`
	Gateway string `json:"gateway,omitempty"`
	IPRange string `json:"ipRange,omitempty"`
}

func (m *Module) interfaces(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, hostInterfaces())
}

// skipIface hides virtual interfaces that can't sensibly parent a network.
func skipIface(name string) bool {
	for _, p := range []string{"lo", "docker", "br-", "veth", "ifb", "dummy", "pcy-", "virbr", "vnet", "tap", "tun", "wg", "tailscale", "zt", "cni", "flannel", "kube"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func hostInterfaces() []Interface {
	gws := defaultGateways("/proc/net/route")
	ifs, _ := net.Interfaces()
	res := []Interface{}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagLoopback != 0 || skipIface(ifc.Name) {
			continue
		}
		it := Interface{Name: ifc.Name, MAC: ifc.HardwareAddr.String(), Addrs: []string{}}
		gw, isDefault := gws[ifc.Name]
		it.Default = isDefault
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			it.Addrs = append(it.Addrs, ipn.String())
			if it.Subnet == "" {
				sub := &net.IPNet{IP: ipn.IP.To4().Mask(ipn.Mask), Mask: ipn.Mask}
				it.Subnet = sub.String()
				if gw != "" && sub.Contains(net.ParseIP(gw)) {
					it.Gateway = gw
				}
				it.IPRange = SuggestRange(it.Subnet)
			}
		}
		res = append(res, it)
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].Default != res[j].Default {
			return res[i].Default
		}
		return res[i].Name < res[j].Name
	})
	return res
}

// defaultGateways reads /proc/net/route and returns interface -> gateway
// for default routes.
func defaultGateways(path string) map[string]string {
	res := map[string]string{}
	b, err := os.ReadFile(path)
	if err != nil {
		return res
	}
	for i, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 3 || f[1] != "00000000" {
			continue
		}
		v, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil {
			continue
		}
		ip := make(net.IP, 4)
		binary.LittleEndian.PutUint32(ip, uint32(v))
		if _, ok := res[f[0]]; !ok {
			res[f[0]] = ip.String()
		}
	}
	return res
}
