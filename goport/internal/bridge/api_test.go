package bridge

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/dashboard"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
	"github.com/reeper316099/GeneExplorer/goport/internal/store"
)

// apiRig is a bridge whose network answers from the recorded responses, through the real network
// client and cache; offline makes every request fail.
type apiRig struct {
	b       *Bridge
	offline atomic.Bool
	calls   atomic.Int64
}

// newAPIRig builds the rig over tests/fixtures/api.
func newAPIRig(t *testing.T) *apiRig {
	t.Helper()
	dir := filepath.Join("..", "..", "..", "tests", "fixtures", "api")
	raw, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx struct {
		Entries []struct{ URL, File string }
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range idx.Entries {
		files[e.URL] = e.File
	}
	r := &apiRig{}
	c, err := cache.Open(cache.Options{Dir: t.TempDir(), MaxBytes: 64 << 20, MaxEntryBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	nc := netclient.New(netclient.Options{
		Doer: doerFunc(func(req *http.Request) (*http.Response, error) {
			r.calls.Add(1)
			if r.offline.Load() {
				return nil, errors.New("offline")
			}
			f, ok := files[req.URL.String()]
			if !ok {
				return &http.Response{StatusCode: 404, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), ContentLength: -1}, nil
			}
			body, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(body))), ContentLength: int64(len(body))}, nil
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

// decode reads an APIResult value into v, failing the test on an error result.
func decode(t *testing.T, r APIResult, v any) {
	t.Helper()
	if !r.OK {
		t.Fatalf("call failed: %+v", r.Error)
	}
	if err := json.Unmarshal(r.Value, v); err != nil {
		t.Fatal(err)
	}
}

func TestResolveThroughBridge(t *testing.T) {
	r := newAPIRig(t)
	res := r.b.Resolve("s1-1", "TP53", 9606)
	var v struct {
		Kind    string
		Gene    struct{ Value struct{ GeneID string } }
		Protein struct{ Value struct{ Accession string } }
	}
	decode(t, res, &v)
	if v.Kind != "resolved" || v.Gene.Value.GeneID != "7157" || v.Protein.Value.Accession != "P04637" {
		t.Fatalf("resolution = %+v", v)
	}
	if len(res.Fetched) != 2 || !strings.Contains(res.Fetched[0].URL, "/gene/symbol/TP53/taxon/9606") || !strings.Contains(res.Fetched[1].URL, "/uniprotkb/P04637.json") {
		t.Fatalf("fetched = %+v", res.Fetched)
	}
	// The JSON the UI gets has an empty fetched list, never null, on a call that fetched nothing.
	if got := asJSON(t, r.b.Resolve("s1-2", "", 0)); !strings.Contains(got, `"fetched":[]`) || !strings.Contains(got, `"kind":"unsupported"`) {
		t.Fatalf("empty search = %s", got)
	}
}

func TestDataMethodsRejectMalformedArguments(t *testing.T) {
	r := newAPIRig(t)
	for name, res := range map[string]APIResult{
		"request ID":   r.b.ApiGetUniProt("", "P04637"),
		"accession":    r.b.ApiGetUniProt("x", "not an accession"),
		"gene ID":      r.b.ApiGetNcbiGene("x", "12a"),
		"taxon":        r.b.ApiGetNcbiTaxon("x", -5),
		"taxon list":   r.b.ApiGetNcbiOrthologs("x", "7157", []int64{9606, 0}),
		"group":        r.b.ApiGetOrthoDbGroup("x", "742841"),
		"long text":    r.b.ApiSearchTaxa("x", strings.Repeat("a", 1001)),
		"resolve text": r.b.Resolve("x", strings.Repeat("a", 1001), 0),
		"compare":      r.b.Compare("x", json.RawMessage(`{"protein":5}`), json.RawMessage(`{}`), nil),
		"overlay URL":  r.b.Overlay("x", nil, "", "https://alphafold.ebi.ac.uk/x.pdb", 70),
	} {
		if res.OK || res.Error == nil || res.Error.Kind != netclient.InvalidRequest {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if calls := r.calls.Load(); calls != 0 {
		t.Fatalf("malformed calls reached the network %d times", calls)
	}
}

func TestOpenGeneDataIsSavedAndServedOffline(t *testing.T) {
	r := newAPIRig(t)
	if d := r.b.LibraryOpenGene(tp53, nil); !d.OK {
		t.Fatalf("open: %+v", d)
	}
	if res := r.b.LoadStructure("g-1", "P04637", 0); !res.OK {
		t.Fatalf("structure: %+v", res.Error)
	}
	r.b.LibraryCloseGene()
	r.offline.Store(true)
	if err := r.b.cache.Clear(); err != nil {
		t.Fatal(err)
	}
	again := r.b.LoadStructure("g-2", "P04637", 0)
	var v struct {
		Status string
		Data   struct {
			Residues []bio.Residue
			Pdb      string
		}
		FromCache bool
	}
	decode(t, again, &v)
	if v.Status != "ready" || len(v.Data.Residues) != 393 || !v.FromCache {
		t.Fatalf("offline structure: status %s, %d residues, fromCache %v", v.Status, len(v.Data.Residues), v.FromCache)
	}
}

func TestCompareAndOverlayThroughBridge(t *testing.T) {
	r := newAPIRig(t)
	var human, mouse struct {
		Status string
		Data   struct {
			Models []struct{ Value struct{ PdbURL string } }
		}
	}
	decode(t, r.b.LoadStructure("o-1", "P04637", 0), &human)
	decode(t, r.b.LoadStructure("o-2", "P02340", 0), &mouse)
	var pa, pb struct {
		Kind   string
		Record json.RawMessage
	}
	decode(t, r.b.ApiGetUniProt("o-3", "P04637"), &pa)
	decode(t, r.b.ApiGetUniProt("o-4", "P02340"), &pb)
	var seqA, seqB struct{ Value struct{ Sequence string } }
	_ = json.Unmarshal(pa.Record, &seqA)
	_ = json.Unmarshal(pb.Record, &seqB)
	aln := r.b.Align("o-5", seqA.Value.Sequence, seqB.Value.Sequence)
	if !aln.OK {
		t.Fatalf("align: %+v", aln)
	}

	before := r.calls.Load()
	res := r.b.Overlay("o-6", aln.Alignment, human.Data.Models[0].Value.PdbURL, mouse.Data.Models[0].Value.PdbURL, 70)
	var o struct {
		Overlay struct {
			OK            bool
			Used, Aligned int
			Superposition struct{ RMSD float64 }
		}
		MovedB string
	}
	decode(t, res, &o)
	if !o.Overlay.OK || o.Overlay.Used < 100 || !strings.Contains(o.MovedB, "ATOM  ") {
		t.Fatalf("overlay = %+v (moved %d bytes)", o.Overlay, len(o.MovedB))
	}
	if r.calls.Load() != before || len(res.Fetched) != 0 {
		t.Fatal("the overlay re-fetched structures the gene page had already loaded")
	}
	if bad := r.b.Overlay("o-7", aln.Alignment, "https://example.com/a.pdb", mouse.Data.Models[0].Value.PdbURL, 70); bad.OK || bad.Error.Kind != netclient.BlockedHost {
		t.Fatalf("overlay of an off-list host = %+v", bad)
	}

	side := func(rec json.RawMessage) json.RawMessage { return json.RawMessage(`{"protein":` + string(rec) + `}`) }
	var m struct {
		SameSpecies bool
		Alignment   struct{ OK bool }
		Orthology   struct{ Kind string }
		Warnings    []string
	}
	decode(t, r.b.Compare("o-8", side(pa.Record), side(pb.Record), json.RawMessage(`{}`)), &m)
	if m.SameSpecies || !m.Alignment.OK || m.Orthology.Kind != "not_reported" || len(m.Warnings) == 0 {
		t.Fatalf("comparison = %+v", m)
	}
}

// TestGoDataMethodsMatchTheUI keeps the UI's GoDataMethod list (src/shared/types.ts) and the bridge's
// data methods the same, both ways, and checks each takes a request ID first.
func TestGoDataMethodsMatchTheUI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "src", "shared", "types.ts"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "export type GoDataMethod =")
	end := strings.Index(text[start:], ";")
	if start < 0 || end < 0 {
		t.Fatal("GoDataMethod not found in types.ts")
	}
	ui := map[string]bool{}
	for _, part := range strings.Split(text[start:start+end], "'")[1:] {
		if name := strings.TrimSpace(part); name != "" && !strings.HasPrefix(name, "|") {
			ui[name] = true
		}
	}
	bt := reflect.TypeOf(&Bridge{})
	for name := range ui {
		m, ok := bt.MethodByName(name)
		if !ok {
			t.Errorf("UI lists %s, the bridge has no such method", name)
			continue
		}
		if m.Type.NumIn() < 2 || m.Type.In(1).Kind() != reflect.String || m.Type.NumOut() != 1 || m.Type.Out(0) != reflect.TypeOf(APIResult{}) {
			t.Errorf("%s must take a request ID first and return APIResult", name)
		}
	}
	for i := 0; i < bt.NumMethod(); i++ {
		m := bt.Method(i)
		if m.Type.NumOut() == 1 && m.Type.Out(0) == reflect.TypeOf(APIResult{}) && !ui[m.Name] {
			t.Errorf("bridge method %s is missing from GoDataMethod in types.ts", m.Name)
		}
	}
}

func TestOfflineSymbolSearchOpensTheSavedGene(t *testing.T) {
	r := newAPIRig(t)
	// Open TP53 the way the app does after a search: by gene ID, saving what its page loads.
	if res := r.b.Resolve("s-1", "TP53", 9606); !res.OK {
		t.Fatal(res.Error)
	}
	if d := r.b.LibraryOpenGene(tp53, nil); !d.OK {
		t.Fatal(d.Error)
	}
	if res := r.b.Resolve("s-2", "7157", 0); !res.OK {
		t.Fatal(res.Error)
	}
	r.b.LibraryCloseGene()
	if err := r.b.cache.Clear(); err != nil {
		t.Fatal(err)
	}
	r.b.net.SetOffline(true)

	var v struct {
		Kind  string
		Gene  struct{ Value struct{ GeneID string } }
		Notes []string
	}
	decode(t, r.b.Resolve("s-3", "tp53", 9606), &v)
	if v.Kind != "resolved" || v.Gene.Value.GeneID != "7157" || len(v.Notes) == 0 || !strings.Contains(v.Notes[len(v.Notes)-1], "saved copy") {
		t.Fatalf("offline symbol search = %+v", v)
	}
	// Other species, or online failures that are not about the connection, are not redirected.
	if res := r.b.Resolve("s-4", "TP53", 10090); res.OK {
		t.Fatal("matched a saved gene of another species")
	}
}
