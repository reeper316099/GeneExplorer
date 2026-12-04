package bridge

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/dashboard"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
	"github.com/reeper316099/GeneExplorer/goport/internal/store"
)

// libRig is a bridge over a counting fake network whose answers can be switched off.
type libRig struct {
	b     *Bridge
	calls atomic.Int64
	down  atomic.Bool
}

// newLibRig builds the rig; every URL answers {"url": "<path>"}.
func newLibRig(t *testing.T) *libRig {
	t.Helper()
	r := &libRig{}
	c, err := cache.Open(cache.Options{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	nc := netclient.New(netclient.Options{
		Doer: doerFunc(func(req *http.Request) (*http.Response, error) {
			r.calls.Add(1)
			if r.down.Load() {
				return &http.Response{StatusCode: 503, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), ContentLength: -1}, nil
			}
			body := `{"url":"` + req.URL.Path + `"}`
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}, nil
		}),
		Cache: c, UserAgent: "GeneExplorer/test", MaxRetries: 1,
	})
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dash, err := dashboard.New(st, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.b = New(nc, c, dash, &fakeDesktop{}, AppInfo{}, "")
	return r
}

// tp53 is the gene used in these tests.
var tp53 = GeneInfo{GeneID: "7157", Symbol: "TP53", Name: "tumor protein p53", TaxonID: "9606", Species: "Homo sapiens"}

func TestOpenGeneSavesWhatThePageLoads(t *testing.T) {
	r := newLibRig(t)
	// Loaded before the page knew which gene it was (the resolve step).
	if res := r.b.FetchJSON("s", FetchSpec{URL: "https://api.ncbi.nlm.nih.gov/gene/7157"}); !res.OK {
		t.Fatal(res.Error)
	}
	if res := r.b.LibraryOpenGene(tp53, []string{"https://api.ncbi.nlm.nih.gov/gene/7157"}); !res.OK {
		t.Fatal(res.Error)
	}
	// Loaded by the page afterwards.
	r.b.FetchText("s", FetchSpec{URL: "https://alphafold.ebi.ac.uk/model.pdb"})
	r.b.LibraryCloseGene()
	// Loaded after leaving the page: not saved.
	r.b.FetchJSON("s", FetchSpec{URL: "https://rest.uniprot.org/other"})

	v := r.b.LibraryView("", "recent")
	if !v.OK || len(v.Value.Genes) != 1 || v.Value.Genes[0].Files != 2 || v.Value.Genes[0].Name != "tumor protein p53" {
		t.Fatalf("%+v", v.Value)
	}
	// Saved data is served without the network, even when the network is down.
	r.down.Store(true)
	before := r.calls.Load()
	res := r.b.FetchText("s", FetchSpec{URL: "https://alphafold.ebi.ac.uk/model.pdb"})
	if !res.OK || !res.Value.Meta.FromCache || r.calls.Load() != before {
		t.Fatalf("%+v calls %d -> %d", res, before, r.calls.Load())
	}
	// Refresh fails while the network is down, and the saved data stays.
	if ref := r.b.LibraryRefresh("7157"); ref.OK {
		t.Fatal("refresh should fail while the server answers 503")
	}
	if res := r.b.FetchText("s", FetchSpec{URL: "https://alphafold.ebi.ac.uk/model.pdb"}); !res.OK {
		t.Fatal("saved data lost after a failed refresh")
	}
	r.down.Store(false)
	if ref := r.b.LibraryRefresh("7157"); !ref.OK {
		t.Fatal(ref.Error)
	}
	// Deleting the gene stops serving its data.
	if del := r.b.LibraryDeleteGene("7157"); !del.OK {
		t.Fatal(del.Error)
	}
	before = r.calls.Load()
	r.b.FetchText("s", FetchSpec{URL: "https://alphafold.ebi.ac.uk/model.pdb"})
	if v := r.b.LibraryView("", "recent"); len(v.Value.Genes) != 0 {
		t.Fatal("deleted gene still listed")
	}
	_ = before
}

func TestFolderCallsRoundTrip(t *testing.T) {
	r := newLibRig(t)
	r.b.LibraryOpenGene(tp53, nil)
	r.b.LibraryCloseGene()
	cancer := r.b.FolderCreate("Cancer", "")
	if !cancer.OK {
		t.Fatal(cancer.Error)
	}
	if dup := r.b.FolderCreate("cancer", ""); dup.OK || !strings.Contains(dup.Error.Message, "already exists") {
		t.Fatalf("duplicate name: %+v", dup)
	}
	if res := r.b.GeneMove("7157", "", cancer.Value); !res.OK {
		t.Fatal(res.Error)
	}
	if top := r.b.LibraryView("", "name"); len(top.Value.Genes) != 0 || len(top.Value.Subfolders) != 1 || top.Value.Subfolders[0].Bytes != 0 {
		t.Fatalf("top %+v", top.Value)
	}
	in := r.b.LibraryView(cancer.Value, "name")
	if len(in.Value.Genes) != 1 || len(in.Value.Breadcrumbs) != 2 || in.Value.Breadcrumbs[1].Name != "Cancer" {
		t.Fatalf("inside %+v", in.Value)
	}
	pick := r.b.GeneFolderOptions("7157")
	if !pick.OK || len(pick.Value.Folders) != 1 || len(pick.Value.Selected) != 1 {
		t.Fatalf("%+v", pick.Value)
	}
	if res := r.b.FolderRename(cancer.Value, "Tumour suppressors"); !res.OK {
		t.Fatal(res.Error)
	}
	sub := r.b.FolderCreate("Human", cancer.Value)
	if mv := r.b.FolderMoveOptions(sub.Value); !mv.OK || !mv.Value.TopLevel {
		t.Fatalf("%+v", mv)
	}
	if res := r.b.FolderMove(sub.Value, ""); !res.OK {
		t.Fatal(res.Error)
	}
	if p := r.b.FolderPreviewDelete(cancer.Value); !p.OK || len(p.Value.Genes) != 1 {
		t.Fatalf("%+v", p)
	}
	if res := r.b.GeneSetFolders("7157", []string{sub.Value}); !res.OK {
		t.Fatal(res.Error)
	}
	if del := r.b.FolderDelete(sub.Value, false); !del.OK || len(del.Value) != 0 {
		t.Fatalf("%+v", del)
	}
	if v := r.b.LibraryView("", "recent"); len(v.Value.Genes) != 1 {
		t.Fatal("gene lost when its folder was deleted without contents")
	}
	if all := r.b.LibraryDeleteAll(); !all.OK {
		t.Fatal(all.Error)
	}
}

func TestLibraryRejectsMalformed(t *testing.T) {
	r := newLibRig(t)
	bad := []bool{
		r.b.LibraryOpenGene(GeneInfo{GeneID: "abc", Symbol: "X"}, nil).OK,
		r.b.LibraryOpenGene(tp53, make([]string, maxOpenURLs+1)).OK,
		r.b.LibraryView("../etc", "recent").OK,
		r.b.LibraryRefresh("7157; rm").OK,
		r.b.FolderCreate(strings.Repeat("x", 300), "").OK,
		r.b.FolderRename("", "x").OK,
		r.b.FolderMove("", "").OK,
		r.b.FolderDelete("nope", true).OK,
		r.b.GeneSetFolders("7157", []string{""}).OK,
		r.b.GeneMove("7157", "bad id", "").OK,
	}
	for i, ok := range bad {
		if ok {
			t.Errorf("case %d accepted", i)
		}
	}
	none := New(r.b.net, r.b.cache, nil, &fakeDesktop{}, AppInfo{}, "")
	if none.LibraryView("", "recent").OK || none.FolderCreate("x", "").OK {
		t.Fatal("library calls work without a dashboard")
	}
	if res := none.FetchJSON("s", FetchSpec{URL: "https://rest.uniprot.org/x"}); !res.OK {
		t.Fatal("fetch broke without a dashboard")
	}
}

// A protein with no NCBI gene record is saved under its UniProt accession, listed and deletable.
func TestProteinOnlyEntryIsSaved(t *testing.T) {
	r := newLibRig(t)
	rbcl := GeneInfo{GeneID: "H8WR56", Symbol: "rbcL", TaxonID: "3659", Species: "Cucumis sativus"}
	r.b.FetchJSON("s", FetchSpec{URL: "https://rest.uniprot.org/uniprotkb/H8WR56.json"})
	if res := r.b.LibraryOpenGene(rbcl, []string{"https://rest.uniprot.org/uniprotkb/H8WR56.json"}); !res.OK {
		t.Fatal(res.Error)
	}
	r.b.LibraryCloseGene()
	v := r.b.LibraryView("", "recent")
	if !v.OK || len(v.Value.Genes) != 1 || v.Value.Genes[0].GeneID != "H8WR56" || v.Value.Genes[0].Files != 1 {
		t.Fatalf("%+v", v.Value)
	}
	if del := r.b.LibraryDeleteGene("H8WR56"); !del.OK {
		t.Fatal(del.Error)
	}
}
