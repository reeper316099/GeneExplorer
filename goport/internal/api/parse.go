// Package api is the typed data layer, the Go version of src/api: URL builders for every request,
// response checks, and parsers that turn checked responses into domain records. Parsers are pure (the
// caller passes the fetch metadata), so they are tested with recorded real responses.
package api

import (
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// Meta is the fetch metadata a parser stamps on records.
type Meta = netclient.Meta

// bad builds a bad_response error.
func bad(message string) *netclient.AppError {
	return &netclient.AppError{Kind: netclient.BadResponse, Message: message}
}

// sourced wraps a value with its source, record ID, fetch time and URL.
func sourced[T any](v T, src domain.Source, recordID string, m Meta) domain.Sourced[T] {
	return domain.Sourced[T]{Value: v, Source: src, RecordID: recordID, FetchedAt: m.FetchedAt, URL: m.URL}
}

// isAutomatic is true for evidence that was inferred electronically, not reviewed by a curator.
func isAutomatic(code string) bool { return jsnum.Upper(code) == "IEA" }

// orEmpty turns a nil slice into an empty one, so it encodes as [] like TypeScript's arrays.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// ---------------------------------------------------------------- UniProt

// UniProtParsed is an active entry or an inactive (obsolete) one; JSON {kind, record|inactive}.
type UniProtParsed struct {
	Kind     string                                `json:"kind"` // "active" or "inactive"
	Record   *domain.ProteinRecord                 `json:"record,omitempty"`
	Inactive *domain.Sourced[domain.InactiveEntry] `json:"inactive,omitempty"`
}

// isoformStatus maps UniProt's isoform status to the app's.
var isoformStatus = map[string]string{
	"Displayed": "displayed", "Described": "described", "External": "external", "Not described": "not_described",
}

// goAspect maps UniProt's GoTerm prefix (F:, P:, C:) to a GO aspect.
func goAspect(term string) string {
	switch {
	case strings.HasPrefix(term, "F:"):
		return "molecular_function"
	case strings.HasPrefix(term, "P:"):
		return "biological_process"
	case strings.HasPrefix(term, "C:"):
		return "cellular_component"
	}
	return ""
}

// sliceFrom is JavaScript's s.slice(n) on UTF-16 units, for the ASCII prefixes it is used with.
func sliceFrom(s string, n int) string {
	if n >= len(s) {
		return ""
	}
	return s[n:]
}

// ParseUniProtEntry parses a UniProtKB entry, active or inactive. The entry is read as an active one
// first (nearly all are); only when its entryType says "Inactive" is it read again with that schema.
func ParseUniProtEntry(raw []byte, m Meta) (UniProtParsed, error) {
	e, activeErr := validate[uniprotActive](raw, "UniProt")
	if e.EntryType.set && e.EntryType.issue == nil && e.EntryType.V == "Inactive" {
		v, err := validate[uniprotInactive](raw, "UniProt")
		if err != nil {
			return UniProtParsed{}, err
		}
		acc, ok := ids.ParseUniProtAccession(v.PrimaryAccession.V)
		if !ok {
			return UniProtParsed{}, bad("UniProt returned an accession in an unknown format.")
		}
		r := v.InactiveReason.V
		reason := r.InactiveReasonType.V
		if reason != "DELETED" && reason != "MERGED" && reason != "DEMERGED" {
			reason = "UNKNOWN"
		}
		entry := domain.InactiveEntry{Accession: acc, Reason: reason, Detail: r.DeletedReason.V, ReplacedBy: []ids.UniProtAccession{}}
		for _, x := range r.MergeDemergeTo.V {
			if a, ok := ids.ParseUniProtAccession(x); ok {
				entry.ReplacedBy = append(entry.ReplacedBy, a)
			}
		}
		s := sourced(entry, domain.UniProt, string(acc), m)
		return UniProtParsed{Kind: "inactive", Inactive: &s}, nil
	}
	if activeErr != nil {
		return UniProtParsed{}, activeErr
	}
	acc, ok := ids.ParseUniProtAccession(e.PrimaryAccession.V)
	if !ok {
		return UniProtParsed{}, bad("UniProt returned an accession in an unknown format.")
	}
	if float64(jsnum.Len(e.Sequence.V.Value.V)) != e.Sequence.V.Length.V {
		return UniProtParsed{}, bad("UniProt sequence length does not match its stated length.")
	}
	taxID, ok := ids.TaxonFromNumber(e.Organism.V.TaxonID.V)
	if !ok {
		return UniProtParsed{}, bad("UniProt returned an invalid taxon ID.")
	}

	desc := e.ProteinDescription.V
	var proteinName *string
	switch {
	case desc.RecommendedName.Set:
		proteinName = &desc.RecommendedName.V.FullName.V.Value.V
	case desc.SubmissionNames.Set && len(desc.SubmissionNames.V) > 0:
		proteinName = &desc.SubmissionNames.V[0].FullName.V.Value.V
	case desc.AlternativeNames.Set && len(desc.AlternativeNames.V) > 0:
		proteinName = &desc.AlternativeNames.V[0].FullName.V.Value.V
	}
	names := domain.GeneNames{Synonyms: []string{}}
	if len(e.Genes.V) > 0 && e.Genes.V[0].GeneName.Set {
		names.Primary = e.Genes.V[0].GeneName.V.Value.V
	}
	for _, g := range e.Genes.V {
		for _, s := range g.Synonyms.V {
			names.Synonyms = append(names.Synonyms, s.Value.V)
		}
	}

	features := []domain.ProteinFeature{}
	for _, f := range e.Features.V {
		start, end := f.Location.V.Start.V.Value, f.Location.V.End.V.Value
		if start.Set && end.Set {
			features = append(features, domain.ProteinFeature{Type: f.Type.V, Description: f.Description.V, Start: start.V, End: end.V})
		}
	}

	isoforms := []domain.IsoformInfo{}
	for _, c := range e.Comments.V {
		if c.CommentType.V != "ALTERNATIVE PRODUCTS" {
			continue
		}
		for _, iso := range c.Isoforms.V {
			first := ""
			if len(iso.IsoformIDs.V) > 0 {
				first = iso.IsoformIDs.V[0]
			}
			id, _, okID := ids.ParseUniProtIsoformID(first)
			status, okStatus := isoformStatus[iso.IsoformSequenceStatus.V]
			if okID && okStatus {
				isoforms = append(isoforms, domain.IsoformInfo{ID: id, Name: iso.Name.V.Value.V, Status: status})
			}
		}
		break // the first ALTERNATIVE PRODUCTS comment, as Array.find
	}

	xrefs := []domain.CrossRef{}
	geneIDs := []ids.NcbiGeneID{}
	goTerms := []domain.GoAnnotation{}
	for _, x := range e.UniProtKBCrossReferences.V {
		xrefs = append(xrefs, domain.CrossRef{Database: x.Database.V, ID: x.ID.V})
		switch x.Database.V {
		case "GeneID":
			if id, ok := ids.ParseNcbiGeneID(x.ID.V); ok {
				geneIDs = append(geneIDs, id)
			}
		case "GO":
			term, ev := "", ""
			termFound, evFound := false, false
			for _, p := range x.Properties.V {
				if !termFound && p.Key.V == "GoTerm" {
					term, termFound = p.Value.V, true
				}
				if !evFound && p.Key.V == "GoEvidenceType" {
					ev, evFound = p.Value.V, true
				}
			}
			ev = strings.SplitN(ev, ":", 2)[0]
			if aspect := goAspect(term); aspect != "" {
				goTerms = append(goTerms, domain.GoAnnotation{GoID: x.ID.V, Name: sliceFrom(term, 2), Aspect: aspect, EvidenceCode: ev, Automatic: isAutomatic(ev)})
			}
		}
	}

	locations := []string{}
	seen := map[string]bool{}
	functionText := ""
	functionFound := false
	for _, c := range e.Comments.V {
		if c.CommentType.V == "SUBCELLULAR LOCATION" {
			for _, l := range c.SubcellularLocations.V {
				if l.Location.Set && !seen[l.Location.V.Value.V] {
					seen[l.Location.V.Value.V] = true
					locations = append(locations, l.Location.V.Value.V)
				}
			}
		}
		if !functionFound && c.CommentType.V == "FUNCTION" {
			functionFound = true
			if len(c.Texts.V) > 0 {
				functionText = c.Texts.V[0].Value.V
			}
		}
	}

	org := e.Organism.V
	p := domain.ProteinData{
		Accession:            acc,
		EntryName:            e.UniProtkbID.V,
		Reviewed:             strings.HasPrefix(e.EntryType.V, "UniProtKB reviewed"),
		ProteinExistence:     e.ProteinExistence.V,
		AnnotationScore:      e.AnnotationScore.V,
		ProteinName:          proteinName,
		GeneNames:            names,
		Taxon:                domain.TaxonInfo{ID: taxID, ScientificName: org.ScientificName.V, CommonName: org.CommonName.V},
		Lineage:              orEmpty(org.Lineage.V),
		Sequence:             e.Sequence.V.Value.V,
		SequenceLength:       e.Sequence.V.Length.V,
		SequenceVersion:      e.EntryAudit.V.SequenceVersion.V,
		EntryVersion:         e.EntryAudit.V.EntryVersion.V,
		LastAnnotationUpdate: e.EntryAudit.V.LastAnnotationUpdateDate.V,
		FunctionText:         functionText,
		SubcellularLocations: locations,
		Features:             features,
		Isoforms:             isoforms,
		Xrefs:                xrefs,
		NcbiGeneIDs:          geneIDs,
		Go:                   goTerms,
	}
	rec := sourced(p, domain.UniProt, string(acc), m)
	return UniProtParsed{Kind: "active", Record: &rec}, nil
}

// UniProtSearchHit is one UniProt search result.
type UniProtSearchHit struct {
	Accession       ids.UniProtAccession `json:"accession"`
	Reviewed        bool                 `json:"reviewed"`
	EntryName       string               `json:"entryName,omitempty"`
	TaxonID         ids.TaxonID          `json:"taxonId,omitempty"`
	PrimaryGeneName string               `json:"primaryGeneName,omitempty"`
	ProteinName     string               `json:"proteinName,omitempty"`
	OrganismName    string               `json:"organismName,omitempty"`
	CommonName      string               `json:"commonName,omitempty"`
	Length          *float64             `json:"length,omitempty"`
}

// ParseUniProtSearch parses a UniProt search result list (UniProt's order: reviewed first).
func ParseUniProtSearch(raw []byte, m Meta) (domain.Sourced[[]UniProtSearchHit], error) {
	v, err := validate[uniprotSearch](raw, "UniProt search")
	if err != nil {
		return domain.Sourced[[]UniProtSearchHit]{}, err
	}
	hits := []UniProtSearchHit{}
	for _, r := range v.Results.V {
		acc, ok := ids.ParseUniProtAccession(r.PrimaryAccession.V)
		if !ok {
			continue
		}
		h := UniProtSearchHit{Accession: acc, Reviewed: strings.HasPrefix(r.EntryType.V, "UniProtKB reviewed"), EntryName: r.UniProtkbID.V}
		if r.Organism.Set {
			if t, ok := ids.TaxonFromNumber(r.Organism.V.TaxonID.V); ok {
				h.TaxonID = t
			}
			h.OrganismName = r.Organism.V.ScientificName.V
			h.CommonName = r.Organism.V.CommonName.V
		}
		if len(r.Genes.V) > 0 && r.Genes.V[0].GeneName.Set {
			h.PrimaryGeneName = r.Genes.V[0].GeneName.V.Value.V
		}
		pd := r.ProteinDescription.V
		if pd.RecommendedName.Set {
			h.ProteinName = pd.RecommendedName.V.FullName.V.Value.V
		} else if len(pd.SubmissionNames.V) > 0 {
			h.ProteinName = pd.SubmissionNames.V[0].FullName.V.Value.V
		}
		if r.Sequence.Set {
			l := r.Sequence.V.Length.V
			h.Length = &l
		}
		hits = append(hits, h)
	}
	return sourced(hits, domain.UniProt, "search", m), nil
}

// ParseUniProtTaxonomy parses UniProt taxonomy search results, most reviewed proteins first.
func ParseUniProtTaxonomy(raw []byte, m Meta) (domain.Sourced[[]domain.TaxonCandidate], error) {
	v, err := validate[uniprotTaxonomySearch](raw, "UniProt taxonomy")
	if err != nil {
		return domain.Sourced[[]domain.TaxonCandidate]{}, err
	}
	out := []domain.TaxonCandidate{}
	for _, r := range v.Results.V {
		id, ok := ids.TaxonFromNumber(r.TaxonID.V)
		// Hidden taxa (metagenomes and the like) are not species a user means.
		if !ok || (r.Active.Set && !r.Active.V) || (r.Hidden.Set && r.Hidden.V) {
			continue
		}
		c := domain.TaxonCandidate{ID: id, ScientificName: r.ScientificName.V, CommonName: r.CommonName.V, Rank: r.Rank.V}
		if r.Statistics.Set && r.Statistics.V.ReviewedProteinCount.Set {
			n := r.Statistics.V.ReviewedProteinCount.V
			c.ReviewedProteinCount = &n
		}
		out = append(out, c)
	}
	count := func(c domain.TaxonCandidate) float64 {
		if c.ReviewedProteinCount == nil {
			return 0
		}
		return *c.ReviewedProteinCount
	}
	sort.SliceStable(out, func(i, j int) bool { return count(out[i]) > count(out[j]) })
	return sourced(out, domain.UniProt, "taxonomy-search", m), nil
}

// ---------------------------------------------------------------- NCBI

// NcbiGenesParsed is a gene report list plus NCBI's messages (shown to the user, never hidden).
type NcbiGenesParsed struct {
	Genes    []domain.GeneRecord `json:"genes"`
	Warnings []string            `json:"warnings"`
}

// toGeneRecord converts one NCBI gene; ok is false if its IDs are malformed.
func toGeneRecord(g ncbiGene, m Meta) (domain.GeneRecord, bool) {
	geneID, ok1 := ids.ParseNcbiGeneID(g.GeneID.V)
	taxID, ok2 := ids.TaxonFromString(g.TaxID.V)
	if !ok1 || !ok2 {
		return domain.GeneRecord{}, false
	}
	locations := []domain.GenomicLocation{}
	for _, a := range g.Annotations.V {
		for _, loc := range a.GenomicLocations.V {
			r := loc.GenomicRange.V
			begin, end := jsnum.Number(r.Begin.V), jsnum.Number(r.End.V)
			strand := r.Orientation.V
			if !jsnum.IsFinite(begin) || !jsnum.IsFinite(end) || (strand != "plus" && strand != "minus") {
				continue
			}
			locations = append(locations, domain.GenomicLocation{
				AssemblyAccession: a.AssemblyAccession.V, AssemblyName: a.AssemblyName.V,
				SequenceAccession: loc.GenomicAccessionVersion.V, SequenceName: loc.SequenceName.V,
				Begin: math.Min(begin, end), End: math.Max(begin, end), Strand: strand,
			})
		}
	}
	goTerms := []domain.GoAnnotation{}
	add := func(list []ncbiGoTerm, aspect string) {
		for _, t := range list {
			goTerms = append(goTerms, domain.GoAnnotation{GoID: t.GoID.V, Name: t.Name.V, Aspect: aspect, EvidenceCode: t.EvidenceCode.V, Automatic: isAutomatic(t.EvidenceCode.V)})
		}
	}
	gont := g.GeneOntology.V
	add(gont.MolecularFunctions.V, "molecular_function")
	add(gont.BiologicalProcesses.V, "biological_process")
	add(gont.CellularComponents.V, "cellular_component")

	d := domain.GeneData{
		GeneID:              geneID,
		Symbol:              g.Symbol.V,
		Description:         g.Description.V,
		Taxon:               domain.TaxonInfo{ID: taxID, ScientificName: g.Taxname.V, CommonName: g.CommonName.V},
		Type:                g.Type.V,
		Chromosomes:         orEmpty(g.Chromosomes.V),
		Locations:           locations,
		Synonyms:            orEmpty(g.Synonyms.V),
		AlternateNames:      orEmpty(g.AlternateNames.V),
		MapLocations:        []domain.MapLocation{},
		SwissProtAccessions: []ids.UniProtAccession{},
		EnsemblGeneIDs:      []ids.EnsemblGeneID{},
		Go:                  goTerms,
	}
	for _, ml := range g.MapLocations.V {
		d.MapLocations = append(d.MapLocations, domain.MapLocation{Type: ml.MapType.V, Value: ml.MapValue.V})
	}
	if len(g.Annotations.V) > 0 {
		d.AnnotationName = g.Annotations.V[0].AnnotationName.V
		d.AnnotationDate = g.Annotations.V[0].AnnotationReleaseDate.V
	}
	if g.NomenclatureAuthority.Set {
		n := g.NomenclatureAuthority.V
		d.Nomenclature = &domain.Nomenclature{Authority: n.Authority.V, Identifier: n.Identifier.V}
	}
	for _, s := range g.SwissProtAccessions.V {
		if a, ok := ids.ParseUniProtAccession(s); ok {
			d.SwissProtAccessions = append(d.SwissProtAccessions, a)
		}
	}
	for _, s := range g.EnsemblGeneIDs.V {
		if e, ok := ids.ParseEnsemblGeneID(s); ok {
			d.EnsemblGeneIDs = append(d.EnsemblGeneIDs, e)
		}
	}
	if len(g.Summary.V) > 0 {
		d.Summary = g.Summary.V[0].Description.V
	}
	return sourced(d, domain.NCBI, string(geneID), m), true
}

// ParseNcbiGenes parses an NCBI Datasets gene report list (by ID, symbol or accession).
func ParseNcbiGenes(raw []byte, m Meta) (NcbiGenesParsed, error) {
	v, err := validate[ncbiGeneReports](raw, "NCBI gene")
	if err != nil {
		return NcbiGenesParsed{}, err
	}
	out := NcbiGenesParsed{Genes: []domain.GeneRecord{}, Warnings: []string{}}
	for _, r := range v.Reports.V {
		if rec, ok := toGeneRecord(r.Gene.V, m); ok {
			out.Genes = append(out.Genes, rec)
		}
	}
	for _, msg := range v.Messages.V {
		t := msg.Warning.V.Message.V
		if !msg.Warning.Set || !msg.Warning.V.Message.Set {
			t = msg.Error.V.Message.V
		}
		if t != "" {
			out.Warnings = append(out.Warnings, t)
		}
	}
	return out, nil
}

// ParseNcbiOrthologs parses NCBI ortholog reports (each one gene in another species).
func ParseNcbiOrthologs(raw []byte, m Meta) ([]domain.OrthologCall, error) {
	v, err := validate[ncbiGeneReports](raw, "NCBI orthologs")
	if err != nil {
		return nil, err
	}
	calls := []domain.OrthologCall{}
	for _, r := range v.Reports.V {
		rec, ok := toGeneRecord(r.Gene.V, m)
		if !ok {
			continue
		}
		g := rec.Value
		call := domain.OrthologData{GeneID: g.GeneID, Symbol: g.Symbol, Description: g.Description, Taxon: g.Taxon, Method: "NCBI Orthologs"}
		if len(g.SwissProtAccessions) > 0 {
			call.UniprotAccession = g.SwissProtAccessions[0]
		}
		calls = append(calls, sourced(call, domain.NCBI, string(g.GeneID), m))
	}
	return calls, nil
}

// NcbiTaxon is one taxonomy node with its lineage.
type NcbiTaxon struct {
	Taxon      domain.TaxonInfo `json:"taxon"`
	LineageIDs []ids.TaxonID    `json:"lineageIds"`
	Rank       string           `json:"rank,omitempty"`
}

// lineage keeps the valid taxon IDs of a lineage.
func lineage(nums []float64) []ids.TaxonID {
	out := []ids.TaxonID{}
	for _, n := range nums {
		if t, ok := ids.TaxonFromNumber(n); ok {
			out = append(out, t)
		}
	}
	return out
}

// ParseNcbiTaxon parses an NCBI taxonomy node lookup.
func ParseNcbiTaxon(raw []byte) (NcbiTaxon, error) {
	v, err := validate[ncbiTaxonNodes](raw, "NCBI taxonomy")
	if err != nil {
		return NcbiTaxon{}, err
	}
	if len(v.TaxonomyNodes.V) == 0 {
		return NcbiTaxon{}, bad("NCBI returned no taxonomy node.")
	}
	t := v.TaxonomyNodes.V[0].Taxonomy.V
	id, ok := ids.TaxonFromNumber(t.TaxID.V)
	if !ok {
		return NcbiTaxon{}, bad("NCBI returned no taxonomy node.")
	}
	return NcbiTaxon{
		Taxon:      domain.TaxonInfo{ID: id, ScientificName: t.OrganismName.V, CommonName: t.GenbankCommonName.V},
		LineageIDs: lineage(t.Lineage.V),
		Rank:       t.Rank.V,
	}, nil
}

// TaxonLineage is one entry of a batch taxonomy answer.
type TaxonLineage struct {
	Taxon      domain.TaxonInfo `json:"taxon"`
	LineageIDs []ids.TaxonID    `json:"lineageIds"`
}

// ParseNcbiTaxa parses a batch taxonomy answer into taxon ID -> lineage, in answer order.
func ParseNcbiTaxa(raw []byte) ([]ids.TaxonID, map[ids.TaxonID]TaxonLineage, error) {
	v, err := validate[ncbiTaxonNodes](raw, "NCBI taxonomy")
	if err != nil {
		return nil, nil, err
	}
	order := []ids.TaxonID{}
	out := map[ids.TaxonID]TaxonLineage{}
	for _, n := range v.TaxonomyNodes.V {
		t := n.Taxonomy.V
		id, ok := ids.TaxonFromNumber(t.TaxID.V)
		if !ok {
			continue
		}
		if _, dup := out[id]; !dup {
			order = append(order, id)
		}
		out[id] = TaxonLineage{
			Taxon:      domain.TaxonInfo{ID: id, ScientificName: t.OrganismName.V, CommonName: t.GenbankCommonName.V},
			LineageIDs: lineage(t.Lineage.V),
		}
	}
	return order, out, nil
}

// ParseNcbiTaxonSuggest parses NCBI species autocomplete results.
func ParseNcbiTaxonSuggest(raw []byte, m Meta) (domain.Sourced[[]domain.TaxonCandidate], error) {
	v, err := validate[ncbiTaxonSuggest](raw, "NCBI taxon suggest")
	if err != nil {
		return domain.Sourced[[]domain.TaxonCandidate]{}, err
	}
	out := []domain.TaxonCandidate{}
	for _, r := range v.SciNameAndIDs.V {
		id, ok := ids.TaxonFromString(r.TaxID.V)
		if !ok {
			continue
		}
		out = append(out, domain.TaxonCandidate{ID: id, ScientificName: r.SciName.V, CommonName: r.CommonName.V, Rank: jsnum.Lower(r.Rank.V)})
	}
	return sourced(out, domain.NCBI, "taxon_suggest", m), nil
}

// ---------------------------------------------------------------- AlphaFold

// fragmentRE matches a fragment suffix such as -F2.
var fragmentRE = regexp.MustCompile(`-F[0-9]+$`)

// ParseAlphaFoldModels lists every AlphaFold model (fragment) for an accession.
func ParseAlphaFoldModels(raw []byte, accession ids.UniProtAccession, m Meta) ([]domain.StructureRecord, error) {
	list, err := validate[[]alphafoldModel](raw, "AlphaFold")
	if err != nil {
		return nil, err
	}
	out := []domain.StructureRecord{}
	for _, p := range list {
		if p.UniprotAccession.V != string(accession) {
			continue
		}
		acc, ok := ids.ParseUniProtAccession(p.UniprotAccession.V)
		if !ok {
			return nil, bad("AlphaFold returned an accession in an unknown format.")
		}
		s := domain.StructureData{
			EntryID: p.EntryID.V, UniprotAccession: acc, ModelVersion: p.LatestVersion.V, CreatedDate: p.ModelCreatedDate.V,
			MeanPlddt: p.GlobalMetricValue.V,
			Fractions: domain.Fractions{VeryLow: p.FractionPlddtVeryLow.V, Low: p.FractionPlddtLow.V, Confident: p.FractionPlddtConfident.V, VeryHigh: p.FractionPlddtVeryHigh.V},
			Sequence:  p.Sequence.V, PdbURL: p.PdbURL.V, CifURL: p.CifURL.V, PaeImageURL: p.PaeImageURL.V, Tool: p.ToolUsed.V,
		}
		if p.UniprotStart.Set && p.UniprotEnd.Set && fragmentRE.MatchString(p.EntryID.V) && !strings.HasSuffix(p.EntryID.V, "-F1") {
			s.Fragment = &domain.Range{Start: p.UniprotStart.V, End: p.UniprotEnd.V}
		}
		out = append(out, sourced(s, domain.AlphaFold, p.EntryID.V, m))
	}
	return out, nil
}

// ---------------------------------------------------------------- OrthoDB

// OrthoDBGroupHit is one orthologous group a search found.
type OrthoDBGroupHit struct {
	ID           ids.OrthoDBGroupID `json:"id"`
	Name         string             `json:"name"`
	LevelName    string             `json:"levelName"`
	GeneCount    *float64           `json:"geneCount,omitempty"`
	SpeciesCount *float64           `json:"speciesCount,omitempty"`
}

// strNum is JavaScript's num(): a string or number as a finite number, or nil.
func strNum(o Opt[StrNum]) *float64 {
	if !o.Set {
		return nil
	}
	n := o.V.Num
	if o.V.IsText {
		n = jsnum.Number(o.V.Text)
	}
	if !jsnum.IsFinite(n) {
		return nil
	}
	return &n
}

// ParseOrthoDBSearch parses an OrthoDB search into candidate groups.
func ParseOrthoDBSearch(raw []byte, m Meta) (domain.Sourced[[]OrthoDBGroupHit], error) {
	v, err := validate[orthodbSearch](raw, "OrthoDB search")
	if err != nil {
		return domain.Sourced[[]OrthoDBGroupHit]{}, err
	}
	hits := []OrthoDBGroupHit{}
	for _, b := range v.Bigdata.V {
		id, ok := ids.ParseOrthoDBGroupID(b.ID.V)
		if !ok {
			continue
		}
		hits = append(hits, OrthoDBGroupHit{ID: id, Name: b.Name.V, LevelName: b.LevelName.V, GeneCount: strNum(b.GeneCount), SpeciesCount: strNum(b.PresentIn)})
	}
	return sourced(hits, domain.OrthoDB, "search", m), nil
}

// ParseOrthoDBOrthologs parses the members of an OrthoDB group (OrthoDB's gene label is kept as is).
func ParseOrthoDBOrthologs(raw []byte, group ids.OrthoDBGroupID, m Meta) ([]domain.OrthologCall, error) {
	v, err := validate[orthodbOrthologs](raw, "OrthoDB orthologs")
	if err != nil {
		return nil, err
	}
	calls := []domain.OrthologCall{}
	for _, block := range v.Data.V {
		org := block.Organism.V
		// Organism IDs look like "10090_1": the taxon ID, then an assembly counter.
		taxID, ok := ids.TaxonFromString(strings.SplitN(org.ID.V, "_", 2)[0])
		if !ok {
			continue
		}
		for _, g := range block.Genes.V {
			gid := g.GeneID.V
			record := gid.ID.V
			if gid.Param.Set {
				record = gid.Param.V
			}
			calls = append(calls, sourced(domain.OrthologData{
				Symbol: gid.ID.V, Description: g.Description.V,
				Taxon:  domain.TaxonInfo{ID: taxID, ScientificName: org.Name.V, CommonName: org.Description.V},
				Method: "OrthoDB group " + string(group), GroupID: group, ProteinLength: strNum(g.Aas),
			}, domain.OrthoDB, record, m))
		}
	}
	return calls, nil
}

// IDDesc is an ID with a description (EC numbers, InterPro domains).
type IDDesc struct {
	ID          string `json:"id"`
	Description string `json:"description"`
}

// OrthoDBGroupInfo describes one OrthoDB group.
type OrthoDBGroupInfo struct {
	ID           ids.OrthoDBGroupID `json:"id"`
	Name         string             `json:"name"`
	LevelName    string             `json:"levelName"`
	GeneCount    *float64           `json:"geneCount,omitempty"`
	SpeciesCount *float64           `json:"speciesCount,omitempty"`
	PresentIn    *float64           `json:"presentIn,omitempty"`
	EcNumbers    []IDDesc           `json:"ecNumbers"`
	Interpro     []IDDesc           `json:"interpro"`
}

// optPtr returns a pointer to a set optional number, or nil.
func optPtr(o optNum) *float64 {
	if !o.Set {
		return nil
	}
	v := o.V
	return &v
}

// ParseOrthoDBGroup parses OrthoDB group details.
func ParseOrthoDBGroup(raw []byte, m Meta) (domain.Sourced[OrthoDBGroupInfo], error) {
	v, err := validate[orthodbGroup](raw, "OrthoDB group")
	if err != nil {
		return domain.Sourced[OrthoDBGroupInfo]{}, err
	}
	d := v.Data.V
	id, ok := ids.ParseOrthoDBGroupID(d.ID.V)
	if !ok {
		return domain.Sourced[OrthoDBGroupInfo]{}, bad("OrthoDB returned a group ID in an unknown format.")
	}
	info := OrthoDBGroupInfo{ID: id, Name: d.Name.V, LevelName: d.LevelName.V, EcNumbers: []IDDesc{}, Interpro: []IDDesc{}}
	if d.PhyleticProfile.Set {
		pp := d.PhyleticProfile.V
		info.GeneCount, info.SpeciesCount, info.PresentIn = optPtr(pp.GeneCount), optPtr(pp.SpeciesCount), optPtr(pp.PresentIn)
	}
	for _, e := range d.ECnumber.V {
		info.EcNumbers = append(info.EcNumbers, IDDesc{ID: e.ID.V, Description: e.Description.V})
	}
	for _, e := range d.InterproDomains.V {
		info.Interpro = append(info.Interpro, IDDesc{ID: e.ID.V, Description: e.Description.V})
	}
	return sourced(info, domain.OrthoDB, string(id), m), nil
}

// ---------------------------------------------------------------- NCBI transcripts and sequences

// ParseNcbiProducts parses the NCBI product report: transcripts with exons on their first location.
func ParseNcbiProducts(raw []byte, geneID ids.NcbiGeneID, m Meta) (domain.TranscriptSet, error) {
	v, err := validate[ncbiProductReport](raw, "NCBI product report")
	if err != nil {
		return domain.TranscriptSet{}, err
	}
	out := []domain.Transcript{}
	if len(v.Reports.V) > 0 {
		for _, t := range v.Reports.V[0].Product.V.Transcripts.V {
			if len(t.GenomicLocations.V) == 0 {
				continue
			}
			loc := t.GenomicLocations.V[0]
			strand := loc.GenomicRange.V.Orientation.V
			if strand != "plus" && strand != "minus" {
				continue
			}
			exons := []domain.Exon{}
			for _, x := range loc.Exons.V {
				b, e := jsnum.Number(x.Begin.V), jsnum.Number(x.End.V)
				if !jsnum.IsFinite(b) || !jsnum.IsFinite(e) {
					continue
				}
				exons = append(exons, domain.Exon{Order: x.Order.V, Begin: math.Min(b, e), End: math.Max(b, e)})
			}
			sort.SliceStable(exons, func(i, j int) bool { return exons[i].Order < exons[j].Order })
			tr := domain.Transcript{
				Name: t.Name.V, ProteinOnly: !t.AccessionVersion.Set, Type: t.Type.V,
				SelectCategory: t.SelectCategory.V, SequenceAccession: loc.GenomicAccessionVersion.V,
				Strand: strand, Exons: exons,
			}
			switch {
			case t.AccessionVersion.Set:
				tr.Accession = t.AccessionVersion.V
			case t.Protein.Set:
				tr.Accession = t.Protein.V.AccessionVersion.V
			default:
				tr.Accession = "no accession"
			}
			if !t.Name.Set && t.Protein.Set {
				tr.Name = t.Protein.V.Name.V
			}
			if t.Protein.Set {
				pr := t.Protein.V
				tr.Protein = &domain.TranscriptProtein{Accession: pr.AccessionVersion.V, Name: pr.Name.V, Length: optPtr(pr.Length)}
			}
			tr.Length = optPtr(t.Length)
			if t.CDS.Set && len(t.CDS.V.Range.V) > 0 {
				c := t.CDS.V.Range.V[0]
				b, e := jsnum.Number(c.Begin.V), jsnum.Number(c.End.V)
				if jsnum.IsFinite(b) && jsnum.IsFinite(e) {
					tr.CDS = &domain.Span{Begin: b, End: e}
				}
			}
			out = append(out, tr)
		}
	}
	return sourced(domain.Transcripts{GeneID: geneID, Transcripts: out}, domain.NCBI, string(geneID)+" product report", m), nil
}

// ParseNcbiSequenceReport finds one sequence by accession in an NCBI sequence report; nil if absent.
func ParseNcbiSequenceReport(raw []byte, accession string) (*domain.SequenceInfo, error) {
	v, err := validate[ncbiSequenceReports](raw, "NCBI sequence report")
	if err != nil {
		return nil, err
	}
	for _, r := range v.Reports.V {
		if (r.RefseqAccession.Set && r.RefseqAccession.V == accession) || (r.GenbankAccession.Set && r.GenbankAccession.V == accession) {
			name := accession
			if r.SequenceName.Set {
				name = r.SequenceName.V
			} else if r.ChrName.Set {
				name = r.ChrName.V
			}
			mol := "unknown"
			if r.AssignedMoleculeLocationType.Set {
				mol = r.AssignedMoleculeLocationType.V
			}
			return &domain.SequenceInfo{Accession: accession, Name: name, Length: r.Length.V, MoleculeType: mol}, nil
		}
	}
	return nil, nil
}
