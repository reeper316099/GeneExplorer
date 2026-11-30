# Go port plan

Decisions (2026-11-29):

- **Wails v2**, keeping the existing TypeScript/HTML UI and 3Dmol. Go replaces the Electron main process, the network layer and all science and data logic.
- **Lives in `goport/`** next to the Electron app. Electron is removed only once the Go app matches it feature for feature.
- **Science code moves to Go** and is checked against the same Biopython reference files as the TypeScript version.
- **Goal: no Electron and no Node.** The app never ships Node, and building it should not need Node either. `cmd/buildui` bundles the UI with esbuild's Go library. 3Dmol and zod are vendored in `goport/uivendor/`, and any other bare import fails the build, so it can never quietly need `node_modules` again.
- **A report after every phase** in `docs/go-port/G<n>-REPORT.md`, with measured speed and size against the TypeScript/Electron version.

The rules from the original project still apply:

- no invented data;
- generic User-Agent;
- every function commented;
- no `any`/`interface{}` in app code;
- the UI makes no network requests;
- only allowlisted hosts;
- tests run in the background on macOS, and Linux runs in CI only.

## Phases

| Phase | What                                                                                                                                                                                                                                                                                                                                                                                        | Status |
| ----- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------ |
| G0    | Saved genes + nested folders (`genekey`, `folders`, `library`, `store`, `dashboard`)                                                                                                                                                                                                                                                                                                        | Done   |
| G1    | Network foundation: disk cache (`cache`, same file format as Electron) and the network client (`netclient`). Covers the allowlist, per-host token bucket, concurrency cap, user-before-prefetch queue, shared in-flight requests, per-caller cancel, retries with backoff and Retry-After, timeouts, size caps, re-checked redirects, offline mode, stale fallback, and external-link check | Done   |
| G2    | Wails shell. Opens the window, serves the built UI with the same CSP, and gives the UI a `window.geneExplorer` bridge with the same functions the preload exposes today. Also covers the menu and shortcuts, window-state file, single instance, and native save dialog. Fixture mode is behind a Go build tag so release builds cannot contain it                                          | Done   |
| G3    | Science code in Go: BLOSUM62, the aligner (replaces the Web Worker), PDB parsing, superposition. Tested against `tests/fixtures/reference` (Biopython)                                                                                                                                                                                                                                      |        |
| G4    | Data and logic in Go: endpoints, response parsing and checks, gene resolve/search ranking, identity, isoforms, lineage, gene view, orthologs, comparison, overlay, CSV. The UI asks Go for finished results instead of building URLs. Same recorded fixtures as the TS tests                                                                                                                |        |
| G5    | Saved-genes dashboard in the VariantScope style. Genes save automatically when opened, and saved data is used offline at any age. Includes Refresh, two-click Delete and Delete all; folders with breadcrumbs, "New folder", "Folders…", "Move to…", delete dialogs and drag-and-drop; sizes on gene and folder cards; and a top bar where clicking the brand goes home, with no arrow buttons. Done before G3/G4 at your request | Done   |
| G6    | Ship: end-to-end tests against the Wails app, packaging (macOS dmg, Windows installer, Linux), release workflow, docs. Then switch over and remove Electron                                                                                                                                                                                                                                 |        |

## Where Node is still needed

| What                         | Why                                                                                                      | Goes away in                                                    |
| ---------------------------- | -------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------- |
| `zod` in the UI bundle | `src/api` checks API responses with zod. It is now vendored as one file (`goport/uivendor/zod`, made by `cmd/vendorzod`), so building needs no `node_modules`. | G4: response checking moves to Go, and the vendored copy is deleted |
| Type checking and linting the UI | `tsc` and ESLint are Node programs                                                                     | To decide in G6 (see below)                                     |
| Electron app and its tests   | Still the reference version                                                                              | G6 switch-over                                                  |

## Known gaps to decide later

- **PDF report.** Electron has `printToPDF`. Wails v2 only has `WindowPrint`, which opens the system print dialog: landscape, no margins, and it returns before printing finishes, so the report page is gone by then. For now the Go app says PDF export is not available yet. Options are a fixed print flow (keep the report page open until the dialog closes) or building the PDF in Go. To decide in G4 or G5.
- **Type checking the UI without Node.** Options: keep `tsc` in CI only, so Node is never needed on your machine or in the app; or make the UI thin enough (after G4) that type checking it matters less. To decide in G6.
- **End-to-end tests.** On macOS, Wails always brings the app to the front at launch, even with a hidden window, so tests on the real app would steal focus. G2 added `cmd/uiserve`, a test-only server that serves the real UI and calls the real Go bridge over JSON, as `wails dev` does. It can be driven from a normal browser. The plan for G6 is end-to-end tests through it with a Go browser driver (chromedp), so no Node is needed.
- **Zoom in/out menu items.** Wails v2 has no zoom roles. Not done.
