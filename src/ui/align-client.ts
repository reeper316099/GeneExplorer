// Starts an alignment: in Go when the app provides it (Go app), else in a Web Worker (Electron). Returns a
// promise plus a cancel function; a cancelled alignment resolves null.
import type { AlignResult } from '../bio/align';
import type { AlignRequest, AlignResponse } from '../shared/worker-messages';

export interface AlignJob {
  promise: Promise<AlignResult | null>;
  cancel: () => void;
}

let jobCounter = 0;

/** Aligns two sequences in Go (Go app) or in a worker (Electron). The promise resolves null when cancelled. */
export function runAlignment(a: string, b: string, onProgress: (fraction: number) => void): AlignJob {
  const science = window.geneExplorer.science;
  if (science) return runInGo(science, a, b, onProgress);
  const worker = new Worker(new URL('../workers/align.worker.ts', import.meta.url), { type: 'module' });
  let finish: (r: AlignResult | null) => void = () => undefined;
  const promise = new Promise<AlignResult | null>((resolve) => {
    finish = resolve;
  });
  worker.onmessage = (e: MessageEvent<AlignResponse>): void => {
    if (e.data.type === 'progress') onProgress(e.data.fraction);
    else {
      worker.terminate();
      finish(e.data.result);
    }
  };
  worker.onerror = (): void => {
    worker.terminate();
    finish({ ok: false, reason: 'too_large', message: 'The alignment worker failed to run.' });
  };
  const req: AlignRequest = { a, b };
  worker.postMessage(req);
  return {
    promise,
    cancel: () => {
      worker.terminate();
      finish(null);
    },
  };
}

/** Runs the alignment through the Go bridge; cancel answers null at once and stops the Go job. */
function runInGo(
  science: NonNullable<Window['geneExplorer']['science']>,
  a: string,
  b: string,
  onProgress: (fraction: number) => void,
): AlignJob {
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
