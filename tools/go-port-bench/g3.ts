// G3 benchmark, TypeScript side: the same science workloads as BenchmarkG3* in goport/internal/bio.
// Run: node scripts/run-tool.mjs tools/go-port-bench/g3.ts
import { readFileSync, readdirSync } from 'node:fs';
import { alignGlobal } from '../../src/bio/align';
import { parsePdbResidues, transformPdb } from '../../src/bio/pdb';
import { superpose } from '../../src/bio/superpose';
import type { Vec3 } from '../../src/bio/superpose';

const refs = JSON.parse(readFileSync('tests/fixtures/reference/align-refs.json', 'utf8')) as {
  cases: { name: string; a: string; b: string; gapOpen: number; gapExtend: number }[];
};
const lacz = refs.cases.find((c) => c.name === 'real P00722 vs P06864');
if (!lacz) throw new Error('lacZ case missing');
const big = 'ACDEFGHIKLMNPQRSTVWY'.repeat(100);
const pdbs = readdirSync('tests/fixtures/api')
  .filter((f) => f.endsWith('.pdb'))
  .map((f) => readFileSync(`tests/fixtures/api/${f}`, 'utf8'));
const cloud = (n: number, k: number): Vec3[] =>
  Array.from(
    { length: n },
    (_, i) => [Math.sin(i * k) * 30, Math.cos(i * 1.3 * k) * 30, (i % 17) - 8] as Vec3,
  );
const moving = cloud(1000, 1);
const fixed = cloud(1000, 1.01);

/** Best-of-5 milliseconds for one call of fn (after one warm-up). */
function best(fn: () => void): number {
  fn();
  let t = Infinity;
  for (let r = 0; r < 5; r++) {
    const s = process.hrtime.bigint();
    fn();
    t = Math.min(t, Number(process.hrtime.bigint() - s) / 1e6);
  }
  return t;
}

const out = {
  node: process.version,
  allReferenceCasesMs: best(() => {
    for (const c of refs.cases) alignGlobal(c.a, c.b, { gapOpen: c.gapOpen, gapExtend: c.gapExtend });
  }),
  laczMs: best(() => void alignGlobal(lacz.a, lacz.b)),
  largest2000x1999Ms: best(() => void alignGlobal(big, big.slice(1))),
  parseAndTransform4PdbMs: best(() => {
    for (const p of pdbs) {
      parsePdbResidues(p);
      transformPdb(p, [0.36, 0.48, -0.8, -0.8, 0.6, 0, 0.48, 0.64, 0.6], [1, 2, 3]);
    }
  }),
  superpose1000pointsX100Ms: best(() => {
    for (let i = 0; i < 100; i++) superpose(moving, fixed);
  }),
  rssMB: process.memoryUsage().rss / 1e6,
};
console.log(JSON.stringify(out));
