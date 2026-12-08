package vms

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

// ISO is a file in the ISO library.
type ISO struct {
	Name     string    `json:"name"`
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
}

// Download is an ISO download in progress (or just finished).
type Download struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Total int64  `json:"total"` // -1 when the server doesn't say
	Done  int64  `json:"done"`
	Error string `json:"error,omitempty"`
	Ended bool   `json:"ended"`
}

// dlJob is a running download. Error and Ended are guarded by Module.dmu.
type dlJob struct {
	Download
	done  atomic.Int64
	total atomic.Int64
}

var isoNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,150}\.(iso|ISO|img|IMG)$`)

// VirtioWinURL is the stable virtio-win drivers ISO for Windows guests.
const VirtioWinURL = "https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/stable-virtio/virtio-win.iso"

// ISOs lists the ISO library and the running downloads.
func (m *Module) ISOs() ([]ISO, []Download, error) {
	dir := m.GetSettings().ISODir
	res := []ISO{}
	ents, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	for _, e := range ents {
		if e.IsDir() || !isoNameRe.MatchString(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		res = append(res, ISO{Name: e.Name(), Path: filepath.Join(dir, e.Name()), Size: fi.Size(), Modified: fi.ModTime()})
	}
	sort.Slice(res, func(i, j int) bool { return strings.ToLower(res[i].Name) < strings.ToLower(res[j].Name) })
	m.dmu.Lock()
	defer m.dmu.Unlock()
	dls := []Download{}
	for _, d := range m.dls {
		c := Download{Name: d.Name, URL: d.URL, Total: d.total.Load(), Done: d.done.Load(), Error: d.Error, Ended: d.Ended}
		dls = append(dls, c)
	}
	sort.Slice(dls, func(i, j int) bool { return dls[i].Name < dls[j].Name })
	return res, dls, nil
}

// StartDownload fetches an ISO into the library in the background. name
// defaults to the URL's file name.
func (m *Module) StartDownload(rawURL, name string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", errors.New("use an http or https URL")
	}
	if name == "" {
		name = path.Base(u.Path)
	}
	if !isoNameRe.MatchString(name) {
		return "", fmt.Errorf("file name %q: use letters, digits, _ . + - and end in .iso or .img", name)
	}
	dir := m.GetSettings().ISODir
	dst := filepath.Join(dir, name)
	if _, err := os.Stat(dst); err == nil {
		return "", fmt.Errorf("%s is already in the ISO library", name)
	}
	m.dmu.Lock()
	if m.dls == nil {
		m.dls = map[string]*dlJob{}
	}
	if d, ok := m.dls[name]; ok && !d.Ended {
		m.dmu.Unlock()
		return "", fmt.Errorf("%s is already downloading", name)
	}
	d := &dlJob{Download: Download{Name: name, URL: u.String()}}
	d.total.Store(-1)
	m.dls[name] = d
	m.dmu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	go func() {
		err := fetch(d, dst)
		m.dmu.Lock()
		defer m.dmu.Unlock()
		d.Ended = true
		if err != nil {
			d.Error = err.Error()
		}
	}()
	return name, nil
}

func fetch(d *dlJob, dst string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SGIU-Procyon")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	d.total.Store(resp.ContentLength)
	part := dst + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.TeeReader(resp.Body, counter{&d.done}))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(part)
		return err
	}
	return os.Rename(part, dst)
}

type counter struct{ n *atomic.Int64 }

func (c counter) Write(p []byte) (int, error) { c.n.Add(int64(len(p))); return len(p), nil }

// DeleteISO removes a file from the ISO library, unless a VM uses it.
func (m *Module) DeleteISO(name string) error {
	if !isoNameRe.MatchString(name) {
		return fmt.Errorf("ISO %q: %w", name, ErrNotFound)
	}
	p := filepath.Join(m.GetSettings().ISODir, name)
	specs, _ := m.loadAll()
	for _, v := range specs {
		if v.ISO == p || v.DriversISO == p {
			return fmt.Errorf("VM %s uses %s. Remove it from the VM first", v.Name, name)
		}
	}
	if err := os.Remove(p); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ISO %q: %w", name, ErrNotFound)
	} else if err != nil {
		return err
	}
	m.dmu.Lock()
	delete(m.dls, name)
	m.dmu.Unlock()
	return nil
}
