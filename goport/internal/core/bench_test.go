package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// The G4 benchmarks run the same workloads as tools/go-port-bench/g4.ts. Recorded responses are read
// into memory first, so no disk or network time is measured.

// memFetcher answers from responses held in memory (unknown URLs: not_found, like the test transport).
type memFetcher map[string]string

// Fetch implements api.Fetcher.
func (m memFetcher) Fetch(_ context.Context, _, url string, _ netclient.FetchKind) (netclient.Result, error) {
	text, ok := m[url]
	if !ok {
		return netclient.Result{}, &netclient.AppError{Kind: netclient.NotFound, Message: "No recorded fixture for " + url}
	}
	return netclient.Result{Text: text, Meta: netclient.Meta{URL: url, FetchedAt: 1}}, nil
}

// g4Data is everything the benchmarks need, loaded once.
type g4Data struct {
	files  []struct{ name, parser, text string }
	bodies memFetcher
}

// loadG4 reads the recorded responses and which parser each one is for.
func loadG4(b *testing.B) g4Data {
	b.Helper()
	d := loadDumpB(b)
	right := map[string]string{}
	for _, m := range d.Mutations {
		right[m.Fixture] = m.Parser
	}
	var g g4Data
	entries, err := os.ReadDir(fixtureDir)
	if err != nil {
		b.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || e.Name() == "index.json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(fixtureDir, e.Name()))
		if err != nil {
			b.Fatal(err)
		}
		name := strings.TrimSuffix(e.Name(), ".json")
		g.files = append(g.files, struct{ name, parser, text string }{name, right[name], string(raw)})
	}
	raw, err := os.ReadFile(filepath.Join(fixtureDir, "index.json"))
	if err != nil {
		b.Fatal(err)
	}
	var idx struct{ Entries []struct{ URL, File string } }
	if err := json.Unmarshal(raw, &idx); err != nil {
		b.Fatal(err)
	}
	g.bodies = memFetcher{}
	for _, e := range idx.Entries {
		body, err := os.ReadFile(filepath.Join(fixtureDir, e.File))
		if err != nil {
			b.Fatal(err)
		}
		g.bodies[e.URL] = string(body)
	}
	return g
}

// loadDumpB reads the TypeScript results file for a benchmark.
func loadDumpB(b *testing.B) *tsCore {
	b.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "ts-core.json"))
	if err != nil {
		b.Fatal(err)
	}
	var d tsCore
	if err := json.Unmarshal(raw, &d); err != nil {
		b.Fatal(err)
	}
	return &d
}

// BenchmarkG4ParseAll runs every recorded response through its parser.
func BenchmarkG4ParseAll(b *testing.B) {
	g := loadG4(b)
	parsers := goParsers(api.Meta{URL: "https://example.test/x", FetchedAt: 1})
	ok := 0
	for _, f := range g.files {
		if _, err := parsers[f.parser]([]byte(f.text)); err == nil {
			ok++
		}
	}
	b.ReportMetric(float64(ok), "parsed-ok")
	b.ResetTimer()
	for range b.N {
		for _, f := range g.files {
			_, _ = parsers[f.parser]([]byte(f.text))
		}
	}
}

// BenchmarkG4ParseLargest parses the largest response (all NCBI orthologs of TP53).
func BenchmarkG4ParseLargest(b *testing.B) {
	g := loadG4(b)
	raw := []byte(g.bodies["https://api.ncbi.nlm.nih.gov/datasets/v2/gene/id/7157/orthologs"])
	b.ResetTimer()
	for range b.N {
		_, _ = api.ParseNcbiOrthologs(raw, api.Meta{FetchedAt: 1})
	}
}

// g4Queries are the ten searches resolved in BenchmarkG4Resolve10.
var g4Queries = []struct {
	q     string
	taxon ids.TaxonID
}{{"TP53", 9606}, {"7157", 0}, {"P04637", 0}, {"P02340", 0}, {"NM_000546.6", 0}, {"lacZ", 511145}, {"COX1", 9606}, {"Z9Z9Z9", 0}, {"945006", 0}, {"22059", 0}}

// BenchmarkG4Resolve10 resolves ten searches through the recorded responses.
func BenchmarkG4Resolve10(b *testing.B) {
	g := loadG4(b)
	b.ResetTimer()
	for range b.N {
		for _, q := range g4Queries {
			_, _ = Resolve(api.NewClient(context.Background(), g.bodies, "b"), q.q, q.taxon)
		}
	}
}

// BenchmarkG4NcbiOrthologsTP53 loads NCBI's 668-species ortholog list with lineage groups.
func BenchmarkG4NcbiOrthologsTP53(b *testing.B) {
	g := loadG4(b)
	b.ResetTimer()
	for range b.N {
		_, _ = LoadNcbiOrthologs(api.NewClient(context.Background(), g.bodies, "b"), "7157")
	}
}

// BenchmarkG4OrthoDBTP53 loads OrthoDB's default group for P04637.
func BenchmarkG4OrthoDBTP53(b *testing.B) {
	g := loadG4(b)
	b.ResetTimer()
	for range b.N {
		_, _ = LoadOrthoDB(api.NewClient(context.Background(), g.bodies, "b"), "P04637", "")
	}
}

// g4Pair loads the human and mouse p53 inputs for the comparison and overlay benchmarks.
func g4Pair(b *testing.B, g g4Data) (CompareSide, CompareSide, AlignResult, []bio.Residue, []bio.Residue, string) {
	m := api.Meta{URL: "https://example.test/x", FetchedAt: 1}
	human := fixtureProtein(b, "uniprot-tp53-entry", m)
	mouse := fixtureProtein(b, "uniprot-entry-mouse-p53", m)
	resHuman := fixtureResidues(b, "alphafold-tp53-model.pdb")
	resMouse := fixtureResidues(b, "alphafold-mouse-p53-model.pdb")
	pdbMouse := string(readFixture(b, "alphafold-mouse-p53-model.pdb"))
	aln := AlignDefault(human.Value.Sequence, mouse.Value.Sequence)
	return CompareSide{Protein: human}, CompareSide{Protein: mouse}, aln, resHuman, resMouse, pdbMouse
}

// BenchmarkG4CompareHumanMouse builds the human/mouse p53 comparison (alignment given).
func BenchmarkG4CompareHumanMouse(b *testing.B) {
	g := loadG4(b)
	a, c, aln, _, _, _ := g4Pair(b, g)
	calls, err := api.ParseNcbiOrthologs([]byte(g.bodies["https://api.ncbi.nlm.nih.gov/datasets/v2/gene/id/7157/orthologs?taxon_filter=10090"]), api.Meta{FetchedAt: 1})
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		_ = BuildComparison(a, c, CompareOptions{OrthologCalls: calls, Alignment: &aln})
	}
}

// BenchmarkG4OverlaySlider21 redraws the overlay at thresholds 0, 5, ... 100 (dragging the slider).
func BenchmarkG4OverlaySlider21(b *testing.B) {
	g := loadG4(b)
	_, _, aln, ra, rb, pdbB := g4Pair(b, g)
	b.ResetTimer()
	for range b.N {
		for thr := 0.0; thr <= 100; thr += 5 {
			o := BuildOverlay(aln.Alignment, ra, rb, thr)
			if o.OK {
				_ = bio.TransformPDB(pdbB, o.Superposition.Rotation, o.Superposition.Translation)
			}
		}
	}
}
