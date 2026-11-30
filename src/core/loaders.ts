// The network part of the gene page's slow panels: each loader returns a finished panel result ("ready" with data, or
// "empty" with a reason) or an error. GeneView and OrthologState keep the panel state; this module does the fetching
// and the work on the results. The Go app swaps this module for src/platform/go/loaders.ts, which asks Go for the
// same results, so this file must stay limited to the four loaders.
import type { GeneApi } from '../api/client';
import { parsePdbResidues } from '../bio/pdb';
import type { OrthologCall } from '../shared/domain';
import type { NcbiGeneId, OrthoDbGroupId, TaxonId, UniProtAccession } from '../shared/ids';
import type { AppError, IpcResult } from '../shared/types';
import { buildRows } from './ortholog-table';
import type { OrthologRow } from './ortholog-table';
import { chooseDefaultGroup, parseFasta } from './panels';
import type { OrthoDbResult, PanelResult, SourceResult, StructureBundle } from './panels';

const err = (message: string): AppError => ({ kind: 'bad_response', message });

/** Loads the AlphaFold record(s) of a protein and the structure file for one fragment. */
export async function loadStructure(
  api: GeneApi,
  accession: UniProtAccession,
  index: number,
): Promise<IpcResult<PanelResult<StructureBundle>>> {
  const list = await api.getAlphaFoldModels(accession);
  if (!list.ok) return list;
  const model = list.value[index];
  if (!model)
    return {
      ok: true,
      value: {
        status: 'empty',
        reason: `AlphaFold DB has no predicted model for ${accession}. It does not cover every protein (very large proteins are a common gap).`,
      },
    };
  const file = await api.getStructureFile(model.value.pdbUrl);
  if (!file.ok) return file;
  const parsed = parsePdbResidues(file.value.data);
  if (!parsed.ok) return { ok: false, error: err(`The structure file could not be read: ${parsed.message}`) };
  return {
    ok: true,
    value: {
      status: 'ready',
      data: { models: list.value, selected: index, pdb: file.value.data, residues: parsed.residues },
      fetchedAt: file.value.meta.fetchedAt,
      fromCache: file.value.meta.fromCache,
    },
  };
}

/** Fetches the sequence of another isoform (the canonical sequence is already in the protein record). */
export async function loadIsoformSequence(api: GeneApi, isoformId: string): Promise<IpcResult<string>> {
  const r = await api.getIsoformFasta(isoformId);
  if (!r.ok) return r;
  const seq = parseFasta(r.value.data);
  return seq ? { ok: true, value: seq } : { ok: false, error: err('The isoform file was not valid FASTA.') };
}

/** Looks up lineages for the species in a call list; a failure leaves them unclassified instead of failing. */
async function rowsFor(
  api: GeneApi,
  calls: readonly OrthologCall[],
): Promise<{ rows: OrthologRow[]; lineageMissing: boolean }> {
  const taxa = [...new Set(calls.map((c) => c.value.taxon.id))] as TaxonId[];
  const l = await api.getTaxaLineages(taxa);
  return { rows: buildRows(calls, l.ok ? l.value : new Map()), lineageMissing: !l.ok };
}

/** NCBI ortholog calls for a gene, with lineage groups. */
export async function loadNcbiOrthologs(
  api: GeneApi,
  geneId: NcbiGeneId,
): Promise<IpcResult<PanelResult<SourceResult>>> {
  const r = await api.getNcbiOrthologs(geneId, []);
  if (!r.ok) return r;
  // NCBI lists the query gene itself for some species; it is not an ortholog of itself.
  const calls = r.value.filter((c) => c.value.geneId !== geneId);
  const { rows, lineageMissing } = await rowsFor(api, calls);
  const at = r.value[0]?.fetchedAt ?? Date.now();
  return {
    ok: true,
    value: {
      status: 'ready',
      data: { rows, fetchedAt: at, lineageMissing },
      fetchedAt: at,
      fromCache: false,
    },
  };
}

/** OrthoDB groups for a protein, then the members of the wanted group (or the default one) with lineage groups. */
export async function loadOrthoDb(
  api: GeneApi,
  accession: UniProtAccession,
  wanted?: OrthoDbGroupId,
): Promise<IpcResult<PanelResult<OrthoDbResult>>> {
  const s = await api.searchOrthoDb(accession);
  if (!s.ok) return s;
  const groups = s.value.value;
  const chosen = groups.find((g) => g.id === wanted) ?? chooseDefaultGroup(groups);
  if (!chosen)
    return {
      ok: true,
      value: {
        status: 'empty',
        reason: `OrthoDB has no orthologous group containing ${accession}. That is not evidence the gene is unique to this species.`,
      },
    };
  const [info, members] = await Promise.all([
    api.getOrthoDbGroup(chosen.id),
    api.getOrthoDbOrthologs(chosen.id, []),
  ]);
  if (!members.ok) return members;
  const { rows, lineageMissing } = await rowsFor(api, members.value);
  const at = members.value[0]?.fetchedAt ?? Date.now();
  return {
    ok: true,
    value: {
      status: 'ready',
      data: {
        rows,
        fetchedAt: at,
        lineageMissing,
        groups,
        selected: chosen.id,
        info: info.ok ? info.value : null,
      },
      fetchedAt: at,
      fromCache: false,
    },
  };
}
