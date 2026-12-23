# Testing

CI runs everything here on each pull request (`.github/workflows/ci.yml`).

| What | Run it | Needs |
|---|---|---|
| Go vet and unit tests | `make test` | Go |
| Store and plugin index checks | `go run ./cmd/storegen -check` | Go |
| Script syntax | `bash -n scripts/install.sh`, `node --check web/app.js` | bash, Node |
| Browser tests | `make e2e` | Go, Node 20 or newer |
| Certificates against Pebble | the `acme` job in CI | Pebble |
| ISO install | the ISO workflow, by hand after changing `install.sh` (see [ISO](ISO.md)) | GitHub Actions |

## Browser tests

The tests in `e2e/` open the web UI in headless Chromium with [Playwright](https://playwright.dev). They don't need Docker,
and don't change anything on the machine: `e2e/server.mjs` builds Procyon and runs it on `127.0.0.1:8898` with

- its state, app data and config files in a temporary folder that is removed afterwards,
- a fake `docker` (`e2e/fake/docker`) first on `PATH`, where an installed app counts as running until it's stopped, and
- a fake Ollama that asks to stop an app when told `stop <app>`, and gives a fixed reply otherwise.

| File | Checks |
|---|---|
| `pages.spec.mjs` | every page in the menu loads, on a desktop and at 390×844, without sideways scrolling |
| `router.spec.mjs` | a slow page doesn't draw over the page opened after it |
| `apps.spec.mjs` | installing from the form, and that a slow install doesn't hold up another |
| `rebuild.spec.mjs` | rebuilding a missing disk on a phone screen, and accepting a partial rebuild (the pool API is stubbed) |
| `assistant.spec.mjs` | approvals survive leaving the page and reloading, a message declines them, late replies show up |
| `agents.spec.mjs` | an access token from Settings connects an agent read-only, and stops working when revoked |

Every test also fails on an uncaught JavaScript error. A page that a module adds to the menu is checked without a new test.
For a new flow, add `e2e/<feature>.spec.mjs` and import `test` from `helpers.mjs`, which signs in first.

```bash
cd e2e
npm ci && npx playwright install --only-shell chromium   # once
npm test                                                 # all
npx playwright test assistant                            # one file
npx playwright test --headed --trace on -g "slow page"   # watch one test
```

Failed tests leave a screenshot in `e2e/test-results/`; CI keeps them with the run as `browser-test-results`.

Playwright is a development tool only. The web UI itself still has no build step and no npm packages.
