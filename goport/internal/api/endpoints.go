package api

import (
	"strings"

	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
)

// The service roots, as in src/api/endpoints.ts.
const (
	UniProtRoot   = "https://rest.uniprot.org"
	NCBIRoot      = "https://api.ncbi.nlm.nih.gov/datasets/v2"
	AlphaFoldRoot = "https://alphafold.ebi.ac.uk"
	OrthoDBRoot   = "https://data.orthodb.org/v12"
)

// UniProtEntryFields are the fields asked for on a gene page (keeps big entries near 100 KB).
const UniProtEntryFields = "accession,id,gene_names,gene_primary,protein_name,organism_name,organism_id,reviewed,annotation_score,length,sequence,cc_function,ft_domain,ft_region,go,xref_geneid,xref_refseq,xref_ensembl,xref_orthodb,xref_pdb,xref_alphafolddb,cc_subcellular_location,protein_existence,ft_repeat,ft_transmem,ft_signal,ft_zn_fing,ft_motif,ft_coiled,ft_topo_dom,ft_propep,ft_transit,ft_dna_bind,cc_alternative_products,lineage,sequence_version,version,date_modified"

// searchFields are the fields of the broader UniProt searches.
const searchFields = "accession,id,gene_primary,protein_name,organism_name,reviewed,organism_id,length"

// symbolValue keeps only characters valid in a gene symbol, so nothing typed adds query operators.
func symbolValue(v string) string {
	var b strings.Builder
	for _, r := range v {
		if r < 128 && (r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// textValue keeps letters, digits, spaces, hyphens, dots and apostrophes of a free-text search.
func textValue(v string) string {
	var b strings.Builder
	for _, r := range v {
		if jsnum.IsLetterOrNumber(r) || r == ' ' || r == '\'' || r == '.' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return jsnum.Trim(jsnum.CollapseSpace(b.String()))
}

// enc is encodeURIComponent.
func enc(s string) string { return jsnum.EncodeURIComponent(s) }

// joinTaxa joins taxon IDs with a separator.
func joinTaxa(taxa []ids.TaxonID, sep, prefix string) string {
	parts := make([]string, len(taxa))
	for i, t := range taxa {
		parts[i] = prefix + t.String()
	}
	return strings.Join(parts, sep)
}

// URLUniProtEntry is one UniProtKB entry with the gene-page fields.
func URLUniProtEntry(acc ids.UniProtAccession) string {
	return UniProtRoot + "/uniprotkb/" + string(acc) + ".json?fields=" + UniProtEntryFields
}

// URLUniProtSearchSymbol searches an exact gene symbol within one taxon.
func URLUniProtSearchSymbol(symbol string, taxon ids.TaxonID) string {
	return UniProtRoot + "/uniprotkb/search?query=" + enc("gene_exact:"+symbolValue(symbol)+" AND organism_id:"+taxon.String()) + "&fields=accession,id,gene_primary,reviewed,organism_id&size=10"
}

// URLUniProtTaxonomySearch searches UniProt taxonomy.
func URLUniProtTaxonomySearch(text string) string {
	return UniProtRoot + "/taxonomy/search?query=" + enc(textValue(text)) + "&size=10"
}

// URLNcbiGeneByID looks up an NCBI gene.
func URLNcbiGeneByID(id ids.NcbiGeneID) string { return NCBIRoot + "/gene/id/" + string(id) }

// URLNcbiGeneBySymbol looks up genes by symbol in one taxon.
func URLNcbiGeneBySymbol(symbol string, taxon ids.TaxonID) string {
	return NCBIRoot + "/gene/symbol/" + enc(symbol) + "/taxon/" + taxon.String()
}

// URLNcbiProductReport is a gene's transcripts and exons.
func URLNcbiProductReport(id ids.NcbiGeneID) string {
	return NCBIRoot + "/gene/id/" + string(id) + "/product_report"
}

// URLNcbiSequenceReport is an assembly's sequence list; chromosome narrows it ("" for all).
func URLNcbiSequenceReport(assembly, chromosome string) string {
	u := NCBIRoot + "/genome/accession/" + enc(assembly) + "/sequence_reports"
	if chromosome != "" {
		u += "?chromosomes=" + enc(chromosome)
	}
	return u
}

// URLUniProtSearchGeneID finds UniProt entries that cross-reference an NCBI Gene ID.
func URLUniProtSearchGeneID(id ids.NcbiGeneID) string {
	return UniProtRoot + "/uniprotkb/search?query=" + enc("xref:geneid-"+string(id)) + "&fields=" + searchFields + "&size=10"
}

// URLUniProtSearchText is a free-text search, optionally in one taxon (0 = any).
func URLUniProtSearchText(text string, taxon ids.TaxonID) string {
	q := textValue(text)
	if taxon != 0 {
		q += " AND organism_id:" + taxon.String()
	}
	return UniProtRoot + "/uniprotkb/search?query=" + enc(q) + "&fields=" + searchFields + "&size=15"
}

// URLUniProtSearchSymbolAny searches an exact gene symbol in any species.
func URLUniProtSearchSymbolAny(symbol string) string {
	return UniProtRoot + "/uniprotkb/search?query=" + enc("gene_exact:"+symbolValue(symbol)) + "&fields=" + searchFields + "&size=25"
}

// URLUniProtSearchEnsembl finds UniProt entries that cross-reference an Ensembl gene.
func URLUniProtSearchEnsembl(id ids.EnsemblGeneID) string {
	return UniProtRoot + "/uniprotkb/search?query=" + enc("xref:ensembl-"+string(id)) + "&fields=" + searchFields + "&size=15"
}

// URLUniProtIsoformFasta is one isoform's FASTA.
func URLUniProtIsoformFasta(isoform string) string {
	return UniProtRoot + "/uniprotkb/" + enc(isoform) + ".fasta"
}

// URLNcbiGeneByAccession looks up genes by RefSeq accession.
func URLNcbiGeneByAccession(accession string) string {
	return NCBIRoot + "/gene/accession/" + enc(accession)
}

// URLNcbiOrthologs is a gene's orthologs, limited to taxa when any are given.
func URLNcbiOrthologs(id ids.NcbiGeneID, taxa []ids.TaxonID) string {
	u := NCBIRoot + "/gene/id/" + string(id) + "/orthologs"
	if len(taxa) > 0 {
		u += "?" + joinTaxa(taxa, "&", "taxon_filter=")
	}
	return u
}

// URLNcbiTaxon is one taxonomy node.
func URLNcbiTaxon(id ids.TaxonID) string { return NCBIRoot + "/taxonomy/taxon/" + id.String() }

// URLNcbiTaxa is several taxonomy nodes in one request.
func URLNcbiTaxa(taxa []ids.TaxonID) string {
	return NCBIRoot + "/taxonomy/taxon/" + joinTaxa(taxa, ",", "")
}

// URLNcbiTaxonSuggest is species autocomplete.
func URLNcbiTaxonSuggest(text string) string {
	return NCBIRoot + "/taxonomy/taxon_suggest/" + enc(text)
}

// URLAlphaFoldPrediction lists the AlphaFold models of an accession.
func URLAlphaFoldPrediction(acc ids.UniProtAccession) string {
	return AlphaFoldRoot + "/api/prediction/" + string(acc)
}

// URLOrthoDBSearch searches OrthoDB groups for an accession, optionally within one species (0 = any).
func URLOrthoDBSearch(acc ids.UniProtAccession, species ids.TaxonID) string {
	u := OrthoDBRoot + "/search?query=" + string(acc) + "&limit=30"
	if species != 0 {
		u += "&species=" + species.String()
	}
	return u
}

// URLOrthoDBGroup is one group's details.
func URLOrthoDBGroup(group ids.OrthoDBGroupID) string {
	return OrthoDBRoot + "/group?id=" + string(group)
}

// URLOrthoDBOrthologs is a group's members, limited to species when any are given.
func URLOrthoDBOrthologs(group ids.OrthoDBGroupID, species []ids.TaxonID) string {
	u := OrthoDBRoot + "/orthologs?id=" + string(group)
	if len(species) > 0 {
		u += "&species=" + joinTaxa(species, ",", "")
	}
	return u
}
