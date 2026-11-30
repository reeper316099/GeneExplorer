// G4 benchmark, TypeScript side: the same data and gene-logic workloads as BenchmarkG4* in goport/internal/core.
// Recorded responses are read into memory first, so no disk or network time is measured.
// Run: node scripts/run-tool.mjs tools/go-port-bench/g4.ts
import { readFileSync, readdirSync } from 'node:fs';
import { GeneApi } from '../../src/api/client';
import type { Transport } from '../../src/api/client';
import * as P from '../../src/api/parse';
import { alignGlobal } from '../../src/bio/align';
import type { AlignResult, Alignment } from '../../src/bio/align';
import { parsePdbResidues, transformPdb } from '../../src/bio/pdb';
import { buildComparison } from '../../src/core/compare';
import { loadNcbiOrthologs, loadOrthoDb } from '../../src/core/loaders';
import { buildOverlay } from '../../src/core/overlay';
import { resolveQuery } from '../../src/core/resolve';
import type { OrthologCall, Residue } from '../../src/shared/domain';
import type { NcbiGeneId, OrthoDbGroupId, TaxonId, UniProtAccession } from '../../src/shared/ids';
import type { FetchMeta, IpcResult } from '../../src/shared/types';

const DIR = 'tests/fixtures/api';
const META: FetchMeta = {
  url: 'https://example.test/x',
  fetchedAt: 1,
  fromCache: false,
  stale: false,
  bytes: 0,
};
const acc = (s: string): UniProtAccession => s as UniProtAccession;

// The parser meant for each recorded response (as in dump-ts-core.ts).
const ts = JSON.parse(readFileSync('goport/internal/core/testdata/ts-core.json', 'utf8')) as {
  mutations: { fixture: string; parser: string }[];
};
const rightParser = new Map(ts.mutations.map((m) => [m.fixture, m.parser]));
const parsers: Record<string, (raw: unknown) => IpcResult<unknown>> = {
  uniprotEntry: (r) => P.parseUniProtEntry(r, META),
  uniprotSearch: (r) => P.parseUniProtSearch(r, META),
  uniprotTaxonomy: (r) => P.parseUniProtTaxonomy(r, META),
  ncbiGenes: (r) => P.parseNcbiGenes(r, META),
  ncbiOrthologs: (r) => P.parseNcbiOrthologs(r, META),
  ncbiTaxon: (r) => P.parseNcbiTaxon(r),
  ncbiTaxa: (r) => P.parseNcbiTaxa(r),
  ncbiTaxonSuggest: (r) => P.parseNcbiTaxonSuggest(r, META),
  ncbiProducts: (r) => P.parseNcbiProducts(r, '7157' as NcbiGeneId, META),
  ncbiSequenceReport: (r) => P.parseNcbiSequenceReport(r, 'NC_000017.11'),
  ncbiSequenceReportEcoli: (r) => P.parseNcbiSequenceReport(r, 'NC_000913.3'),
  alphafoldP04637: (r) => P.parseAlphaFoldModels(r, acc('P04637'), META),
  alphafoldP00722: (r) => P.parseAlphaFoldModels(r, acc('P00722'), META),
  orthodbSearch: (r) => P.parseOrthoDbSearch(r, META),
  orthodbOrthologs: (r) => P.parseOrthoDbOrthologs(r, '742841at7742' as OrthoDbGroupId, META),
  orthodbGroup: (r) => P.parseOrthoDbGroup(r, META),
};
const files = readdirSync(DIR)
  .filter((f) => f.endsWith('.json') && f !== 'index.json')
  .sort()
  .map((f) => ({ name: f.replace(/\.json$/, ''), text: readFileSync(`${DIR}/${f}`, 'utf8') }));

// In-memory transport over the recorded responses (unknown URLs fail as not_found, like the test transport).
const index = JSON.parse(readFileSync(`${DIR}/index.json`, 'utf8')) as {
  entries: { url: string; file: string }[];
};
const bodies = new Map(index.entries.map((e) => [e.url, readFileSync(`${DIR}/${e.file}`, 'utf8')]));
/** Looks a URL up in memory. */
function body(url: string): IpcResult<{ text: string; meta: FetchMeta }> {
  const text = bodies.get(url);
  return text === undefined
    ? { ok: false, error: { kind: 'not_found', message: `No recorded fixture for ${url}` } }
    : { ok: true, value: { text, meta: { ...META, url } } };
}
const memory: Transport = {
  fetchJson: (_id, spec) => {
    const r = body(spec.url);
    return Promise.resolve(
      r.ok ? { ok: true, value: { data: JSON.parse(r.value.text) as unknown, meta: r.value.meta } } : r,
    );
  },
  fetchText: (_id, spec) => {
    const r = body(spec.url);
    return Promise.resolve(r.ok ? { ok: true, value: { data: r.value.text, meta: r.value.meta } } : r);
  },
};
const api = new GeneApi(memory);

const QUERIES: [string, number][] = [
  ['TP53', 9606],
  ['7157', 0],
  ['P04637', 0],
  ['P02340', 0],
  ['NM_000546.6', 0],
  ['lacZ', 511145],
  ['COX1', 9606],
  ['Z9Z9Z9', 0],
  ['945006', 0],
  ['22059', 0],
];

/** The active protein record of a recorded entry. */
function protein(name: string): NonNullable<Extract<P.UniProtParsed, { kind: 'active' }>>['record'] {
  const r = P.parseUniProtEntry(JSON.parse(readFileSync(`${DIR}/${name}.json`, 'utf8')), META);
  if (!r.ok || r.value.kind !== 'active') throw new Error(name);
  return r.value.record;
}
const human = protein('uniprot-tp53-entry');
const mouse = protein('uniprot-entry-mouse-p53');
const pdbHuman = readFileSync(`${DIR}/alphafold-tp53-model.pdb`, 'utf8');
const pdbMouse = readFileSync(`${DIR}/alphafold-mouse-p53-model.pdb`, 'utf8');
const resHuman = parsePdbResidues(pdbHuman);
const resMouse = parsePdbResidues(pdbMouse);
const aln = alignGlobal(human.value.sequence, mouse.value.sequence);
const calls = P.parseNcbiOrthologs(
  JSON.parse(
    bodies.get('https://api.ncbi.nlm.nih.gov/datasets/v2/gene/id/7157/orthologs?taxon_filter=10090') ?? '',
  ),
  META,
);
if (!resHuman.ok || !resMouse.ok || !aln.ok || !calls.ok) throw new Error('inputs');
const alignment: Alignment = aln.alignment;
const alignResult: AlignResult = aln;
const residuesHuman: Residue[] = resHuman.residues;
const residuesMouse: Residue[] = resMouse.residues;
const orthologCalls: OrthologCall[] = calls.value;

/** Best-of-5 milliseconds for one run of fn (after one warm-up). */
async function best(fn: () => unknown): Promise<number> {
  await fn();
  let t = Infinity;
  for (let r = 0; r < 5; r++) {
    const s = process.hrtime.bigint();
    await fn();
    t = Math.min(t, Number(process.hrtime.bigint() - s) / 1e6);
  }
  return t;
}

/** Runs the workloads and prints one JSON line. */
async function main(): Promise<void> {
  let parsedOk = 0;
  for (const f of files) {
    const p = parsers[rightParser.get(f.name) ?? ''];
    if (p?.(JSON.parse(f.text)).ok) parsedOk++;
  }
  const out = {
    node: process.version,
    fixtures: files.length,
    parsedOk,
    jsonMB: files.reduce((n, f) => n + f.text.length, 0) / 1e6,
    parseAllMs: await best(() => {
      for (const f of files) parsers[rightParser.get(f.name) ?? '']?.(JSON.parse(f.text));
    }),
    parseLargestMs: await best(() =>
      parsers.ncbiOrthologs?.(
        JSON.parse(bodies.get('https://api.ncbi.nlm.nih.gov/datasets/v2/gene/id/7157/orthologs') ?? ''),
      ),
    ),
    resolve10Ms: await best(async () => {
      for (const [q, t] of QUERIES) await resolveQuery(api, q, t ? (t as TaxonId) : undefined);
    }),
    ncbiOrthologsTp53Ms: await best(() => loadNcbiOrthologs(api, '7157' as NcbiGeneId)),
    orthodbTp53Ms: await best(() => loadOrthoDb(api, acc('P04637'))),
    compareHumanMouseMs: await best(() =>
      buildComparison({ protein: human }, { protein: mouse }, { orthologCalls, alignment: alignResult }),
    ),
    overlaySlider21Ms: await best(() => {
      for (let thr = 0; thr <= 100; thr += 5) {
        const o = buildOverlay(alignment, residuesHuman, residuesMouse, thr);
        if (o.ok) transformPdb(pdbMouse, o.superposition.rotation, o.superposition.translation);
      }
    }),
    rssMB: process.memoryUsage().rss / 1e6,
  };
  console.log(JSON.stringify(out));
}

void main();
