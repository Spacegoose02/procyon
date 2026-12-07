package apps

// Widget describes a dashboard widget an app can provide. Owned by the
// widgets module (internal/widgets); see docs/WIDGETS.md.
type Widget struct {
	// Path is fetched from the app at http://127.0.0.1:<WebUIPort><Path>.
	Path string `json:"path"`
	// Refresh is the poll interval in seconds (default 60).
	Refresh int `json:"refresh,omitempty"`
}
