// Resolves what the user typed into linked records (NCBI gene + UniProt protein). The lookup runs in Go
// (goport/internal/core/resolve.go): an ID is looked up directly; a symbol needs a species and only an exact symbol match
// is auto-selected (alias matches are offered as choices); gene and protein are linked by cross-reference only.
import type { GeneApi } from '../api/client';
import type { GeneRecord, InactiveEntry, ProteinRecord } from '../shared/domain';
import type { TaxonId } from '../shared/ids';
import type { IpcResult, Sourced } from '../shared/types';
import type { IdentityCheck } from './identity';

export type Resolution =
  | {
      kind: 'resolved';
      gene: GeneRecord | null;
      protein: ProteinRecord | null;
      identity: IdentityCheck | null;
      notes: string[];
    }
  /** Several genes matched (aliases, paralogs): the user must pick one. */
  | { kind: 'ambiguous'; candidates: GeneRecord[]; message: string }
  /** The UniProt accession is obsolete: show what replaced it. */
  | { kind: 'inactive'; entry: Sourced<InactiveEntry> }
  | { kind: 'needs_species'; message: string }
  | { kind: 'unsupported'; message: string }
  | { kind: 'not_found'; message: string };

/** Resolves a search-box string (plus an optional species) into records; network errors are returned, not thrown. */
export function resolveQuery(api: GeneApi, input: string, taxon?: TaxonId): Promise<IpcResult<Resolution>> {
  return api.call('Resolve', [input, taxon ?? 0]);
}
