// Writes what the TypeScript science code returns for a fixed set of inputs, so the Go port can be
// checked against it exactly (goport/internal/bio/testdata/ts-bio.json). Inputs: the Biopython reference
// cases, 300 seeded random sequence pairs, the recorded AlphaFold PDB files, and seeded point clouds.
// Run: node scripts/run-tool.mjs tools/go-port-bench/dump-ts-bio.ts
import { createHash } from 'node:crypto';
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { alignGlobal } from '../../src/bio/align';
import { parsePdbResidues, transformPdb } from '../../src/bio/pdb';
import { superpose } from '../../src/bio/superpose';
import type { Vec3 } from '../../src/bio/superpose';

/** Small seeded random generator (mulberry32) so the inputs are the same every run. */
function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const rand = rng(20261129);
const AA = 'ACDEFGHIKLMNPQRSTVWYBZXUO*';
const seq = (n: number): string =>
  Array.from({ length: n }, () => AA[Math.floor(rand() * AA.length)]).join('');
const mutate = (s: string): string =>
  [...s].map((c) => (rand() < 0.15 ? (rand() < 0.5 ? '' : seq(1 + Math.floor(rand() * 3))) : c)).join('');

const refs = JSON.parse(readFileSync('tests/fixtures/reference/align-refs.json', 'utf8')) as {
  cases: { a: string; b: string; gapOpen: number; gapExtend: number }[];
};
const alignInputs: { a: string; b: string; gapOpen: number; gapExtend: number }[] = refs.cases.map((c) => ({
  a: c.a,
  b: c.b,
  gapOpen: c.gapOpen,
  gapExtend: c.gapExtend,
}));
for (let i = 0; i < 300; i++) {
  const a = seq(1 + Math.floor(rand() * 150));
  const b = rand() < 0.6 ? mutate(a) || 'A' : seq(1 + Math.floor(rand() * 150));
  const gaps = [
    [-11, -1],
    [-8, -2],
    [-5, -5],
    [-1, -1],
    [-15, 0],
  ][i % 5] as [number, number];
  alignInputs.push({ a, b, gapOpen: gaps[0], gapExtend: gaps[1] });
}
alignInputs.push({ a: '', b: 'MK', gapOpen: -11, gapExtend: -1 });
alignInputs.push({ a: 'MK1', b: 'MK', gapOpen: -11, gapExtend: -1 });
alignInputs.push({ a: 'mk v\n', b: 'MKV', gapOpen: -11, gapExtend: -1 });
alignInputs.push({ a: 'M'.repeat(2001), b: 'M'.repeat(2001), gapOpen: -11, gapExtend: -1 });
const align = alignInputs.map((x) => ({
  ...x,
  result: alignGlobal(x.a, x.b, { gapOpen: x.gapOpen, gapExtend: x.gapExtend }),
}));

const dir = 'tests/fixtures/api';
const pdbs = readdirSync(dir)
  .filter((f) => f.endsWith('.pdb'))
  .map((f) => {
    const text = readFileSync(`${dir}/${f}`, 'utf8');
    const r = parsePdbResidues(text);
    const rot = [0.36, 0.48, -0.8, -0.8, 0.6, 0, 0.48, 0.64, 0.6];
    const moved = transformPdb(text, rot, [12.3456, -0.0625, 7]);
    return {
      file: f,
      parse: r.ok
        ? {
            ok: true,
            count: r.residues.length,
            mean: r.meanBfactor,
            first: r.residues[0],
            last: r.residues.at(-1),
            sha: sha(JSON.stringify(r.residues)),
          }
        : { ok: false, message: r.message },
      transformSha: sha(moved),
    };
  });

const clouds: { moving: Vec3[]; fixed: Vec3[] }[] = [];
for (let i = 0; i < 100; i++) {
  const n = 3 + Math.floor(rand() * 60);
  const pt = (): Vec3 => [rand() * 100 - 50, rand() * 100 - 50, rand() * 100 - 50];
  clouds.push({ moving: Array.from({ length: n }, pt), fixed: Array.from({ length: n }, pt) });
}
const sup = clouds.map((c) => ({ ...c, result: superpose(c.moving, c.fixed) }));

/** Hex SHA-256 of text. */
function sha(text: string): string {
  return createHash('sha256').update(text).digest('hex');
}

writeFileSync(
  'goport/internal/bio/testdata/ts-bio.json',
  JSON.stringify({
    note: 'Generated from the TypeScript science code by tools/go-port-bench/dump-ts-bio.ts',
    align,
    pdbs,
    superpose: sup,
  }),
);
console.log(`align ${align.length}, pdb ${pdbs.length}, superpose ${sup.length}`);
