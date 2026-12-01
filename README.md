# GeneExplorer

GeneExplorer is a desktop app (Windows, macOS, Linux) for exploring a gene in any species: what it is, where it sits in the genome, its protein and AlphaFold 3D structure, its orthologs (the same gene in other species, from a common ancestor gene), and a side-by-side comparison of two genes with a structure overlay. Every fact shows where it came from, and anything missing says "not available" instead of being guessed.

**Educational use only.** Not a medical or clinical tool. AlphaFold structures are computer predictions, and orthology is inferred, not measured.

![Protein and structure tab, light theme](docs/screenshots/light-5-protein.png)

| Overview                                           | Compare                                           | Dark theme                                               |
| -------------------------------------------------- | ------------------------------------------------- | -------------------------------------------------------- |
| ![Overview](docs/screenshots/light-3-overview.png) | ![Compare](docs/screenshots/light-5c-compare.png) | ![Dark protein tab](docs/screenshots/dark-5-protein.png) |

## Download

Get an installer from the [Releases page](https://github.com/reeper316099/GeneExplorer/releases) and check it against `SHA256SUMS` on the same page.

| OS      | File                                                                          |
| ------- | ----------------------------------------------------------------------------- |
| Windows | `-windows-x64-setup.exe` installer, or `-windows-x64-portable.exe`            |
| macOS   | `-macos-universal.dmg` (one app for Apple Silicon and Intel)                  |
| Linux   | `-linux-x64.tar.gz` (needs GTK 3 and WebKitGTK 4.1, standard on Ubuntu 24.04) |

The app is about 23 MB installed on macOS (10.5 MB download). It is a Go program with the system's own web view (Wails); it does not bundle a browser.

### Unsigned apps (please read)

Windows and macOS builds are **UNSIGNED** (signing needs paid certificates). Your OS will warn you; that is expected for an unsigned app and not proof of a problem. Compare the file's SHA-256 with `SHA256SUMS` first.

- **Windows (SmartScreen):** "Windows protected your PC" → **More info** → **Run anyway**.
- **macOS (Gatekeeper):** open the `.dmg` and drag the app to Applications. If it "can't be opened" or is "damaged", right-click the app → **Open** → **Open**. If that is not offered, run `xattr -dr com.apple.quarantine /Applications/GeneExplorer.app` once in Terminal (removes the download quarantine flag from this one app).
- **Linux:** unpack the `.tar.gz` and run `./GeneExplorer` (if it does not start: `sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0`). The folder has a `.desktop` file and an icon for your app menu.

There is no auto-update; download new versions manually. The app needs the internet for new genes. Every gene you open is saved on your computer (see "Your saved genes" on the home screen) and opens offline from then on.

## Features

- Search by symbol plus species, NCBI Gene ID, UniProt accession (and isoform) or RefSeq accession.
- Gene overview, genome location and exon structure, UniProt protein features, AlphaFold 3D structure coloured by confidence (pLDDT).
- Orthologs from NCBI and OrthoDB, shown separately and never merged, with clade grouping, filters and CSV export.
- Compare two genes: field table, protein alignment, identity windows, FASTA/CSV export, and 3D overlay with RMSD.
- Saved genes with nested folders: every gene you open is kept for offline use, with sizes, refresh and delete.
- JSON export and a printable report (the system print dialog saves it as PDF). Light and dark themes, and zoom.

## How it works

```text
 UI (vanilla TypeScript + 3Dmol.js, in the system web view; strict CSP, makes no network requests)
   |  window.geneExplorer -> Wails bindings (typed; errors come back as data)
   v
 Go
   bridge     every argument checked; 30 data methods, each cancellable by request ID
   core       gene lookup (identity via cross-references), panel loaders, comparison, structure overlay
   api        URL builders, response checks (like zod: required/optional/null, first bad path), parsers -> Sourced<T>
   bio        global alignment (Gotoh, BLOSUM62), PDB reading, superposition (Horn)
   netclient  allowlist -> per-host rate limit -> in-flight de-dupe -> saved genes / disk cache -> retry/backoff
   |
   v
 Public APIs: UniProt | NCBI Datasets | AlphaFold DB | OrthoDB
```

The code is in `goport/` (Go) and `src/` (UI). Identity mapping, ranking, alignment, superposition and the cache design are written up in [ALGORITHMS.md](ALGORITHMS.md). How the parts fit together is in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md). Sources, licences and citations are in [DATA-SOURCES.md](DATA-SOURCES.md) and on the app's About page.

## Honest-science notes

- Orthology is inferred by software. NCBI and OrthoDB use different methods, so they are shown side by side and "none in this source" does not mean "none exist".
- Genes and proteins are linked only by database cross-references, never by matching symbols. Unconfirmed links are labelled.
- UniProt entries are marked reviewed or unreviewed; the canonical isoform is shown with a manual switch; obsolete accessions show their replacements.
- AlphaFold models are predictions. Low-pLDDT regions are often flexible or disordered. A superposition RMSD measures backbone closeness for the matched residues, not shared function. Overlays are refused below 30% sequence identity.

## Validation

The app was first built in TypeScript/Electron (validated 2026-11-18/19, [docs/PHASE7-REPORT.md](docs/PHASE7-REPORT.md)) and then ported to Go phase by phase ([docs/go-port/](docs/go-port/PLAN.md)). The Go code was checked against the TypeScript results before the TypeScript copies were removed.

| Check                                                                                        | Data                                                | Result                                                    |
| -------------------------------------------------------------------------------------------- | --------------------------------------------------- | --------------------------------------------------------- |
| Go unit, property and fuzz tests                                                             | offline, fixtures                                   | all pass, race detector on                                |
| Go vs the TypeScript version (parsers, 1,400 broken responses, lookups, comparison, overlay) | recorded responses                                  | identical, down to error messages (G4)                    |
| End-to-end: real UI and Go bridge in headless Chrome                                         | recorded fixtures                                   | 34 passed                                                 |
| UI unit and property tests (Vitest, CI only)                                                 | records written by the Go parsers                   | 65 passed                                                 |
| Aligner vs Biopython 1.86                                                                    | 38 reference cases, plus 8 fresh real protein pairs | scores identical                                          |
| Aligner vs brute force                                                                       | 400 small random pairs                              | identical scores                                          |
| Superposition vs Biopython                                                                   | 17 reference cases, plus 4 fresh structure pairs    | RMSD within 1e-6; bit-identical to the TypeScript version |
| Spot-check vs NCBI E-utilities, UniProt FASTA, AlphaFold files, Alliance of Genome Resources | live, 9 genes in 8 species (TypeScript version)     | 76 PASS, 0 FAIL, 14 informational                         |

## Run it yourself

Needs Go 1.27 and the Wails CLI (`go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1`). No Node is needed to build or run the app. All commands run in `goport/`.

```bash
wails dev                                    # run with live rebuilds
wails build                                  # build the app into build/bin
scripts/package.sh macos                     # release package (macos, windows or linux; on that OS)
go test ./internal/... ./cmd/...             # unit, property and comparison tests (offline)
go test -tags testmode ./e2e                 # end-to-end tests: real UI in headless Chrome (needs Chrome)
go run -tags testmode ./cmd/uiserve          # the UI with recorded data at http://127.0.0.1:34199
go run ./cmd/devtool smoke                   # one real request per source for 8 genes (needs internet)
go run ./cmd/devtool record                  # re-record the fixtures from the real servers
go run ./cmd/devtool records                 # refresh the parsed records the UI's unit tests read
```

The UI's TypeScript checks run in CI (Node 22): `npm ci && npm run lint && npm run typecheck && npm run format:check && npm test`. Biopython references: `npm run ref:generate` (needs `tools/requirements.txt` in a venv).

## Security

The page has a strict Content-Security-Policy (no `eval`, no network access); only the Go side fetches, from an allowlist of `https` hosts, with size caps and timeouts. Every argument the UI sends is checked in Go, and errors come back as data. External links open only for allowlisted hosts. Fixture (test) mode exists only in builds made with `-tags testmode`; the packaging script and CI check that a release binary does not contain it.

## Limitations

- Windows/macOS builds unsigned (macOS: ad-hoc signed only); no auto-update.
- Ensembl is not used (unreachable from the development network). Ensembl IDs, HGNC IDs, OrthoDB group IDs and free-text name search are not searchable yet.
- NCBI lists at most one ortholog per species, so the "pick one of several" flow is covered by logic tests only.
- No per-domain superposition.
- The report is printed through the system print dialog ("Save as PDF" there); macOS opens it in landscape, so pick portrait under Show Details if you prefer.
- The Windows and Linux packages are built and checked in CI only; they have not been run by hand.

## Release a version

1. Make sure **CI** is green on `main` (it also builds the three packages).
2. Tag and push: `git tag v0.2.0 && git push origin v0.2.0`. The **Release** workflow builds the packages on macOS, Windows and Linux and publishes them with `SHA256SUMS` under **Releases**.

## Stretch features, ranked by impact versus effort

1. **Scheduled live check that opens an issue on API drift** (high impact, low effort). `go run ./cmd/devtool smoke` already reports drift; add a weekly workflow.
2. **PAE viewer** (high impact, medium effort). AlphaFold's predicted aligned error shows which parts of a model are placed confidently relative to each other.
3. **Code signing, notarization and auto-update** (high impact, high effort, costs money). Removes the OS warnings.
4. **Gene neighbourhood / synteny view** (medium impact, medium effort). Shows neighbouring genes across species.
5. **Per-domain superposition and RMSD** (medium impact, medium effort). Fits each UniProt domain separately.

## What I learned

TODO (yours to write): a few honest sentences about what you learned building this.

## Licence

Code: MIT, see [LICENSE](LICENSE). The data belongs to its providers and stays under their licences ([DATA-SOURCES.md](DATA-SOURCES.md)).
