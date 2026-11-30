// Package domain holds the app's records, like src/shared/domain.ts. Their JSON is exactly what the
// TypeScript types describe (same names, optional fields left out when absent), so the UI can use a
// record from Go as if TypeScript had built it.
package domain

import "github.com/reeper316099/GeneExplorer/goport/internal/ids"

// Source names a database.
type Source string

// The sources a fact can come from.
const (
	UniProt   Source = "UniProt"
	NCBI      Source = "NCBI"
	AlphaFold Source = "AlphaFold"
	OrthoDB   Source = "OrthoDB"
)

// Sourced is a value with where and when it came from.
type Sourced[T any] struct {
	Value     T      `json:"value"`
	Source    Source `json:"source"`
	RecordID  string `json:"recordId"`
	FetchedAt int64  `json:"fetchedAt"`
	URL       string `json:"url,omitempty"`
}

// TaxonInfo names a species (or other taxon).
type TaxonInfo struct {
	ID             ids.TaxonID `json:"id"`
	ScientificName string      `json:"scientificName"`
	CommonName     string      `json:"commonName,omitempty"`
}

// GenomicLocation is where a gene sits; begin <= end, 1-based inclusive.
type GenomicLocation struct {
	AssemblyAccession string  `json:"assemblyAccession"`
	AssemblyName      string  `json:"assemblyName"`
	SequenceAccession string  `json:"sequenceAccession"`
	SequenceName      string  `json:"sequenceName"`
	Begin             float64 `json:"begin"`
	End               float64 `json:"end"`
	Strand            string  `json:"strand"` // "plus" or "minus"
}

// GoAnnotation is one Gene Ontology term.
type GoAnnotation struct {
	GoID         string `json:"goId"`
	Name         string `json:"name"`
	Aspect       string `json:"aspect"` // molecular_function, biological_process or cellular_component
	EvidenceCode string `json:"evidenceCode"`
	Automatic    bool   `json:"automatic"`
}

// MapLocation is a cytogenetic or genetic map position.
type MapLocation struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// Nomenclature is the naming authority's ID for a gene.
type Nomenclature struct {
	Authority  string `json:"authority"`
	Identifier string `json:"identifier"`
}

// GeneData is one gene as NCBI Gene describes it.
type GeneData struct {
	GeneID              ids.NcbiGeneID         `json:"geneId"`
	Symbol              string                 `json:"symbol"`
	Description         string                 `json:"description"`
	Taxon               TaxonInfo              `json:"taxon"`
	Type                string                 `json:"type"`
	Chromosomes         []string               `json:"chromosomes"`
	Locations           []GenomicLocation      `json:"locations"`
	Synonyms            []string               `json:"synonyms"`
	AlternateNames      []string               `json:"alternateNames"`
	MapLocations        []MapLocation          `json:"mapLocations"`
	AnnotationName      string                 `json:"annotationName,omitempty"`
	AnnotationDate      string                 `json:"annotationDate,omitempty"`
	Nomenclature        *Nomenclature          `json:"nomenclature,omitempty"`
	SwissProtAccessions []ids.UniProtAccession `json:"swissProtAccessions"`
	EnsemblGeneIDs      []ids.EnsemblGeneID    `json:"ensemblGeneIds"`
	Summary             string                 `json:"summary,omitempty"`
	Go                  []GoAnnotation         `json:"go"`
}

// GeneRecord is a gene with its provenance.
type GeneRecord = Sourced[GeneData]

// ProteinFeature is an annotated range of the canonical sequence (1-based inclusive).
type ProteinFeature struct {
	Type        string  `json:"type"`
	Description string  `json:"description"`
	Start       float64 `json:"start"`
	End         float64 `json:"end"`
}

// IsoformInfo is one isoform UniProt lists.
type IsoformInfo struct {
	ID     ids.UniProtIsoformID `json:"id"`
	Name   string               `json:"name"`
	Status string               `json:"status"` // displayed, described, external, not_described
}

// CrossRef is a link to another database.
type CrossRef struct {
	Database string `json:"database"`
	ID       string `json:"id"`
}

// GeneNames are UniProt's gene names for an entry.
type GeneNames struct {
	Primary  string   `json:"primary,omitempty"`
	Synonyms []string `json:"synonyms"`
}

// ProteinData is one active UniProtKB entry.
type ProteinData struct {
	Accession            ids.UniProtAccession `json:"accession"`
	EntryName            string               `json:"entryName"`
	Reviewed             bool                 `json:"reviewed"`
	ProteinExistence     string               `json:"proteinExistence"`
	AnnotationScore      float64              `json:"annotationScore"`
	ProteinName          *string              `json:"proteinName"`
	GeneNames            GeneNames            `json:"geneNames"`
	Taxon                TaxonInfo            `json:"taxon"`
	Lineage              []string             `json:"lineage"`
	Sequence             string               `json:"sequence"`
	SequenceLength       float64              `json:"sequenceLength"`
	SequenceVersion      float64              `json:"sequenceVersion"`
	EntryVersion         float64              `json:"entryVersion"`
	LastAnnotationUpdate string               `json:"lastAnnotationUpdate"`
	FunctionText         string               `json:"functionText,omitempty"`
	SubcellularLocations []string             `json:"subcellularLocations"`
	Features             []ProteinFeature     `json:"features"`
	Isoforms             []IsoformInfo        `json:"isoforms"`
	Xrefs                []CrossRef           `json:"xrefs"`
	NcbiGeneIDs          []ids.NcbiGeneID     `json:"ncbiGeneIds"`
	Go                   []GoAnnotation       `json:"go"`
}

// ProteinRecord is a protein with its provenance.
type ProteinRecord = Sourced[ProteinData]

// InactiveEntry is an obsolete UniProt accession and what replaced it.
type InactiveEntry struct {
	Accession  ids.UniProtAccession   `json:"accession"`
	Reason     string                 `json:"reason"` // DELETED, MERGED, DEMERGED or UNKNOWN
	Detail     string                 `json:"detail,omitempty"`
	ReplacedBy []ids.UniProtAccession `json:"replacedBy"`
}

// Fractions are the shares of an AlphaFold model in each pLDDT band.
type Fractions struct {
	VeryLow   float64 `json:"veryLow"`
	Low       float64 `json:"low"`
	Confident float64 `json:"confident"`
	VeryHigh  float64 `json:"veryHigh"`
}

// Range is a 1-based inclusive residue range.
type Range struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// StructureData is one AlphaFold model.
type StructureData struct {
	EntryID          string               `json:"entryId"`
	UniprotAccession ids.UniProtAccession `json:"uniprotAccession"`
	ModelVersion     float64              `json:"modelVersion"`
	CreatedDate      string               `json:"createdDate"`
	MeanPlddt        float64              `json:"meanPlddt"`
	Fractions        Fractions            `json:"fractions"`
	Sequence         string               `json:"sequence"`
	PdbURL           string               `json:"pdbUrl"`
	CifURL           string               `json:"cifUrl"`
	PaeImageURL      string               `json:"paeImageUrl,omitempty"`
	Fragment         *Range               `json:"fragment,omitempty"`
	Tool             string               `json:"tool"`
}

// StructureRecord is a model with its provenance.
type StructureRecord = Sourced[StructureData]

// OrthologData is one ortholog call: an inference, which keeps its method and source.
type OrthologData struct {
	GeneID           ids.NcbiGeneID       `json:"geneId,omitempty"`
	Symbol           string               `json:"symbol"`
	Description      string               `json:"description"`
	Taxon            TaxonInfo            `json:"taxon"`
	Method           string               `json:"method"`
	GroupID          ids.OrthoDBGroupID   `json:"groupId,omitempty"`
	ProteinLength    *float64             `json:"proteinLength,omitempty"`
	UniprotAccession ids.UniProtAccession `json:"uniprotAccession,omitempty"`
}

// OrthologCall is an ortholog call with its provenance.
type OrthologCall = Sourced[OrthologData]

// TaxonCandidate is one species-search result.
type TaxonCandidate struct {
	ID                   ids.TaxonID `json:"id"`
	ScientificName       string      `json:"scientificName"`
	CommonName           string      `json:"commonName,omitempty"`
	Rank                 string      `json:"rank,omitempty"`
	ReviewedProteinCount *float64    `json:"reviewedProteinCount,omitempty"`
}

// Exon is one exon, begin <= end whatever the strand.
type Exon struct {
	Order float64 `json:"order"`
	Begin float64 `json:"begin"`
	End   float64 `json:"end"`
}

// Span is a begin/end pair (the coding region of a transcript).
type Span struct {
	Begin float64 `json:"begin"`
	End   float64 `json:"end"`
}

// TranscriptProtein is the protein a transcript codes for.
type TranscriptProtein struct {
	Accession string   `json:"accession"`
	Name      string   `json:"name"`
	Length    *float64 `json:"length,omitempty"`
}

// Transcript is one RNA (or, for bacteria and organelles, only its protein).
type Transcript struct {
	Accession         string             `json:"accession"`
	Name              string             `json:"name"`
	ProteinOnly       bool               `json:"proteinOnly"`
	Protein           *TranscriptProtein `json:"protein,omitempty"`
	Type              string             `json:"type"`
	Length            *float64           `json:"length,omitempty"`
	SelectCategory    string             `json:"selectCategory,omitempty"`
	CDS               *Span              `json:"cds,omitempty"`
	SequenceAccession string             `json:"sequenceAccession"`
	Strand            string             `json:"strand"`
	Exons             []Exon             `json:"exons"`
}

// Transcripts are a gene's transcripts.
type Transcripts struct {
	GeneID      ids.NcbiGeneID `json:"geneId"`
	Transcripts []Transcript   `json:"transcripts"`
}

// TranscriptSet is a gene's transcripts with provenance.
type TranscriptSet = Sourced[Transcripts]

// SequenceInfo is the length and kind of one chromosome, organelle genome or plasmid.
type SequenceInfo struct {
	Accession    string  `json:"accession"`
	Name         string  `json:"name"`
	Length       float64 `json:"length"`
	MoleculeType string  `json:"moleculeType"`
}
