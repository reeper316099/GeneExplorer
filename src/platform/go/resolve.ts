// Go app only: replaces src/core/resolve.ts in the Go build. Gene lookup runs in Go (goport/internal/core).
import type { GeneApi } from '../../api/client';
import type { resolveQuery as tsResolveQuery, Resolution } from '../../core/resolve';
import type { TaxonId } from '../../shared/ids';
import type { IpcResult } from '../../shared/types';
import { goClient } from './client';

export type { Resolution } from '../../core/resolve';

/** Resolves a search-box string (plus an optional species) into records, in Go. */
export const resolveQuery: typeof tsResolveQuery = (
  api: GeneApi,
  input: string,
  taxon?: TaxonId,
): Promise<IpcResult<Resolution>> => goClient(api).call('Resolve', [input, taxon ?? 0]);
