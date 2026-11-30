// The comparison and structure overlay run in Go (goport/internal/core). The overlay reads both models by URL in Go, so
// only the alignment and the threshold cross the bridge when the slider moves.
import type { Alignment } from '../bio/align';
import type { CompareModel, CompareOptions, CompareSide } from '../core/compare';
import type { OverlayResult } from '../core/overlay';
import type { GoDataMethod } from '../shared/types';

/** One AlphaFold model for the overlay, named by its structure-file URL (Go reads the model itself). */
export interface OverlayModel {
  pdbUrl: string;
}

/** The overlay plus B's structure file moved onto A (null when no overlay was made). */
export interface OverlayView {
  overlay: OverlayResult;
  movedB: string | null;
}

let counter = 0;

/** Calls a Go data method; an error becomes a rejected promise (the views show it). */
async function run<T>(method: GoDataMethod, args: readonly unknown[]): Promise<T> {
  const goData = window.geneExplorer.goData;
  if (!goData) throw new Error('The Go data methods are not available.');
  const r = await goData(method, [`compute-${++counter}`, ...args]);
  if (!r.ok) throw new Error(r.error.message);
  return r.value as T;
}

/** Builds the comparison of two loaded proteins, in Go. */
export function compareProteins(
  a: CompareSide,
  b: CompareSide,
  options: CompareOptions = {},
): Promise<CompareModel> {
  return run('Compare', [a, b, options]);
}

/** Superimposes model B onto model A, in Go. */
export async function overlayModels(
  alignment: Alignment | null,
  a: OverlayModel,
  b: OverlayModel,
  threshold: number,
): Promise<OverlayView> {
  const r = await run<{ overlay: OverlayResult; movedB?: string }>('Overlay', [
    alignment,
    a.pdbUrl,
    b.pdbUrl,
    threshold,
  ]);
  return { overlay: r.overlay, movedB: r.movedB ?? null };
}
