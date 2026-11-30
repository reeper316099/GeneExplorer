package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// These tests check the Go data layer and gene logic against what the TypeScript code returns for the
// same inputs (testdata/ts-core.json, written by tools/go-port-bench/dump-ts-core.ts). Values are
// compared as SHA-256 of canonical JSON (keys sorted); set GO_CORE_DUMP=dir to write Go's outputs.

// fixtureDir holds the recorded API responses shared with the TypeScript tests.
var fixtureDir = filepath.Join("..", "..", "..", "tests", "fixtures", "api")

// outcome mirrors the dump's {ok, hash | kind, message}.
type outcome struct {
	OK      bool   `json:"ok"`
	Hash    string `json:"hash,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Message string `json:"message,omitempty"`
}

// tsCore is the dump file.
type tsCore struct {
	Meta  netclient.Meta `json:"meta"`
	Parse []struct {
		Fixture string  `json:"fixture"`
		Parser  string  `json:"parser"`
		Result  outcome `json:"result"`
	} `json:"parse"`
	Mutations []struct {
		Fixture string            `json:"fixture"`
		Parser  string            `json:"parser"`
		Path    []json.RawMessage `json:"path"`
		Op      string            `json:"op"`
		Result  outcome           `json:"result"`
	} `json:"mutations"`
	URLs []struct {
		Fn   string            `json:"fn"`
		Args []json.RawMessage `json:"args"`
		URL  string            `json:"url"`
	} `json:"urls"`
	Classify []struct {
		Input  string          `json:"input"`
		Result json.RawMessage `json:"result"`
	} `json:"classify"`
	Resolve []struct {
		Input     string                        `json:"input"`
		Taxon     int64                         `json:"taxon"`
		Overrides map[string]netclient.AppError `json:"overrides"`
		Result    outcome                       `json:"result"`
		Requested []string                      `json:"requested"`
	} `json:"resolve"`
	Loaders []struct {
		Fn        string            `json:"fn"`
		Args      []json.RawMessage `json:"args"`
		Result    outcome           `json:"result"`
		Requested []string          `json:"requested"`
	} `json:"loaders"`
	Compare []struct {
		Label string `json:"label"`
		Hash  string `json:"hash"`
	} `json:"compare"`
	Overlay []struct {
		Label     string  `json:"label"`
		Pair      string  `json:"pair"`
		Threshold float64 `json:"threshold"`
		Hash      string  `json:"hash"`
	} `json:"overlay"`
	JSNum struct {
		Number []struct {
			Input string `json:"input"`
			Value string `json:"value"`
		} `json:"number"`
		ToFixed []struct {
			Value  float64 `json:"value"`
			Digits int     `json:"digits"`
			Text   string  `json:"text"`
		} `json:"toFixed"`
		String []struct {
			Value float64 `json:"value"`
			Text  string  `json:"text"`
		} `json:"string"`
		Encode []struct{ Input, Text string } `json:"encode"`
		Upper  []struct{ Input, Text string } `json:"upper"`
		Trim   []struct{ Input, Text string } `json:"trim"`
		Length []struct {
			Input  string `json:"input"`
			Length int    `json:"length"`
		} `json:"length"`
	} `json:"jsnum"`
}

var (
	dumpOnce sync.Once
	dump     tsCore
	dumpErr  error
)

// loadDump reads the TypeScript results once.
func loadDump(t *testing.T) *tsCore {
	t.Helper()
	dumpOnce.Do(func() {
		raw, err := os.ReadFile(filepath.Join("testdata", "ts-core.json"))
		if err == nil {
			err = json.Unmarshal(raw, &dump)
		}
		dumpErr = err
	})
	if dumpErr != nil {
		t.Fatal(dumpErr)
	}
	return &dump
}

// canonical encodes v as JSON with sorted keys, no HTML escaping, like the dump's canon().
func canonical(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		panic(err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(generic); err != nil {
		panic(err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

// hashOf hashes the canonical JSON; with GO_CORE_DUMP set it also writes the JSON there.
func hashOf(v any, label string) string {
	text := canonical(v)
	if dir := os.Getenv("GO_CORE_DUMP"); dir != "" {
		name := strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-' {
				return r
			}
			return '_'
		}, label)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, name[:min(len(name), 150)]+".json"), text, 0o644)
	}
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// result turns a Go value and error into an outcome.
func result(v any, err error, label string) outcome {
	if err != nil {
		e := netclient.AsAppError(err)
		return outcome{Kind: string(e.Kind), Message: e.Message}
	}
	return outcome{OK: true, Hash: hashOf(v, label)}
}

// fixtureFetcher answers from the recorded responses, like tests/helpers/fixture-transport.ts.
type fixtureFetcher struct {
	byURL     map[string]fixtureEntry
	overrides map[string]netclient.AppError
	mu        sync.Mutex
	requested []string
}

// fixtureEntry is one recorded response.
type fixtureEntry struct {
	URL        string `json:"url"`
	File       string `json:"file"`
	RecordedAt string `json:"recordedAt"`
}

// newFixtureFetcher loads the index of recorded responses.
func newFixtureFetcher(t testing.TB, overrides map[string]netclient.AppError) *fixtureFetcher {
	raw, err := os.ReadFile(filepath.Join(fixtureDir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx struct{ Entries []fixtureEntry }
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	f := &fixtureFetcher{byURL: map[string]fixtureEntry{}, overrides: overrides}
	for _, e := range idx.Entries {
		f.byURL[e.URL] = e
	}
	return f
}

// Fetch implements api.Fetcher.
func (f *fixtureFetcher) Fetch(_ context.Context, _, url string, _ netclient.FetchKind) (netclient.Result, error) {
	f.mu.Lock()
	f.requested = append(f.requested, url)
	f.mu.Unlock()
	if e, ok := f.overrides[url]; ok {
		return netclient.Result{}, &e
	}
	e, ok := f.byURL[url]
	if !ok {
		return netclient.Result{}, &netclient.AppError{Kind: netclient.NotFound, Message: "No recorded fixture for " + url}
	}
	body, err := os.ReadFile(filepath.Join(fixtureDir, e.File))
	if err != nil {
		return netclient.Result{}, err
	}
	at, err := time.Parse(time.RFC3339Nano, e.RecordedAt)
	if err != nil {
		return netclient.Result{}, err
	}
	return netclient.Result{Text: string(body), Meta: netclient.Meta{URL: url, FetchedAt: at.UnixMilli(), Bytes: jsnum.Len(string(body))}}, nil
}

// goParsers are the Go parsers under the names the dump uses.
func goParsers(m api.Meta) map[string]func([]byte) (any, error) {
	wrap := func(v any, err error) (any, error) { return v, err }
	return map[string]func([]byte) (any, error){
		"uniprotEntry":     func(r []byte) (any, error) { return wrap(api.ParseUniProtEntry(r, m)) },
		"uniprotSearch":    func(r []byte) (any, error) { return wrap(api.ParseUniProtSearch(r, m)) },
		"uniprotTaxonomy":  func(r []byte) (any, error) { return wrap(api.ParseUniProtTaxonomy(r, m)) },
		"ncbiGenes":        func(r []byte) (any, error) { return wrap(api.ParseNcbiGenes(r, m)) },
		"ncbiOrthologs":    func(r []byte) (any, error) { return wrap(api.ParseNcbiOrthologs(r, m)) },
		"ncbiTaxon":        func(r []byte) (any, error) { return wrap(api.ParseNcbiTaxon(r)) },
		"ncbiTaxonSuggest": func(r []byte) (any, error) { return wrap(api.ParseNcbiTaxonSuggest(r, m)) },
		"ncbiTaxa": func(r []byte) (any, error) {
			order, by, err := api.ParseNcbiTaxa(r)
			if err != nil {
				return nil, err
			}
			pairs := [][2]any{}
			for _, id := range order {
				pairs = append(pairs, [2]any{id, by[id]})
			}
			return pairs, nil
		},
		"ncbiProducts":            func(r []byte) (any, error) { return wrap(api.ParseNcbiProducts(r, "7157", m)) },
		"ncbiSequenceReport":      func(r []byte) (any, error) { return wrap(api.ParseNcbiSequenceReport(r, "NC_000017.11")) },
		"ncbiSequenceReportEcoli": func(r []byte) (any, error) { return wrap(api.ParseNcbiSequenceReport(r, "NC_000913.3")) },
		"alphafoldP04637":         func(r []byte) (any, error) { return wrap(api.ParseAlphaFoldModels(r, "P04637", m)) },
		"alphafoldP00722":         func(r []byte) (any, error) { return wrap(api.ParseAlphaFoldModels(r, "P00722", m)) },
		"orthodbSearch":           func(r []byte) (any, error) { return wrap(api.ParseOrthoDBSearch(r, m)) },
		"orthodbOrthologs":        func(r []byte) (any, error) { return wrap(api.ParseOrthoDBOrthologs(r, "742841at7742", m)) },
		"orthodbGroup":            func(r []byte) (any, error) { return wrap(api.ParseOrthoDBGroup(r, m)) },
	}
}

// readFixture reads a recorded response.
func readFixture(t testing.TB, name string) []byte {
	raw, err := os.ReadFile(filepath.Join(fixtureDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestParsersMatchTypeScript runs every recorded response through every parser.
func TestParsersMatchTypeScript(t *testing.T) {
	d := loadDump(t)
	parsers := goParsers(d.Meta)
	msgDiff := 0
	for i, c := range d.Parse {
		if underRace && i%8 != 0 {
			continue
		}
		raw := readFixture(t, c.Fixture+".json")
		v, err := parsers[c.Parser](raw)
		got := result(v, err, "parse-"+c.Fixture+"-"+c.Parser)
		if got.OK != c.Result.OK || got.Hash != c.Result.Hash || got.Kind != c.Result.Kind {
			t.Errorf("%s via %s: Go %+v, TypeScript %+v", c.Fixture, c.Parser, got, c.Result)
		}
		if got.Message != c.Result.Message {
			msgDiff++
			t.Errorf("%s via %s message:\n  Go %s\n  TS %s", c.Fixture, c.Parser, got.Message, c.Result.Message)
		}
	}
	t.Logf("%d parser runs; %d error messages worded differently", len(d.Parse), msgDiff)
}

// applyMutation changes one path of a decoded JSON value like the dump's mutate().
func applyMutation(root any, path []json.RawMessage, op string) any {
	values := map[string]any{"null": nil, "number": 123.0, "string": "x", "array": []any{}, "object": map[string]any{}, "bool": true}
	var set func(v any, i int) any
	set = func(v any, i int) any {
		var key string
		var index int
		isIndex := json.Unmarshal(path[i], &index) == nil
		if !isIndex {
			_ = json.Unmarshal(path[i], &key)
		}
		last := i == len(path)-1
		switch x := v.(type) {
		case []any:
			if last {
				if op == "delete" {
					return slices.Delete(slices.Clone(x), index, index+1)
				}
				x[index] = values[op]
				return x
			}
			x[index] = set(x[index], i+1)
			return x
		case map[string]any:
			if last {
				if op == "delete" {
					delete(x, key)
				} else {
					x[key] = values[op]
				}
				return x
			}
			x[key] = set(x[key], i+1)
			return x
		}
		panic(fmt.Sprintf("bad path at %d", i))
	}
	return set(root, 0)
}

// TestMutatedResponsesMatchTypeScript feeds broken responses (missing fields, nulls, wrong types).
func TestMutatedResponsesMatchTypeScript(t *testing.T) {
	d := loadDump(t)
	parsers := goParsers(d.Meta)
	msgDiff := 0
	for i, c := range d.Mutations {
		if underRace && i%8 != 0 {
			continue
		}
		var v any
		if err := json.Unmarshal(readFixture(t, c.Fixture+".json"), &v); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(applyMutation(v, c.Path, c.Op))
		if err != nil {
			t.Fatal(err)
		}
		pv, perr := parsers[c.Parser](raw)
		got := result(pv, perr, fmt.Sprintf("mut-%s-%d", c.Fixture, i))
		if got.OK != c.Result.OK || got.Hash != c.Result.Hash || got.Kind != c.Result.Kind {
			t.Errorf("%s %s at %s: Go %+v, TypeScript %+v", c.Fixture, c.Op, joinPath(c.Path), got, c.Result)
		}
		if got.Message != c.Result.Message {
			msgDiff++
			t.Errorf("message %s %s at %s:\n  Go: %s\n  TS: %s", c.Fixture, c.Op, joinPath(c.Path), got.Message, c.Result.Message)
		}
	}
	t.Logf("%d mutations; %d error messages worded differently", len(d.Mutations), msgDiff)
}

// joinPath prints a mutation path.
func joinPath(p []json.RawMessage) string {
	parts := make([]string, len(p))
	for i, x := range p {
		parts[i] = strings.Trim(string(x), `"`)
	}
	return strings.Join(parts, ".")
}

// TestURLsMatchTypeScript checks every URL builder.
func TestURLsMatchTypeScript(t *testing.T) {
	d := loadDump(t)
	for _, c := range d.URLs {
		str := func(i int) string {
			var s string
			_ = json.Unmarshal(c.Args[i], &s)
			return s
		}
		tax := func(i int) ids.TaxonID {
			var n int64
			_ = json.Unmarshal(c.Args[i], &n)
			return ids.TaxonID(n)
		}
		taxa := func(i int) []ids.TaxonID {
			var ns []ids.TaxonID
			_ = json.Unmarshal(c.Args[i], &ns)
			return ns
		}
		var got string
		switch c.Fn {
		case "uniprotSearchSymbol":
			got = api.URLUniProtSearchSymbol(str(0), tax(1))
		case "uniprotTaxonomySearch":
			got = api.URLUniProtTaxonomySearch(str(0))
		case "ncbiGeneBySymbol":
			got = api.URLNcbiGeneBySymbol(str(0), tax(1))
		case "uniprotSearchText":
			got = api.URLUniProtSearchText(str(0), tax(1))
		case "uniprotSearchSymbolAny":
			got = api.URLUniProtSearchSymbolAny(str(0))
		case "uniprotIsoformFasta":
			got = api.URLUniProtIsoformFasta(str(0))
		case "ncbiGeneByAccession":
			got = api.URLNcbiGeneByAccession(str(0))
		case "ncbiTaxonSuggest":
			got = api.URLNcbiTaxonSuggest(str(0))
		case "ncbiSequenceReport":
			got = api.URLNcbiSequenceReport(str(0), str(1))
		case "uniprotEntry":
			got = api.URLUniProtEntry(ids.UniProtAccession(str(0)))
		case "ncbiGeneById":
			got = api.URLNcbiGeneByID(ids.NcbiGeneID(str(0)))
		case "ncbiProductReport":
			got = api.URLNcbiProductReport(ids.NcbiGeneID(str(0)))
		case "uniprotSearchGeneId":
			got = api.URLUniProtSearchGeneID(ids.NcbiGeneID(str(0)))
		case "uniprotSearchEnsembl":
			got = api.URLUniProtSearchEnsembl(ids.EnsemblGeneID(str(0)))
		case "ncbiOrthologs":
			got = api.URLNcbiOrthologs(ids.NcbiGeneID(str(0)), taxa(1))
		case "ncbiTaxon":
			got = api.URLNcbiTaxon(tax(0))
		case "ncbiTaxa":
			got = api.URLNcbiTaxa(taxa(0))
		case "alphafoldPrediction":
			got = api.URLAlphaFoldPrediction(ids.UniProtAccession(str(0)))
		case "orthodbSearch":
			got = api.URLOrthoDBSearch(ids.UniProtAccession(str(0)), tax(1))
		case "orthodbGroup":
			got = api.URLOrthoDBGroup(ids.OrthoDBGroupID(str(0)))
		case "orthodbOrthologs":
			got = api.URLOrthoDBOrthologs(ids.OrthoDBGroupID(str(0)), taxa(1))
		default:
			t.Fatalf("unknown URL builder %s", c.Fn)
		}
		if got != c.URL {
			t.Errorf("%s%s:\n  Go %s\n  TS %s", c.Fn, c.Args, got, c.URL)
		}
	}
}

// TestClassifyMatchesTypeScript checks query classification, including Unicode and length edge cases.
func TestClassifyMatchesTypeScript(t *testing.T) {
	d := loadDump(t)
	for _, c := range d.Classify {
		var want any
		_ = json.Unmarshal(c.Result, &want)
		if got := canonical(ClassifyQuery(c.Input)); !bytes.Equal(got, canonical(want)) {
			t.Errorf("%q: Go %s, TypeScript %s", c.Input, got, canonical(want))
		}
	}
}

// TestResolveMatchesTypeScript runs gene lookups through the recorded responses.
func TestResolveMatchesTypeScript(t *testing.T) {
	d := loadDump(t)
	for _, c := range d.Resolve {
		f := newFixtureFetcher(t, c.Overrides)
		r, err := Resolve(api.NewClient(context.Background(), f, "t"), c.Input, ids.TaxonID(c.Taxon))
		got := result(r, err, fmt.Sprintf("resolve-%s-%d", c.Input, c.Taxon))
		if got != c.Result {
			t.Errorf("resolve %q (taxon %d): Go %+v, TypeScript %+v", c.Input, c.Taxon, got, c.Result)
		}
		if !reflect.DeepEqual(orEmptyStrings(f.requested), orEmptyStrings(c.Requested)) {
			t.Errorf("resolve %q requests:\n  Go %v\n  TS %v", c.Input, f.requested, c.Requested)
		}
	}
}

// orEmptyStrings treats nil and empty alike.
func orEmptyStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// TestLoadersMatchTypeScript runs the panel loaders through the recorded responses.
func TestLoadersMatchTypeScript(t *testing.T) {
	d := loadDump(t)
	old := now
	now = func() int64 { return 1_800_000_000_000 }
	defer func() { now = old }()
	for _, c := range d.Loaders {
		var a0, a1 string
		_ = json.Unmarshal(c.Args[0], &a0)
		f := newFixtureFetcher(t, nil)
		cl := api.NewClient(context.Background(), f, "t")
		var v any
		var err error
		switch c.Fn {
		case "structure":
			var i int
			_ = json.Unmarshal(c.Args[1], &i)
			v, err = LoadStructure(cl, ids.UniProtAccession(a0), i)
		case "ncbiOrthologs":
			v, err = LoadNcbiOrthologs(cl, ids.NcbiGeneID(a0))
		case "orthodb":
			_ = json.Unmarshal(c.Args[1], &a1)
			v, err = LoadOrthoDB(cl, ids.UniProtAccession(a0), ids.OrthoDBGroupID(a1))
		}
		got := result(v, err, fmt.Sprintf("%s-%s-%s", c.Fn, a0, a1))
		if got != c.Result {
			t.Errorf("%s %s: Go %+v, TypeScript %+v", c.Fn, c.Args, got, c.Result)
		}
		gotReq, wantReq := slices.Clone(f.requested), slices.Clone(c.Requested)
		slices.Sort(gotReq) // OrthoDB group details and members are fetched at the same time
		slices.Sort(wantReq)
		if !reflect.DeepEqual(orEmptyStrings(gotReq), orEmptyStrings(wantReq)) {
			t.Errorf("%s %s requests:\n  Go %v\n  TS %v", c.Fn, c.Args, f.requested, c.Requested)
		}
	}
}

// fixtureProtein parses a recorded UniProt entry.
func fixtureProtein(t testing.TB, name string, m api.Meta) domain.ProteinRecord {
	p, err := api.ParseUniProtEntry(readFixture(t, name+".json"), m)
	if err != nil || p.Record == nil {
		t.Fatalf("%s: %v", name, err)
	}
	return *p.Record
}

// fixtureResidues parses a recorded AlphaFold model.
func fixtureResidues(t testing.TB, file string) []bio.Residue {
	r, _, err := bio.ParseResidues(string(readFixture(t, file)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// fixtureModel returns the first AlphaFold model of a recorded prediction list.
func fixtureModel(t testing.TB, name string, acc ids.UniProtAccession, m api.Meta) *domain.StructureRecord {
	list, err := api.ParseAlphaFoldModels(readFixture(t, name+".json"), acc, m)
	if err != nil || len(list) == 0 {
		t.Fatalf("%s: %v", name, err)
	}
	return &list[0]
}

// TestCompareAndOverlayMatchTypeScript checks the comparison and structure overlay.
func TestCompareAndOverlayMatchTypeScript(t *testing.T) {
	d := loadDump(t)
	m := d.Meta
	human := fixtureProtein(t, "uniprot-tp53-entry", m)
	mouse := fixtureProtein(t, "uniprot-entry-mouse-p53", m)
	lacz := fixtureProtein(t, "uniprot-entry-lacz", m)
	resHuman := fixtureResidues(t, "alphafold-tp53-model.pdb")
	resMouse := fixtureResidues(t, "alphafold-mouse-p53-model.pdb")
	resLacz := fixtureResidues(t, "alphafold-lacz-model.pdb")
	calls, err := api.ParseNcbiOrthologs(readFixture(t, "ncbi-orthologs-tp53-mouse.json"), m)
	if err != nil {
		t.Fatal(err)
	}
	cut90, cut0 := 90.0, 0.0
	cases := map[string]func() CompareModel{
		"human-mouse plain": func() CompareModel {
			return BuildComparison(CompareSide{Protein: human}, CompareSide{Protein: mouse}, CompareOptions{})
		},
		"human-mouse calls": func() CompareModel {
			return BuildComparison(CompareSide{Protein: human}, CompareSide{Protein: mouse}, CompareOptions{OrthologCalls: calls})
		},
		"human-mouse structures": func() CompareModel {
			return BuildComparison(
				CompareSide{Protein: human, Structure: fixtureModel(t, "alphafold-tp53", "P04637", m), Residues: resHuman},
				CompareSide{Protein: mouse, Structure: fixtureModel(t, "alphafold-mouse-p53", "P02340", m), Residues: resMouse},
				CompareOptions{OrthologCalls: calls, PlddtCutoff: &cut90})
		},
		"human-lacz": func() CompareModel {
			return BuildComparison(CompareSide{Protein: human, Residues: resHuman}, CompareSide{Protein: lacz, Residues: resLacz}, CompareOptions{})
		},
		"given failed alignment": func() CompareModel {
			return BuildComparison(CompareSide{Protein: human}, CompareSide{Protein: mouse}, CompareOptions{Alignment: &AlignResult{Reason: "too_large", Message: "Too big."}})
		},
		"same protein": func() CompareModel {
			return BuildComparison(CompareSide{Protein: human, Residues: resHuman}, CompareSide{Protein: human, Residues: resHuman}, CompareOptions{PlddtCutoff: &cut0})
		},
	}
	for _, c := range d.Compare {
		build, ok := cases[c.Label]
		if !ok {
			t.Fatalf("no Go case for %q", c.Label)
		}
		if got := hashOf(build(), "compare-"+c.Label); got != c.Hash {
			t.Errorf("compare %q differs from TypeScript", c.Label)
		}
	}
	hm := AlignDefault(human.Value.Sequence, mouse.Value.Sequence)
	hl := AlignDefault(human.Value.Sequence, lacz.Value.Sequence)
	for _, c := range d.Overlay {
		var o OverlayResult
		switch c.Pair {
		case "human-mouse":
			o = BuildOverlay(hm.Alignment, resHuman, resMouse, c.Threshold)
		case "human-lacz":
			o = BuildOverlay(hl.Alignment, resHuman, resLacz, c.Threshold)
		case "none":
			o = BuildOverlay(nil, resHuman, resMouse, c.Threshold)
		case "human-mouse-empty":
			o = BuildOverlay(hm.Alignment, nil, resMouse, c.Threshold)
		}
		if got := hashOf(o, "overlay-"+c.Label); got != c.Hash {
			t.Errorf("overlay %q differs from TypeScript", c.Label)
		}
	}
}

// TestJSRulesMatchJavaScript checks the copied JavaScript number and string rules against Node.
func TestJSRulesMatchJavaScript(t *testing.T) {
	d := loadDump(t)
	for _, c := range d.JSNum.Number {
		if got := jsnum.String(jsnum.Number(c.Input)); got != c.Value {
			t.Errorf("Number(%q) = %s, JavaScript %s", c.Input, got, c.Value)
		}
	}
	for _, c := range d.JSNum.ToFixed {
		if got := jsnum.ToFixed(c.Value, c.Digits); got != c.Text {
			t.Errorf("(%v).toFixed(%d) = %s, JavaScript %s", c.Value, c.Digits, got, c.Text)
		}
	}
	for _, c := range d.JSNum.String {
		if got := jsnum.String(c.Value); got != c.Text {
			t.Errorf("String(%v) = %s, JavaScript %s", c.Value, got, c.Text)
		}
	}
	for _, c := range d.JSNum.Encode {
		if got := jsnum.EncodeURIComponent(c.Input); got != c.Text {
			t.Errorf("encodeURIComponent(%q) = %s, JavaScript %s", c.Input, got, c.Text)
		}
	}
	for _, c := range d.JSNum.Upper {
		if got := jsnum.Upper(c.Input); got != c.Text {
			t.Errorf("toUpperCase(%q) = %q, JavaScript %q", c.Input, got, c.Text)
		}
	}
	for _, c := range d.JSNum.Trim {
		if got := jsnum.Trim(c.Input); got != c.Text {
			t.Errorf("trim(%q) = %q, JavaScript %q", c.Input, got, c.Text)
		}
	}
	for _, c := range d.JSNum.Length {
		if got := jsnum.Len(c.Input); got != c.Length {
			t.Errorf("length(%q) = %d, JavaScript %d", c.Input, got, c.Length)
		}
	}
	if math.IsNaN(jsnum.Number("x")) != true {
		t.Error("Number(x) should be NaN")
	}
}
