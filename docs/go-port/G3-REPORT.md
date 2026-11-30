# G3 report: science code in Go

**Status:** done (2026-11-29).
- All four parts of the science code are ported and checked: BLOSUM62, the aligner, the PDB reader and writer, and superposition.
- In the Go app, **alignment now runs in Go**, replacing the Web Worker.
- Superposition and the PDB functions are ported and tested, but the UI still calls the TypeScript versions. Their callers (`core/compare.ts`, `core/overlay.ts`, `core/gene-view.ts`) move to Go in G4, so they get wired in then, without plumbing them twice.

## What was built

- **`goport/internal/bio`:**
  - `blosum62.go`, generated from the TypeScript table.
  - `align.go`: Needleman-Wunsch with affine gaps (Gotoh), the same tie-breaking as TypeScript, cancellable, with progress every 32 rows.
  - `pdb.go`: the C-alpha reader, pLDDT bands, and rewriting coordinates of a whole PDB file.
  - `superpose.go`: Horn's quaternion method, always a proper rotation.
- **Bridge:** `Align(jobId, a, b)` and `AlignCancel(jobId)`, with progress sent to the UI as `align:progress` events. Wails runs each call on its own goroutine, so a long alignment never holds up network calls, and Cancel reaches it mid-run.
- **UI:** `src/ui/align-client.ts` uses the Go aligner when the app provides it (`window.geneExplorer.science`). Under Electron it still uses the Web Worker. Cancel answers at once and stops the Go job.

## Same results as before

The Go code is checked three ways:

1. **Against Biopython 1.86**, using the same reference files as the TypeScript tests:
   - All 38 alignment cases match on score. Each alignment strips back to its inputs and re-scores to that score. Where Biopython found exactly one best alignment, ours is that alignment.
   - All 17 superposition cases match: RMSD to 1e-6, and rotation and translation to 1e-5 and 1e-4 where the rotation is unique.
2. **Against the TypeScript code itself.** `tools/go-port-bench/dump-ts-bio.ts` wrote what TypeScript returns for 342 alignments (the 38 Biopython cases, 300 seeded random pairs with five gap settings and rare letters, and 4 refusals), the 4 recorded AlphaFold models, and 100 point clouds. The Go tests require:
   - **identical alignment results**: same JSON, column for column, including refusal messages;
   - **identical PDB parsing**: the same SHA-256 of every residue;
   - **byte-identical transformed PDB files**;
   - superposition equal to 1e-9.
3. **Properties:**
   - Score equals brute force on 400 small random pairs, half of them with cheap gaps so gaps really get used.
   - Alignment score is symmetric, and residue pairs are always increasing.
   - Superposition always returns a proper rotation (determinant +1) and is never worse than not moving, over 300 random and mirror-image sets.
   - Refusals, cancelling, progress calls, and PDB edge cases are covered: alternate locations, unknown residues, a blank chain, a broken record, and no C-alpha atoms.
   - Two fuzz tests: the PDB reader and the aligner, 20 s each in CI.

**One real difference was found and fixed.** The first comparison showed 17 lines of a transformed structure file differing from TypeScript in the third decimal. The cause: on Apple Silicon the Go compiler fuses `a*b + c` into a single rounding step (FMA), while JavaScript rounds after the multiply and again after the add. Wrapping each product in `float64(…)`, which Go's spec says prevents fusing, made the files byte-identical. `toFixed(3)` rounding is also matched to JavaScript, including exact halves and `-0`; the expected values come from Node itself.

**In the real UI**, checked in my browser pane through the Go bridge with recorded data:
- Human TP53 vs mouse Trp53 made one `Align` call, started **no Web Worker**, and showed **"Identity 78.6% (304 identical of 387 aligned positions)… Score 1540"**. That is the same text as before, and the score matches Biopython.
- The alignment overview and all 3 structure viewers rendered, with no console errors.

## Go vs TypeScript

Same inputs on both sides (`tools/go-port-bench/g3.ts` and `BenchmarkG3*`). Apple M2, Node 22.15.1, Go 1.27.4. TypeScript: best of 5 after a warm-up. Go: `go test -bench`, 5 runs.

| Workload                                          | TypeScript | Go       | Result          |
| ------------------------------------------------- | ---------- | -------- | --------------- |
| All 38 Biopython reference alignments             | 25.6 ms    | 11.0 ms  | **2.3× faster** |
| lacZ vs lacZ (1024 x 1030 residues)               | 11.6 ms    | 4.6 ms   | **2.5× faster** |
| Largest allowed (2000 x 1999, ~4M cells)          | 20.7 ms    | 16.9 ms  | **1.2× faster** |
| Parse + transform the 4 AlphaFold models          | 10.8 ms    | 7.2 ms   | **1.5× faster** |
| Superpose 1,000 point pairs, 100 times            | 3.4 ms     | 2.4 ms   | **1.4× faster** |
| Peak memory of the benchmark process              | 278 MB     | 72 MB    | **3.9× less**   |

Some notes:
- The gap is smallest on the biggest alignment. Once V8's JIT has warmed up, its typed-array loop is close to native speed.
- These timings leave out what the Web Worker added in the Electron app: starting a worker and copying the result back through `postMessage`. They also leave out the Go bridge's own cost. In the browser-pane check, the whole TP53 vs Trp53 alignment came back about 240 ms after the click, but that includes the test server's HTTP round trip, so it is not a fair figure for the Wails app.
- The Go aligner allocates the same three `int32` tables as TypeScript: 48 MB at the 4M-cell limit.

### Size

| What (no tests)                                                       | TypeScript | Go  |
| --------------------------------------------------------------------- | ---------- | --- |
| Science code (aligner, BLOSUM62, PDB, superposition) + worker/bridge  | 568 lines  | 794 lines |
| Tests                                                                 | 352 lines  | 505 lines |

As in earlier phases, the Go code is longer (about 40%), mostly explicit loops and error types. The app size is unchanged: the Go science code adds a few KB to a 10.8 MB app.

## Not done / notes

- **Superposition and PDB parsing are not yet called from the UI in Go.** They will be in G4, when compare, overlay and gene-view move to Go.
- **The Web Worker is still built into the Go app's UI files** (4.6 KB), because Electron uses it. It goes away when Electron is removed in G6.
- **Alignment progress events are not shown in the test server.** It has no event channel to the browser. The real Wails app sends them; that path is unit-tested on the Go side but not seen on screen yet.
