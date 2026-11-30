// Writes what the TypeScript data layer and gene logic return for a fixed set of inputs, so the Go port (G4) can be
// checked against it exactly. Outputs are compared as SHA-256 hashes of canonical JSON (keys sorted), which keeps the
// file small; run with --full to also write every output to scratch/ts-core-full/ for debugging a mismatch.
// Inputs: every recorded API response through every parser, seeded mutations of the responses (missing fields, nulls,
// wrong types), URL builders, query classification, gene lookup through the recorded responses, the panel loaders,
// the comparison and the structure overlay, plus the JavaScript number/string rules the Go code copies.
// Run: node scripts/run-tool.mjs tools/go-port-bench/dump-ts-core.ts [--full]
import { createHash } from 'node:crypto';
import { mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { GeneApi } from '../../src/api/client';
import { endpoints } from '../../src/api/endpoints';
import * as P from '../../src/api/parse';
import { alignGlobal } from '../../src/bio/align';
import { parsePdbResidues } from '../../src/bio/pdb';
import { buildComparison } from '../../src/core/compare';
import { loadNcbiOrthologs, loadOrthoDb, loadStructure } from '../../src/core/loaders';
import { buildOverlay } from '../../src/core/overlay';
import { resolveQuery } from '../../src/core/resolve';
import { classifyQuery } from '../../src/core/search';
import type { OrthologCall, ProteinRecord } from '../../src/shared/domain';
import type {
  EnsemblGeneId,
  NcbiGeneId,
  OrthoDbGroupId,
  TaxonId,
  UniProtAccession,
} from '../../src/shared/ids';
import type { AppError, FetchMeta, IpcResult } from '../../src/shared/types';
import { createFixtureTransport } from '../../tests/helpers/fixture-transport';

const FULL = process.argv.includes('--full');
const FULL_DIR = 'scratch/ts-core-full';
if (FULL) mkdirSync(FULL_DIR, { recursive: true });
// Fixed clock: loaders use Date.now() only when a source returned nothing.
Date.now = () => 1_800_000_000_000;

/** Sorts object keys recursively (Maps become [key, value] lists) so equal values print equally. */
function canon(v: unknown): unknown {
  if (v instanceof Map) return [...v.entries()].map(([k, x]) => [canon(k), canon(x)]);
  if (Array.isArray(v)) return v.map(canon);
  if (v && typeof v === 'object') {
    const o: Record<string, unknown> = {};
    for (const k of Object.keys(v).sort()) {
      const x = (v as Record<string, unknown>)[k];
      if (x !== undefined) o[k] = canon(x);
    }
    return o;
  }
  return v;
}

/** Hex SHA-256 of the canonical JSON of a value. */
function hash(v: unknown, label: string): string {
  const text = JSON.stringify(canon(v));
  if (FULL) writeFileSync(`${FULL_DIR}/${label.replace(/[^A-Za-z0-9_.-]/g, '_').slice(0, 150)}.json`, text);
  return createHash('sha256').update(text).digest('hex');
}

/** Summarises a parser/loader result: ok with a hash, or the error kind and message. */
function outcome(
  r: IpcResult<unknown>,
  label: string,
): { ok: boolean; hash?: string; kind?: string; message?: string } {
  return r.ok
    ? { ok: true, hash: hash(r.value, label) }
    : { ok: false, kind: r.error.kind, message: r.error.message };
}

const META: FetchMeta = {
  url: 'https://example.test/fixture',
  fetchedAt: 1_700_000_000_000,
  fromCache: false,
  stale: false,
  bytes: 0,
};

// ---------------------------------------------------------------- parsers

const acc = (s: string): UniProtAccession => s as UniProtAccession;
type Parser = (raw: unknown) => IpcResult<unknown>;
const parsers: Record<string, Parser> = {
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

/** The parser meant for a fixture, by its file name. */
function rightParser(name: string): string {
  if (/^uniprot-(tp53-entry|obsolete|entry)/.test(name)) return 'uniprotEntry';
  if (name.startsWith('uniprot-taxonomy')) return 'uniprotTaxonomy';
  if (/^(uniprot-|symbol_any|ensembl_|text_)/.test(name)) return 'uniprotSearch';
  if (name.startsWith('ncbi-taxon-suggest')) return 'ncbiTaxonSuggest';
  if (name.startsWith('ncbi-taxon-')) return 'ncbiTaxon';
  if (name.startsWith('ncbi-taxa-')) return 'ncbiTaxa';
  if (/^(ncbi-orthologs|orthologs_)/.test(name)) return 'ncbiOrthologs';
  if (name.startsWith('ncbi-product')) return 'ncbiProducts';
  if (name === 'ncbi-seqreport-ecoli') return 'ncbiSequenceReportEcoli';
  if (name.startsWith('ncbi-seqreport')) return 'ncbiSequenceReport';
  if (/^(ncbi-gene|refseq_)/.test(name)) return 'ncbiGenes';
  if (name === 'alphafold-lacz') return 'alphafoldP00722';
  if (name.startsWith('alphafold')) return 'alphafoldP04637';
  if (name.startsWith('orthodb-search')) return 'orthodbSearch';
  if (name.startsWith('orthodb-orthologs')) return 'orthodbOrthologs';
  if (name.startsWith('orthodb-group')) return 'orthodbGroup';
  throw new Error(`no parser for ${name}`);
}

const DIR = 'tests/fixtures/api';
const fixtures = readdirSync(DIR)
  .filter((f) => f.endsWith('.json') && f !== 'index.json')
  .sort()
  .map((f) => ({
    name: f.replace(/\.json$/, ''),
    raw: JSON.parse(readFileSync(`${DIR}/${f}`, 'utf8')) as unknown,
  }));

const parse: { fixture: string; parser: string; result: ReturnType<typeof outcome> }[] = [];
for (const f of fixtures)
  for (const [name, fn] of Object.entries(parsers))
    parse.push({ fixture: f.name, parser: name, result: outcome(fn(f.raw), `parse-${f.name}-${name}`) });

// ---------------------------------------------------------------- mutations

/** mulberry32: a small seeded random generator so the mutations are the same every run. */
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
const rand = rng(20261130);
type Path = (string | number)[];

/** Every path in a JSON value (objects and arrays), depth first. Long arrays contribute their first 3 items only. */
function paths(v: unknown, at: Path = [], out: Path[] = []): Path[] {
  if (Array.isArray(v)) v.slice(0, 3).forEach((x, i) => (out.push([...at, i]), paths(x, [...at, i], out)));
  else if (v && typeof v === 'object')
    for (const k of Object.keys(v)) {
      out.push([...at, k]);
      paths((v as Record<string, unknown>)[k], [...at, k], out);
    }
  return out;
}

const OPS = ['delete', 'null', 'number', 'string', 'array', 'object', 'bool'] as const;
const OP_VALUES: Record<string, unknown> = {
  null: null,
  number: 123,
  string: 'x',
  array: [],
  object: {},
  bool: true,
};

/** Applies one mutation at a path (on a deep copy). */
function mutate(v: unknown, path: Path, op: string): unknown {
  const copy = JSON.parse(JSON.stringify(v)) as unknown;
  let parent = copy as Record<string | number, unknown>;
  for (const k of path.slice(0, -1)) parent = parent[k] as Record<string | number, unknown>;
  const last = path[path.length - 1] as string | number;
  if (op === 'delete') {
    if (Array.isArray(parent)) parent.splice(last as number, 1);
    else delete parent[last];
  } else parent[last] = OP_VALUES[op];
  return copy;
}

const mutations: {
  fixture: string;
  parser: string;
  path: Path;
  op: string;
  result: ReturnType<typeof outcome>;
}[] = [];
for (const f of fixtures) {
  const parser = rightParser(f.name);
  const all = paths(f.raw);
  for (let i = 0; i < 25 && all.length; i++) {
    const path = all[Math.floor(rand() * all.length)] as Path;
    const op = OPS[Math.floor(rand() * OPS.length)] as string;
    const fn = parsers[parser] as Parser;
    mutations.push({
      fixture: f.name,
      parser,
      path,
      op,
      result: outcome(fn(mutate(f.raw, path, op)), `mut-${f.name}-${i}`),
    });
  }
}

// ---------------------------------------------------------------- URLs and queries

const T = (n: number): TaxonId => n as TaxonId;
const texts = [
  'TP53',
  'tp53 ',
  'zebra fish',
  "o'brien",
  'naïve café',
  'a&b=c?d/e#f',
  '日本語 テキスト',
  'x y',
  '  ',
  'A+B',
  'Ä-ö.ü',
];
const urls: { fn: string; args: unknown[]; url: string }[] = [];
const u = (fn: string, args: unknown[], url: string): void => void urls.push({ fn, args, url });
for (const t of texts) {
  u('uniprotSearchSymbol', [t, 9606], endpoints.uniprotSearchSymbol(t, T(9606)));
  u('uniprotTaxonomySearch', [t], endpoints.uniprotTaxonomySearch(t));
  u('ncbiGeneBySymbol', [t, 10090], endpoints.ncbiGeneBySymbol(t, T(10090)));
  u('uniprotSearchText', [t, 0], endpoints.uniprotSearchText(t));
  u('uniprotSearchText', [t, 7955], endpoints.uniprotSearchText(t, T(7955)));
  u('uniprotSearchSymbolAny', [t], endpoints.uniprotSearchSymbolAny(t));
  u('uniprotIsoformFasta', [t], endpoints.uniprotIsoformFasta(t));
  u('ncbiGeneByAccession', [t], endpoints.ncbiGeneByAccession(t));
  u('ncbiTaxonSuggest', [t], endpoints.ncbiTaxonSuggest(t));
  u('ncbiSequenceReport', [t, t], endpoints.ncbiSequenceReport(t, t));
}
u('uniprotEntry', ['P04637'], endpoints.uniprotEntry(acc('P04637')));
u('ncbiGeneById', ['7157'], endpoints.ncbiGeneById('7157' as NcbiGeneId));
u('ncbiProductReport', ['7157'], endpoints.ncbiProductReport('7157' as NcbiGeneId));
u('ncbiSequenceReport', ['GCF_000005845.2', ''], endpoints.ncbiSequenceReport('GCF_000005845.2', null));
u('uniprotSearchGeneId', ['945006'], endpoints.uniprotSearchGeneId('945006' as NcbiGeneId));
u(
  'uniprotSearchEnsembl',
  ['ENSG00000141510'],
  endpoints.uniprotSearchEnsembl('ENSG00000141510' as EnsemblGeneId),
);
u('ncbiOrthologs', ['7157', []], endpoints.ncbiOrthologs('7157' as NcbiGeneId, []));
u(
  'ncbiOrthologs',
  ['7157', [7955, 10090]],
  endpoints.ncbiOrthologs('7157' as NcbiGeneId, [T(7955), T(10090)]),
);
u('ncbiTaxon', [9606], endpoints.ncbiTaxon(T(9606)));
u('ncbiTaxa', [[9606, 10090]], endpoints.ncbiTaxa([T(9606), T(10090)]));
u('alphafoldPrediction', ['P04637'], endpoints.alphafoldPrediction(acc('P04637')));
u('orthodbSearch', ['P04637', 0], endpoints.orthodbSearch(acc('P04637')));
u('orthodbSearch', ['P04637', 9606], endpoints.orthodbSearch(acc('P04637'), T(9606)));
u('orthodbGroup', ['742841at7742'], endpoints.orthodbGroup('742841at7742' as OrthoDbGroupId));
u('orthodbOrthologs', ['742841at7742', []], endpoints.orthodbOrthologs('742841at7742' as OrthoDbGroupId, []));
u(
  'orthodbOrthologs',
  ['742841at7742', [9606, 10090]],
  endpoints.orthodbOrthologs('742841at7742' as OrthoDbGroupId, [T(9606), T(10090)]),
);

const queries = [
  '',
  '   ',
  'TP53',
  ' tp53 ',
  'p04637',
  'P04637-2',
  'p04637-02',
  'A0A386NCW8',
  '7157',
  'GeneID: 7157',
  'gene id:7157',
  'NCBI : 22059',
  '0',
  '01234',
  '12345678901',
  'HGNC:11998',
  'hgnc : 5',
  '742841at7742',
  'ENSG00000141510.17',
  'ensmusg00000059552',
  'NM_000546.6',
  'nm_000546',
  'XP_123',
  'tumor protein p53',
  'BRCA1!',
  'a',
  '1abc',
  'x'.repeat(100),
  'x'.repeat(101),
  '😀'.repeat(50),
  '😀'.repeat(51),
  'ＴＰ５３',
  'Ｐ０４６３７',
  '\u0000TP53\u001f',
  'TP 53',
  'ﬁ',
  'Q9ß01',
  'ﬀ1',
  'TP53 ',
  'lacZ',
  'COX1',
  'rbcL',
];
const classify = queries.map((q) => ({ input: q, result: classifyQuery(q) }));

// ---------------------------------------------------------------- gene lookup through the recorded responses

const resolveCases: { input: string; taxon: number; overrides?: Record<string, AppError> }[] = [
  { input: 'TP53', taxon: 9606 },
  { input: ' tp53', taxon: 9606 },
  { input: 'TP53', taxon: 0 },
  { input: 'COX1', taxon: 9606 },
  { input: 'lacZ', taxon: 511145 },
  { input: 'lacZ', taxon: 83333 },
  { input: 'rbcL', taxon: 3702 },
  { input: '7157', taxon: 0 },
  { input: 'GeneID:22059', taxon: 0 },
  { input: '945006', taxon: 0 },
  { input: '99999999', taxon: 0 },
  { input: 'P04637', taxon: 0 },
  { input: 'P04637-2', taxon: 0 },
  { input: 'P02340', taxon: 0 },
  { input: 'P00722', taxon: 0 },
  { input: 'Z9Z9Z9', taxon: 0 },
  { input: 'P0CG05', taxon: 0 },
  { input: 'P99999', taxon: 0 },
  { input: 'NM_000546.6', taxon: 0 },
  { input: 'NM_999999.1', taxon: 0 },
  { input: '', taxon: 0 },
  { input: 'x'.repeat(101), taxon: 0 },
  { input: 'ENSG00000141510', taxon: 0 },
  { input: 'HGNC:11998', taxon: 0 },
  { input: '742841at7742', taxon: 0 },
  { input: 'tumor protein p53', taxon: 0 },
  {
    input: '1',
    taxon: 0,
    overrides: {
      'https://api.ncbi.nlm.nih.gov/datasets/v2/gene/id/1': {
        kind: 'bad_response',
        status: 400,
        message: 'HTTP 400',
      },
    },
  },
  {
    input: 'P04637',
    taxon: 0,
    overrides: {
      [endpoints.uniprotEntry(acc('P04637'))]: { kind: 'server_error', message: 'Server error.' },
    },
  },
  {
    input: 'P04637',
    taxon: 0,
    overrides: { [endpoints.ncbiGeneById('7157' as NcbiGeneId)]: { kind: 'timeout', message: 'Timed out.' } },
  },
  {
    input: '945006',
    taxon: 0,
    overrides: {
      [endpoints.uniprotSearchGeneId('945006' as NcbiGeneId)]: { kind: 'network_down', message: 'Offline.' },
    },
  },
];
/** Runs the asynchronous cases and writes the file. */
async function main(): Promise<void> {
  const resolve: unknown[] = [];
  for (const c of resolveCases) {
    const t = createFixtureTransport(c.overrides);
    const r = await resolveQuery(new GeneApi(t), c.input, c.taxon ? T(c.taxon) : undefined);
    resolve.push({ ...c, result: outcome(r, `resolve-${c.input}-${c.taxon}`), requested: t.requested });
  }

  // ---------------------------------------------------------------- panel loaders

  const loaders: unknown[] = [];
  for (const [a, i] of [
    ['P04637', 0],
    ['P01308', 0],
    ['P00722', 0],
    ['P02340', 0],
    ['P04637', 3],
    ['P99999', 0],
  ] as const) {
    const t = createFixtureTransport();
    const r = await loadStructure(new GeneApi(t), acc(a), i);
    loaders.push({
      fn: 'structure',
      args: [a, i],
      result: outcome(r, `structure-${a}-${i}`),
      requested: t.requested,
    });
  }
  for (const g of ['7157', '945006', '22059', '5080']) {
    const t = createFixtureTransport();
    const r = await loadNcbiOrthologs(new GeneApi(t), g as NcbiGeneId);
    loaders.push({ fn: 'ncbiOrthologs', args: [g], result: outcome(r, `ncbi-${g}`), requested: t.requested });
  }
  for (const [a, w] of [
    ['P04637', ''],
    ['P04637', '742841at7742'],
    ['P00722', ''],
    ['O03042', ''],
    ['P99999', ''],
  ] as const) {
    const t = createFixtureTransport();
    const r = await loadOrthoDb(new GeneApi(t), acc(a), (w || undefined) as OrthoDbGroupId | undefined);
    loaders.push({
      fn: 'orthodb',
      args: [a, w],
      result: outcome(r, `orthodb-${a}-${w}`),
      requested: t.requested,
    });
  }

  // ---------------------------------------------------------------- comparison and overlay

  /** The active protein record of a recorded UniProt entry. */
  function protein(name: string): ProteinRecord {
    const r = P.parseUniProtEntry(JSON.parse(readFileSync(`${DIR}/${name}.json`, 'utf8')), META);
    if (!r.ok || r.value.kind !== 'active') throw new Error(name);
    return r.value.record;
  }
  /** C-alpha residues of a recorded model. */
  function residues(file: string): ReturnType<typeof parsePdbResidues> & { ok: true } {
    const r = parsePdbResidues(readFileSync(`${DIR}/${file}`, 'utf8'));
    if (!r.ok) throw new Error(file);
    return r;
  }
  /** The first AlphaFold model of a recorded prediction list. */
  function model(
    name: string,
    a: string,
  ): NonNullable<ReturnType<typeof P.parseAlphaFold> & { ok: true }>['value'] {
    const r = P.parseAlphaFold(JSON.parse(readFileSync(`${DIR}/${name}.json`, 'utf8')), acc(a), META);
    if (!r.ok) throw new Error(name);
    return r.value;
  }
  const human = protein('uniprot-tp53-entry');
  const mouse = protein('uniprot-entry-mouse-p53');
  const lacz = protein('uniprot-entry-lacz');
  const resHuman = residues('alphafold-tp53-model.pdb').residues;
  const resMouse = residues('alphafold-mouse-p53-model.pdb').residues;
  const resLacz = residues('alphafold-lacz-model.pdb').residues;
  const modelHuman = model('alphafold-tp53', 'P04637');
  const modelMouse = model('alphafold-mouse-p53', 'P02340');
  const callsR = P.parseNcbiOrthologs(
    JSON.parse(readFileSync(`${DIR}/ncbi-orthologs-tp53-mouse.json`, 'utf8')),
    META,
  );
  const calls: OrthologCall[] = callsR.ok ? callsR.value : [];

  const compare: unknown[] = [];
  const cmp = (
    label: string,
    a: Parameters<typeof buildComparison>[0],
    b: Parameters<typeof buildComparison>[1],
    o: Parameters<typeof buildComparison>[2],
  ): void =>
    void compare.push({
      label,
      a,
      b,
      options: o ?? null,
      hash: hash(buildComparison(a, b, o), `compare-${label}`),
    });
  cmp('human-mouse plain', { protein: human }, { protein: mouse }, {});
  cmp('human-mouse calls', { protein: human }, { protein: mouse }, { orthologCalls: calls });
  cmp(
    'human-mouse structures',
    { protein: human, ...(modelHuman ? { structure: modelHuman } : {}), residues: resHuman },
    { protein: mouse, ...(modelMouse ? { structure: modelMouse } : {}), residues: resMouse },
    { orthologCalls: calls, plddtCutoff: 90 },
  );
  cmp('human-lacz', { protein: human, residues: resHuman }, { protein: lacz, residues: resLacz }, {});
  cmp(
    'given failed alignment',
    { protein: human },
    { protein: mouse },
    { alignment: { ok: false, reason: 'too_large', message: 'Too big.' } },
  );
  cmp(
    'same protein',
    { protein: human, residues: resHuman },
    { protein: human, residues: resHuman },
    { plddtCutoff: 0 },
  );

  const overlay: unknown[] = [];
  const alnHM = alignGlobal(human.value.sequence, mouse.value.sequence);
  const alnHL = alignGlobal(human.value.sequence, lacz.value.sequence);
  for (const thr of [0, 50, 70, 85.5, 90, 95, 101]) {
    if (!alnHM.ok) throw new Error('align');
    overlay.push({
      label: `human-mouse ${thr}`,
      pair: 'human-mouse',
      threshold: thr,
      hash: hash(buildOverlay(alnHM.alignment, resHuman, resMouse, thr), `overlay-hm-${thr}`),
    });
  }
  overlay.push({
    label: 'human-lacz',
    pair: 'human-lacz',
    threshold: 70,
    hash: hash(buildOverlay(alnHL.ok ? alnHL.alignment : null, resHuman, resLacz, 70), 'overlay-hl'),
  });
  overlay.push({
    label: 'no alignment',
    pair: 'none',
    threshold: 70,
    hash: hash(buildOverlay(null, resHuman, resMouse, 70), 'overlay-none'),
  });
  overlay.push({
    label: 'no residues',
    pair: 'human-mouse-empty',
    threshold: 70,
    hash: hash(buildOverlay(alnHM.ok ? alnHM.alignment : null, [], resMouse, 70), 'overlay-empty'),
  });

  // ---------------------------------------------------------------- JavaScript rules copied in Go

  const numberInputs = [
    '',
    ' 12 ',
    '1e3',
    '-0',
    '0x1F',
    '0b101',
    '0o17',
    '1_000',
    '12abc',
    '.5',
    '5.',
    '+5',
    '- 5',
    'Infinity',
    '-Infinity',
    'infinity',
    '1e400',
    ' 7﻿',
    '0x',
    '1.7976931348623157e308',
    'NaN',
    '00012',
    '0.1e-5',
  ];
  const fixedInputs: [number, number][] = [
    [0.05, 1],
    [0.15, 1],
    [0.25, 1],
    [1.005, 2],
    [2.5, 0],
    [-2.5, 0],
    [-0.04, 1],
    [78.55, 1],
    [99.95, 1],
    [0.0005, 3],
    [123.456, 1],
    [1e20, 2],
    [-0, 1],
    [0.3 * 100, 1],
    [91.2345, 1],
    [70, 1],
  ];
  const stringNums = [0, -0, 1, 1.5, 0.1 + 0.2, 1e21, 1e-7, 123456789012, 85.5, 0.000001];
  const jsnum = {
    number: numberInputs.map((s) => ({ input: s, value: String(Number(s)) })),
    toFixed: fixedInputs.map(([v, d]) => ({ value: v, digits: d, text: v.toFixed(d) })),
    string: stringNums.map((v) => ({ value: v, text: String(v) })),
    encode: texts.map((t) => ({ input: t, text: encodeURIComponent(t) })),
    upper: ['abc', 'straße', 'ﬁx', 'ǆ', 'éa'].map((t) => ({ input: t, text: t.toUpperCase() })),
    trim: [' a ', ' a﻿', ' a　', '\u0085a'].map((t) => ({ input: t, text: t.trim() })),
    length: ['abc', '😀', 'é', '日本'].map((t) => ({ input: t, length: t.length })),
  };

  writeFileSync(
    'goport/internal/core/testdata/ts-core.json',
    JSON.stringify({
      note: 'Generated from the TypeScript data layer and gene logic by tools/go-port-bench/dump-ts-core.ts',
      meta: META,
      parse,
      mutations,
      urls,
      classify,
      resolve,
      loaders,
      compare: compare.map((c) => ({ ...(c as object), a: undefined, b: undefined, options: undefined })),
      overlay,
      jsnum,
    }),
  );
  console.log(
    `parse ${parse.length}, mutations ${mutations.length}, urls ${urls.length}, classify ${classify.length}, resolve ${resolve.length}, loaders ${loaders.length}, compare ${compare.length}, overlay ${overlay.length}`,
  );
}

void main();
