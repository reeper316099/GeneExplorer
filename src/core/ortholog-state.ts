// Loads ortholog calls for one gene from each source SEPARATELY (never merged): NCBI Orthologs and OrthoDB. Each source
// has its own Loadable, so one failing or slow source never blocks the other.
import type { GeneApi } from '../api/client';
import type { OrthoDbGroupId } from '../shared/ids';
import type { Loadable } from '../shared/types';
import type { GeneView } from './gene-view';
import { loadNcbiOrthologs, loadOrthoDb } from './loaders';
import type { OrthoDbResult, SourceResult } from './panels';

export type { OrthoDbResult, SourceResult } from './panels';
export { chooseDefaultGroup, DEFAULT_MAX_GROUP_GENES } from './panels';

export type SourceKey = 'ncbi' | 'orthodb';

export class OrthologState {
  ncbi: Loadable<SourceResult> = { status: 'idle' };
  orthodb: Loadable<OrthoDbResult> = { status: 'idle' };
  private listeners = new Set<() => void>();

  /** Creates the state for a gene view; nothing is fetched until load() is called for a source. */
  constructor(
    private readonly view: GeneView,
    private readonly api: GeneApi,
    private readonly isCancelled: () => boolean,
  ) {}

  /** Registers a change listener; returns an unsubscribe function. */
  subscribe(fn: () => void): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }

  /** Notifies listeners unless the screen was left. */
  private emit(): void {
    if (!this.isCancelled()) for (const l of this.listeners) l();
  }

  /** Loads one source (used by the first view of the tab and by each Retry button). */
  async load(source: SourceKey, group?: OrthoDbGroupId): Promise<void> {
    if (source === 'ncbi') await this.loadNcbi();
    else await this.loadOrthoDb(group);
  }

  /** NCBI Orthologs for the gene's NCBI Gene ID. */
  private async loadNcbi(): Promise<void> {
    const gene = this.view.gene;
    if (!gene) {
      this.ncbi = {
        status: 'empty',
        reason: 'NCBI orthologs are looked up by NCBI Gene ID, and no gene record is linked to this entry.',
      };
      return this.emit();
    }
    this.ncbi = { status: 'loading', startedAt: Date.now() };
    this.emit();
    const r = await loadNcbiOrthologs(this.api, gene.value.geneId);
    if (this.isCancelled()) return;
    this.ncbi = r.ok ? r.value : { status: 'error', error: r.error };
    this.emit();
  }

  /** OrthoDB groups for the protein's UniProt accession, then the members of one group. */
  private async loadOrthoDb(wanted?: OrthoDbGroupId): Promise<void> {
    const protein = this.view.protein;
    if (!protein) {
      this.orthodb = {
        status: 'empty',
        reason: 'OrthoDB is searched by UniProt accession, and no UniProt protein is linked to this entry.',
      };
      return this.emit();
    }
    this.orthodb = { status: 'loading', startedAt: Date.now() };
    this.emit();
    const r = await loadOrthoDb(this.api, protein.value.accession, wanted);
    if (this.isCancelled()) return;
    this.orthodb = r.ok ? r.value : { status: 'error', error: r.error };
    this.emit();
  }
}
