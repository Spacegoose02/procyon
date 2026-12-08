# Phone layout and the Procyon app

Every page works on a phone. Below 760 px wide the sidebar turns into a menu behind the **☰** button in a top bar
that names the current page, and forms, tables and buttons resize for touch.

| | | |
|---|---|---|
| ![Dashboard on a phone](screenshots/56-phone-dashboard.png) | ![Menu](screenshots/57-phone-menu.png) | ![Install form](screenshots/58-phone-install-form.png) |

## What changes on a small screen

- **Menu:** a drawer slides in from the left. Tapping a page, the dark area beside it or Escape closes it. The
  server name, version and Log out are at the bottom of the drawer.
- **Forms:** labels sit above their fields. Port, path and variable rows wrap to two columns. Inputs use a 16 px
  font so iPhones don't zoom in when you tap one.
- **Tables** that don't fit scroll sideways inside their card instead of widening the page. Long words and paths wrap.
- **Buttons** are at least 32 px tall (38 px for normal buttons). Dialogs open as a sheet from the bottom, and
  messages span the width of the screen.
- Feature modules keep their own small-screen rules in their `web/<module>.js` styles (Files, Storage, Logs,
  Terminal, Monitoring, Shares, Backups and Widgets all stack their columns).

When you add a page, check it at 390 × 844 (an iPhone 14) as well as on a desktop: nothing should scroll sideways.

## Install Procyon as an app

Procyon ships a web app manifest (`web/manifest.json`) and icons (`web/icons/`), so a phone or computer can add it
to the home screen and open it full screen, without browser bars, with the Procyon icon. The manifest also adds
shortcuts to the App Store, Files and Terminal (long-press the icon on Android).

- **iPhone and iPad (Safari):** Share → **Add to Home Screen**. This works over plain `http://` on your LAN.
- **Android (Chrome) and desktop Chrome or Edge:** menu → **Install app** (or **Add to Home screen**). Browsers
  only offer a full install on a secure origin: `https://`, or `localhost`. On `http://192.168.x.x` Chrome adds a
  shortcut that opens in a normal tab instead. Put Procyon behind HTTPS (for example the reverse proxy) to get the
  full app on Android.

There is no service worker on purpose: Procyon needs the server to do anything, and a cache could keep an old UI
after an upgrade.
