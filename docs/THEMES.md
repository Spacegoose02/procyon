# Themes

**Settings → Appearance** changes how Procyon looks. Pick a theme and it applies at once, to every browser and to the
login page. You can make your own from any theme, export a theme as a file to share it, import a file someone gave
you, and use community themes that App Store sources publish.

![Appearance](screenshots/73-appearance.png)

## Built-in themes

| Theme | Style |
|---|---|
| **Procyon** | The default: deep navy with an indigo-to-mint glow. |
| **Light** | Clean and bright, for daytime. |
| **Modern** | Graphite with electric blue and violet, rounded type. |
| **Phosphor** | Retro terminal: green phosphor on a black CRT, scanlines and glow. |
| **Wasteland** | Post-apocalyptic: amber CRT readouts over rust and dust, film grain. |
| **Reactor** | Nuclear: Cherenkov blue glow with hazard-yellow stripes. |
| **Civil Defense** | Nuclear fallout: a 1950s shelter in olive drab with hazard stripes and stencil capitals. |
| **8-Bit Arcade** | Gaming: square pixels, hard drop shadows and segmented health-bar meters. |
| **Atomic Age** | Retro-futurist and light: 1950s cream, coral and teal. |

| Phosphor | Wasteland | Reactor |
|---|---|---|
| ![Phosphor](screenshots/75-theme-phosphor.png) | ![Wasteland](screenshots/76-theme-wasteland.png) | ![Reactor](screenshots/77-theme-reactor.png) |
| **Civil Defense** | **8-Bit Arcade** | **Atomic Age** |
| ![Civil Defense](screenshots/78-theme-civil-defense.png) | ![8-Bit Arcade](screenshots/79-theme-arcade.png) | ![Atomic Age](screenshots/80-theme-atomic-age.png) |
| **Modern** | **Light** | **Login page (Wasteland)** |
| ![Modern](screenshots/81-theme-modern.png) | ![Light](screenshots/82-theme-light.png) | ![Login](screenshots/83-theme-login.png) |

The retro themes are original designs built from generic period looks (CRT terminals, civil-defense signage,
atomic-age color, 8-bit games). They don't copy any game's names, logos, fonts or screens.

## Make your own

Select a theme and press **Customize**. Procyon opens a copy with a color picker for each of its twelve colors, a font
and the effects; the page changes as you go. **Save and use** keeps it under **Your themes**. Pick one of your themes
to **Edit** or **Delete** it (deleting the active theme goes back to Procyon).

![Theme editor](screenshots/74-theme-editor.png)

## Share a theme

- **Export** downloads the selected theme as `<id>.procyon-theme.json`.
- **Import a theme file** adds a theme file to **Your themes** and applies it. A file with the id of one of your
  themes replaces it; a built-in theme can't be replaced.
- **Community themes:** a Procyon App Store source can list themes in its `index.json`, next to `apps` and `bundles`
  (see [STORE](STORE.md#community-themes)). Every enabled source's themes show in the picker under
  **Community: <source>**. When you pick one, Procyon keeps a copy, so it stays if the source drops it.

To add a theme to Procyon Community, export it, put the file in `store/themes/<id>.json` and run
`go run ./cmd/storegen`, which validates it and adds it to `store/index.json`. Synthwave is the first one.

## The theme file

```json
{
  "version": 1,
  "id": "synthwave",
  "name": "Synthwave",
  "description": "Neon sunset: hot pink and cyan over a midnight purple grid.",
  "author": "Procyon Community",
  "base": "dark",
  "colors": {
    "bg": "#120b24", "panel": "#1b1135", "panel2": "#26184a", "line": "#3b2668",
    "text": "#fbeaff", "muted": "#b49bd6", "accent": "#ff2fa8", "accent2": "#3ff3ff",
    "onAccent": "#12051f", "red": "#ff5470", "amber": "#ffc857", "green": "#5cffb0"
  },
  "font": "system",
  "effects": ["glow"]
}
```

| Field | Rules |
|---|---|
| `id` | 1 to 40 lowercase letters, digits and dashes |
| `name` | 1 to 40 characters; `description` up to 200, `author` up to 60. No control characters |
| `base` | `dark` or `light`: sets the browser's form controls and scrollbars, and a few derived shades |
| `colors` | All twelve, each `#rgb`, `#rrggbb` or `#rrggbbaa`. `bg` page, `panel` cards and menu, `panel2` buttons, `line` borders, `text`, `muted` quieter text, `accent` focus and selection, `accent2` links and the second stop of the button gradient, `onAccent` text on primary buttons, `red`, `amber`, `green` status colors |
| `font` | `system`, `mono`, `rounded`, `serif` or `condensed`. These are font stacks of fonts already on the viewer's device; Procyon downloads no fonts |
| `effects` | Any of `scanlines`, `glow`, `pixel` (square corners, hard shadows, segmented bars), `square`, `grain`, `caps`, `hazard` |

## Safety

A theme is data, not CSS. Procyon checks every field on the server (unknown keys are refused) and again in the
browser, then only sets twelve CSS custom properties and adds class names for the font and effects. The CSS behind
those classes ships with Procyon. So a theme from the internet can't load a URL, add a rule, hide part of the page or
run script. Text must also be readable: `text` needs a contrast of at least 4.5:1 on `bg` and on `panel` (WCAG AA),
or the theme is refused.

If a theme makes Procyon hard to use, open `http://<server>/?theme=default`: that page load ignores the saved theme,
so you can pick another one in Settings.

## Where it is kept

`/var/lib/procyon/themes.json` holds the active theme, your own themes and a copy of the active community theme. It is
part of configuration backups. Each browser also remembers the last theme so the page doesn't flash on load.

## API and assistant

| Request | What |
|---|---|
| `GET /api/themes/active` | The active theme (public, so the login page is themed) |
| `GET /api/themes` | `{active, themes, problems}`: every theme with its `source`, and skipped community themes |
| `PUT /api/themes/active` | `{"id": "phosphor"}` |
| `POST /api/themes[?apply=1]` | Body: a theme file. Adds or replaces one of your themes |
| `GET /api/themes/{id}/export` | The theme as a file |
| `DELETE /api/themes/{id}` | Deletes one of your themes |

The assistant has `themes_list` and `themes_apply` (asks first), so "switch to the 8-bit theme" works.

## Development

Built-in themes are `internal/themes/builtin/<id>.json`. `go test ./internal/themes` also checks that built-in themes
keep muted text readable (3:1) and button text readable on the accents. The effect and font CSS is at the end of
`web/style.css`; adding an effect means adding its name to `Effects` in `internal/themes/model.go`, `THEME_EFFECTS` in
`web/app.js` and the list in `web/themes.js`.
