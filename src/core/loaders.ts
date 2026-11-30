// The network part of the gene page's slow panels. Each loader runs in Go (goport/internal/core/loaders.go) and returns a
// finished panel result ("ready" with data, or "empty" with a reason) or an error. GeneView and OrthologState keep the
// panel state.
import type { GeneApi } from '../api/client';
import type { NcbiGeneId, OrthoDbGroupId, UniProtAccession } from '../shared/ids';
import type { IpcResult } from '../shared/types';
import type { OrthoDbResult, PanelResult, SourceResult, StructureBundle } from './panels';

/** Loads the AlphaFold models of a protein and the structure file of one fragment, in Go. */
export function loadStructure(
  api: GeneApi,
  accession: UniProtAccession,
  index: number,
): Promise<IpcResult<PanelResult<StructureBundle>>> {
  return api.call('LoadStructure', [accession, index]);
}

/** Fetches another isoform's sequence, in Go. */
export function loadIsoformSequence(api: GeneApi, isoformId: string): Promise<IpcResult<string>> {
  return api.call('LoadIsoformSequence', [isoformId]);
}

/** NCBI ortholog calls with lineage groups, in Go. */
export function loadNcbiOrthologs(
  api: GeneApi,
  geneId: NcbiGeneId,
): Promise<IpcResult<PanelResult<SourceResult>>> {
  return api.call('LoadNcbiOrthologs', [geneId]);
}

/** OrthoDB groups and the members of one group with lineage groups, in Go. */
export function loadOrthoDb(
  api: GeneApi,
  accession: UniProtAccession,
  wanted?: OrthoDbGroupId,
): Promise<IpcResult<PanelResult<OrthoDbResult>>> {
  return api.call('LoadOrthoDb', [accession, wanted ?? '']);
}
