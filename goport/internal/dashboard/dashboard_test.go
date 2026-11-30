package dashboard

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/folders"
	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
	"github.com/reeper316099/GeneExplorer/goport/internal/library"
	"github.com/reeper316099/GeneExplorer/goport/internal/store"
)

// clock is a settable test clock.
type clock struct{ t time.Time }

// now returns the clock's time.
func (c *clock) now() time.Time { return c.t }

// seqIDs hands out predictable folder IDs.
func seqIDs() func() folders.ID {
	n := 0
	return func() folders.ID { n++; return folders.ID(fmt.Sprintf("f%012x", n)) }
}

// setup makes a service over a temp store with three saved genes (two share the symbol TP53).
func setup(t *testing.T) (*Service, *store.Store, string, *clock) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}
	s, err := New(st, c.now, seqIDs())
	if err != nil {
		t.Fatal(err)
	}
	genes := []library.Entry{
		{GeneID: "7157", Symbol: "TP53", TaxonID: "9606", Species: "Homo sapiens"},
		{GeneID: "30590", Symbol: "tp53", TaxonID: "7955", Species: "Danio rerio"},
		{GeneID: "945006", Symbol: "lacZ", TaxonID: "511145", Species: "Escherichia coli"},
	}
	for i, g := range genes {
		c.t = c.t.Add(time.Hour)
		resp := map[string][]byte{fmt.Sprintf("https://api.example/gene/%s", g.GeneID): []byte(fmt.Sprintf(`{"n":%d}`, i))}
		if err := s.SaveGene(g, resp, c.t); err != nil {
			t.Fatal(err)
		}
	}
	return s, st, dir, c
}

// symbols lists the gene cards' "symbol (species)".
func symbols(v View) []string {
	var out []string
	for _, g := range v.Genes {
		out = append(out, g.Symbol+" ("+g.Species+")")
	}
	return out
}

// TestViewSortingAndSizes: cards sort by name or recency, same-symbol genes stay separate, sizes show.
func TestViewSortingAndSizes(t *testing.T) {
	s, _, _, _ := setup(t)
	v, err := s.View(folders.Root, library.SortName)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"lacZ (Escherichia coli)", "tp53 (Danio rerio)", "TP53 (Homo sapiens)"}; !slices.Equal(symbols(v), want) {
		t.Errorf("by name = %v", symbols(v))
	}
	for _, g := range v.Genes {
		if g.Files != 1 || g.Bytes == 0 {
			t.Errorf("%s size: %d files, %d bytes", g.Symbol, g.Files, g.Bytes)
		}
	}
	if err := s.Opened("7157"); err != nil {
		t.Fatal(err)
	}
	v, _ = s.View(folders.Root, library.SortRecent)
	if symbols(v)[0] != "TP53 (Homo sapiens)" {
		t.Errorf("recent = %v", symbols(v))
	}
	if !slices.Equal([]Crumb{{folders.Root, "All genes"}}, v.Breadcrumbs) {
		t.Errorf("crumbs = %v", v.Breadcrumbs)
	}
	if err := s.Opened("1"); !errors.Is(err, ErrNotSaved) {
		t.Errorf("unsaved: %v", err)
	}
}

// TestOutOfDateLabelNeverDeletes: after 7 days the card says out of date and the data is still there.
func TestOutOfDateLabelNeverDeletes(t *testing.T) {
	s, _, _, c := setup(t)
	c.t = c.t.Add(8 * 24 * time.Hour)
	v, _ := s.View(folders.Root, library.SortName)
	for _, g := range v.Genes {
		if !g.OutOfDate || g.Files != 1 {
			t.Errorf("%s: outOfDate=%v files=%d", g.Symbol, g.OutOfDate, g.Files)
		}
	}
}

// TestRefresh re-downloads one gene and clears its out-of-date label; a failure keeps the old data.
func TestRefresh(t *testing.T) {
	s, st, _, c := setup(t)
	c.t = c.t.Add(8 * 24 * time.Hour)
	bad := func(ctx context.Context, url string) ([]byte, error) { return nil, errors.New("offline") }
	if err := s.Refresh(context.Background(), "7157", bad); err == nil {
		t.Fatal("failed refresh reported success")
	}
	if body, _, _ := st.Get("TP53_7157", "https://api.example/gene/7157"); string(body) != `{"n":0}` {
		t.Errorf("old data lost: %q", body)
	}
	good := func(ctx context.Context, url string) ([]byte, error) { return []byte(`{"n":"new"}`), nil }
	if err := s.Refresh(context.Background(), "7157", good); err != nil {
		t.Fatal(err)
	}
	v, _ := s.View(folders.Root, library.SortName)
	for _, g := range v.Genes {
		if want := g.GeneID != "7157"; g.OutOfDate != want {
			t.Errorf("%s outOfDate = %v", g.GeneID, g.OutOfDate)
		}
	}
	if err := s.Refresh(context.Background(), "1", good); !errors.Is(err, ErrNotSaved) {
		t.Errorf("unsaved: %v", err)
	}
}

// TestFoldersInTheView: breadcrumbs, subfolder counts, and genes shown only where they are placed.
func TestFoldersInTheView(t *testing.T) {
	s, _, _, _ := setup(t)
	cancer, err := s.CreateFolder("Cancer", folders.Root)
	if err != nil {
		t.Fatal(err)
	}
	p53, _ := s.CreateFolder("p53 family", cancer)
	if err := s.MoveGene("7157", folders.Root, p53); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveGene("30590", folders.Root, p53); err != nil { // drag-and-drop calls the same method
		t.Fatal(err)
	}
	if err := s.MoveGene("1", folders.Root, p53); !errors.Is(err, ErrNotSaved) {
		t.Errorf("unsaved gene moved: %v", err)
	}
	top, _ := s.View(folders.Root, library.SortName)
	if !slices.Equal(symbols(top), []string{"lacZ (Escherichia coli)"}) || len(top.Subfolders) != 1 || top.Subfolders[0].Subfolders != 1 {
		t.Errorf("top = %v %+v", symbols(top), top.Subfolders)
	}
	inner, _ := s.View(p53, library.SortName)
	if len(inner.Breadcrumbs) != 3 || inner.Breadcrumbs[1].Name != "Cancer" || inner.Breadcrumbs[2].Name != "p53 family" {
		t.Errorf("crumbs = %v", inner.Breadcrumbs)
	}
	if len(inner.Genes) != 2 || !slices.Equal(inner.Genes[0].InFolders, []string{"p53 family"}) {
		t.Errorf("inner genes = %+v", inner.Genes)
	}
	if _, err := s.View("f0000000000ff", library.SortName); !errors.Is(err, folders.ErrFolderGone) {
		t.Errorf("missing folder view: %v", err)
	}
	targets, top2 := s.MoveTargets(cancer)
	if len(targets) != 0 || top2 {
		t.Errorf("Cancer can go nowhere (only its own child exists, and it is already top level): %v %v", targets, top2)
	}
	targets, top2 = s.MoveTargets(p53)
	if len(targets) != 0 || !top2 {
		t.Errorf("p53 family: targets %v top %v", targets, top2)
	}
}

// TestDeleteGeneAndPersistence: delete removes files, entry and placement; a reload sees the same state.
func TestDeleteGeneAndPersistence(t *testing.T) {
	s, st, dir, c := setup(t)
	box, _ := s.CreateFolder("Box", folders.Root)
	s.MoveGene("7157", folders.Root, box)
	s.MoveGene("945006", folders.Root, box)
	if err := s.DeleteGene("7157"); err != nil {
		t.Fatal(err)
	}
	if u, _ := st.Usage(); u["TP53_7157"].Files != 0 || u["TP53_30590"].Files != 1 {
		t.Errorf("usage after delete = %v", u)
	}
	if err := s.DeleteGene("7157"); !errors.Is(err, ErrNotSaved) {
		t.Errorf("second delete: %v", err)
	}
	st2, _ := store.Open(dir)
	again, err := New(st2, c.now, seqIDs())
	if err != nil {
		t.Fatal(err)
	}
	v, _ := again.View(box, library.SortName)
	if !slices.Equal(symbols(v), []string{"lacZ (Escherichia coli)"}) {
		t.Errorf("after reload, Box holds %v", symbols(v))
	}
}

// TestDeleteFolderModes: default keeps genes at the top; withContents deletes genes only inside it.
func TestDeleteFolderModes(t *testing.T) {
	s, st, _, _ := setup(t)
	a, _ := s.CreateFolder("A", folders.Root)
	b, _ := s.CreateFolder("B", folders.Root)
	s.MoveGene("7157", folders.Root, a)
	s.MoveGene("945006", folders.Root, a)
	s.MoveGene("945006", folders.Root, b) // also in B, so it survives deleting A with contents
	deleted, err := s.DeleteFolder(a, true)
	if err != nil || !slices.Equal(deleted, []genekey.GeneID{"7157"}) {
		t.Fatalf("deleted %v, %v", deleted, err)
	}
	if u, _ := st.Usage(); u["TP53_7157"].Files != 0 || u["LACZ_945006"].Files != 1 {
		t.Errorf("usage = %v", u)
	}
	deleted, err = s.DeleteFolder(b, false)
	if err != nil || len(deleted) != 0 {
		t.Fatalf("default delete: %v %v", deleted, err)
	}
	v, _ := s.View(folders.Root, library.SortName)
	if len(v.Subfolders) != 0 || !slices.Equal(symbols(v), []string{"lacZ (Escherichia coli)", "tp53 (Danio rerio)"}) {
		t.Errorf("after deletes: %v %v", v.Subfolders, symbols(v))
	}
}

// TestUnsafeSymbolStillSaves: a fly symbol with brackets is stored under the GENE_<id> tag.
func TestUnsafeSymbolStillSaves(t *testing.T) {
	s, st, _, c := setup(t)
	e := library.Entry{GeneID: "34881", Symbol: "Su(H)", TaxonID: "7227", Species: "Drosophila melanogaster"}
	if err := s.SaveGene(e, map[string][]byte{"https://api.example/gene/34881": []byte("{}")}, c.t); err != nil {
		t.Fatal(err)
	}
	if u, _ := st.Usage(); u["GENE_34881"].Files != 1 {
		t.Errorf("usage = %v", u)
	}
	v, _ := s.View(folders.Root, library.SortName)
	if symbols(v)[0] != "lacZ (Escherichia coli)" || !slices.Contains(symbols(v), "Su(H) (Drosophila melanogaster)") {
		t.Errorf("cards = %v", symbols(v))
	}
}

// TestNewPrunesForgottenGenes: placements of genes missing from the library are dropped on load.
func TestNewPrunesForgottenGenes(t *testing.T) {
	_, st, _, c := setup(t)
	fs, id, _ := folders.CreateFolder(folders.Empty(), "Old", folders.Root, seqIDs())
	fs, _ = folders.MoveGene(fs, "999", folders.Root, id)
	if err := st.SaveFolders(fs); err != nil {
		t.Fatal(err)
	}
	if _, err := New(st, c.now, seqIDs()); err != nil {
		t.Fatal(err)
	}
	if got := st.LoadFolders().Placement; len(got) != 0 {
		t.Errorf("placement kept: %v", got)
	}
}
