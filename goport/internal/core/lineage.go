package core

import (
	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
)

// CladeDef is a display group of species. The list and order are an app choice, not a database fact;
// membership is decided by an NCBI Taxonomy ID in the species' lineage.
type CladeDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	TaxID int64  `json:"taxId"`
}

// Clades are the groups, most specific first: the first whose ID is in a lineage wins.
var Clades = []CladeDef{
	{"mammals", "Mammals", 40674},
	{"birds", "Birds", 8782},
	{"reptiles", "Reptiles", 8457},
	{"amphibians", "Amphibians", 8292},
	{"fish", "Ray-finned fishes", 7898},
	{"vertebrates", "Other vertebrates", 7742},
	{"insects", "Insects", 50557},
	{"nematodes", "Nematodes", 6231},
	{"arthropods", "Other arthropods", 6656},
	{"animals", "Other animals", 33208},
	{"fungi", "Fungi", 4751},
	{"plants", "Plants", 33090},
	{"eukaryotes", "Other eukaryotes", 2759},
	{"archaea", "Archaea", 2157},
	{"bacteria", "Bacteria", 2},
}

// Unclassified is the group for species whose lineage is unknown (never guessed).
var Unclassified = CladeDef{"unclassified", "Unclassified (lineage not available)", 0}

// AssignClade returns the most specific clade for a taxon and its lineage (known=false: no lineage).
func AssignClade(taxon ids.TaxonID, lineage []ids.TaxonID, known bool) CladeDef {
	if !known {
		return Unclassified
	}
	in := map[int64]bool{int64(taxon): true}
	for _, t := range lineage {
		in[int64(t)] = true
	}
	for _, c := range Clades {
		if in[c.TaxID] {
			return c
		}
	}
	return Unclassified
}

// OrthologRow is an ortholog call with its lineage group.
type OrthologRow struct {
	Call  domain.OrthologCall `json:"call"`
	Clade CladeDef            `json:"clade"`
}

// BuildRows attaches a lineage group to every call.
func BuildRows(calls []domain.OrthologCall, lineages map[ids.TaxonID][]ids.TaxonID) []OrthologRow {
	rows := make([]OrthologRow, len(calls))
	for i, c := range calls {
		l, ok := lineages[c.Value.Taxon.ID]
		rows[i] = OrthologRow{Call: c, Clade: AssignClade(c.Value.Taxon.ID, l, ok)}
	}
	return rows
}
