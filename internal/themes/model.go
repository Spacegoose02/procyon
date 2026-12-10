// Package themes is Procyon's look: a set of built-in color themes (the
// default Procyon dark, Light, and a retro pack), themes the user imports or
// makes in Settings, and community themes published by App Store sources.
//
// A theme is data, not CSS. It names a dozen colors (hex only), a font from a
// fixed list and effects from a fixed list. The web UI turns those into CSS
// custom properties and classes whose CSS ships with Procyon, so a theme file
// from the internet can't load URLs, inject rules or run script.
package themes

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed builtin/*.json
var builtinFS embed.FS

// DefaultID is the theme used when none is chosen, or the chosen one is gone.
const DefaultID = "procyon"

// Theme is a shareable color theme.
type Theme struct {
	// Version is the theme file format. 1 (or 0, meaning 1) is the only one.
	Version     int    `json:"version,omitempty"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	// Base is "dark" or "light": it sets the browser's color-scheme (form
	// controls, scrollbars) and a few derived shades.
	Base   string `json:"base"`
	Colors Colors `json:"colors"`
	// Font is one of Fonts. Empty means system.
	Font string `json:"font,omitempty"`
	// Effects are from Effects, such as scanlines or pixel.
	Effects []string `json:"effects,omitempty"`
	// Source is where the theme came from: "Built-in", "Custom", or an App
	// Store source's name. Set by Procyon; a theme file must leave it out.
	Source string `json:"source,omitempty"`
}

// Colors are the theme's palette. Every color is required, as #rgb, #rrggbb
// or #rrggbbaa.
type Colors struct {
	Bg       string `json:"bg"`       // page background
	Panel    string `json:"panel"`    // cards, sidebar
	Panel2   string `json:"panel2"`   // buttons, raised surfaces
	Line     string `json:"line"`     // borders
	Text     string `json:"text"`     // body text
	Muted    string `json:"muted"`    // secondary text
	Accent   string `json:"accent"`   // focus, selection, active menu item
	Accent2  string `json:"accent2"`  // links; the second stop of the button gradient
	OnAccent string `json:"onAccent"` // text on primary buttons
	Red      string `json:"red"`
	Amber    string `json:"amber"`
	Green    string `json:"green"`
}

// Fonts are the font choices. Each maps to a font stack of fonts installed
// on the viewer's device (web/style.css); Procyon downloads no fonts.
var Fonts = []string{"system", "mono", "rounded", "serif", "condensed"}

// Effects are the optional visual effects, implemented in web/style.css.
var Effects = []string{
	"scanlines", // CRT scanlines over the page
	"glow",      // glowing accent text and buttons, like phosphor
	"pixel",     // square corners, hard stepped shadows, pixelated images
	"square",    // square corners only
	"grain",     // a faint film-grain noise
	"caps",      // headings and menu in capitals with wide spacing
	"hazard",    // hazard stripes in the amber color on the menu and stat tiles
}

var (
	idRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	hexRe = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
)

// MinContrast is the lowest text-on-background contrast ratio accepted, so a
// shared theme can't make Procyon unreadable. WCAG asks for 4.5 for body text.
const MinContrast = 4.5

// Validate checks every field. It is strict on purpose: themes come from the
// internet and are applied to the page that can manage the whole server.
func Validate(t *Theme) error {
	if t.Version != 0 && t.Version != 1 {
		return fmt.Errorf("theme version %d is not supported (this Procyon reads version 1)", t.Version)
	}
	if !idRe.MatchString(t.ID) {
		return fmt.Errorf("theme id %q must be 1 to 40 lowercase letters, digits and dashes", t.ID)
	}
	if err := text("name", t.Name, 1, 40); err != nil {
		return err
	}
	if err := text("description", t.Description, 0, 200); err != nil {
		return err
	}
	if err := text("author", t.Author, 0, 60); err != nil {
		return err
	}
	if t.Base != "dark" && t.Base != "light" {
		return fmt.Errorf("theme %s: base must be dark or light", t.ID)
	}
	for _, c := range t.Colors.list() {
		if !hexRe.MatchString(c.v) {
			return fmt.Errorf("theme %s: color %s must be a hex color like #1a2b3c, not %q", t.ID, c.k, c.v)
		}
	}
	if t.Font != "" && !slices.Contains(Fonts, t.Font) {
		return fmt.Errorf("theme %s: font must be one of %s", t.ID, strings.Join(Fonts, ", "))
	}
	if len(t.Effects) > len(Effects) {
		return fmt.Errorf("theme %s: too many effects", t.ID)
	}
	seen := map[string]bool{}
	for _, e := range t.Effects {
		if !slices.Contains(Effects, e) {
			return fmt.Errorf("theme %s: unknown effect %q (use %s)", t.ID, e, strings.Join(Effects, ", "))
		}
		if seen[e] {
			return fmt.Errorf("theme %s: effect %s is listed twice", t.ID, e)
		}
		seen[e] = true
	}
	if r := Contrast(t.Colors.Text, t.Colors.Bg); r < MinContrast {
		return fmt.Errorf("theme %s: text on the background is too hard to read (contrast %.1f:1, needs %.1f:1)", t.ID, r, MinContrast)
	}
	if r := Contrast(t.Colors.Text, t.Colors.Panel); r < MinContrast {
		return fmt.Errorf("theme %s: text on panels is too hard to read (contrast %.1f:1, needs %.1f:1)", t.ID, r, MinContrast)
	}
	return nil
}

func text(field, s string, min, max int) error {
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n < min || n > max {
		if min > 0 {
			return fmt.Errorf("theme %s must be %d to %d characters", field, min, max)
		}
		return fmt.Errorf("theme %s must be at most %d characters", field, max)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("theme %s has a control character", field)
		}
	}
	return nil
}

type kv struct{ k, v string }

func (c Colors) list() []kv {
	return []kv{{"bg", c.Bg}, {"panel", c.Panel}, {"panel2", c.Panel2}, {"line", c.Line}, {"text", c.Text},
		{"muted", c.Muted}, {"accent", c.Accent}, {"accent2", c.Accent2}, {"onAccent", c.OnAccent},
		{"red", c.Red}, {"amber", c.Amber}, {"green", c.Green}}
}

// Contrast is the WCAG contrast ratio of two hex colors (alpha ignored).
// It returns 0 for a color that doesn't parse.
func Contrast(a, b string) float64 {
	la, oka := luminance(a)
	lb, okb := luminance(b)
	if !oka || !okb {
		return 0
	}
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(hex string) (float64, bool) {
	if !hexRe.MatchString(hex) {
		return 0, false
	}
	h := hex[1:]
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	ch := func(i int) float64 {
		v, _ := strconv.ParseUint(h[i:i+2], 16, 8)
		c := float64(v) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(0) + 0.7152*ch(2) + 0.0722*ch(4), true
}

// Parse reads a theme file strictly (unknown keys are an error, to catch
// typos and anything that isn't part of the format) and validates it.
func Parse(raw []byte) (*Theme, error) {
	var t Theme
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("reading the theme: %v", err)
	}
	if dec.More() {
		return nil, errors.New("reading the theme: more than one JSON value")
	}
	if t.Source != "" {
		return nil, fmt.Errorf("theme %s: source is set by Procyon, not by the theme", t.ID)
	}
	if err := Validate(&t); err != nil {
		return nil, err
	}
	t.Version = 1
	return &t, nil
}

// Export returns a theme as a shareable file: Source is dropped.
func Export(t Theme) []byte {
	t.Source = ""
	t.Version = 1
	b, _ := json.MarshalIndent(t, "", "  ")
	return append(b, '\n')
}

// Builtin returns the built-in themes: Procyon, Light and Modern first, then
// the retro pack by name.
func Builtin() ([]Theme, error) {
	entries, err := builtinFS.ReadDir("builtin")
	if err != nil {
		return nil, err
	}
	var res []Theme
	for _, e := range entries {
		raw, err := builtinFS.ReadFile("builtin/" + e.Name())
		if err != nil {
			return nil, err
		}
		t, err := Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if want := strings.TrimSuffix(e.Name(), ".json"); t.ID != want {
			return nil, fmt.Errorf("%s: id %q must match the file name", e.Name(), t.ID)
		}
		t.Source = "Built-in"
		res = append(res, *t)
	}
	rank := func(id string) int {
		switch id {
		case DefaultID:
			return 0
		case "light":
			return 1
		case "modern":
			return 2
		}
		return 3
	}
	sort.SliceStable(res, func(i, j int) bool {
		if ri, rj := rank(res[i].ID), rank(res[j].ID); ri != rj {
			return ri < rj
		}
		return res[i].Name < res[j].Name
	})
	return res, nil
}
