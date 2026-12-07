package apps

import (
	"fmt"
	"strings"
)

// Widget describes a dashboard widget an app provides. Owned by the widgets
// module (internal/widgets); see docs/WIDGETS.md for the JSON the app serves.
type Widget struct {
	// Path is fetched from the app at http://127.0.0.1:<Port or WebUIPort><Path>.
	Path string `json:"path"`
	// Port overrides WebUIPort when the widget is served on another host port.
	Port int `json:"port,omitempty"`
	// Refresh is the poll interval in seconds (default 60, minimum 15). The
	// widget JSON can also suggest one; this setting wins when set.
	Refresh int `json:"refresh,omitempty"`
}

// Validate checks the widget settings.
func (w *Widget) Validate() error {
	if w == nil {
		return nil
	}
	if !strings.HasPrefix(w.Path, "/") || strings.ContainsAny(w.Path, " \t\n#") {
		return fmt.Errorf("widget path %q must start with / (for example /procyon-widget.json)", w.Path)
	}
	if w.Port < 0 || w.Port > 65535 {
		return fmt.Errorf("widget port %d out of range", w.Port)
	}
	if w.Refresh < 0 {
		return fmt.Errorf("widget refresh must be zero or more seconds")
	}
	return nil
}

// WidgetPort is the host port the widget is fetched from (0 if none).
func (a *App) WidgetPort() int {
	if a.Widget == nil {
		return 0
	}
	if a.Widget.Port != 0 {
		return a.Widget.Port
	}
	return a.WebUIPort
}
