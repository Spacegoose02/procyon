# Dashboard layouts

Arrange the dashboard the way you like it: drag widgets around, make them wider or taller, hide the ones you don't
use, pick how dense the page is, and choose a sidebar or a top-bar menu. The layout is saved on the server for your
account, so it follows you to every browser.

![The dashboard with a custom layout](screenshots/73-dashboard-layout.png)

## Customize the dashboard

Press **Customize** at the top of the dashboard. Each widget gets a bar with its name, its size and buttons.

![Customizing the dashboard](screenshots/74-dashboard-customize.png)

- **Move:** drag the **⠿** handle and drop the widget where you want it; the others make room as you go. The **↑** and
  **↓** buttons move it one place, and with the handle focused the arrow keys do the same.
- **Resize:** drag the widget's bottom-right corner. The width snaps to 12 columns (a stat tile is 3, a full-width
  section is 12), the height to rows of 40 pixels. A widget fits its content until you drag its height; double-click
  the corner to make it fit again. Content taller than a fixed height scrolls inside the widget.
- **Hide:** press **Hide**. Hidden widgets are listed at the top of the panel; press one to bring it back in the same
  place.
- **Reset to default** puts every widget back, shows the hidden ones, and sets the density and menu back to Comfy and
  Sidebar.

Press **Done** when you are finished. Every change is saved as you make it.

The widgets are the server stats (apps running, memory, disks, GPU, load and uptime), the assistant's ask box, UPS,
your custom [widgets](WIDGETS.md), VMs, the app cards, and widgets from [plugins](PLUGINS.md). Banners that need your
attention (Doctor problems, alerts, disk health, app updates, CasaOS found) always stay at the top and can't be moved
or hidden.

## Density

| Density | For |
|---|---|
| **Compact** | Smaller text, tighter spacing and narrower app cards, so more fits on the screen |
| **Comfy** | The default |
| **TV mode** | Big text, numbers and cards, and the page uses the whole width, for a screen across the room |

![Compact with the top-bar menu](screenshots/75-dashboard-compact-top-bar.png)

![TV mode on a 1080p screen](screenshots/76-dashboard-tv-mode.png)

## Sidebar or top bar

**Sidebar** is the menu on the left. **Top bar** puts the menu across the top of the page, wrapping onto a second line
when there are many pages, and centers the page below it. Phones always use the menu button, whichever you choose.

Density and menu are also in **Settings → Dashboard layout**, with an **Arrange widgets** button that opens the
dashboard in Customize mode.

![Settings → Dashboard layout](screenshots/77-settings-layout.png)

## On a phone

Widgets are one column on a phone, in your order. Move them with the handle or the arrows, and hide them the same way.
Widths and heights you set on a bigger screen are kept for it, but a phone always fits each widget to its content.

![Customizing on a phone](screenshots/78-phone-dashboard-customize.png)

## Assistant

The assistant can read and change the layout:

- `layout_get` returns the density, the menu and the widgets with their sizes.
- `layout_set` (asks you first) changes the density (`compact`, `comfy`, `tv`), the menu (`side`, `top`), hides or
  shows widgets by id, replaces the whole list, or resets to the default. Try "switch my dashboard to TV mode and
  hide the VMs".

## For developers

The layout is stored in `layout.json` in the Procyon state folder (part of configuration backups), keyed by user.
Only root signs in to the web UI today, so there is one layout per server for now.

| API | |
|---|---|
| `GET /api/layout` | `{"density":"comfy","nav":"side","widgets":[{"id":"apps","w":12,"h":0,"hidden":false}]}` |
| `PUT /api/layout` | Save a whole layout. `w` is 1 to 12 columns (0 = the widget's default), `h` is 1 to 24 rows (0 = fit) |
| `DELETE /api/layout` | Reset to the default |

Widgets are listed in display order. A widget the list doesn't name keeps its default place, right after the widget
before it in the default order; ids in the list that no widget uses (say, UPS while no UPS is set up) are kept.

A `dashboardSections` function becomes a widget when it carries an id. Without one it is a banner pinned to the top:

```js
P.dashboardSections.push(Object.assign(async (sys, apps) => h("div", {}, "…"), {
  id: "plugin-media-report", // lowercase letters, digits and - _ . :, unique; plugins start with plugin-
  title: "Media report",     // shown in Customize mode and in the hidden list
  w: 6,                      // default width in columns of 12
  order: 50,                 // default place: stats 0-4, assistant 10, UPS 20, widgets 30, VMs 40, apps 1000
}));
```

The function still works on older Procyon versions, which ignore the extra fields. Hidden widgets aren't rendered at
all. `Procyon.layout` (`web/layout.js`) arranges the blocks; `Procyon.layout.get()` returns the current layout.
