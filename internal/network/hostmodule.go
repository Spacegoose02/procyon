package network

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// PendingInfo describes an IP change waiting for confirmation.
type PendingInfo struct {
	Interface   string    `json:"interface"`
	Deadline    time.Time `json:"deadline"`
	SecondsLeft int       `json:"secondsLeft"`
	// NewAddress is the server's address after the change (static), or the
	// address DHCP handed out if Procyon saw one. "" if unknown yet.
	NewAddress string `json:"newAddress,omitempty"`
	// ConfirmURL opens a small page on the new address that keeps the change.
	ConfirmURL string `json:"confirmUrl,omitempty"`
	Token      string `json:"token,omitempty"`
	Error      string `json:"error,omitempty"`
}

// pendingFile is what's saved to disk so a restart still reverts.
type pendingFile struct {
	Token      string     `json:"token"`
	Interface  string     `json:"interface"`
	Deadline   time.Time  `json:"deadline"`
	NewAddress string     `json:"newAddress,omitempty"`
	Port       string     `json:"port,omitempty"`
	Undo       hostSteps  `json:"undo"`
	Change     HostChange `json:"change"`
}

func (m *Module) hostEnv() *hostEnv {
	if m.env != nil {
		return m.env
	}
	return defaultEnv
}

func (m *Module) pendingPath() string { return filepath.Join(m.Dir, "network-pending.json") }

func (m *Module) savePending(p *pendingFile) error {
	if m.Dir == "" {
		return nil
	}
	b, _ := json.Marshal(p)
	tmp := m.pendingPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.pendingPath())
}

func (m *Module) info(withToken bool) *PendingInfo {
	p := m.pending
	if p == nil {
		return nil
	}
	in := &PendingInfo{Interface: p.Interface, Deadline: p.Deadline, NewAddress: p.NewAddress, Error: m.pendingErr,
		SecondsLeft: max(0, int(time.Until(p.Deadline).Seconds()))}
	if withToken {
		in.Token = p.Token
		if p.NewAddress != "" {
			host := strings.SplitN(p.NewAddress, "/", 2)[0]
			hp := host
			if p.Port != "" && p.Port != "80" {
				hp = net.JoinHostPort(host, p.Port)
			}
			in.ConfirmURL = "http://" + hp + "/api/network/host/confirm?token=" + p.Token
		}
	}
	return in
}

// HostState returns the server's network settings.
func (m *Module) HostState(ctx context.Context, localIP string) HostState {
	st := m.hostEnv().ReadHost(ctx, localIP)
	m.hmu.Lock()
	st.Pending = m.info(true)
	m.hmu.Unlock()
	return st
}

// ApplyHost changes the server's network. DNS-only changes apply at once.
// IP changes apply a second later (so this response reaches the browser)
// and revert after RevertAfter seconds unless ConfirmHost is called.
// port is the port Procyon listens on, for the confirm link.
func (m *Module) ApplyHost(ctx context.Context, c HostChange, port string) (*PendingInfo, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	e := m.hostEnv()
	if _, err := net.InterfaceByName(c.Interface); err != nil && e == defaultEnv {
		return nil, fmt.Errorf("interface %q not found", c.Interface)
	}
	m.hmu.Lock()
	defer m.hmu.Unlock()
	if m.pending != nil {
		return nil, errors.New("another change is waiting for confirmation; keep or revert it first")
	}
	b := e.detect(ctx, c.Interface)
	if b.name == "" {
		return nil, fmt.Errorf("%s is %s", c.Interface, b.reason)
	}
	if c.IPv4 != nil && c.IPv4.Method == "static" && c.IPv4.Gateway == "" {
		return nil, errors.New("a static address needs a gateway (your router), or the server loses internet access")
	}
	do, undo, err := e.plan(ctx, b, c)
	if err != nil {
		return nil, err
	}
	if c.IPv4 == nil {
		// DNS only: can't cut off the browser, so no confirm step.
		if err := e.exec(ctx, do); err != nil {
			_ = e.exec(context.WithoutCancel(ctx), undo)
			return nil, fmt.Errorf("changing DNS failed and was undone: %w", err)
		}
		return nil, nil
	}
	p := &pendingFile{Token: newToken(), Interface: c.Interface, Port: port, Undo: undo, Change: c,
		Deadline: time.Now().Add(RevertAfter * time.Second)}
	if c.IPv4.Method == "static" {
		p.NewAddress = c.IPv4.Address
	}
	if err := m.savePending(p); err != nil {
		return nil, fmt.Errorf("saving the undo information failed, nothing was changed: %w", err)
	}
	m.pending, m.pendingErr, m.lastRevert = p, "", ""
	m.armRevert(p)
	go func() {
		time.Sleep(time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		err := e.exec(ctx, do)
		m.hmu.Lock()
		defer m.hmu.Unlock()
		if m.pending != p {
			return
		}
		if err != nil {
			m.pendingErr = "applying failed, previous settings restored: " + err.Error()
			m.revertLocked("apply failed")
			return
		}
		if c.IPv4.Method == "dhcp" { // learn the new lease if we can
			time.Sleep(4 * time.Second)
			if ifc, err := net.InterfaceByName(c.Interface); err == nil {
				addrs, _ := ifc.Addrs()
				for _, a := range addrs {
					if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
						p.NewAddress = ipn.String()
						_ = m.savePending(p)
						break
					}
				}
			}
		}
	}()
	return m.info(true), nil
}

func (m *Module) armRevert(p *pendingFile) {
	if m.timer != nil {
		m.timer.Stop()
	}
	m.timer = time.AfterFunc(time.Until(p.Deadline), func() {
		m.hmu.Lock()
		defer m.hmu.Unlock()
		if m.pending == p {
			m.revertLocked("not confirmed in time")
		}
	})
}

// revertLocked puts the previous settings back. Caller holds hmu.
func (m *Module) revertLocked(why string) {
	p := m.pending
	if p == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := m.hostEnv().exec(ctx, p.Undo); err != nil {
		log.Printf("network: reverting %s (%s) failed: %v", p.Interface, why, err)
		m.lastRevert = "reverting failed: " + err.Error()
	} else {
		log.Printf("network: reverted %s (%s)", p.Interface, why)
		m.lastRevert = "the previous settings for " + p.Interface + " were restored (" + why + ")"
	}
	m.pending = nil
	if m.timer != nil {
		m.timer.Stop()
	}
	_ = os.Remove(m.pendingPath())
}

// ConfirmHost keeps a pending change.
func (m *Module) ConfirmHost(token string) error {
	m.hmu.Lock()
	defer m.hmu.Unlock()
	p := m.pending
	if p == nil || subtle.ConstantTimeCompare([]byte(token), []byte(p.Token)) != 1 {
		return errors.New("no change is waiting for confirmation (it may already have been reverted)")
	}
	if m.timer != nil {
		m.timer.Stop()
	}
	m.pending, m.lastRevert = nil, ""
	_ = os.Remove(m.pendingPath())
	return nil
}

// RevertHost undoes a pending change now.
func (m *Module) RevertHost() error {
	m.hmu.Lock()
	defer m.hmu.Unlock()
	if m.pending == nil {
		return errors.New("no change is waiting")
	}
	m.revertLocked("reverted from the UI")
	return nil
}

// resumePending picks up a pending change after a restart.
func (m *Module) resumePending() {
	if m.Dir == "" {
		return
	}
	b, err := os.ReadFile(m.pendingPath())
	if err != nil {
		return
	}
	var p pendingFile
	if json.Unmarshal(b, &p) != nil {
		_ = os.Remove(m.pendingPath())
		return
	}
	m.hmu.Lock()
	defer m.hmu.Unlock()
	m.pending = &p
	if time.Until(p.Deadline) <= 0 {
		m.revertLocked("Procyon restarted after the confirm window")
		return
	}
	m.armRevert(&p)
}

// ---------------- HTTP ----------------

func (m *Module) hostRoutes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/network/host", authed(m.getHost))
	mux.Handle("PUT /api/network/host", authed(m.putHost))
	mux.Handle("POST /api/network/host/revert", authed(m.revertHost))
	// Confirm works without a session: after an IP change the browser is on a
	// new address (a new origin, so no cookie). The one-time token, shown
	// only to the logged-in user who made the change, authorizes it.
	mux.HandleFunc("GET /api/network/host/confirm", m.confirmPage)
	mux.HandleFunc("POST /api/network/host/confirm", m.confirmHost)
}

func localIP(r *http.Request) string {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if host, _, err := net.SplitHostPort(a.String()); err == nil {
			return host
		}
	}
	return ""
}

func localPort(r *http.Request) string {
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if _, port, err := net.SplitHostPort(a.String()); err == nil {
			return port
		}
	}
	return ""
}

func (m *Module) getHost(w http.ResponseWriter, r *http.Request) {
	st := m.HostState(r.Context(), localIP(r))
	m.hmu.Lock()
	last := m.lastRevert
	m.hmu.Unlock()
	writeJSON(w, 200, map[string]any{"state": st, "lastRevert": last, "revertAfter": RevertAfter})
}

func (m *Module) putHost(w http.ResponseWriter, r *http.Request) {
	var c HostChange
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&c); err != nil {
		writeErr(w, 400, err)
		return
	}
	p, err := m.ApplyHost(r.Context(), c, localPort(r))
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"pending": p})
}

func (m *Module) revertHost(w http.ResponseWriter, r *http.Request) {
	if err := m.RevertHost(); err != nil {
		writeErr(w, 409, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) confirmHost(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Procyon") != "1" {
		writeErr(w, http.StatusForbidden, errors.New("missing X-Procyon header"))
		return
	}
	var body struct{ Token string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := m.ConfirmHost(body.Token); err != nil {
		writeErr(w, 409, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// confirmPage is a tiny standalone page on the new address with a Keep button.
func (m *Module) confirmPage(w http.ResponseWriter, r *http.Request) {
	tok := r.URL.Query().Get("token")
	m.hmu.Lock()
	in := m.info(false)
	m.hmu.Unlock()
	msg := "No network change is waiting for confirmation. If you waited too long, the previous settings were restored."
	if in != nil {
		msg = fmt.Sprintf("You reached SGIU Procyon at its new address. Keep the new settings for %s? If you don't, they are undone in %d seconds.", in.Interface, in.SecondsLeft)
	}
	tokJSON, _ := json.Marshal(tok)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Keep network settings · SGIU Procyon</title>
<style>body{font-family:system-ui,sans-serif;background:#0d1117;color:#e6edf3;display:grid;place-items:center;min-height:100vh;margin:0}
main{max-width:440px;padding:28px;border:1px solid #30363d;border-radius:12px;background:#161b22}button{font:inherit;padding:10px 18px;border-radius:8px;border:0;background:#6d6df5;color:#fff;cursor:pointer}
p{line-height:1.5}#out{color:#7ee2b8}</style></head><body><main><h2>Network settings</h2><p>%s</p>
%s<p id="out"></p></main><script>
const t=%s;const b=document.getElementById("keep");if(b)b.onclick=async()=>{b.disabled=true;
const r=await fetch("/api/network/host/confirm",{method:"POST",headers:{"X-Procyon":"1","Content-Type":"application/json"},body:JSON.stringify({token:t})});
const o=document.getElementById("out");if(r.ok){o.textContent="Kept. Opening Procyon…";setTimeout(()=>location.href="/#/network",1200)}else{o.textContent=(await r.json()).error;o.style.color="#f87171"}};
</script></body></html>`, html.EscapeString(msg), map[bool]string{true: `<button id="keep">Keep new settings</button>`, false: ""}[in != nil], tokJSON)
}
