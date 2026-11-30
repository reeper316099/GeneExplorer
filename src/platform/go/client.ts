// Go app only: replaces src/api/client.ts in the Go build (see goport/cmd/buildui). Same class name and methods as
// the TypeScript GeneApi, but every request is made, checked and parsed in Go; this file only passes arguments and
// hands back the finished records. Nothing here checks response shapes, so zod is not in the Go app's bundle.
import type { GeneApi as TsGeneApi, CallOptions, Transport } from '../../api/client';
import type {
  NcbiGenesParsed,
  OrthoDbGroupHit,
  OrthoDbGroupInfo,
  UniProtParsed,
  UniProtSearchHit,
} from '../../api/parse';
import type {
  OrthologCall,
  SequenceInfo,
  StructureRecord,
  TaxonCandidate,
  TaxonInfo,
  TranscriptSet,
} from '../../shared/domain';
import type { EnsemblGeneId, NcbiGeneId, OrthoDbGroupId, TaxonId, UniProtAccession } from '../../shared/ids';
import type { FetchedPayload, GoDataMethod, IpcResult, Sourced } from '../../shared/types';

export type { CallOptions, Transport } from '../../api/client';

/** The public methods of the TypeScript client; this class must offer exactly these. */
type GeneApiSurface = { [K in keyof TsGeneApi]: TsGeneApi[K] };

export class GeneApi implements GeneApiSurface {
  private counter = 0;

  /** Creates a client over a transport that can call Go (`goData`); `prefix` keeps request IDs unique. */
  constructor(
    private readonly transport: Transport,
    private readonly prefix = 'api',
  ) {}

  /** Calls one Go data method under a fresh (or given) request ID. The value is typed by the caller. */
  async call<T>(method: GoDataMethod, args: readonly unknown[], o?: CallOptions): Promise<IpcResult<T>> {
    if (!this.transport.goData) {
      return {
        ok: false,
        error: { kind: 'invalid_request', message: 'The Go data methods are not available.' },
      };
    }
    const id = o?.requestId ?? `${this.prefix}-${++this.counter}`;
    const r = await this.transport.goData(id, method, args);
    return r.ok ? { ok: true, value: r.value as T } : { ok: false, error: r.error };
  }

  getUniProt(acc: UniProtAccession, o?: CallOptions): Promise<IpcResult<UniProtParsed>> {
    return this.call('ApiGetUniProt', [acc], o);
  }

  searchUniProtText(
    text: string,
    taxon?: TaxonId,
    o?: CallOptions,
  ): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtText', [text, taxon ?? 0], o);
  }

  searchUniProtSymbolAny(symbol: string, o?: CallOptions): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtSymbolAny', [symbol], o);
  }

  searchUniProtGeneId(id: NcbiGeneId, o?: CallOptions): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtGeneId', [id], o);
  }

  searchUniProtEnsembl(id: EnsemblGeneId, o?: CallOptions): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtEnsembl', [id], o);
  }

  getTranscripts(id: NcbiGeneId, o?: CallOptions): Promise<IpcResult<TranscriptSet>> {
    return this.call('ApiGetTranscripts', [id], o);
  }

  getSequenceInfo(
    assembly: string,
    chromosome: string | null,
    accession: string,
    o?: CallOptions,
  ): Promise<IpcResult<SequenceInfo | null>> {
    return this.call('ApiGetSequenceInfo', [assembly, chromosome ?? '', accession], o);
  }

  getIsoformFasta(isoform: string, o?: CallOptions): Promise<IpcResult<FetchedPayload<string>>> {
    return this.call('ApiGetIsoformFasta', [isoform], o);
  }

  searchUniProtSymbol(
    symbol: string,
    taxon: TaxonId,
    o?: CallOptions,
  ): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtSymbol', [symbol, taxon], o);
  }

  searchTaxa(text: string, o?: CallOptions): Promise<IpcResult<Sourced<TaxonCandidate[]>>> {
    return this.call('ApiSearchTaxa', [text], o);
  }

  searchTaxaUniProt(text: string, o?: CallOptions): Promise<IpcResult<Sourced<TaxonCandidate[]>>> {
    return this.call('ApiSearchTaxaUniProt', [text], o);
  }

  getNcbiGene(id: NcbiGeneId, o?: CallOptions): Promise<IpcResult<NcbiGenesParsed>> {
    return this.call('ApiGetNcbiGene', [id], o);
  }

  getNcbiGeneBySymbol(symbol: string, taxon: TaxonId, o?: CallOptions): Promise<IpcResult<NcbiGenesParsed>> {
    return this.call('ApiGetNcbiGeneBySymbol', [symbol, taxon], o);
  }

  getNcbiGeneByAccession(accession: string, o?: CallOptions): Promise<IpcResult<NcbiGenesParsed>> {
    return this.call('ApiGetNcbiGeneByAccession', [accession], o);
  }

  getNcbiOrthologs(
    id: NcbiGeneId,
    taxa: readonly TaxonId[],
    o?: CallOptions,
  ): Promise<IpcResult<OrthologCall[]>> {
    return this.call('ApiGetNcbiOrthologs', [id, taxa], o);
  }

  getNcbiTaxon(
    id: TaxonId,
    o?: CallOptions,
  ): Promise<IpcResult<{ taxon: TaxonInfo; lineageIds: TaxonId[]; rank?: string }>> {
    return this.call('ApiGetNcbiTaxon', [id], o);
  }

  async getTaxaLineages(
    ids: readonly TaxonId[],
    o?: CallOptions,
  ): Promise<IpcResult<Map<TaxonId, readonly TaxonId[]>>> {
    const r = await this.call<[TaxonId, TaxonId[]][]>('ApiGetTaxaLineages', [ids], o);
    return r.ok ? { ok: true, value: new Map(r.value) } : r;
  }

  getAlphaFold(acc: UniProtAccession, o?: CallOptions): Promise<IpcResult<StructureRecord | null>> {
    return this.call('ApiGetAlphaFold', [acc], o);
  }

  getAlphaFoldModels(acc: UniProtAccession, o?: CallOptions): Promise<IpcResult<StructureRecord[]>> {
    return this.call('ApiGetAlphaFoldModels', [acc], o);
  }

  getStructureFile(url: string, o?: CallOptions): Promise<IpcResult<FetchedPayload<string>>> {
    return this.call('ApiGetStructureFile', [url], o);
  }

  searchOrthoDb(
    acc: UniProtAccession,
    species?: TaxonId,
    o?: CallOptions,
  ): Promise<IpcResult<Sourced<OrthoDbGroupHit[]>>> {
    return this.call('ApiSearchOrthoDb', [acc, species ?? 0], o);
  }

  getOrthoDbGroup(group: OrthoDbGroupId, o?: CallOptions): Promise<IpcResult<Sourced<OrthoDbGroupInfo>>> {
    return this.call('ApiGetOrthoDbGroup', [group], o);
  }

  getOrthoDbOrthologs(
    group: OrthoDbGroupId,
    species: readonly TaxonId[],
    o?: CallOptions,
  ): Promise<IpcResult<OrthologCall[]>> {
    return this.call('ApiGetOrthoDbOrthologs', [group, species], o);
  }
}

/** The Go client behind a GeneApi-typed value (in the Go build every GeneApi is this class). */
export function goClient(api: unknown): GeneApi {
  if (!(api instanceof GeneApi)) throw new Error('The Go data client is not in use.');
  return api;
}
