# Architecture

GeneExplorer is a desktop app built with [Wails](https://wails.io) v2. It has two parts:

- **The Go side** (`goport/`) does everything that touches the outside world or does heavy work: networking, caching, saved genes, parsing and checking server responses, gene logic, alignment and structure superposition.
- **The UI** (`src/`) is TypeScript, shown in the system web view (WebKit on macOS and Linux, WebView2 on Windows). It only draws screens and handles clicks. It makes **no network requests** and has no file access; everything goes through the bridge.

There is no Electron and no Node at runtime. Node is used only in CI, to lint, type-check and unit-test the TypeScript.

```mermaid
flowchart LR
  subgraph WebView["Web view (src/, TypeScript)"]
    UI["ui/ views and app.ts"] --> CORE_TS["core/ (display logic)"]
    UI --> API_TS["api/client.ts"]
    API_TS --> WB["platform/wails-bridge.ts<br/>window.geneExplorer"]
  end
  WB <-->|"Wails bindings<br/>+ events"| BR
  subgraph Go["Go process (goport/)"]
    BR["internal/bridge"] --> CORE["internal/core<br/>gene logic"]
    BR --> BIO["internal/bio<br/>alignment, PDB, superposition"]
    BR --> DASH["internal/dashboard<br/>saved genes + folders"]
    CORE --> API["internal/api<br/>endpoints, parse, checks"]
    API --> NET["internal/netclient<br/>allowlist, rate limits"]
    NET --> CACHE["internal/cache"]
    DASH --> STORE["internal/store"]
  end
  NET -->|HTTPS| EXT["UniProt · NCBI · Ensembl<br/>AlphaFold · OrthoDB"]
```

## Repository layout

| Path | What it is |
| --- | --- |
| `goport/main.go` | Entry point: opens the data folder, cache and store, wires the parts together and starts the Wails window. |
| `goport/shell.go` | Window glue: menus, save dialog, print, opening links, window state, events sent to the UI. |
| `goport/internal/` | All Go packages (below). |
| `goport/cmd/buildui` | Bundles `src/` into `goport/frontend/dist` with esbuild's Go library, so building needs no npm. |
| `goport/cmd/devtool` | Developer commands: re-record fixtures, live smoke test, spot-check and cross-check helpers, UI test records. |
| `goport/cmd/uiserve` | Test only: serves the UI to an ordinary browser through the real Go bridge. |
| `goport/e2e` | End-to-end tests (chromedp, headless Chrome). |
| `goport/uivendor/3dmol` | Vendored 3Dmol.js for the structure viewer. |
| `goport/scripts/package.sh` | Builds the macOS, Windows or Linux package. |
| `goport/build/` | App icon and macOS `Info.plist`. Build output (`bin/`, `release/`) is git-ignored. |
| `src/` | The TypeScript UI. |
| `tests/unit`, `tests/fixtures` | Vitest unit tests for the UI, and recorded server responses. |
| `tools/` | Python reference checks (Biopython), the palette check, and benchmark helpers from the port. |
| `docs/` | Phase reports, Go-port reports (`go-port/`), screenshots, and this file. |

## The Go side

The packages go roughly from the outside world inwards.

### Network and storage

- **`netclient`**: the only code that talks to the internet.
  - Allows only `https` URLs on the hosts in `allowlist.go`: `rest.uniprot.org`, `api.ncbi.nlm.nih.gov`, `rest.ensembl.org`, `alphafold.ebi.ac.uk` and `data.orthodb.org`. URLs with credentials or custom ports are refused.
  - Each host has its own rate limit, concurrency limit, size limit and cache lifetime.
  - Sends the same `User-Agent` everywhere: `GeneExplorer/<version>`, with no personal data.
  - Retries, cancellation, and an offline mode that only answers from the cache.
  - Unpacks UniProt's doubly gzipped responses.
  - A separate list says which sites "open in browser" links may go to.
- **`cache`**: the HTTP response cache. One JSON file per request, an expiry time per entry, and a 500 MB total limit (50 MB per entry). The least recently used entries are removed first. Every read is checked, and a damaged file counts as a miss.
- **`store`**: saved gene data on disk, one file per response, named `<TAG>~<hash>.json`. This lets one gene's data be listed, sized and deleted from file names alone. Writes are atomic (temp file, then rename).
- **`library`**: the list of saved genes that the home-screen cards show.
- **`folders`**: the nested-folder model for the dashboard. A folder is only a label.
- **`dashboard`**: ties the library, the folders and the store together, and builds the home screen: breadcrumbs, subfolders and cards. Changes are written to disk before they are applied in memory.
- **`winstate`**: remembers the window size and position.
- **`genekey`**: checks gene IDs before they are used in file names.

All of it lives in the user config folder under `GeneExplorerGo/`: `cache/`, `saved/` and the window state file. On macOS that is `~/Library/Application Support/GeneExplorerGo`.

### Data and science

- **`api`**: one function per data-source call (`endpoints.go`, `client.go`).
  - Every response is decoded and checked against a schema (`schemas.go`, `decode.go`), the way zod did in the TypeScript version.
  - Unknown extra fields are ignored. A missing or wrong-typed field becomes an error that names the field. Bad data is never passed on.
  - Decoding uses `encoding/json/v2`.
- **`domain`** and **`ids`**: the app's record types and identifier parsers. The JSON they produce is exactly what the UI's TypeScript types expect.
- **`core`**: the gene logic.
  - What a search means (symbol, accession, NCBI Gene ID, Ensembl ID, free text).
  - How a gene and a protein are linked. This uses cross-references only; a shared symbol is never enough.
  - Lineage groups for species.
  - The gene page's slower panels: structure, isoforms, NCBI orthologs and OrthoDB.
  - The two-protein comparison and the structure overlay.
- **`bio`**: the science code.
  - Global protein alignment: Needleman–Wunsch with affine gaps (Gotoh), scored with BLOSUM62.
  - A PDB C-alpha reader. AlphaFold's pLDDT is read from the B-factor column.
  - Optimal rigid superposition with Horn's quaternion method.
  - Checked against Biopython reference files. See [ALGORITHMS.md](../ALGORITHMS.md).
- **`jsnum`**: copies of JavaScript's number and string rules (`toFixed`, `encodeURIComponent`, `Math.hypot`, and others). With them the Go results match the old TypeScript results bit for bit, and the parity tests can compare hashes.

### The bridge

**`bridge`** is everything the UI is allowed to ask for. Wails exposes every exported method on `bridge.Bridge` to the page.

- **Data methods:**
  - `Api*`: one per data-source call.
  - `Resolve`: runs a search.
  - `Load*`: the gene page panels.
  - `Compare` and `Overlay`.

  Each returns `{ok, value, error, fetched}`.
- **Alignment:** `Align` and `AlignCancel`. Progress goes to the page as `align:progress` events.
- **Saved genes:** `Library*`, `Folder*` and `Gene*`.
- **App:** `CacheInfo`, `ClearCache`, `SaveFile` (opens a save dialog), `PrintReport` (opens the system print dialog), `OpenExternal` (only for hosts on the link allowlist), `AppInfo` and `Cancel`.

Every argument from the UI is checked (length, format, allowed values) before it is used. Errors go back as data and never as exceptions.

**Where data comes from.** When a data method needs a response, it looks in this order:

1. **Saved genes.** The open gene's saved copy is used first.
2. **The cache.**
3. **The network.**

What a gene page loads is saved for that gene, so it opens offline later. Offline, a symbol search that matches exactly one saved gene opens that gene from its saved data (`resolveSaved`).

**Menus.** Menu items reach the UI as `menu:command` events (export, zoom, about, sources). The handlers are in `shell.go`.

### Security

- **`webguard`**:
  - Sets a strict Content-Security-Policy on every page response: nothing remote, no `eval`, no inline scripts.
  - Also sets `nosniff` and `no-referrer`.
  - Provides the same policy for a `<meta>` tag.
- **Pages:** Wails serves them only from the embedded UI files. Outside links open in the system browser, through `OpenExternal`.
- **Network:** the hosts are allowlisted in `netclient`, and the UI never fetches anything itself.
- **App data:** stays on the user's machine. No accounts and no telemetry.

### Test mode

`internal/testmode` and `internal/uiharness` are compiled in only with the `testmode` build tag.

- **Recorded answers:** test mode answers requests from the recordings in `tests/fixtures` instead of the network.
- **Temporary data:** it can use a throwaway data folder.
- **The harness** serves the UI over HTTP with a JSON bridge and an event stream, so the end-to-end tests drive the real UI and the real Go bridge in headless Chrome. No window opens.
- **Release check:** `package.sh` fails if a release binary contains test-mode code.

## The UI (`src/`)

- **`main.ts`**: loads the styles, installs the bridge and starts the app.
- **`platform/wails-bridge.ts`**: builds `window.geneExplorer` (typed in `shared/types.ts`) on top of the Wails bindings, and turns failures into error results.
- **`api/client.ts`**: the `GeneApi` the rest of the UI uses. Every call goes to a Go data method.
- **`core/`**: display logic that stays in TypeScript.
  - Search routing, isoform lists, ortholog tables, comparison tables and CSV export.
  - `resolve.ts`, `loaders.ts` and `compare.ts` are thin wrappers over the Go methods.
- **`bio/`**: types only, plus the pLDDT colour bands and a BLOSUM62 lookup for the alignment match line. The actual alignment and superposition run in Go.
- **`ui/`**: the app shell (`app.ts`), status bar, preferences, exports, the 3D viewer (`viewer3d.ts`, 3Dmol) and SVG drawings (`svg/`).
- **`ui/views/`**: one file per screen or tab: search, gene page, overview, location, protein, compare, overlay, report, species, library (home), about.
- **`styles/`**: design tokens (light and dark) and layout. Zoom is CSS zoom on the root element, with the layout sized to the window.

Preferences, recent genes, favorites, theme and zoom are kept in the web view's `localStorage`. Saved genes and the cache are on the Go side.

## What happens when you open a gene

1. You type `TP53` with "human" picked. The UI calls `Resolve` through `window.geneExplorer.goData`.
2. In Go, `core` works out that this is a symbol search. It asks `api` for the NCBI gene and the matching UniProt entry.
3. Each request goes through the fetch order above. A network request is allowlisted, rate-limited, cached, and its response is checked against its schema.
4. `core` checks that the gene and protein records cross-reference each other, and returns a resolution: the gene, the protein and how strong the link is.
5. The UI draws the gene page, then asks for the slower panels (`LoadStructure`, `LoadNcbiOrthologs`, `LoadOrthoDb`, …) as you open each tab.
6. The dashboard saves what the page loaded under that gene, so it opens offline next time.

## Building, testing, shipping

- **Build:** `go run ./cmd/buildui`, then `wails build` (both in `goport/`). The UI bundle is embedded in the binary.
- **Go tests:** unit tests, and parity tests against the old TypeScript results (`core/testdata/ts-core.json`). There are also fuzz tests (API decoding, alignment, library and folders) and 34 end-to-end tests (`go test -tags testmode ./e2e`).
- **UI tests:** 65 Vitest tests, on real records written by the Go parsers. In CI, a Go test fails if those records are out of date.
- **CI** (`.github/workflows/ci.yml`):
  - `ui-checks` (Node): lint, format, types, unit tests and the palette check.
  - `go`: format, vet, race tests, the full TypeScript comparison, fixture mode, end-to-end tests and fuzzing.
  - `packages`: builds the three packages.
- **Release** (`release.yml`): pushing a `v*` tag builds the macOS `.dmg` (universal), the Windows installer and portable `.exe`, and the Linux `.tar.gz`. It publishes them to GitHub Releases with `SHA256SUMS`.

## Known loose ends

- `Bridge.FetchJSON` and `FetchText` still exist on the Go side and are callable from the page, although the UI no longer uses them. They go through the same allowlist and checks, and the package comment in `bridge.go` still describes the old Electron preload.
- The saved-data folder is named `GeneExplorerGo`, a name left over from when both versions were installed side by side.


## Diagram

```mermaid
%% Generated by https://gitdiagram.com/reeper316099/geneexplorer
flowchart TD

subgraph group_ui["Desktop interface"]
  node_app["App routing<br/>[app.ts]"]
  node_search["Gene search<br/>[search.ts]"]
  node_panels["Gene panels<br/>[gene-page.ts]"]
  node_orthologs["Ortholog browsing<br/>[species.ts]"]
  node_structureui["Protein structure view<br/>[protein.ts]"]
  node_exports["Reports and exports<br/>[exports.ts]"]
  node_shell["Desktop runtime<br/>[main.go]"]
end

subgraph group_data["Data retrieval"]
  node_api_ts["Typed API client<br/>[client.ts]"]
  node_wails["Wails transport<br/>[wails-bridge.ts]"]
  node_bridge["Go data bridge<br/>[api.go]"]
  node_goapi["API parsing<br/>[client.go]"]
  node_net["Network client<br/>[client.go]"]
end

subgraph group_science["Gene analysis"]
  node_geneview["Gene page model<br/>[gene-view.ts]"]
  node_compare["Gene comparison<br/>[compare.ts]"]
  node_resolve["Identity resolution<br/>[resolve.ts]"]
  node_coreload["Panel loaders<br/>[loaders.ts]"]
  node_alignment["Protein alignment<br/>[align.go]"]
  node_overlay["Structure superposition<br/>[superpose.go]"]
end

subgraph group_saved["Local library"]
  node_store[("Saved gene library<br/>[library.go]")]
  node_folders["Library folders<br/>[folders.go]"]
  node_cache[("Disk cache<br/>[cache.go]")]
end

node_user(("Researcher"))
node_services{{"Public biology APIs"}}

node_user -->|"searches"| node_search
node_search -->|"opens gene"| node_app
node_app -->|"resolves query"| node_resolve
node_resolve -->|"requests records"| node_api_ts
node_app -->|"creates view"| node_geneview
node_geneview -->|"loads panels"| node_coreload
node_geneview -->|"supplies page data"| node_panels
node_panels -->|"renders orthologs"| node_orthologs
node_panels -->|"renders protein"| node_structureui
node_app -->|"routes comparison"| node_compare
node_compare -->|"aligns sequences"| node_alignment
node_compare -->|"overlays structures"| node_overlay
node_geneview -->|"exports records"| node_exports
node_api_ts -->|"dispatches calls"| node_wails
node_wails -->|"invokes methods"| node_bridge
node_shell -->|"registers bridge"| node_bridge
node_bridge -->|"requests data"| node_goapi
node_goapi -->|"fetches endpoints"| node_net
node_net -->|"fetches records"| node_services
node_shell -->|"opens cache"| node_cache
node_shell -->|"creates library"| node_store
node_app -->|"manages saved genes"| node_store
node_app -->|"organizes saved genes"| node_folders

click node_app "https://github.com/reeper316099/geneexplorer/blob/main/src/ui/app.ts"
click node_search "https://github.com/reeper316099/geneexplorer/blob/main/src/ui/views/search.ts"
click node_geneview "https://github.com/reeper316099/geneexplorer/blob/main/src/core/gene-view.ts"
click node_panels "https://github.com/reeper316099/geneexplorer/blob/main/src/ui/views/gene-page.ts"
click node_compare "https://github.com/reeper316099/geneexplorer/blob/main/src/ui/views/compare.ts"
click node_orthologs "https://github.com/reeper316099/geneexplorer/blob/main/src/ui/views/species.ts"
click node_structureui "https://github.com/reeper316099/geneexplorer/blob/main/src/ui/views/protein.ts"
click node_exports "https://github.com/reeper316099/geneexplorer/blob/main/src/ui/exports.ts"
click node_api_ts "https://github.com/reeper316099/geneexplorer/blob/main/src/api/client.ts"
click node_wails "https://github.com/reeper316099/geneexplorer/blob/main/src/platform/wails-bridge.ts"
click node_bridge "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/bridge/api.go"
click node_resolve "https://github.com/reeper316099/geneexplorer/blob/main/src/core/resolve.ts"
click node_coreload "https://github.com/reeper316099/geneexplorer/blob/main/src/core/loaders.ts"
click node_goapi "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/api/client.go"
click node_net "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/netclient/client.go"
click node_alignment "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/bio/align.go"
click node_overlay "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/bio/superpose.go"
click node_store "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/library/library.go"
click node_folders "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/folders/folders.go"
click node_cache "https://github.com/reeper316099/geneexplorer/blob/main/goport/internal/cache/cache.go"
click node_shell "https://github.com/reeper316099/geneexplorer/blob/main/goport/main.go"

classDef toneNeutral fill:#f8fafc,stroke:#334155,stroke-width:1.5px,color:#0f172a
classDef toneBlue fill:#dbeafe,stroke:#2563eb,stroke-width:1.5px,color:#172554
classDef toneAmber fill:#fef3c7,stroke:#d97706,stroke-width:1.5px,color:#78350f
classDef toneMint fill:#dcfce7,stroke:#16a34a,stroke-width:1.5px,color:#14532d
classDef toneRose fill:#ffe4e6,stroke:#e11d48,stroke-width:1.5px,color:#881337
classDef toneIndigo fill:#e0e7ff,stroke:#4f46e5,stroke-width:1.5px,color:#312e81
classDef toneTeal fill:#ccfbf1,stroke:#0f766e,stroke-width:1.5px,color:#134e4a
class node_app,node_search,node_panels,node_orthologs,node_structureui,node_exports,node_shell toneBlue
class node_api_ts,node_wails,node_bridge,node_goapi,node_net toneAmber
class node_geneview,node_compare,node_resolve,node_coreload,node_alignment,node_overlay,node_services toneMint
class node_store,node_folders,node_cache toneRose
class node_user toneIndigo
```
