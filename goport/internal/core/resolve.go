package core

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// Resolution is what a search resolved to. Kind: resolved, ambiguous, inactive, needs_species,
// unsupported or not_found. It serialises with only the fields of its kind, like the TypeScript union.
type Resolution struct {
	Kind       string
	Gene       *domain.GeneRecord
	Protein    *domain.ProteinRecord
	Identity   *IdentityCheck
	Notes      []string
	Candidates []domain.GeneRecord
	Entry      *domain.Sourced[domain.InactiveEntry]
	Message    string
}

// MarshalJSON writes the fields of the resolution's kind.
func (r Resolution) MarshalJSON() ([]byte, error) {
	switch r.Kind {
	case "resolved":
		notes := r.Notes
		if notes == nil {
			notes = []string{}
		}
		return json.Marshal(struct {
			Kind     string                `json:"kind"`
			Gene     *domain.GeneRecord    `json:"gene"`
			Protein  *domain.ProteinRecord `json:"protein"`
			Identity *IdentityCheck        `json:"identity"`
			Notes    []string              `json:"notes"`
		}{r.Kind, r.Gene, r.Protein, r.Identity, notes})
	case "ambiguous":
		return json.Marshal(struct {
			Kind       string              `json:"kind"`
			Candidates []domain.GeneRecord `json:"candidates"`
			Message    string              `json:"message"`
		}{r.Kind, r.Candidates, r.Message})
	case "inactive":
		return json.Marshal(struct {
			Kind  string                                `json:"kind"`
			Entry *domain.Sourced[domain.InactiveEntry] `json:"entry"`
		}{r.Kind, r.Entry})
	}
	return json.Marshal(struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	}{r.Kind, r.Message})
}

// message builds a resolution that is only a kind and a message.
func message(kind, msg string) Resolution { return Resolution{Kind: kind, Message: msg} }

// errMessage returns the message of an app error.
func errMessage(err error) string { return netclient.AsAppError(err).Message }

// isNotFound reports a not_found error.
func isNotFound(err error) bool { return netclient.AsAppError(err).Kind == netclient.NotFound }

// proteinForGene loads the UniProt protein for a gene: the entry NCBI lists, or else one found
// through UniProt's own cross-reference to the Gene ID. A nil protein with no error means none.
func proteinForGene(c *api.Client, gene domain.GeneRecord, notes *[]string) (*domain.ProteinRecord, error) {
	var acc ids.UniProtAccession
	if len(gene.Value.SwissProtAccessions) > 0 {
		acc = gene.Value.SwissProtAccessions[0]
	} else {
		// NCBI lists UniProt entries only for some species; ask UniProt which entries point at this gene.
		found, err := c.SearchUniProtGeneID(gene.Value.GeneID)
		if err != nil {
			*notes = append(*notes, "The protein for this gene could not be looked up in UniProt: "+errMessage(err))
			return nil, nil
		}
		list := found.Value
		chosen := -1
		for i, h := range list {
			if h.Reviewed {
				chosen = i
				break
			}
		}
		if chosen < 0 && len(list) > 0 {
			chosen = 0
		}
		if chosen < 0 {
			*notes = append(*notes, "Neither NCBI nor UniProt links a protein entry to this gene.")
			return nil, nil
		}
		acc = list[chosen].Accession
		plural := "ies"
		if len(list) == 1 {
			plural = "y"
		}
		which := "the first one, which is unreviewed"
		if list[chosen].Reviewed {
			which = "the reviewed one"
		}
		*notes = append(*notes, fmt.Sprintf("NCBI names no UniProt entry for this gene, so the protein was found through UniProt's own cross-reference to GeneID %s. %d UniProt entr%s cross-reference it; showing %s (%s).",
			gene.Value.GeneID, len(list), plural, which, acc))
	}
	p, err := c.GetUniProt(acc)
	if err != nil {
		return nil, err
	}
	if p.Kind == "inactive" {
		*notes = append(*notes, fmt.Sprintf("UniProt %s is obsolete (%s).", acc, jsnum.Lower(p.Inactive.Value.Reason)))
		return nil, nil
	}
	return p.Record, nil
}

// link checks a gene against a protein, fetching the gene taxon's lineage only when the taxa differ.
func link(c *api.Client, gene domain.GeneRecord, protein domain.ProteinRecord) *IdentityCheck {
	var lineage []ids.TaxonID
	if gene.Value.Taxon.ID != protein.Value.Taxon.ID {
		if t, err := c.GetNcbiTaxon(gene.Value.Taxon.ID); err == nil {
			lineage = t.LineageIDs
		}
	}
	check := CheckIdentity(gene, protein, lineage)
	return &check
}

// fromGene finishes a resolution once a gene is chosen.
func fromGene(c *api.Client, gene domain.GeneRecord, notes []string) (Resolution, error) {
	p, err := proteinForGene(c, gene, &notes)
	if err != nil {
		return Resolution{}, err
	}
	var identity *IdentityCheck
	if p != nil {
		identity = link(c, gene, *p)
	}
	g := gene
	return Resolution{Kind: "resolved", Gene: &g, Protein: p, Identity: identity, Notes: notes}, nil
}

// Resolve turns a search (and an optional species, 0 = none) into linked records. Network failures
// are returned as errors; "nothing found" and the like are resolutions.
func Resolve(c *api.Client, input string, taxon ids.TaxonID) (Resolution, error) {
	q := ClassifyQuery(input)
	notes := []string{}
	switch q.Kind {
	case "empty":
		return message("unsupported", "Type a gene symbol, a gene ID, or a UniProt accession."), nil
	case "too_long":
		return message("unsupported", fmt.Sprintf("Please keep the search under %d characters.", q.Max)), nil
	case "uniprot", "uniprot_isoform":
		acc := ids.UniProtAccession(q.Accession)
		u, err := c.GetUniProt(acc)
		if err != nil {
			if isNotFound(err) {
				return message("not_found", "UniProt has no entry "+q.Accession+"."), nil
			}
			return Resolution{}, err
		}
		if u.Kind == "inactive" {
			return Resolution{Kind: "inactive", Entry: u.Inactive}, nil
		}
		protein := u.Record
		if q.Kind == "uniprot_isoform" {
			notes = append(notes, fmt.Sprintf("Showing the canonical isoform of %s; %s can be selected as an alternative.", q.Accession, q.Isoform))
		}
		geneIDs := protein.Value.NcbiGeneIDs
		if len(geneIDs) == 0 {
			notes = append(notes, "UniProt lists no NCBI Gene ID for this entry, so no gene record is shown.")
			return Resolution{Kind: "resolved", Protein: protein, Notes: notes}, nil
		}
		if len(geneIDs) > 1 {
			parts := make([]string, len(geneIDs))
			for i, g := range geneIDs {
				parts[i] = string(g)
			}
			notes = append(notes, "UniProt lists several Gene IDs ("+strings.Join(parts, ", ")+"); showing the first.")
		}
		g, err := c.GetNcbiGene(geneIDs[0])
		if err != nil {
			notes = append(notes, "The NCBI gene record could not be loaded: "+errMessage(err))
			return Resolution{Kind: "resolved", Protein: protein, Notes: notes}, nil
		}
		if len(g.Genes) == 0 {
			return Resolution{Kind: "resolved", Protein: protein, Notes: notes}, nil
		}
		gene := g.Genes[0]
		return Resolution{Kind: "resolved", Gene: &gene, Protein: protein, Identity: link(c, gene, *protein), Notes: notes}, nil
	case "ncbi_gene":
		g, err := c.GetNcbiGene(q.GeneID)
		if err != nil {
			if isNotFound(err) {
				return message("not_found", errMessage(err)), nil
			}
			return Resolution{}, err
		}
		if len(g.Genes) == 0 {
			return message("not_found", "NCBI has no gene "+string(q.GeneID)+"."), nil
		}
		return fromGene(c, g.Genes[0], notes)
	case "refseq":
		g, err := c.GetNcbiGeneByAccession(q.Accession)
		if err != nil {
			if isNotFound(err) {
				return message("not_found", errMessage(err)), nil
			}
			return Resolution{}, err
		}
		if len(g.Genes) > 1 {
			return Resolution{Kind: "ambiguous", Candidates: g.Genes, Message: q.Accession + " matches several genes."}, nil
		}
		if len(g.Genes) == 0 {
			return message("not_found", "NCBI has no gene for "+q.Accession+"."), nil
		}
		return fromGene(c, g.Genes[0], notes)
	case "symbol":
		if taxon == 0 {
			return message("needs_species", fmt.Sprintf(`"%s" is a gene symbol; pick a species so we look up the right gene (symbols repeat across species).`, q.Symbol)), nil
		}
		notFound := "NCBI has no gene with symbol " + q.Symbol + " in that species."
		g, err := c.GetNcbiGeneBySymbol(q.Symbol, taxon)
		if err != nil {
			if isNotFound(err) {
				return message("not_found", notFound), nil
			}
			return Resolution{}, err
		}
		exact := []domain.GeneRecord{}
		for _, x := range g.Genes {
			if jsnum.Lower(x.Value.Symbol) == jsnum.Lower(q.Symbol) {
				exact = append(exact, x)
			}
		}
		if len(exact) == 1 {
			if len(g.Genes) > 1 {
				notes = append(notes, fmt.Sprintf("%d other gene(s) matched only through an alias and were ignored.", len(g.Genes)-1))
			}
			return fromGene(c, exact[0], notes)
		}
		if len(g.Genes) == 0 {
			return message("not_found", notFound), nil
		}
		msg := "Several genes are named " + q.Symbol + ". Pick one."
		if len(exact) == 0 {
			msg = "No gene is officially named " + q.Symbol + "; these matched an alias. Pick the one you mean."
		}
		return Resolution{Kind: "ambiguous", Candidates: g.Genes, Message: msg}, nil
	case "ensembl_gene", "hgnc", "orthodb_group":
		return message("unsupported", "This kind of ID is not searchable yet. Use a gene symbol with a species, an NCBI Gene ID, a UniProt accession or a RefSeq accession."), nil
	}
	return message("unsupported", "Name search is not available. Use a gene symbol with a species, an NCBI Gene ID, a UniProt accession or a RefSeq accession."), nil
}
