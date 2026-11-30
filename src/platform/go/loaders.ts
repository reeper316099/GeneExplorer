// Go app only: replaces src/core/loaders.ts in the Go build. The gene page's slow panels are loaded in Go
// (goport/internal/core/loaders.go), which returns the finished panel results.
import type * as Ts from '../../core/loaders';
import { goClient } from './client';

/** Loads the AlphaFold models of a protein and the structure file of one fragment, in Go. */
export const loadStructure: typeof Ts.loadStructure = (api, accession, index) =>
  goClient(api).call('LoadStructure', [accession, index]);

/** Fetches another isoform's sequence, in Go. */
export const loadIsoformSequence: typeof Ts.loadIsoformSequence = (api, isoformId) =>
  goClient(api).call('LoadIsoformSequence', [isoformId]);

/** NCBI ortholog calls with lineage groups, in Go. */
export const loadNcbiOrthologs: typeof Ts.loadNcbiOrthologs = (api, geneId) =>
  goClient(api).call('LoadNcbiOrthologs', [geneId]);

/** OrthoDB groups and the members of one group with lineage groups, in Go. */
export const loadOrthoDb: typeof Ts.loadOrthoDb = (api, accession, wanted) =>
  goClient(api).call('LoadOrthoDb', [accession, wanted ?? '']);
