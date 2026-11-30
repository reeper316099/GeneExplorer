# G6 report: switch-over, end-to-end tests in Go, packaging

**Status:** done (2026-11-30).
- **Electron and Node are gone from the app.** Building, running and packaging GeneExplorer need only Go and the Wails CLI. Node remains only in CI, for type-checking, linting, formatting and unit-testing the TypeScript UI (your choice).
- **The end-to-end tests run in Go:** 34 tests with chromedp in headless Chrome, against the real UI and the real Go bridge. No window opens and nothing takes focus. They take about 25 s.
- **Packages for all three systems:** a universal macOS `.dmg`, a Windows installer and portable `.exe`, and a Linux `.tar.gz`. CI builds all three on every push; a tag publishes them.

## What changed

### Removed

- **Electron:**
  - `electron/` (main process, preload, network layer, cache, allowlist, test mode);
  - `electron-builder.yml`, the Vite config and the Electron build scripts;
  - `scripts/verify-package.mjs`, `tsconfig.node.json` and `tsconfig.worker.json`.
- **Playwright** and the four Electron end-to-end specs.
- **TypeScript copies of code that runs in Go:**
  - `src/api/{endpoints,parse,schemas}.ts` (zod is gone);
  - the aligner, PDB reader and superposition in `src/bio/` (only the types, the pLDDT bands and the BLOSUM62 lookup for the match line stay);
  - the Web Worker;
  - `src/shared/schemas.ts` and `worker-messages.ts`;
  - the network and cache unit tests.
- **The G4 build-time module swap:** the Go-backed modules are now the real `src/api/client.ts`, `src/core/resolve.ts`, `src/core/loaders.ts` and `src/ui/compute.ts`.
- **Tools that ran the TypeScript code:**
  - the fixture recorders, live smoke test, spot-check and cross-check (ported to Go, below);
  - the G1/G3/G4 benchmark scripts and dump tools. Their results are in those reports, the golden files they wrote are kept in `goport/internal/*/testdata`, and the scripts are in git history before this commit.

`package.json` went from 479 locked packages to 213 (Electron, electron-builder, Playwright, esbuild, Vite and zod removed). TypeScript under `src/` and `electron/` went from 12,868 lines to 9,075.

### Added or changed

- **`goport/e2e`:** the end-to-end tests (details below).
- **`internal/uiharness`:** the test stand-in for the app window. `cmd/uiserve` and the tests use it. It serves the built UI, answers bridge calls through the real Go bridge, and sends events (alignment progress, menu commands) to the page over a server-sent event stream. In G3 and G4 the harness could not send progress events, so progress is now tested for the first time.
- **Report:** "Export report" shows the report as an on-screen preview (white paper in both themes). "Print or save as PDF…" opens the system print dialog through Wails; macOS offers "Save as PDF" there. "Close report" or Escape closes it. The preview stays open while the dialog is up, which fixes the G2 problem of the page disappearing before printing.
- **Zoom:** View → Zoom In / Zoom Out / Actual Size (Cmd/Ctrl + =, -, 0), from 50% to 200%, remembered on this computer. Wails has no zoom roles, so the UI applies CSS zoom.
- **Menu commands that only said "not available yet"** since the Electron app now work: File → Export Table / Sequences / Image run the matching export on screen, and Help → About / Data sources open those pages. With no gene open, they say what to open first.
- **`window.geneExplorer` is smaller.** `fetchJson` and `fetchText` are gone (all data goes through the Go data methods); `printPdf` became `printReport`. A test checks the exact list.
- **`cmd/devtool` replaces the Node tools:**
  - `record`: re-records fixtures; `index.json` is now the URL list;
  - `smoke`: live check of every source;
  - `spotcheck` and `crosscheck`: the Go side of the Python checks;
  - `records`: see "UI unit tests" below.
- **UI unit tests:** 65 Vitest tests for the TypeScript that stays (search routing, isoforms, lineage groups, ortholog tables, CSV, comparison table, alignment views, preferences, colours). They read real records that the Go parsers wrote to `tests/fixtures/records`. A Go test fails when those files fall out of date.
- **Moved to Go tests:** the identity rules, the comparison and feature-mapping behaviour, and the insulin-model check (`internal/core/core_test.go`), so none of that coverage was lost.
- **Packaging:** `goport/scripts/package.sh macos|windows|linux`, used by CI and by the release workflow.
  - Release builds use the tag's version, including the macOS Info.plist.
  - The script fails if a release binary contains test-mode code.
  - The macOS app is universal and ad-hoc signed; the bundle ID is now `com.reeper316099.geneexplorer`, as Electron's was.
- **CI:**
  - `ui-checks` (Node): lint, format, types, unit tests, colour checks;
  - `go`: format, vet, race tests, the full TypeScript comparison, fixture mode, end-to-end, fuzz;
  - `packages`: builds the three packages on macOS, Windows and Ubuntu 24.04 and keeps them for 7 days.
- **Release workflow:** on a `v*` tag, builds the three packages and publishes them with `SHA256SUMS`.
- **Docs:** README (download, how it works, validation, running it, security, limits), CHANGELOG (v0.2.0), ALGORITHMS and DATA-SOURCES now point at the Go code.

## End-to-end tests

The Electron suite had 41 tests. The Go suite has 34:
- **Ported:** 36 of the old tests, in 30 Go tests. Some were merged; for example, title, every identifier type, symbol search, Ensembl and free-text search, exports and the clean console are now one main-flow test. The PDF test became the report-preview-and-print test.
- **New:** 4 tests: menu commands, zoom (remembered, and fitting the window), and alignment progress reaching the page.
- **Not ported:** 5 tests checked Electron itself, which no longer exists:
  - the hidden window;
  - Electron's web preferences;
  - the `app://` protocol's path checks;
  - blocking `window.open` and navigation;
  - dark mode surviving a real app restart.
- **What covers those parts now:** the CSP, the bridge's surface and the Go side's refusals are tested. Serving files and blocking navigation are up to Wails and its embedded file system. Dark mode across a reload is tested; across a real restart it depends on the web view's storage and is not tested.

How the tests work:
- **Fresh app per test:** every test gets a fresh harness (empty cache, saved genes and browser storage) and its own tab, so tests can run in parallel.
- **Like a person:** elements are found by role and visible name, and clicked with real mouse events once they have stopped moving. Early runs were flaky because the saved-genes card loads after the examples and pushes them down.
- **Clean console:** the main-flow test fails on any console error or uncaught exception.

| Suite                     | Tests | Time                     | Needs                          |
| ------------------------- | ----- | ------------------------ | ------------------------------ |
| Electron + Playwright     | 41    | 40–46 s                  | Node, Electron, a display (CI) |
| Go + chromedp (this)      | 34    | 25 s (8 tabs in parallel) | Go, Chrome                     |

Run in a row, the Go suite takes about 96 s: each test starts a fresh app and opens TP53 from scratch, where the Electron suite shared one app per file. The tests are fully independent, so they now run in parallel. That took them to 25 s, and they passed 3 runs in a row that way.

## Size: Go vs Electron

| What                                         | Electron (G2)                      | Go (G6)                                            | Result                    |
| -------------------------------------------- | ---------------------------------- | -------------------------------------------------- | ------------------------- |
| macOS app, installed                         | 259.6 MB (Apple Silicon only)      | 23 MB (Apple Silicon **and** Intel); 11.1 MB one arch | **11× smaller, and universal** |
| macOS download                               | 121.3 MB zipped (one architecture) | 10.5 MB `.dmg` (universal)                         | **11.5× smaller**         |
| UI bundle                                    | 840 KB                             | 671 KB                                             | 20% smaller               |
| Locked npm packages (development only)       | 479                                | 213                                                | 2.2× fewer                |

Package sizes from CI (run 46515968054, all three built and checked there):

| Package                                   | Size     |
| ----------------------------------------- | -------- |
| macOS `.dmg` (universal)                  | 10.5 MB  |
| Windows installer (`-setup.exe`)          | 7.2 MB   |
| Windows portable `.exe`                   | 13.9 MB  |
| Linux `.tar.gz`                           | 5.0 MB   |

Speed was measured phase by phase in G1–G5 and did not change here.

## Not done / not verified

- **Not run in the real window:** the new report preview, the print dialog and zoom have not been run in the real Wails window on your Mac; that would open the app and take focus. They are tested in headless Chrome through the harness. Printing uses Wails' `WindowPrint`, which opens in landscape with no margins (portrait is under Show Details).
- **Windows and Linux packages** are built and checked by CI only, and have not been run by hand. The Linux package needs GTK 3 and WebKitGTK 4.1 (standard on Ubuntu 24.04). There is no `.AppImage` or `.deb` any more.
- **Unsigned builds**, as before. macOS is ad-hoc signed only, so Gatekeeper still warns.
- **The saved-genes folder** is still `~/Library/Application Support/GeneExplorerGo` (named in G2 so the Go app never touched Electron's files). It was left as is, so genes you saved while testing stay where they are.
- **What still uses Node, in CI only:** the TypeScript UI's type check, lint, format check, unit tests, and the palette check.
