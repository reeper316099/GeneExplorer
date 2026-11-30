package core

import (
	"slices"
	"strings"

	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
)

// IdentityCheck says how strongly a gene and a protein are linked, using cross-references only (a
// shared symbol is never enough). Status: confirmed, one_way, unconfirmed or conflict. Taxon: same,
// ancestor (UniProt uses a broader taxon) or different.
type IdentityCheck struct {
	Status   string   `json:"status"`
	Evidence []string `json:"evidence"`
	Taxon    string   `json:"taxon"`
}

// joinIDs joins IDs with ", ".
func joinIDs[T ~string](list []T) string {
	parts := make([]string, len(list))
	for i, v := range list {
		parts[i] = string(v)
	}
	return strings.Join(parts, ", ")
}

// CheckIdentity compares an NCBI gene with a UniProt protein through their cross-references.
func CheckIdentity(gene domain.GeneRecord, protein domain.ProteinRecord, geneLineage []ids.TaxonID) IdentityCheck {
	g, p := gene.Value, protein.Value
	ncbiToUniProt := slices.Contains(g.SwissProtAccessions, p.Accession)
	uniprotToNcbi := slices.Contains(p.NcbiGeneIDs, g.GeneID)
	evidence := []string{}
	if ncbiToUniProt {
		evidence = append(evidence, "NCBI Gene "+string(g.GeneID)+" lists UniProt "+string(p.Accession)+".")
	}
	if uniprotToNcbi {
		evidence = append(evidence, "UniProt "+string(p.Accession)+" lists NCBI GeneID "+string(g.GeneID)+".")
	}
	var status string
	switch {
	case ncbiToUniProt && uniprotToNcbi:
		status = "confirmed"
	case ncbiToUniProt || uniprotToNcbi:
		status = "one_way"
	default:
		uniprotNamesOther := len(p.NcbiGeneIDs) > 0
		ncbiNamesOther := len(g.SwissProtAccessions) > 0
		if uniprotNamesOther {
			evidence = append(evidence, "UniProt "+string(p.Accession)+" lists NCBI GeneID "+joinIDs(p.NcbiGeneIDs)+", not "+string(g.GeneID)+".")
		}
		if ncbiNamesOther {
			evidence = append(evidence, "NCBI Gene "+string(g.GeneID)+" lists UniProt "+joinIDs(g.SwissProtAccessions)+", not "+string(p.Accession)+".")
		}
		status = "unconfirmed"
		if uniprotNamesOther || ncbiNamesOther {
			status = "conflict"
		} else {
			evidence = append(evidence, "Neither database links these two records; they may only share a name.")
		}
	}
	taxon := "different"
	if g.Taxon.ID == p.Taxon.ID {
		taxon = "same"
	} else if slices.Contains(geneLineage, p.Taxon.ID) {
		taxon = "ancestor"
	}
	return IdentityCheck{Status: status, Evidence: evidence, Taxon: taxon}
}
