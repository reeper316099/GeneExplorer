// The comparison and structure overlay, behind an async seam: here they run in TypeScript, and the Go app swaps this
// module for src/platform/go/compute.ts, which runs them in Go. The views await these functions either way.
import type { Alignment } from '../bio/align';
import { transformPdb } from '../bio/pdb';
import { buildComparison } from '../core/compare';
import type { CompareModel, CompareOptions, CompareSide } from '../core/compare';
import { buildOverlay } from '../core/overlay';
import type { OverlayResult } from '../core/overlay';
import type { Residue } from '../shared/domain';

/** One AlphaFold model for the overlay: its file URL (Go reads the model by URL), text and C-alpha residues. */
export interface OverlayModel {
  pdbUrl: string;
  pdb: string;
  residues: readonly Residue[];
}

/** The overlay plus B's structure file moved onto A (null when no overlay was made). */
export interface OverlayView {
  overlay: OverlayResult;
  movedB: string | null;
}

/** Builds the comparison of two loaded proteins. */
export function compareProteins(
  a: CompareSide,
  b: CompareSide,
  options: CompareOptions = {},
): Promise<CompareModel> {
  return Promise.resolve(buildComparison(a, b, options));
}

/** Superimposes model B onto model A through the alignment, keeping pairs with pLDDT >= threshold in both. */
export function overlayModels(
  alignment: Alignment | null,
  a: OverlayModel,
  b: OverlayModel,
  threshold: number,
): Promise<OverlayView> {
  const overlay = buildOverlay(alignment, a.residues, b.residues, threshold);
  const movedB = overlay.ok
    ? transformPdb(b.pdb, overlay.superposition.rotation, overlay.superposition.translation)
    : null;
  return Promise.resolve({ overlay, movedB });
}
