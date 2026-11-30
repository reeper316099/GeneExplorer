// Types and pure helpers of the gene page's slow panels, shared by GeneView, OrthologState, the loaders and the Go
// app's replacement loaders.
import type { OrthoDbGroupHit, OrthoDbGroupInfo } from '../api/types';
import type { Residue, StructureRecord } from '../shared/domain';
import type { OrthoDbGroupId } from '../shared/ids';
import type { Sourced } from '../shared/types';
import type { OrthologRow } from './ortholog-table';

/** A panel result: ready with data, or empty with a reason shown to the user. */
export type PanelResult<T> =
  { status: 'ready'; data: T; fetchedAt: number; fromCache: boolean } | { status: 'empty'; reason: string };

export interface StructureBundle {
  /** All AlphaFold fragments for the protein (usually one). */
  models: StructureRecord[];
  /** Index of the fragment shown. */
  selected: number;
  pdb: string;
  residues: Residue[];
}

export interface SourceResult {
  rows: OrthologRow[];
  fetchedAt: number;
  /** True when lineages could not be fetched, so groups may read "Unclassified". */
  lineageMissing: boolean;
}

export interface OrthoDbResult extends SourceResult {
  groups: OrthoDbGroupHit[];
  selected: OrthoDbGroupId;
  info: Sourced<OrthoDbGroupInfo> | null;
}

/** Largest group loaded by default: bigger groups (several MB of JSON) are available but only on request. */
export const DEFAULT_MAX_GROUP_GENES = 1500;

/** Pulls the residue letters out of a FASTA text. */
export function parseFasta(text: string): string | null {
  const lines = text.split('\n').filter((l) => l.length > 0);
  if (lines.length < 2 || !lines[0]?.startsWith('>')) return null;
  const seq = lines.slice(1).join('').replace(/\s+/g, '');
  return /^[A-Za-z*]+$/.test(seq) ? seq.toUpperCase() : null;
}

/** Default OrthoDB group: the broadest group with at most DEFAULT_MAX_GROUP_GENES genes, else the smallest group offered. */
export function chooseDefaultGroup(groups: readonly OrthoDbGroupHit[]): OrthoDbGroupHit | null {
  if (groups.length === 0) return null;
  const fits = groups.filter((g) => (g.geneCount ?? Infinity) <= DEFAULT_MAX_GROUP_GENES);
  if (fits.length)
    return fits.reduce((best, g) => ((g.speciesCount ?? 0) > (best.speciesCount ?? 0) ? g : best));
  return groups.reduce((best, g) => ((g.geneCount ?? Infinity) < (best.geneCount ?? Infinity) ? g : best));
}
