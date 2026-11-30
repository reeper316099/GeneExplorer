// Types of the records the Go data layer returns (goport/internal/api). Requests, response checks and parsing all run in
// Go; these types describe the JSON the UI receives.
import type { GeneRecord, InactiveEntry, ProteinRecord, TaxonInfo } from '../shared/domain';
import type { OrthoDbGroupId, TaxonId, UniProtAccession } from '../shared/ids';
import type { Sourced } from '../shared/types';

export type UniProtParsed =
  { kind: 'active'; record: ProteinRecord } | { kind: 'inactive'; inactive: Sourced<InactiveEntry> };

export interface UniProtSearchHit {
  accession: UniProtAccession;
  reviewed: boolean;
  entryName?: string;
  taxonId?: TaxonId;
  primaryGeneName?: string;
  proteinName?: string;
  organismName?: string;
  commonName?: string;
  length?: number;
}

export interface NcbiGenesParsed {
  genes: GeneRecord[];
  /** Messages NCBI attached (e.g. ABOVE_SPECIES_TAXON); shown to the user, never hidden. */
  warnings: string[];
}

export interface OrthoDbGroupHit {
  id: OrthoDbGroupId;
  name: string;
  levelName: string;
  geneCount?: number;
  speciesCount?: number;
}

export interface OrthoDbGroupInfo {
  id: OrthoDbGroupId;
  name: string;
  levelName: string;
  geneCount?: number;
  speciesCount?: number;
  /** Species in which the group has at least one member. */
  presentIn?: number;
  ecNumbers: { id: string; description: string }[];
  interpro: { id: string; description: string }[];
}

/** One NCBI taxonomy node with its lineage (ancestor IDs). */
export interface NcbiTaxon {
  taxon: TaxonInfo;
  lineageIds: TaxonId[];
  rank?: string;
}
