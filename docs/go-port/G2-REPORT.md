# G2 report: Wails shell

**Status:** done (2026-11-29). The Go app builds, and the UI runs against the Go bridge. Startup time and memory were measured on real launches.

## What was built

- **`goport/main.go` and `shell.go`:** the Wails app.
  - The window remembers its size and position, and is limited to one running copy.
  - Native Save dialog.
  - The same menu and shortcuts as Electron (File, Edit, View including Work Offline, Window, Help with a confirmed Clear cache), except zoom.
  - App data lives in `GeneExplorerGo`, so it never touches the Electron app's files.
- **`internal/bridge`:** the Go side of `window.geneExplorer`.
  - It provides `fetchJson`, `fetchText`, `cancel`, `cacheInfo`, `clearCache`, `saveFile`, `printPdf`, `openExternal` and `getAppInfo`.
  - Every argument from the UI is checked against the same limits as the Electron zod schemas.
  - Saved file names are reduced to a plain name, so the UI cannot choose a folder.
  - Errors come back as `{ok:false, error}`, never as exceptions.
- **`src/platform/wails-bridge.ts`:** about 100 lines in the UI that build `window.geneExplorer` on top of the Go bindings. Under Electron it does nothing.
- **`internal/webguard`:** the same Content-Security-Policy as Electron (nothing remote, no eval, no inline scripts). It is sent as a header on every response and also written into `index.html`.
- **`internal/testmode`:** answers API calls from the recorded fixtures.
  - It only exists in builds made with `-tags testmode`.
  - CI checks the release binary does not contain it. Locally: 0 matches in the release app, 2 in the test-only harness.
- **`cmd/buildui`:** builds the TypeScript UI with **esbuild's Go library, without Node**. 3Dmol is vendored in `goport/uivendor/3dmol` with its BSD-3 licence.
- **`cmd/uiserve`:** a test-only server. It serves the real UI to a browser and calls the real Go bridge over JSON, the way `wails dev` does.
- **One shared-code change:** `AppInfo.electron` became `AppInfo.runtime`. The About page now shows "Electron 45.3.4" or "Wails 2.17.1 · go1.27.4" depending on which app is running.

## Tests

- **Go unit tests** (race detector):
  - `bridge` 89.8% coverage: result shapes byte for byte, errors as data, malformed requests, save, cancel, base64, dialog failure.
  - `winstate`: damaged files, off-screen positions.
  - `webguard`: headers present; no `unsafe-eval` or remote sources.
- **Fixture mode:** every recorded fixture in `tests/fixtures/api` is fetched through the real Go network client and served.
- **UI checked through the Go bridge** in a browser via `cmd/uiserve`, with recorded data and no native window:
  - TP53 loads fully: names, lineage, IDs, summary. 7 responses were cached in Go.
  - The AlphaFold 3D model renders with the vendored 3Dmol.
  - A menu command (`tab-5`) switches to the Compare tab.
  - Human TP53 vs mouse Trp53: the orthology call is found, "Identity 78.6% (304 identical of 387 aligned positions)", the alignment overview draws, and all 3 structure viewers render.
  - Export alignment (FASTA) is saved through Go.
  - An allowlisted link opens; `https://evil.example/` is blocked for both opening and fetching.
  - The CSP blocks `eval` and any direct `fetch()` from the page.
  - No console errors.
- **TypeScript checks** still pass after the shared change (results below).

## Go vs Electron

Measured on this Mac (Apple M2), Apple Silicon builds of the same app version.

### Size

| What                                        | Electron    | Go (Wails) | Result                 |
| ------------------------------------------- | ----------- | ---------- | ---------------------- |
| Installed app (`GeneExplorer.app`)          | 259.6 MB    | 10.6 MB    | **24.5× smaller**      |
| Download (zipped app)                       | 121.3 MB    | 4.4 MB     | **27.8× smaller**      |
| UI JavaScript + CSS (no source maps)        | 840 KB      | 1,173 KB   | Go build **40% bigger** |

The UI bundle is bigger because esbuild cannot strip the unused parts of the `zod` library the way Vite does. `zod` leaves the UI in G4, when response checking moves to Go.

### Speed

| What                                        | Electron / Node | Go         | Result                     |
| ------------------------------------------- | --------------- | ---------- | -------------------------- |
| Build the UI (best of 3)                    | 0.82 s (Vite)   | 0.11 s     | **7.5× faster**            |
| Build the whole app, typical rebuild        | 13.1 s          | 4.8 s      | **2.7× faster**            |
| Build the whole app, empty Go build cache   | 13.1 s          | 49.6 s     | Go **3.8× slower** (one-off) |

The Go build is slow only the first time, while it compiles Wails and the macOS webview bindings. The Electron build doesn't compile Electron; it copies a prebuilt 250 MB runtime.

### Startup and memory (real apps)

Each app was launched 4 times in a row, on 2026-11-29 with your OK, using `tools/go-port-bench/launch.py`. It starts the app binary and then measures:

- **Window on screen:** time until a window owned by the app is visible (`winup.swift`).
- **Memory:** 3 s after startup work quiets down, summed over all of the app's processes. Electron has a main process plus 3 helpers. Wails has its own process plus the 3 WebKit processes macOS starts for it.
- Two kinds of memory are recorded. **RSS** is what is loaded. **Footprint** is what macOS charges to the app, the same number Activity Monitor shows as "Memory".

| What (median of the 3 warm launches; first launch in brackets) | Electron       | Go (Wails)    | Result               |
| -------------------------------------------------------------- | -------------- | ------------- | -------------------- |
| Window on screen                                               | 460 ms (2,686) | 337 ms (881)  | **1.4× faster** (3.0× on the first launch) |
| Memory, RSS                                                    | 449 MB (413)   | 228 MB (235)  | **2.0× less**        |
| Memory, footprint                                              | 144 MB (244)   | 139 MB (117)  | about the same (3% less) |

What this means:

- **Window time is not quite like for like.** Electron shows its window only after the page has painted (`ready-to-show`). Wails shows the window first and then loads the page. The Go app's window may appear before the page is drawn, so part of the 1.4× is this timing difference.
- **Footprint is the fairer memory number,** and on it the two are close. Both apps run a full browser engine (Chromium in Electron, the system WebKit in Wails), and that is most of the memory. Wails' RSS is lower because WebKit is part of macOS and shared with other apps; Electron carries its own copy of Chromium.
- **The "startup work done" time was too noisy to report** (3–15 s for Electron, 3–8 s for Go between launches), so it is left out. A better "page ready" signal is needed, which comes with the G6 end-to-end tests.

### Code size

| What (no tests)                                                       | Electron                              | Go                                        |
| --------------------------------------------------------------------- | ------------------------------------- | ----------------------------------------- |
| Desktop shell, bridge checks, test mode, CSP, window state, UI build | 585 lines (TS + build script)         | 1,046 lines of Go + 107 lines of TS bridge |

As in G1, the Go version is about **2× longer**. Go spells out what zod schemas and Electron's built-in roles (zoom, close, window state helpers) did in a line each.

## Not done

- **The slow first cache read from G1** still needs re-measuring with the real app; it needs the same launch.
- **PDF export:** the Go app says it is not available yet (see PLAN.md).
- **Zoom in/out:** no menu items; Wails v2 has no zoom roles.
- **Alignment worker:** still the TypeScript worker. `cmd/buildui` builds it as a separate file until G3 moves the aligner to Go.
- **Node at build time: none.** The first CI run failed because `cmd/buildui` still read `zod` from `node_modules`, which only existed on my Mac. zod is now vendored as one file, like 3Dmol, and the UI builds with `node_modules` removed. Any other bare import now fails the build. Node is still used for the UI's type check and lint (see PLAN.md).
- **CI:** all 4 jobs pass on `9e81d31` (run 46360634626), including the new macOS job that builds the Go app (10 MB) with no Node and checks the release binary has no test mode.
