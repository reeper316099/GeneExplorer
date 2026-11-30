// Side-by-side comparison of two proteins. The model is built in Go (goport/internal/core/compare.go): it aligns the
// canonical sequences, maps annotated features through the alignment, optionally superposes the AlphaFold models, and
// collects honest caveats. It never claims orthology: that is reported only if a loaded ortholog call links the two
// records, and is labelled as inferred. This file holds the types and the standing structure note.
import type { AlignResult } from '../bio/align';
import { plddtBand } from '../bio/pdb';
import type { Superposition } from '../bio/superpose';
import type { OrthologCall, ProteinFeature, ProteinRecord, Residue, StructureRecord } from '../shared/domain';

export interface CompareSide {
  protein: ProteinRecord;
  structure?: StructureRecord;
  /** C-alpha residues parsed from the AlphaFold PDB (pLDDT in bfactor). */
  residues?: readonly Residue[];
}

export interface MappedFeature {
  feature: ProteinFeature;
  /** Matching range in the other sequence, 1-based inclusive; null when no residue of the feature is aligned. */
  mapped: { start: number; end: number } | null;
  /** Fraction of the feature's residues that sit in aligned (non-gap) columns. */
  coverage: number;
}

export type StructureComparison =
  | {
      ok: true;
      superposition: Superposition;
      /** Aligned residue pairs that met the pLDDT cut-off and were used. */
      pairsUsed: number;
      pairsAligned: number;
      plddtCutoff: number;
    }
  | { ok: false; reason: string };

export type OrthologyStatement =
  { kind: 'reported'; calls: OrthologCall[]; text: string } | { kind: 'not_reported'; text: string };

export interface CompareModel {
  alignment: AlignResult;
  sameSpecies: boolean;
  orthology: OrthologyStatement;
  featuresOfA: MappedFeature[];
  featuresOfB: MappedFeature[];
  structure: StructureComparison;
  /** Plain-language cautions the UI must show next to the numbers. */
  warnings: string[];
}

export interface CompareOptions {
  /** Ortholog calls already loaded for either side (from NCBI or OrthoDB). */
  orthologCalls?: readonly OrthologCall[];
  /** Only residues with at least this pLDDT are used for superposition. Default 70. */
  plddtCutoff?: number;
  /** A finished alignment; when absent Go computes one.  */
  alignment?: AlignResult;
}

/** Text for the standing AlphaFold caveat, with the model's own confidence band. */
export function structureNote(meanPlddt: number): string {
  const band = plddtBand(meanPlddt);
  const label = {
    very_high: 'very high confidence',
    confident: 'confident',
    low: 'low confidence',
    very_low: 'very low confidence',
  }[band];
  return `Computed prediction (AlphaFold), mean pLDDT ${meanPlddt.toFixed(1)} (${label}). Not an experimental structure and not for clinical use.`;
}
