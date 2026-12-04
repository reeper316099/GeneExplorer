# Changelog

## v0.2.1 (2026-12-03)

- Fixed: proteins with no NCBI gene record (for example many RuBisCO and viral entries) are now saved on the home screen, under their UniProt accession.

## v0.2.0 (2026-11-30): the Go app

GeneExplorer is now a Go program (Wails) with the same TypeScript UI, instead of Electron and Node. The port and its measurements are in [docs/go-port/](docs/go-port/PLAN.md).

- **Much smaller.** About 23 MB installed on macOS for one app that runs on Apple Silicon and Intel (10.5 MB download), instead of about 260 MB per architecture with Electron.
- **Saved genes and folders.** Every gene you open is saved on your computer and opens offline from then on, at any age. Nested folders, sizes, Refresh, Delete and Delete all, and a home screen dashboard.
- **The report** opens as a preview; "Print or save as PDF…" opens the system print dialog (macOS: "Save as PDF" there).
- **Zoom** in the View menu (Cmd/Ctrl + =, -, 0). The File menu's Export Table, Sequences and Image, and Help's About and Data sources, now work.
- **Everything else works as before**, with results identical to the TypeScript version (checked on every recorded response and test input).
- **Fixed:** UniProt lookups failed with "The server did not return valid JSON" (UniProt now compresses its answers twice; the app unpacks both layers).
- **Fixed:** a saved gene can be found by searching for its symbol while offline, even after the cache is cleared.
- Packages: universal macOS `.dmg`, Windows installer and portable `.exe`, Linux `.tar.gz` (the `.AppImage` and `.deb` are gone).

## v0.1.0 (first release)

First public version of GeneExplorer, a desktop app (Windows, macOS, Linux) for exploring a gene in any species.

### What's new

- **Search by ID or symbol.** Gene symbol plus species, NCBI Gene ID, UniProt accession (including isoforms) or RefSeq accession. Ensembl IDs, HGNC IDs, OrthoDB group IDs and free-text name search are recognised but not searchable yet; the app says so. Symbols are never trusted as identity: genes and proteins are linked only through database cross-references, and the app says when a link is confirmed, one-way, conflicting or unconfirmed. Obsolete UniProt accessions show what replaced them.
- **Gene page with five tabs.** Overview, Location (chromosome map and exon structure), Protein and Structure (UniProt feature track and an AlphaFold 3D structure coloured by pLDDT confidence), Species (orthologs) and Compare.
- **Orthologs from two sources, shown separately.** NCBI and OrthoDB are never merged. Filter, sort and group by clade; export CSV. Missing data says "not available".
- **Compare two genes.** Field-by-field table, global protein alignment (own affine-gap implementation, run in a worker), identity windows, FASTA and CSV export, and a 3D structure overlay with RMSD and the number of residue pairs used.
- **Reports and exports.** JSON, CSV, FASTA and a printable PDF report. Every fact lists its source database, record ID and fetch time.
- **Honest science built in.** Standing "prediction, not clinical" note on structures, reviewed versus unreviewed UniProt entries, canonical isoform with a manual switch, and an educational-use disclaimer.
- **Polite and private.** Per-host rate limits, request de-duplication, disk cache with expiry, back-off that honours `Retry-After`, cancellation, and a generic User-Agent. No accounts, no API keys, no tracking.
- **Secure by design.** Sandboxed window with context isolation and a strict Content-Security-Policy; all network access happens in the main process against an allowlist; navigation and new windows are blocked; links open only for allowlisted https sites.
- **Light and dark themes**, keyboard-accessible feature tracks, minimum window 1200x760.

### Checked

- 271 unit and property tests, 58 live contract checks against the real servers, 41 end-to-end tests in the real Electron app (recorded fixtures).
- Alignment scores match Biopython exactly on 8 protein pairs; superposition RMSD agrees to better than 1e-15 angstrom on 4 structure pairs.
- 76 spot-checks against independent sources (NCBI E-utilities, UniProt FASTA, AlphaFold files, Alliance of Genome Resources): 0 failures.

### Known limits

- Windows and macOS installers are **unsigned**; your OS will warn you (see README). No auto-update.
- Ensembl is not used (and Ensembl IDs cannot be searched). NCBI lists at most one ortholog per species, so a one-to-many pick flow is covered by logic tests only.
- No per-domain superposition. The PDF layout was checked by text extraction, not by viewing a rendered PDF.
- Only macOS (development run) was exercised by hand; Windows and Linux builds are verified by CI only.
