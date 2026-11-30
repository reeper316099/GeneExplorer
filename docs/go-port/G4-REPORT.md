# G4 report: data and gene logic in Go

**Status:** done (2026-11-30).
- In the Go app, every request is now built, sent, checked and parsed in Go. That covers gene lookup, the gene page's slow panels (structure, isoforms, NCBI and OrthoDB orthologs), the comparison and the structure overlay. The UI gets finished records.
- **zod is gone from the Go app.** The UI bundle went from 1,173 KB to 675 KB, now smaller than Electron's 840 KB.
- The Go code returns exactly what the TypeScript code returns for every recorded response and every test input, down to the wording of error messages.
- **Speed is mixed.** Parsing responses is about 1.7× **slower** in Go than in Node, because V8's `JSON.parse` is hard to beat. The structure overlay and the comparison are 1.4× and 3.6× faster in Go. Memory is a third.

## What was built

- **`goport/internal/api`**: the Go version of `src/api`.
  - URL builders for every request.
  - Response checks that work like the zod schemas: unknown fields are allowed; required, optional and nullable fields are checked; wrong types are reported at the first bad path.
  - Parsers into domain records, and a client with the same methods as the TypeScript `GeneApi`.
  - Responses are read in one pass with Go 1.27's `encoding/json/v2`.
- **`goport/internal/core`**:
  - query classification;
  - the gene–protein identity check and gene lookup (`Resolve`);
  - lineage groups and the panel loaders (structure, isoform, NCBI orthologs, OrthoDB);
  - the comparison and the structure overlay.
- **`goport/internal/ids`, `domain`, `jsnum`**:
  - ID checks and record types, whose JSON is exactly the TypeScript types.
  - Copies of the JavaScript rules the TypeScript code relies on: `Number()`, `trim`, `toUpperCase`, `toFixed`, `encodeURIComponent`, `Math.hypot`, string length in UTF-16 units. Each is checked against Node's output.
- **Bridge:** 30 data methods (`ApiGetUniProt`, …, `Resolve`, `LoadStructure`, `LoadNcbiOrthologs`, `LoadOrthoDb`, `Compare`, `Overlay`).
  - Each takes a request ID, so Cancel works as before.
  - Each returns the result plus every fetch it made, so the status bar and saved genes keep working.
  - The fetches go through the same path as G5: saved genes, then the cache, then the network. Anything loaded while a gene page is open is saved with that gene.
  - A test keeps the UI's list of methods and the bridge's list identical.
- **UI:**
  - `cmd/buildui` swaps four modules for Go-backed versions with the same exports, all in `src/platform/go/`:
    - `api/client`;
    - `core/resolve`;
    - `core/loaders` (new: the network part of GeneView and OrthologState, split out so there was one seam);
    - `ui/compute` (new: the comparison and overlay behind an async call).
  - The views did not change apart from awaiting the comparison and overlay.
  - The overlay reads both models by URL from memory in Go. Moving the threshold slider sends only the alignment and the number.
  - Electron still builds from the TypeScript modules and works as before (all 41 end-to-end tests pass).
- **Removed:** the vendored zod (`goport/uivendor/zod`) and `cmd/vendorzod`. `src/ui/prefs.ts` now checks stored preferences by hand instead of with zod.

## Same results as before

`tools/go-port-bench/dump-ts-core.ts` records what the TypeScript code returns. `goport/internal/core/parity_test.go` requires Go to return the same, compared as SHA-256 of canonical JSON. Every check passes.

| What                                        | Cases | Result                                                                        |
| ------------------------------------------- | ----- | ----------------------------------------------------------------------------- |
| Every recorded response through every parser | 896   | identical records; identical error kind **and message**                       |
| Broken responses (seeded)                   | 1,400 | identical: accepted or refused the same way, with the same error message     |
| URL builders                                | 126   | identical URLs, including Unicode, `&`, `#`, `'` and non-breaking spaces      |
| Query classification                        | 42    | identical, including full-width characters, `ß`, emoji length, control chars |
| Gene lookup through recorded responses      | 30    | identical result and the identical list of requests, in order                 |
| Panel loaders                               | 15    | identical panels and requests                                                 |
| Comparison / overlay                        | 6 / 10 | bit-identical                                                                |
| JavaScript number/string rules vs Node      | 73    | identical                                                                     |

The broken responses are the recorded ones with a field removed, set to null, or given the wrong type. Gene lookup includes NCBI's HTTP 400, server errors, timeouts and offline cases.

Things this turned up:
- **FMA again, plus one more rounding difference.** G3's superposition matched TypeScript to 1e-9 but not bit for bit. Two causes:
  - Go fused multiply-adds in the 4×4 eigen solver.
  - Go normalised with a plain square root where TypeScript uses `Math.hypot`, which V8 computes with scaling and Kahan summation.

  Both are now copied exactly (`jsnum.Hypot`), and superposition is bit-identical.
- **A TypeScript display bug.** The overlay's refusal message said "below the 30.000000000000004% needed" (0.3 × 100 in JavaScript). Both versions now say 30%.
- **Lists with null items.** A list item that is null is refused by zod, but Go's JSON decoder quietly turns it into an empty value. The Go checker now reads lists item by item and reports the bad item at its index, as zod does.

Other checks:
- `FuzzParsers` feeds random input to all 14 parsers: 20 s in CI, no crashes.
- Bridge tests (`internal/bridge/api_test.go`) run through the real network client and cache:
  - bad arguments are refused before any request is made;
  - a gene page's structure is saved and served offline after the cache is cleared;
  - the overlay does not fetch structures again;
  - a structure URL on another host is blocked.

**In the UI**, checked in my browser pane through the Go bridge with recorded data:
- **Bridge calls:** opening TP53 made no `FetchJSON`/`FetchText` calls at all, only the Go data methods.
- **Tabs:** Overview, Location, Protein & Structure and both ortholog sources rendered. NCBI showed 668 species in 6 lineage groups.
- **Compare with mouse Trp53:** "Orthology reported", Identity 78.6%, Score 1540.
- **Overlay:**
  - "RMSD 2.85 Å over 228 of 387 aligned positions";
  - the slider at 100 refuses with the right message, and at 90 it shows RMSD 0.17 Å over 194;
  - each slider redraw took 2–6 ms through the bridge.
- **Saved genes:** TP53 appeared on the dashboard as 24 files, 3.7 MB.
- **Console:** no errors.

## Go vs TypeScript

Same inputs on both sides, with recorded responses held in memory, so there is no disk or network time (`tools/go-port-bench/g4.ts` and `BenchmarkG4*`). Apple M2, Node 22.15.1, Go 1.27.4. TypeScript: best of 5 after a warm-up, typical of 4 runs. Go: `go test -bench`, mean per run, 5 runs. The TypeScript parse figures include `JSON.parse`; the Go ones include decoding.

| Workload                                                       | TypeScript | Go      | Result               |
| -------------------------------------------------------------- | ---------- | ------- | -------------------- |
| Parse all 56 recorded JSON responses (3.2 MB)                  | 23.1 ms    | 38.2 ms | **1.7× slower**      |
| Parse the largest response (all NCBI orthologs of TP53)        | 9.4 ms     | 17.4 ms | **1.9× slower**      |
| 10 gene lookups (TP53, 7157, P04637, NM_000546.6, lacZ, …)     | 7.1 ms     | 12.7 ms | **1.8× slower**      |
| NCBI orthologs of TP53 with lineage groups (668 species)       | 15.4 ms    | 25.3 ms | **1.6× slower**      |
| OrthoDB group for P04637                                       | 4.0 ms     | 4.9 ms  | **1.2× slower**      |
| Human vs mouse p53 comparison (alignment given)                | 0.29 ms    | 0.08 ms | **3.6× faster**      |
| Overlay redrawn at 21 thresholds (slider drag), with moved PDB | 62.4 ms    | 45.6 ms | **1.4× faster**      |
| Peak memory of the benchmark process                           | 120 MB     | 40 MB   | **3× less**          |

Why parsing is slower:
- **V8's `JSON.parse` is fast.** It's hand-tuned C++, and zod's checks on top are light. Go decodes JSON through reflection.
- **The first Go version was much slower.** Parsing everything took 122 ms, because each checked field decoded its own bytes again, so deep responses were scanned many times. It went to 38 ms after three changes:
  - one pass with `encoding/json/v2`;
  - field names cached per type;
  - each field's error bookkeeping only allocated when something is wrong.
- **The rest is memory churn.** In the profile, about 40% of the remaining time is the Go runtime asking macOS for fresh memory pages (`madvise`), not JSON work.
- **It isn't visible in the app.** A gene page parses a few hundred KB, which is a few milliseconds either way, next to network requests of 100 ms or more.

### Size

| What                                                                      | Before G4 | After G4  |
| ------------------------------------------------------------------------- | --------- | --------- |
| Go app UI bundle (`frontend/dist`)                                        | 1,173 KB  | **675 KB** (Electron's renderer: 840 KB) |
| Go app installed (`wails build`)                                          | 10.6 MB   | 11.1 MB   |
| Go app zipped                                                             | 4.4 MB    | 4.4 MB    |

The app is 0.5 MB bigger for the new Go code (the JSON v2 decoder and the Unicode tables for NFKC and case mapping). The download is unchanged at 4.4 MB.

| Code (no tests)                                                         | TypeScript | Go          |
| ----------------------------------------------------------------------- | ---------- | ----------- |
| API, parsing, IDs, records, gene lookup, identity, lineage, loaders, comparison, overlay | 2,694 lines | 3,724 lines |
| Bridge glue (Go methods / TypeScript swap-in modules)                   | –          | 619 / 292 lines |

As in earlier phases, the Go version is about 40% longer. Most of the difference is the explicit field types that stand in for zod, and the copied JavaScript rules.

## Notes

- **New Go version:** `go.mod` now says Go 1.27, for `encoding/json/v2`. Go 1.27 is what was already used to build locally, and CI follows `go.mod`.
- **New direct dependency:** `golang.org/x/text`, from the Go team, for Unicode NFKC and full case mapping. It was already in the build as a dependency of Wails.
- **CI:**
  - the race-detector run checks a sample of the comparison cases (they are single-threaded and 10× slower under it);
  - a separate step runs all of them without it, in about 5 s;
  - `FuzzParsers` was added to the fuzz step.
- **Benchmark noise in earlier phases:** a stray test process from 18 November (a `vitest` worker) had kept one CPU core busy since then. It is stopped now. G1–G3's TypeScript numbers may have been slightly slowed by it; they were not re-measured.

## Not done

- **Display helpers stay in TypeScript:** table sorting and filtering, CSV writing, alignment wrapping, and the field-by-field comparison table. They are synchronous formatting of data the page already has. Moving them would add a bridge round trip to every sort click, for no gain. Whether to move any of them is left for G6.
- **The Web Worker aligner** is still built into the Go app's UI (4.6 KB) because Electron uses it. It goes in G6.
- **PDF export** is still not available in the Go app; to decide in G6.
- **Startup time and app memory** were not re-measured, since that needs launching the real window, which takes focus. The data work moved to Go, so the webview should hold less. Not measured.
