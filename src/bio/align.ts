// Alignment types and the BLOSUM62 lookup used by the match line. The alignment itself runs in Go
// (goport/internal/bio); these types describe what it returns.
import { BLOSUM62, BLOSUM62_LETTERS } from './blosum62';

export interface AlignmentStats {
  /** Total alignment columns (matches, mismatches and gaps). */
  columns: number;
  /** Columns where neither sequence has a gap. */
  alignedColumns: number;
  identities: number;
  /** Aligned columns with a positive BLOSUM62 score (includes identities). */
  positives: number;
  /** Number of gap positions (both sequences). */
  gapPositions: number;
  /** Number of separate gap runs. */
  gapOpenings: number;
}

/** Identity under three denominators; the UI shows the first and explains the others in a tooltip. */
export interface IdentityViews {
  /** identities / aligned non-gap columns (headline). null when nothing is aligned. */
  overAligned: number | null;
  /** identities / total alignment columns (gaps count against identity). */
  overColumns: number | null;
  /** identities / length of the shorter sequence. */
  overShorter: number | null;
}

export interface Alignment {
  score: number;
  alignedA: string;
  alignedB: string;
  /** Pairs of 0-based residue indices (a, b) for every aligned non-gap column, in order. */
  pairs: readonly [number, number][];
  stats: AlignmentStats;
  identity: IdentityViews;
}

export type AlignResult =
  | { ok: true; alignment: Alignment }
  | { ok: false; reason: 'empty_sequence' | 'too_large' | 'bad_character' | 'cancelled'; message: string };

const STAR_INDEX = BLOSUM62_LETTERS.indexOf('X');

/** Maps an uppercase letter to its BLOSUM62 row index; U, O, J and other rare letters score as X. */
function letterIndex(ch: string): number {
  const i = BLOSUM62_LETTERS.indexOf(ch);
  return i >= 0 ? i : STAR_INDEX;
}

/** Upper-cases a sequence and checks it holds only letters (and '*' for stop). Returns null if it does not. */

/** Returns the BLOSUM62 score for two residue letters. */
export function blosumScore(a: string, b: string): number {
  const row = BLOSUM62[letterIndex(a)];
  const v = row?.[letterIndex(b)];
  if (v === undefined) throw new Error('BLOSUM62 lookup out of range');
  return v;
}
