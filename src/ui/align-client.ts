// Starts an alignment in Go (goport/internal/bio, through the bridge). Returns a promise plus a cancel function; a
// cancelled alignment resolves null at once and the Go job stops.
import type { AlignResult } from '../bio/align';

export interface AlignJob {
  promise: Promise<AlignResult | null>;
  cancel: () => void;
}

let jobCounter = 0;

/** Aligns two sequences in Go, reporting progress (0-1). The promise resolves null when cancelled. */
export function runAlignment(a: string, b: string, onProgress: (fraction: number) => void): AlignJob {
  const science = window.geneExplorer.science;
  const id = `align-${++jobCounter}`;
  let settled = false;
  let finish: (r: AlignResult | null) => void = () => undefined;
  const promise = new Promise<AlignResult | null>((resolve) => {
    finish = resolve;
  });
  const off = science.onAlignProgress((job, fraction) => {
    if (job === id && !settled) onProgress(fraction);
  });
  const settle = (r: AlignResult | null): void => {
    if (settled) return;
    settled = true;
    off();
    finish(r);
  };
  void science.align(id, a, b).then(settle);
  return {
    promise,
    cancel: () => {
      settle(null);
      void science.cancelAlign(id);
    },
  };
}
