// G1 benchmark, TypeScript side: the same workloads as goport/internal/{cache,netclient} BenchmarkG1*.
// Run: node scripts/run-tool.mjs tools/go-port-bench/g1.ts
import { promises as fs } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { DiskCache, cacheKey } from '../../electron/cache';
import { NetClient } from '../../electron/net';

const ENTRIES = 2000;
const BODY = JSON.stringify({ data: 'x'.repeat(10_000) });
const REQUESTS = 5000;

/** Times an async function and returns milliseconds. */
async function time(fn: () => Promise<void>): Promise<number> {
  const t = process.hrtime.bigint();
  await fn();
  return Number(process.hrtime.bigint() - t) / 1e6;
}

/** Cache: write 2000 entries of ~10 KB, then read them all back (integrity check on each read). */
async function benchCache(): Promise<{ putUs: number; getUs: number }> {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'ge-bench-'));
  try {
    const c = new DiskCache({ dir, maxBytes: 1e9, maxEntryBytes: 1e8 });
    await c.init();
    const keys = Array.from({ length: ENTRIES }, (_, i) => cacheKey('GET', `https://x/${i}`));
    const put = await time(async () => {
      for (const [i, k] of keys.entries()) await c.put(k, `https://x/${i}`, BODY, 1e9);
    });
    const get = await time(async () => {
      for (const k of keys) if (!(await c.get(k))) throw new Error('miss');
    });
    return { putUs: (put * 1000) / ENTRIES, getUs: (get * 1000) / ENTRIES };
  } finally {
    await fs.rm(dir, { recursive: true, force: true });
  }
}

/** Network client: 5000 sequential requests answered in memory, so only the client's own overhead is timed. */
async function benchNet(): Promise<number> {
  const payload = JSON.stringify({
    items: Array.from({ length: 20 }, (_, i) => ({ id: i, name: `gene${i}` })),
  });
  const client = new NetClient({
    fetchImpl: () => Promise.resolve(new Response(payload, { status: 200 })),
    cache: null,
    userAgent: 'GeneExplorer/bench',
    hosts: {
      'a.example': {
        ratePerSec: 1e9,
        burst: 1e9,
        maxJsonBytes: 1e8,
        maxFileBytes: 1e8,
        ttlMs: 1e9,
        maxConcurrent: 64,
      },
    },
  });
  const ms = await time(async () => {
    for (let i = 0; i < REQUESTS; i++) {
      await client.request('r', { url: `https://a.example/q?i=${i}`, kind: 'json' });
    }
  });
  return (ms * 1000) / REQUESTS;
}

/** Runs each benchmark five times and prints the best run as JSON. */
async function main(): Promise<void> {
  const best = <T>(runs: T[], f: (r: T) => number): number => Math.min(...runs.map(f));
  const cacheRuns = [];
  const netRuns = [];
  for (let i = 0; i < 5; i++) {
    cacheRuns.push(await benchCache());
    netRuns.push(await benchNet());
  }
  console.log(
    JSON.stringify({
      node: process.version,
      cachePutUs: best(cacheRuns, (r) => r.putUs),
      cacheGetUs: best(cacheRuns, (r) => r.getUs),
      netRequestUs: best(netRuns, (r) => r),
      heapMB: process.memoryUsage().rss / 1e6,
    }),
  );
}

void main();
