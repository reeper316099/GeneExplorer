# G5 report: saved-genes dashboard (VariantScope style)

**Status:** done (2026-11-29), ahead of G3 and G4 at your request. The dashboard exists only in the Go app; the Electron app looks the same except for the new top bar.

## What it does

Modelled on VariantScope's home page (`src/ui/home.js`, `src/core/folders.js`, `src/core/library.js`):

- **Genes save automatically when you open them.** The page tells Go which gene is open. Go saves the responses the page already loaded (copied from the cache) and everything it downloads after that, until you leave the page.
  - Saved data is used **whatever its age**, so a saved gene opens without the network.
  - After 7 days the card says **Out of date**. Old data is never deleted for its age.
  - Genes found only through UniProt (no NCBI Gene record) are not saved, because saved genes are keyed by NCBI Gene ID.
- **"Your saved genes" card** on the home page:
  - Sort by recently opened, name, size or oldest data.
  - **Delete all**, which needs a second click; folders are kept.
  - A storage line: "N saved genes, X MB in total…".
- **Gene cards:** symbol, species, full name, "Saved … ago", "Opened … ago", size and file count, which folders it is in, and an Out of date badge. Buttons:
  - **Open**.
  - **Refresh:** downloads everything again; if anything fails, the old data stays.
  - **Folders…:** tick boxes, so a gene can be in several folders.
  - **Delete:** "Click again to delete" within 4 s.
- **Folder cards** (dashed border, "Folder" badge):
  - The number of different genes inside, including subfolders, with "(N directly here)" when that differs.
  - The number of subfolders.
  - **The saved size of everything inside**, each gene counted once.
  - Buttons: Open, Rename, Move to…, Delete. Double-clicking a folder card opens it.
- **Folder toolbar:** a breadcrumb path ("All genes › Cancer › …") whose earlier steps accept drops, plus **New folder**, which creates the folder inside the open one.
- **Dialogs** (native `<dialog>`, Esc closes, focus returns to the button):
  - **Name:** a duplicate or too-long name keeps the dialog open and shows why.
  - **Folders…** for genes.
  - **Move to…** for folders: only valid places are offered, never into itself or below its own subfolders.
  - **Delete folder:** choose "folder only", where genes stay and subfolders move up, or "folder and its genes", which lists exactly which genes would go.
- **Drag and drop:** drag a gene or folder onto a folder card or breadcrumb. It calls the same Go functions as the dialogs, and the drop target is outlined.
- **Top bar like VariantScope:**
  - **GeneExplorer** is a button that goes home to the dashboard.
  - **No back/forward arrows.** Alt+←/→ and the View menu still work.
  - Rounded search box, and outlined pill buttons **About** and **Theme**.

All the rules live in Go (`internal/folders`, `internal/dashboard`): depth limit 6, no loops, unique sibling names, and at most 200 folders. The UI never edits folder data itself.

## Tests

- **Go**, all with the race detector:
  - `dashboard` 83.7% coverage. Covers: remember and add responses, data time moving back for older responses, saved data found by URL after a restart, deleting forgets saved URLs, Delete all, folder pickers, folder sizes counting each gene once, delete preview, and size and oldest sorts.
  - `bridge` 86.1%. Covers:
    - the whole browse flow: loaded-before-open responses saved, later downloads saved, nothing saved after leaving;
    - saved data served while the network is down;
    - a failed Refresh keeps the data and a working one succeeds;
    - deleting stops serving the data;
    - every folder call end to end;
    - 10 kinds of malformed input refused;
    - fetching still works with no dashboard.
  - `library` 98.4%. Also passing: the folder fuzz tests from G0.
- **TypeScript:** typecheck, lint, Prettier and all **271 unit tests** pass.
- **Electron e2e: 41/41 pass.** The back/forward test now uses Alt+←/→ and also checks that the brand button goes home.
- **Real UI through the Go bridge** (`cmd/uiserve`, recorded data, in my browser pane):
  - Opening TP53 and lacZ saved them: 6 files, 525 KB and 8 files, 703 KB.
  - Created "Cancer" and "Bacteria"; a duplicate "cancer" was refused.
  - TP53 went into Cancer through "Folders…".
  - Created the subfolder "Tumour suppressors" inside Cancer; the breadcrumbs showed the path.
  - Dragging lacZ onto Bacteria worked; the drop target was highlighted.
  - The folder cards then showed "1 gene · 703 KB saved".
  - Move to… offered only the top level and Bacteria.
  - Refresh showed "TP53 is up to date."
  - Delete folder only kept TP53 and moved its subfolder up.
  - The two-click Delete removed TP53, and the totals updated.
  - Light and dark mode both checked. No console errors.

## Go vs JavaScript

The Electron app has no dashboard, so the fair comparison is **VariantScope's own `folders.js`**, the JavaScript this feature is modelled on. Both ran the same workload: 150 folders, 1,000 genes in two folders each, 300 folder moves, 300 dashboard reads, a full picker list, and 20 sanitize passes. Both print the same checksum, **7930**, and a Go test locks that in. JavaScript side: `tools/go-port-bench/g5-folders.mjs`; Go side: `BenchmarkG5Folders`. Measured on Apple M2 with Node 22.15.1 and Go 1.27.4.

| What                                   | JavaScript (VariantScope) | Go     | Result             |
| -------------------------------------- | ------------------------- | ------ | ------------------ |
| Folder workload (best run)             | 236 ms                    | 85 ms  | **2.8× faster**    |
| Peak memory of the benchmark process   | 88 MB                     | 16 MB  | **5.4× less**      |

The memory figure is the whole process, so most of the gap is Node's own runtime.

### Size

| What                                                     | Before G5 | After G5    |
| -------------------------------------------------------- | --------- | ----------- |
| Go app (`GeneExplorer.app`)                              | 10.6 MB   | 10.8 MB     |
| Go app zipped                                            | 4.36 MB   | 4.44 MB     |
| UI JavaScript (`main.js`)                                | 620 KB    | 631 KB (+11 KB) |

The Go app with the dashboard is still **24× smaller** than the Electron app, which has no dashboard (259.6 MB).

Code: VariantScope's folders, library and home page are 916 lines of JavaScript. The Go and TypeScript versions here are 2,268 lines, which also cover what VariantScope doesn't have: Gene ID keys, folder sizes, the bridge checks, saving while browsing, and Refresh that keeps the old data on failure.

## Not done / notes

- **Not tried in the real Wails window.** Drag and drop was checked in my browser pane with synthetic drag events. The real WebKit window should behave the same (Wails' own file drop is off), but nobody has dragged a card there by hand yet.
- **UniProt-only genes are not saved** (see above).
- A rebuild over an old `build/bin` failed at the self-signing step; a clean build works, and CI always builds clean.
