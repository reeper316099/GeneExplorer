# Go port plan

Decisions (2026-11-29):

- **Wails v2**, keeping the existing TypeScript/HTML UI and 3Dmol. Go replaces the Electron main process, the network layer and all science and data logic.
- **Lives in `goport/`** next to the Electron app. Electron is removed only once the Go app matches it feature for feature.
- **Science code moves to Go** and is checked against the same Biopython reference files as the TypeScript version.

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
| G2    | Wails shell. Opens the window, serves the built UI with the same CSP, and gives the UI a `window.geneExplorer` bridge with the same functions the preload exposes today. Also covers the menu and shortcuts, window-state file, single instance, and native save dialog. Fixture mode is behind a Go build tag so release builds cannot contain it                                          | Next   |
| G3    | Science code in Go: BLOSUM62, the aligner (replaces the Web Worker), PDB parsing, superposition. Tested against `tests/fixtures/reference` (Biopython)                                                                                                                                                                                                                                      |        |
| G4    | Data and logic in Go: endpoints, response parsing and checks, gene resolve/search ranking, identity, isoforms, lineage, gene view, orthologs, comparison, overlay, CSV. The UI asks Go for finished results instead of building URLs. Same recorded fixtures as the TS tests                                                                                                                |        |
| G5    | Saved-genes dashboard screen: breadcrumbs, folders, "Move to…", drag-and-drop, Save/Refresh/Delete on the gene page                                                                                                                                                                                                                                                                         |        |
| G6    | Ship: end-to-end tests against the Wails app, packaging (macOS dmg, Windows installer, Linux), release workflow, docs. Then switch over and remove Electron                                                                                                                                                                                                                                 |        |

## Known gaps to decide later

- **PDF report.** Electron has `printToPDF`; Wails v2 has no equivalent. Options are the system print dialog ("Save as PDF" on macOS and Windows) or building the PDF in Go. To decide in G2.
- **End-to-end tests.** Playwright drives Electron directly. For Wails, the likely route is `wails dev`, which serves the UI to a normal browser with the Go bindings attached. To confirm in G6.
