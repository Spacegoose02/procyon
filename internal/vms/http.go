package vms

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/websocket"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/vms", authed(m.hList))
	mux.Handle("POST /api/vms/vm", authed(m.hCreate))
	mux.Handle("GET /api/vms/vm/{name}", authed(m.hGet))
	mux.Handle("PUT /api/vms/vm/{name}", authed(m.hUpdate))
	mux.Handle("DELETE /api/vms/vm/{name}", authed(m.hRemove))
	mux.Handle("POST /api/vms/vm/{name}/{action}", authed(m.hAction))
	mux.Handle("GET /api/vms/vm/{name}/xml", authed(m.hXML))
	mux.Handle("GET /api/vms/console/{name}", authed(m.hConsole))
	mux.Handle("GET /api/vms/devices", authed(m.hDevices))
	mux.Handle("PUT /api/vms/devices/boot", authed(m.hBootDevices))
	mux.Handle("POST /api/vms/devices/{addr}/bind", authed(m.hBind))
	mux.Handle("POST /api/vms/iommu", authed(m.hIOMMU))
	mux.Handle("GET /api/vms/isos", authed(m.hISOs))
	mux.Handle("POST /api/vms/isos", authed(m.hDownload))
	mux.Handle("DELETE /api/vms/isos/{name}", authed(m.hDeleteISO))
	mux.Handle("GET /api/vms/settings", authed(m.hGetSettings))
	mux.Handle("PUT /api/vms/settings", authed(m.hPutSettings))
	mux.Handle("POST /api/vms/install", authed(m.hInstall))
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	if errors.Is(err, ErrNotFound) {
		code = http.StatusNotFound
	}
	reply(w, code, map[string]string{"error": err.Error()})
}

func body(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v); err != nil {
		return errors.New("bad JSON: " + err.Error())
	}
	return nil
}

// ListResult is GET /api/vms.
type ListResult struct {
	Status Status `json:"status"`
	VMs    []Info `json:"vms"`
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	st := m.GetStatus(r.Context())
	list, err := m.List(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, ListResult{Status: st, VMs: list})
}

func (m *Module) hGet(w http.ResponseWriter, r *http.Request) {
	in, err := m.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, in)
}

func (m *Module) hCreate(w http.ResponseWriter, r *http.Request) {
	var v VM
	if err := body(r, &v); err != nil {
		fail(w, err)
		return
	}
	v, err := m.Save(r.Context(), v, true)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusCreated, v)
}

func (m *Module) hUpdate(w http.ResponseWriter, r *http.Request) {
	var v VM
	if err := body(r, &v); err != nil {
		fail(w, err)
		return
	}
	if v.Name != r.PathValue("name") {
		fail(w, errors.New("VMs can't be renamed"))
		return
	}
	v, err := m.Save(r.Context(), v, false)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, v)
}

func (m *Module) hRemove(w http.ResponseWriter, r *http.Request) {
	kept, err := m.Remove(r.Context(), r.PathValue("name"))
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"keptDisks": kept})
}

func (m *Module) hAction(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := m.Action(ctx, r.PathValue("name"), r.PathValue("action")); err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]string{"state": m.state(ctx, r.PathValue("name"))})
}

func (m *Module) hXML(w http.ResponseWriter, r *http.Request) {
	v, err := m.loadSpec(r.PathValue("name"))
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(Render(v, m.Arch, m.kvm()))
}

func (m *Module) hDevices(w http.ResponseWriter, r *http.Request) {
	d, err := m.ListDevices(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, d)
}

func (m *Module) hBootDevices(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Devices []string `json:"devices"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	d, err := m.SetBootDevices(r.Context(), in.Devices)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, d)
}

func (m *Module) hBind(w http.ResponseWriter, r *http.Request) {
	var in struct {
		VFIO bool `json:"vfio"`
	}
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	if err := m.BindNow(r.Context(), r.PathValue("addr"), in.VFIO); err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) hIOMMU(w http.ResponseWriter, r *http.Request) {
	msg, err := m.EnableIOMMU(r.Context())
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "output": msg})
		return
	}
	reply(w, http.StatusOK, map[string]string{"message": msg})
}

func (m *Module) hISOs(w http.ResponseWriter, r *http.Request) {
	isos, dls, err := m.ISOs()
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"dir": m.GetSettings().ISODir, "isos": isos, "downloads": dls, "virtioWin": VirtioWinURL})
}

func (m *Module) hDownload(w http.ResponseWriter, r *http.Request) {
	var in struct{ URL, Name string }
	if err := body(r, &in); err != nil {
		fail(w, err)
		return
	}
	name, err := m.StartDownload(in.URL, in.Name)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusAccepted, map[string]string{"name": name})
}

func (m *Module) hDeleteISO(w http.ResponseWriter, r *http.Request) {
	if err := m.DeleteISO(r.PathValue("name")); err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) hGetSettings(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, m.GetSettings())
}

func (m *Module) hPutSettings(w http.ResponseWriter, r *http.Request) {
	var s Settings
	if err := body(r, &s); err != nil {
		fail(w, err)
		return
	}
	s, err := m.SaveSettings(s)
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, s)
}

func (m *Module) hInstall(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Minute)
	defer cancel()
	out, err := m.InstallTools(ctx)
	if err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "output": out})
		return
	}
	reply(w, http.StatusOK, map[string]string{"output": out})
}

// sameOrigin is the websocket CSRF guard: browsers can't add the
// X-Procyon header to a websocket, but they always send Origin.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, r.Host)
}

// hConsole proxies a websocket to the VM's VNC server on loopback, for
// noVNC in the browser. libvirt only listens on 127.0.0.1, so this
// authenticated proxy is the only way in.
func (m *Module) hConsole(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		reply(w, http.StatusForbidden, map[string]string{"error": "bad origin"})
		return
	}
	port, err := m.vncPort(r.Context(), r.PathValue("name"))
	if err != nil {
		fail(w, err)
		return
	}
	srv := websocket.Server{
		Handshake: func(c *websocket.Config, req *http.Request) error {
			// noVNC asks for the "binary" subprotocol; echo it back.
			for _, p := range c.Protocol {
				if p == "binary" {
					c.Protocol = []string{"binary"}
					return nil
				}
			}
			c.Protocol = nil
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			defer ws.Close()
			ws.PayloadType = websocket.BinaryFrame
			conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 5*time.Second)
			if err != nil {
				return
			}
			defer conn.Close()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(conn, ws); done <- struct{}{} }()
			go func() { _, _ = io.Copy(ws, conn); done <- struct{}{} }()
			<-done
		},
	}
	srv.ServeHTTP(w, r)
}
