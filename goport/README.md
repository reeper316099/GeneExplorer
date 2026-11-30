# GeneExplorer Go port

The Go port of GeneExplorer (Wails, keeping the existing UI). See [PLAN.md](PLAN.md) for the phases and what is done. Standard library only so far; Wails arrives in phase G2.

| Package              | What it does                                                                                                                                                                                                                                                                                   |
| -------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `internal/genekey`   | Checks NCBI Gene IDs and gene symbols (letters, numbers, hyphens, up to 20 characters) before they go into keys or file names. Builds the per-gene file tag, such as `TP53_7157`.                                                                                                              |
| `internal/folders`   | Pure, immutable folder model: `{folders: {id: {id, name, parent}}, placement: {geneId: [folderIds]}}`. Create, rename, move, delete, move gene. Depth limit 6, no loops, unique sibling names, genes kept by default when a folder is deleted. `Sanitize` cleans anything loaded from storage. |
| `internal/library`   | The small saved-genes list behind the cards: symbol, species, last opened, fetched-at. Sort by name or recently opened; "Out of date" after 7 days (data is never deleted for its age).                                                                                                        |
| `internal/store`     | Saved data on disk as `<TAG>~<hash>.json`, so one gene's data can be listed, sized and deleted from file names alone. SHA-256 check on read, atomic writes, and a Refresh that keeps the old data if any download fails.                                                                       |
| `internal/dashboard` | Ties them together and builds the screen: breadcrumbs, subfolders with counts, gene cards with size and out-of-date flag. "Move to…" and drag-and-drop call the same methods.                                                                                                                  |
| `internal/cache`     | Disk cache for API responses: one file per request, TTL, 500 MB LRU cap, integrity check on read. Same file format as the Electron cache.                                                                                                                                                      |
| `internal/netclient` | The only network code: host allowlist, per-host rate limits and concurrency caps, user-before-prefetch queue, shared identical requests, cancel, retries with backoff and Retry-After, timeouts, size caps, offline mode, stale fallback.                                                      |

## How this differs from the VariantScope notes

- **Keyed by NCBI Gene ID, not symbol.** GeneExplorer covers every species and the same symbol exists in many of them (TP53 in human, zebrafish, and more), so a symbol-only key would mix genes together. Placements and library entries use the Gene ID; the file tag is `SYMBOL_GENEID`.
- **Symbols that fail the check still save.** A symbol such as fly `Su(H)` fails the letters/numbers/hyphens rule, so its files use the tag `GENE_34881` instead. Unsafe text never reaches a file name.
- **Refresh is all-or-nothing.** Every download finishes before any old file is replaced.

## Run the checks

Needs Go 1.24 or newer.

```bash
cd goport && gofmt -l . && go vet ./... && go test -race -cover ./...
```

```bash
cd goport && go test ./internal/folders -run '^$' -fuzz FuzzSanitize -fuzztime 30s
```
