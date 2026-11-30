// The Go bridge object on window (built by src/platform/wails-bridge.ts from the Wails bindings).
import type { GeneExplorerApi } from './shared/types';

declare global {
  interface Window {
    geneExplorer: GeneExplorerApi;
  }
}
