package dashboard

import (
	"slices"
	"testing"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/folders"
	"github.com/reeper316099/GeneExplorer/goport/internal/library"
)

// TestRememberAndAddResponse: a gene opened for the first time is saved and its data added as it
// downloads; older responses move its data time back; saved data is found by URL after a restart.
func TestRememberAndAddResponse(t *testing.T) {
	s, st, _, c := setup(t)
	e := library.Entry{GeneID: "672", Symbol: "BRCA1", Name: "BRCA1 DNA repair associated", TaxonID: "9606", Species: "Homo sapiens"}
	if err := s.Remember(e); err != nil {
		t.Fatal(err)
	}
	opened := c.t
	old := opened.Add(-48 * time.Hour)
	if err := s.AddResponse("672", "https://api.example/brca1", []byte(`{"a":1}`), old); err != nil {
		t.Fatal(err)
	}
	if err := s.AddResponse("672", "https://api.example/brca1/structure", []byte("ATOM"), opened); err != nil {
		t.Fatal(err)
	}
	v, _ := s.View(folders.Root, library.SortRecent)
	if v.Genes[0].Symbol != "BRCA1" || v.Genes[0].Name != "BRCA1 DNA repair associated" || !v.Genes[0].FetchedAt.Equal(old) || v.Genes[0].Files != 2 {
		t.Fatalf("card %+v", v.Genes[0])
	}
	if v.TotalGenes != 4 || v.TotalBytes <= 0 {
		t.Fatalf("totals %d %d", v.TotalGenes, v.TotalBytes)
	}
	// Opening it again keeps its data time.
	c.t = c.t.Add(time.Hour)
	if err := s.Remember(e); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.View(folders.Root, library.SortRecent); !v.Genes[0].FetchedAt.Equal(old) {
		t.Fatal("re-opening reset the data time")
	}
	// After a restart the saved responses are still found by URL.
	s2, err := New(st, c.now, seqIDs())
	if err != nil {
		t.Fatal(err)
	}
	body, at, ok := s2.Saved("https://api.example/brca1")
	if !ok || string(body) != `{"a":1}` || !at.Equal(old) {
		t.Fatalf("saved %q %v %v", body, at, ok)
	}
	if _, _, ok := s2.Saved("https://api.example/never"); ok {
		t.Fatal("unknown URL found")
	}
	if err := s2.AddResponse("999999", "https://x", nil, old); err != ErrNotSaved {
		t.Fatalf("unsaved gene: %v", err)
	}
	if err := s2.Remember(library.Entry{GeneID: "bad", Symbol: "X"}); err == nil {
		t.Fatal("bad gene ID accepted")
	}
}

// TestDeleteForgetsSavedURLs: deleting a gene removes its responses from the URL index.
func TestDeleteForgetsSavedURLs(t *testing.T) {
	s, _, _, _ := setup(t)
	if _, _, ok := s.Saved("https://api.example/gene/7157"); !ok {
		t.Fatal("setup data not found")
	}
	if err := s.DeleteGene("7157"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Saved("https://api.example/gene/7157"); ok {
		t.Fatal("deleted gene still served")
	}
	if s.IsSaved("7157") || !s.IsSaved("945006") {
		t.Fatal("IsSaved")
	}
	if err := s.DeleteAll(); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.View(folders.Root, library.SortRecent); v.TotalGenes != 0 || len(v.Genes) != 0 || v.TotalBytes != 0 {
		t.Fatalf("after delete all %+v", v)
	}
}

// TestFolderPickersSizesAndPreview covers the dialogs' data: folder options, a gene's folders,
// move targets, folder card sizes (each gene once) and the delete preview.
func TestFolderPickersSizesAndPreview(t *testing.T) {
	s, _, _, _ := setup(t)
	cancer, _ := s.CreateFolder("Cancer", folders.Root)
	breast, _ := s.CreateFolder("Breast", cancer)
	fish, _ := s.CreateFolder("Fish", folders.Root)
	if err := s.SetGeneFolders("7157", []folders.ID{cancer, breast}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetGeneFolders("30590", []folders.ID{breast, fish}); err != nil {
		t.Fatal(err)
	}
	if got := s.GeneFolders("7157"); !slices.Equal(got, []folders.ID{cancer, breast}) && !slices.Equal(got, []folders.ID{breast, cancer}) {
		t.Fatalf("gene folders %v", got)
	}
	labels := []string{}
	for _, o := range s.FolderOptions() {
		labels = append(labels, o.Label)
	}
	if !slices.Equal(labels, []string{"Cancer", "Cancer / Breast", "Fish"}) {
		t.Fatalf("options %v", labels)
	}
	v, _ := s.View(folders.Root, library.SortName)
	var cancerCard FolderCard
	for _, f := range v.Subfolders {
		if f.ID == cancer {
			cancerCard = f
		}
	}
	// Cancer holds TP53 directly and TP53 + tp53 through Breast: 2 different genes, TP53 counted once.
	if cancerCard.Genes != 1 || cancerCard.AllGenes != 2 || cancerCard.Subfolders != 1 || cancerCard.Bytes <= 0 {
		t.Fatalf("cancer card %+v", cancerCard)
	}
	targets, top := s.MoveOptions(breast)
	if !top || len(targets) != 1 || targets[0].ID != fish { // not into itself or its current parent
		t.Fatalf("move targets %+v top %v", targets, top)
	}
	p, err := s.PreviewDelete(cancer)
	if err != nil {
		t.Fatal(err)
	}
	// tp53 is also in Fish, so only TP53 would be deleted with the folder.
	if p.Subfolders != 1 || !slices.Equal(p.Genes, []string{"TP53"}) {
		t.Fatalf("preview %+v", p)
	}
	if err := s.SetGeneFolders("1", nil); err != ErrNotSaved {
		t.Fatalf("unsaved gene: %v", err)
	}
	if _, err := s.PreviewDelete("f000000000999"); err == nil {
		t.Fatal("missing folder previewed")
	}
}

// TestSizeAndOldestSort: "size" puts the biggest saved gene first, "oldest" the oldest data first.
func TestSizeAndOldestSort(t *testing.T) {
	s, _, _, c := setup(t)
	if err := s.AddResponse("945006", "https://api.example/big", make([]byte, 5000), c.t); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.View(folders.Root, library.SortSize); v.Genes[0].Symbol != "lacZ" {
		t.Fatalf("size order %v", symbols(v))
	}
	if v, _ := s.View(folders.Root, library.SortOldest); v.Genes[0].GeneID != "7157" {
		t.Fatalf("oldest order %v", symbols(v))
	}
	if v, _ := s.View(folders.Root, "bogus"); v.Sort != library.SortRecent {
		t.Fatal("bad sort not replaced")
	}
}

// TestFindSaved: a saved gene is found by symbol (any case) and species, and never guessed between two.
func TestFindSaved(t *testing.T) {
	s, _, _, _ := setup(t)
	for _, e := range []library.Entry{
		{GeneID: "7157", Symbol: "TP53", TaxonID: "9606", Species: "Homo sapiens"},
		{GeneID: "22059", Symbol: "Trp53", TaxonID: "10090", Species: "Mus musculus"},
		{GeneID: "1", Symbol: "DUP", TaxonID: "9606"},
		{GeneID: "2", Symbol: "dup", TaxonID: "9606"},
	} {
		if err := s.Remember(e); err != nil {
			t.Fatal(err)
		}
	}
	if id, ok := s.FindSaved("tp53", "9606"); !ok || id != "7157" {
		t.Fatalf("tp53 in human: %q %v", id, ok)
	}
	if _, ok := s.FindSaved("TP53", "10090"); ok {
		t.Fatal("found TP53 in mouse (it is saved as human only)")
	}
	if _, ok := s.FindSaved("DUP", "9606"); ok {
		t.Fatal("guessed between two saved genes with the same symbol")
	}
}
