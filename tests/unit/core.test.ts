// Tests for search classification, isoform selection, lineage grouping, the pLDDT bands and the structure note: the
// parts of the gene logic that stay in the UI. Records come from the Go parsers (tests/fixtures/records).
import { describe, expect, it } from 'vitest';
import fc from 'fast-check';
import type { NcbiTaxon } from '../../src/api/types';
import { plddtBand } from '../../src/bio/pdb';
import { structureNote } from '../../src/core/compare';
import { selectCanonicalIsoform } from '../../src/core/isoforms';
import { assignClade, groupOrthologsByClade, CLADES } from '../../src/core/lineage';
import { classifyQuery } from '../../src/core/search';
import type { OrthologCall, ProteinRecord } from '../../src/shared/domain';
import { parseTaxonId } from '../../src/shared/ids';
import type { TaxonId } from '../../src/shared/ids';
import { record } from '../helpers/fixtures';

const tax = (n: number): TaxonId => {
  const t = parseTaxonId(n);
  if (!t) throw new Error('taxon');
  return t;
};
/** The TP53 protein record (UniProt P04637). */
function tp53Protein(): ProteinRecord {
  const p = record<{ kind: string; record: ProteinRecord }>('uniprot-tp53-entry');
  if (p.kind !== 'active') throw new Error('expected active');
  return p.record;
}

describe('classifyQuery', () => {
  const cases: [string, string][] = [
    ['', 'empty'],
    ['   ', 'empty'],
    ['P04637', 'uniprot'],
    ['p04637', 'uniprot'],
    ['A0A386NCW8', 'uniprot'],
    ['P04637-2', 'uniprot_isoform'],
    ['7157', 'ncbi_gene'],
    ['GeneID: 7157', 'ncbi_gene'],
    ['NCBI:7157', 'ncbi_gene'],
    ['ENSG00000141510', 'ensembl_gene'],
    ['ENSG00000141510.20', 'ensembl_gene'],
    ['NM_000546.6', 'refseq'],
    ['np_000537.3', 'refseq'],
    ['HGNC:11998', 'hgnc'],
    ['742841at7742', 'orthodb_group'],
    ['TP53', 'symbol'],
    ['lacZ', 'symbol'],
    ['HLA-A', 'symbol'],
    ['tumor protein p53', 'free_text'],
    ['p53 (human)', 'free_text'],
  ];
  for (const [input, kind] of cases) {
    it(`classifies ${JSON.stringify(input)} as ${kind}`, () => {
      expect(classifyQuery(input).kind).toBe(kind);
    });
  }
  it('rejects overlong input and strips control characters', () => {
    expect(classifyQuery('A'.repeat(101)).kind).toBe('too_long');
    expect(classifyQuery('TP53\u0000\n')).toEqual({ kind: 'symbol', symbol: 'TP53' });
  });
  it('never throws on arbitrary strings and always returns a known kind', () => {
    fc.assert(
      fc.property(fc.string({ maxLength: 150 }), (s) => typeof classifyQuery(s).kind === 'string'),
      { numRuns: 500 },
    );
  });
  it('treats a bare symbol as a symbol, never as an identity', () => {
    expect(classifyQuery('TP53').kind).not.toBe('uniprot');
    expect(classifyQuery('TP53').kind).not.toBe('ncbi_gene');
  });
});

describe('selectCanonicalIsoform', () => {
  it('picks the displayed isoform and lists alternatives', () => {
    const s = selectCanonicalIsoform(tp53Protein());
    expect(s.canonicalId).toBe('P04637-1');
    expect(s.sequence).toHaveLength(393);
    expect(s.alternatives.length).toBeGreaterThanOrEqual(8);
    expect(s.alternatives.some((i) => i.id === 'P04637-1')).toBe(false);
    expect(s.hasSwitchableIsoforms).toBe(true);
  });
  it('falls back to the accession when the entry lists no isoforms', () => {
    const p = tp53Protein();
    const s = selectCanonicalIsoform({ ...p, value: { ...p.value, isoforms: [] } });
    expect(s.canonicalId).toBe('P04637');
    expect(s.alternatives).toEqual([]);
    expect(s.hasSwitchableIsoforms).toBe(false);
  });
});

describe('lineage grouping', () => {
  const human = record<NcbiTaxon>('ncbi-taxon-human');
  it('places human in Mammals using the real NCBI lineage', () => {
    expect(assignClade(human.taxon.id, human.lineageIds).key).toBe('mammals');
  });
  it('uses the most specific clade (bird beats reptile beats vertebrate)', () => {
    expect(assignClade(tax(9031), [tax(7742), tax(8457), tax(8782)]).key).toBe('birds');
    expect(assignClade(tax(8524), [tax(7742), tax(8457)]).key).toBe('reptiles');
    expect(assignClade(tax(7955), [tax(7742), tax(7898)]).key).toBe('fish');
    expect(assignClade(tax(10090), [tax(7742)]).key).toBe('vertebrates');
  });
  it('never guesses: unknown lineage is unclassified', () => {
    expect(assignClade(tax(12345), undefined).key).toBe('unclassified');
    expect(assignClade(tax(12345), [tax(1)]).key).toBe('unclassified');
  });
  it('defines each clade key and taxon ID once', () => {
    expect(new Set(CLADES.map((c) => c.key)).size).toBe(CLADES.length);
    expect(new Set(CLADES.map((c) => c.taxId)).size).toBe(CLADES.length);
  });
  it('groups real NCBI orthologs by clade in display order and keeps unknowns apart', () => {
    const calls = record<OrthologCall[]>('ncbi-orthologs-tp53');
    const lineages = new Map<TaxonId, readonly TaxonId[]>([
      [tax(10090), [tax(7742), tax(40674)]],
      [tax(7955), [tax(7742), tax(7898)]],
    ]);
    const g = groupOrthologsByClade(calls, lineages);
    expect(g.map((x) => x.clade.key)).toEqual(['mammals', 'fish']);
    const none = groupOrthologsByClade(calls, new Map());
    expect(none.map((x) => x.clade.key)).toEqual(['unclassified']);
    expect(none[0]?.calls).toHaveLength(2);
  });
});

describe('structure confidence', () => {
  it('bands pLDDT with AlphaFold cut-offs', () => {
    expect([95, 90, 80, 70, 60, 50, 10].map(plddtBand)).toEqual([
      'very_high',
      'confident',
      'confident',
      'low',
      'low',
      'very_low',
      'very_low',
    ]);
  });
  it('writes the standing prediction note with the confidence band', () => {
    expect(structureNote(95)).toContain('very high');
    expect(structureNote(95)).toContain('not for clinical use');
  });
});
