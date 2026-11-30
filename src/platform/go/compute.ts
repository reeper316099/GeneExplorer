// Go app only: replaces src/ui/compute.ts in the Go build. The comparison and overlay run in Go
// (goport/internal/core); the overlay reads both models by URL, so only the alignment and threshold cross the bridge.
import type * as Ts from '../../ui/compute';
import type { OverlayView } from '../../ui/compute';
import type { GoDataMethod } from '../../shared/types';

export type { OverlayModel, OverlayView } from '../../ui/compute';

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
export const compareProteins: typeof Ts.compareProteins = (a, b, options = {}) =>
  run('Compare', [a, b, options]);

/** Superimposes model B onto model A, in Go. */
export const overlayModels: typeof Ts.overlayModels = async (alignment, a, b, threshold) => {
  const r = await run<{ overlay: OverlayView['overlay']; movedB?: string }>('Overlay', [
    alignment,
    a.pdbUrl,
    b.pdbUrl,
    threshold,
  ]);
  return { overlay: r.overlay, movedB: r.movedB ?? null };
};
