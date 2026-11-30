package core

import (
	"strings"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
)

// Behaviour tests moved from the TypeScript unit tests (tests/unit/core.test.ts) when the identity
// check and the comparison moved to Go. The parity tests check Go against TypeScript output; these
// check the rules themselves.

var testMeta = api.Meta{URL: "https://example.test/fixture", FetchedAt: 1_700_000_000_000}

// tp53 returns the recorded human TP53 gene and protein.
func tp53(t *testing.T) (domain.GeneRecord, domain.ProteinRecord) {
	t.Helper()
	g, err := api.ParseNcbiGenes(readFixture(t, "ncbi-gene-human-tp53.json"), testMeta)
	if err != nil || len(g.Genes) == 0 {
		t.Fatal(err)
	}
	return g.Genes[0], fixtureProtein(t, "uniprot-tp53-entry", testMeta)
}

func TestIdentityRules(t *testing.T) {
	gene, protein := tp53(t)
	r := CheckIdentity(gene, protein, nil)
	if r.Status != "confirmed" || r.Taxon != "same" || len(r.Evidence) != 2 {
		t.Fatalf("both ways: %+v", r)
	}
	noXref := protein
	noXref.Value.NcbiGeneIDs = nil
	if r := CheckIdentity(gene, noXref, nil); r.Status != "one_way" {
		t.Fatalf("one way: %+v", r)
	}
	gNo := gene
	gNo.Value.SwissProtAccessions = nil
	if r := CheckIdentity(gNo, noXref, nil); r.Status != "unconfirmed" || !strings.Contains(strings.Join(r.Evidence, " "), "may only share a name") {
		t.Fatalf("symbol only: %+v", r)
	}
	gOther, pOther := gene, protein
	gOther.Value.SwissProtAccessions = []ids.UniProtAccession{"P02340"}
	pOther.Value.NcbiGeneIDs = []ids.NcbiGeneID{"22059"}
	if r := CheckIdentity(gOther, pOther, nil); r.Status != "conflict" {
		t.Fatalf("different records: %+v", r)
	}
	gEcoli, pEcoli := gene, protein
	gEcoli.Value.Taxon = domain.TaxonInfo{ID: 511145, ScientificName: "Escherichia coli str. K-12 substr. MG1655"}
	pEcoli.Value.Taxon = domain.TaxonInfo{ID: 83333, ScientificName: "Escherichia coli (strain K12)"}
	if r := CheckIdentity(gEcoli, pEcoli, []ids.TaxonID{83333, 562}); r.Taxon != "ancestor" {
		t.Fatalf("strain vs substrain: %+v", r)
	}
	if r := CheckIdentity(gEcoli, pEcoli, nil); r.Taxon != "different" {
		t.Fatalf("no lineage: %+v", r)
	}
}

// variant is TP53 with another sequence and one domain at 3-6 (a stand-in second protein).
func variant(p domain.ProteinRecord, seq string) domain.ProteinRecord {
	p.Value.Sequence, p.Value.SequenceLength = seq, float64(len(seq))
	p.Value.Features = []domain.ProteinFeature{{Type: "Domain", Description: "test", Start: 3, End: 6}}
	return p
}

func TestComparisonRules(t *testing.T) {
	_, protein := tp53(t)
	models, err := api.ParseAlphaFoldModels(readFixture(t, "alphafold-insulin.json"), "P01308", testMeta)
	if err != nil || len(models) == 0 {
		t.Fatal(err)
	}
	insulin := models[0]
	residues := fixtureResidues(t, "alphafold-insulin-model.pdb")
	seq := insulin.Value.Sequence
	zero := 0.0

	// A mutated copy, with the same model moved rigidly: identity, feature mapping and RMSD ~0.
	a := variant(protein, seq)
	b := variant(protein, seq[:20]+"W"+seq[21:])
	moved := make([]bio.Residue, len(residues))
	for i, r := range residues {
		moved[i] = r
		moved[i].CA = [3]float64{-r.CA[1] + 5, r.CA[0] - 7, r.CA[2] + 3}
	}
	m := BuildComparison(CompareSide{Protein: a, Structure: &insulin, Residues: residues}, CompareSide{Protein: b, Structure: &insulin, Residues: moved}, CompareOptions{PlddtCutoff: &zero})
	if !m.Alignment.OK || m.Alignment.Alignment.Stats.Identities != len(seq)-1 || !m.SameSpecies {
		t.Fatalf("alignment: %+v", m.Alignment)
	}
	if f := m.FeaturesOfA[0]; f.Mapped == nil || *f.Mapped != (domain.Range{Start: 3, End: 6}) || f.Coverage != 1 {
		t.Fatalf("feature: %+v", f)
	}
	if !m.Structure.OK || m.Structure.Superposition.RMSD > 1e-6 || m.Structure.PairsUsed != len(seq) {
		t.Fatalf("structure: %+v", m.Structure)
	}

	// Orthology is reported only when a loaded call links the two proteins.
	pa := variant(protein, "MKTAYIAKQRQISFVKSHFSRQ")
	pb := variant(protein, "MKTAYIAKQRQISFVKSHFSRQ")
	pb.Value.Accession, pb.Value.Taxon = "P02340", domain.TaxonInfo{ID: 10090, ScientificName: "Mus musculus"}
	none := BuildComparison(CompareSide{Protein: pa}, CompareSide{Protein: pb}, CompareOptions{})
	if none.Orthology.Kind != "not_reported" || none.SameSpecies || !strings.Contains(strings.Join(none.Warnings, " "), "different species") {
		t.Fatalf("no call: %+v", none)
	}
	call := domain.OrthologCall{Value: domain.OrthologData{Symbol: "Trp53", Taxon: pb.Value.Taxon, Method: "NCBI Orthologs", UniprotAccession: "P02340"}, Source: domain.NCBI, RecordID: "22059", FetchedAt: 1}
	linked := BuildComparison(CompareSide{Protein: pa}, CompareSide{Protein: pb}, CompareOptions{OrthologCalls: []domain.OrthologCall{call}})
	if linked.Orthology.Kind != "reported" || !strings.Contains(linked.Orthology.Text, "inferred") {
		t.Fatalf("call: %+v", linked.Orthology)
	}

	// Warnings: low identity, unreviewed entry, low-confidence model, model built from another sequence.
	low := insulin
	low.Value.MeanPlddt = 55
	unrev := variant(protein, "GGGGPPPPDDDDEEEEWWWWHH")
	unrev.Value.Reviewed = false
	w := strings.Join(BuildComparison(CompareSide{Protein: pa, Structure: &low}, CompareSide{Protein: unrev}, CompareOptions{}).Warnings, " ")
	for _, want := range []string{"below 30%", "unreviewed", "low overall confidence", "different sequence"} {
		if !strings.Contains(w, want) {
			t.Errorf("warnings miss %q: %s", want, w)
		}
	}
	huge := BuildComparison(CompareSide{Protein: variant(protein, strings.Repeat("M", 2500))}, CompareSide{Protein: variant(protein, strings.Repeat("M", 2500))}, CompareOptions{})
	if huge.Alignment.OK || huge.Structure.OK {
		t.Fatal("a too-large pair must not align or superpose")
	}

	// Superposition is refused, with a reason, without models or with only low-confidence residues.
	same := variant(protein, seq)
	if r := BuildComparison(CompareSide{Protein: same}, CompareSide{Protein: same}, CompareOptions{}).Structure; r.OK || r.Reason == "" {
		t.Fatalf("no models: %+v", r)
	}
	lowRes := make([]bio.Residue, len(residues))
	for i, r := range residues {
		lowRes[i] = r
		lowRes[i].Bfactor = 40
	}
	if r := BuildComparison(CompareSide{Protein: same, Residues: lowRes}, CompareSide{Protein: same, Residues: lowRes}, CompareOptions{}).Structure; r.OK {
		t.Fatal("low-confidence residues must not be superposed")
	}
}

func TestMapFeatureAcrossAGap(t *testing.T) {
	// Positions 3-4 of A sit in a gap; a feature at 2-5 covers aligned positions 2 and 5 only.
	pairs := [][2]int{{0, 0}, {1, 1}, {4, 2}, {5, 3}}
	mf := MapFeature(domain.ProteinFeature{Type: "Region", Start: 2, End: 5}, pairs, 0)
	if mf.Coverage != 0.5 || mf.Mapped == nil || *mf.Mapped != (domain.Range{Start: 2, End: 3}) {
		t.Fatalf("%+v", mf)
	}
	if MapFeature(domain.ProteinFeature{Type: "Region", Start: 3, End: 4}, pairs, 0).Mapped != nil {
		t.Fatal("a feature entirely in a gap maps to nothing")
	}
}

func TestInsulinModelMatchesItsRecord(t *testing.T) {
	models, err := api.ParseAlphaFoldModels(readFixture(t, "alphafold-insulin.json"), "P01308", testMeta)
	if err != nil || len(models) == 0 {
		t.Fatal(err)
	}
	r, mean, err := bio.ParseResidues(string(readFixture(t, "alphafold-insulin-model.pdb")))
	if err != nil {
		t.Fatal(err)
	}
	codes := make([]byte, len(r))
	for i, x := range r {
		codes[i] = x.Code[0]
	}
	if string(codes) != models[0].Value.Sequence {
		t.Fatal("residues differ from the model's sequence")
	}
	// The mean B-factor agrees with the mean pLDDT AlphaFold reports for the model.
	if d := mean - models[0].Value.MeanPlddt; d > 0.5 || d < -0.5 {
		t.Fatalf("mean B-factor %.2f vs mean pLDDT %.2f", mean, models[0].Value.MeanPlddt)
	}
}
