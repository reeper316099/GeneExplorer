# G1 report: network foundation

**Status:** done (commit `139e7d2`). The report was written afterwards, on 2026-11-29, once per-phase reports were requested.

## What was built

- **`goport/internal/cache`:** a port of `electron/cache.ts`.
  - One JSON file per request, with a time limit (TTL) per entry.
  - A 500 MB cap; when full, the least recently used files go first.
  - A SHA-256 integrity check on every read; a damaged file is deleted and treated as a miss.
  - Same file format as the Electron cache. A test reads a file written in the Electron format.
- **`goport/internal/netclient`:** a port of `electron/net.ts`, `allowlist.ts` and `external.ts`, and the only network code in the Go app. It covers:
  - https-only allowlisted hosts, re-checked on every redirect;
  - per-host token-bucket rate limits and concurrency caps;
  - clicks queued ahead of prefetch;
  - identical requests sharing one download;
  - per-caller cancel;
  - retries with backoff and Retry-After;
  - timeouts and size caps;
  - offline mode and stale-cache fallback;
  - the check for which links may open in the browser.

## Tests

- All 56 TypeScript cases from `net-*.test.ts` and `cache.test.ts` are ported. Extra cases cover redirect loops, odd URL forms (`https:opaque`, `%zz`, uppercase host, explicit `:443`), the caller's own context cancelling, and an entry with no `body` field.
- `go test -race` passes. The two packages also passed 30 repeat runs back to back with no flakes.
- Coverage: `netclient` 92.0%, `cache` 90.9%.

## Go vs TypeScript

All numbers come from this Mac (Apple M2): Go 1.27.4 and Node 22.15.1. Each workload is identical on both sides:

- the TS side is `tools/go-port-bench/g1.ts`;
- the Go side is the `BenchmarkG1*` functions.

Speed figures are the best of 5 runs.

### Speed

| Workload                                                       | TypeScript | Go                     | Result                    |
| -------------------------------------------------------------- | ---------- | ---------------------- | ------------------------- |
| Network client overhead per request (5,000 requests, answered in memory) | 14.6 µs    | 7.0 µs                 | **Go 2.1× faster**        |
| Cache write, 10 KB entry                                       | 386 µs     | 354 µs                 | about the same (1.09×)    |
| Cache read, first read right after writing                     | 153 µs     | 2,070–2,830 µs         | **Go 13–18× slower** (see below) |
| Cache read, file already read once                             | —          | 136 µs                 | —                         |
| Unit tests for these two parts (wall clock)                    | 1.25 s     | 1.22 s                 | the same                  |

**The slow first read.** Profiling showed all of the time is inside the operating system's file-read call; JSON decoding plus the hash take about 70 µs. Three checks narrow it down:

- the same Go code reads files **written by Node** in 144 µs;
- it reads its own files in 136 µs **the second time**;
- the slowdown hits only files the Go test binary has just written.

The test binary is unsigned (ad-hoc, `a.out`). My best explanation is macOS checking new files written by unsigned programs, but **that cause is not proven**. In the real app, the cache is read on a later visit, not straight after writing, so this case is rare. G2 re-measures it with the real app binary.

### Memory

| Process                     | Peak memory (RSS) |
| --------------------------- | ----------------- |
| Node, running both TS benchmarks | 177 MB      |
| Go, cache benchmark         | 14 MB             |
| Go, network benchmark       | 20 MB             |

The Go benchmarks use about **9–12× less memory**. These are whole-process numbers, so much of the gap is Node's own runtime.

### Size

| What                                   | TypeScript | Go        |
| -------------------------------------- | ---------- | --------- |
| Source lines (cache + network, no tests) | 788      | 1,148     |
| Test lines                             | 625        | 1,045     |

The Go code is **46% longer**. Go spells out errors and locking that TypeScript gets from promises. App and download size can't be compared until there is a Go app to build (G2).

## Not done / open

- The slow first read is explained but not fixed; it gets re-measured with the real app in G2.
