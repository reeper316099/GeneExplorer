// Structure overlay. It is built in Go (goport/internal/core/overlay.go): residues are paired through the sequence
// alignment, only positions confident (pLDDT at or above a threshold) in BOTH AlphaFold models are kept, B is superimposed
// onto A, and RMSD is reported with the counts it rests on; it refuses, with a reason, when the result would not mean
// anything. This file holds the types and the CSV export.
import type { Superposition } from '../bio/superpose';
import { toCsv } from './csv';

export interface OverlayPair {
  /** 1-based residue numbers in A and B. */
  a: number;
  b: number;
  plddtA: number;
  plddtB: number;
  /** True when both residues met the pLDDT threshold, so the pair shaped the superposition. */
  used: boolean;
  /** Distance in Angstrom between the paired C-alpha atoms after superposition (all pairs, used or not). */
  distance: number;
}

export type OverlayResult =
  | {
      ok: true;
      superposition: Superposition;
      pairs: OverlayPair[];
      used: number;
      aligned: number;
      /** Aligned pairs where a residue is missing from a structure file (not counted as aligned). */
      withoutCoordinates: number;
      threshold: number;
      caveats: string[];
    }
  | {
      ok: false;
      reason: 'dissimilar' | 'too_few_confident' | 'no_alignment' | 'no_structure';
      message: string;
      identity: number | null;
      used: number;
      aligned: number;
    };

/** The aligned-position list as CSV (one row per aligned pair with pLDDT, whether it was used, and the distance after superposition). */
export function overlayCsv(
  o: Extract<OverlayResult, { ok: true }>,
  info: { a: string; b: string; appVersion: string },
): string {
  return toCsv(
    [
      [
        'residue_A',
        'residue_B',
        'plddt_A',
        'plddt_B',
        'used_for_superposition',
        'distance_after_superposition_angstrom',
      ],
      ...o.pairs.map((p) => [
        p.a,
        p.b,
        p.plddtA,
        p.plddtB,
        p.used ? 'yes' : 'no',
        Number(p.distance.toFixed(3)),
      ]),
    ],
    [
      `Aligned residue pairs of ${info.a} (A) and ${info.b} (B); B superimposed onto A`,
      `RMSD ${o.superposition.rmsd.toFixed(2)} Angstrom over ${o.used} of ${o.aligned} aligned positions (pLDDT >= ${o.threshold} in both models)`,
      `Exported by GeneExplorer ${info.appVersion}. Predicted structures; not an experimental measurement; not for clinical use.`,
    ],
  );
}
