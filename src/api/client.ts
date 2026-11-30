// The data client. Every request is built, sent, checked and parsed in Go (goport/internal/api and core); this class
// only passes arguments to the Go data methods and hands back the finished records, typed.
import type {
  NcbiGenesParsed,
  NcbiTaxon,
  OrthoDbGroupHit,
  OrthoDbGroupInfo,
  UniProtParsed,
  UniProtSearchHit,
} from './types';
import type {
  OrthologCall,
  SequenceInfo,
  StructureRecord,
  TaxonCandidate,
  TranscriptSet,
} from '../shared/domain';
import type { EnsemblGeneId, NcbiGeneId, OrthoDbGroupId, TaxonId, UniProtAccession } from '../shared/ids';
import type { FetchedPayload, GoDataMethod, GoDataResult, IpcResult, Sourced } from '../shared/types';

/** How the client reaches Go: one data method under a request ID, so it is tracked and cancellable. */
export interface Transport {
  goData(requestId: string, method: GoDataMethod, args: readonly unknown[]): Promise<GoDataResult>;
}

export interface CallOptions {
  /** Request ID used for cancellation through the bridge; one is generated when omitted. */
  requestId?: string;
}

export class GeneApi {
  private counter = 0;

  /** Creates a client over a transport that reaches Go; `prefix` keeps request IDs unique. */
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

  /** Looks up one UniProtKB entry (active, or inactive with replacements). */
  getUniProt(acc: UniProtAccession, o?: CallOptions): Promise<IpcResult<UniProtParsed>> {
    return this.call('ApiGetUniProt', [acc], o);
  }

  /** Free-text UniProt search (gene or protein name), optionally within one species. */
  searchUniProtText(
    text: string,
    taxon?: TaxonId,
    o?: CallOptions,
  ): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtText', [text, taxon ?? 0], o);
  }

  /** Searches UniProt for an exact gene symbol in any species (reviewed entries first). */
  searchUniProtSymbolAny(symbol: string, o?: CallOptions): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtSymbolAny', [symbol], o);
  }

  /** Finds UniProt entries that cross-reference an NCBI Gene ID. */
  searchUniProtGeneId(id: NcbiGeneId, o?: CallOptions): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtGeneId', [id], o);
  }

  /** Finds UniProt entries that cross-reference an Ensembl gene ID. */
  searchUniProtEnsembl(id: EnsemblGeneId, o?: CallOptions): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtEnsembl', [id], o);
  }

  /** Transcripts and exon coordinates of a gene (NCBI product report). */
  getTranscripts(id: NcbiGeneId, o?: CallOptions): Promise<IpcResult<TranscriptSet>> {
    return this.call('ApiGetTranscripts', [id], o);
  }

  /** Length and type of one genomic sequence; null when NCBI does not list it. */
  getSequenceInfo(
    assembly: string,
    chromosome: string | null,
    accession: string,
    o?: CallOptions,
  ): Promise<IpcResult<SequenceInfo | null>> {
    return this.call('ApiGetSequenceInfo', [assembly, chromosome ?? '', accession], o);
  }

  /** Downloads the FASTA of one UniProt isoform. */
  getIsoformFasta(isoform: string, o?: CallOptions): Promise<IpcResult<FetchedPayload<string>>> {
    return this.call('ApiGetIsoformFasta', [isoform], o);
  }

  /** Searches UniProt by exact gene symbol within one species. */
  searchUniProtSymbol(
    symbol: string,
    taxon: TaxonId,
    o?: CallOptions,
  ): Promise<IpcResult<Sourced<UniProtSearchHit[]>>> {
    return this.call('ApiSearchUniProtSymbol', [symbol, taxon], o);
  }

  /** Species autocomplete (NCBI taxon_suggest). */
  searchTaxa(text: string, o?: CallOptions): Promise<IpcResult<Sourced<TaxonCandidate[]>>> {
    return this.call('ApiSearchTaxa', [text], o);
  }

  /** Species search through UniProt taxonomy. */
  searchTaxaUniProt(text: string, o?: CallOptions): Promise<IpcResult<Sourced<TaxonCandidate[]>>> {
    return this.call('ApiSearchTaxaUniProt', [text], o);
  }

  /** Looks up an NCBI gene by Gene ID. */
  getNcbiGene(id: NcbiGeneId, o?: CallOptions): Promise<IpcResult<NcbiGenesParsed>> {
    return this.call('ApiGetNcbiGene', [id], o);
  }

  /** Looks up NCBI genes by symbol in one species (alias matches included). */
  getNcbiGeneBySymbol(symbol: string, taxon: TaxonId, o?: CallOptions): Promise<IpcResult<NcbiGenesParsed>> {
    return this.call('ApiGetNcbiGeneBySymbol', [symbol, taxon], o);
  }

  /** Looks up NCBI genes by RefSeq accession. */
  getNcbiGeneByAccession(accession: string, o?: CallOptions): Promise<IpcResult<NcbiGenesParsed>> {
    return this.call('ApiGetNcbiGeneByAccession', [accession], o);
  }

  /** NCBI ortholog calls for a gene, limited to the given species when any are given. */
  getNcbiOrthologs(
    id: NcbiGeneId,
    taxa: readonly TaxonId[],
    o?: CallOptions,
  ): Promise<IpcResult<OrthologCall[]>> {
    return this.call('ApiGetNcbiOrthologs', [id, taxa], o);
  }

  /** An NCBI taxonomy node with its lineage IDs. */
  getNcbiTaxon(id: TaxonId, o?: CallOptions): Promise<IpcResult<NcbiTaxon>> {
    return this.call('ApiGetNcbiTaxon', [id], o);
  }

  /** Lineages of many species (100 per request, in Go), as a map in the order NCBI answered. */
  async getTaxaLineages(
    ids: readonly TaxonId[],
    o?: CallOptions,
  ): Promise<IpcResult<Map<TaxonId, readonly TaxonId[]>>> {
    const r = await this.call<[TaxonId, TaxonId[]][]>('ApiGetTaxaLineages', [ids], o);
    return r.ok ? { ok: true, value: new Map(r.value) } : r;
  }

  /** The first AlphaFold model of an accession, or null when there is none. */
  getAlphaFold(acc: UniProtAccession, o?: CallOptions): Promise<IpcResult<StructureRecord | null>> {
    return this.call('ApiGetAlphaFold', [acc], o);
  }

  /** Every AlphaFold model (fragment) of an accession; empty when there is none. */
  getAlphaFoldModels(acc: UniProtAccession, o?: CallOptions): Promise<IpcResult<StructureRecord[]>> {
    return this.call('ApiGetAlphaFoldModels', [acc], o);
  }

  /** Downloads an AlphaFold structure file; the URL must come from a structure record. */
  getStructureFile(url: string, o?: CallOptions): Promise<IpcResult<FetchedPayload<string>>> {
    return this.call('ApiGetStructureFile', [url], o);
  }

  /** OrthoDB groups that contain a UniProt accession. */
  searchOrthoDb(
    acc: UniProtAccession,
    species?: TaxonId,
    o?: CallOptions,
  ): Promise<IpcResult<Sourced<OrthoDbGroupHit[]>>> {
    return this.call('ApiSearchOrthoDb', [acc, species ?? 0], o);
  }

  /** Details of one OrthoDB group. */
  getOrthoDbGroup(group: OrthoDbGroupId, o?: CallOptions): Promise<IpcResult<Sourced<OrthoDbGroupInfo>>> {
    return this.call('ApiGetOrthoDbGroup', [group], o);
  }

  /** Members of an OrthoDB group, limited to the given species when any are given. */
  getOrthoDbOrthologs(
    group: OrthoDbGroupId,
    species: readonly TaxonId[],
    o?: CallOptions,
  ): Promise<IpcResult<OrthologCall[]>> {
    return this.call('ApiGetOrthoDbOrthologs', [group, species], o);
  }
}
