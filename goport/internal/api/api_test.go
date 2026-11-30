package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// The full comparison with the TypeScript parsers is in internal/core/parity_test.go; these tests
// cover the checker itself and make sure no input can crash a parser.

var meta = Meta{URL: "https://example.test/x", FetchedAt: 1}

// parseAll runs every parser on raw; it only reports whether any of them panicked.
func parseAll(raw []byte) {
	_, _ = ParseUniProtEntry(raw, meta)
	_, _ = ParseUniProtSearch(raw, meta)
	_, _ = ParseUniProtTaxonomy(raw, meta)
	_, _ = ParseNcbiGenes(raw, meta)
	_, _ = ParseNcbiOrthologs(raw, meta)
	_, _ = ParseNcbiTaxon(raw)
	_, _, _ = ParseNcbiTaxa(raw)
	_, _ = ParseNcbiTaxonSuggest(raw, meta)
	_, _ = ParseNcbiProducts(raw, "7157", meta)
	_, _ = ParseNcbiSequenceReport(raw, "NC_000017.11")
	_, _ = ParseAlphaFoldModels(raw, "P04637", meta)
	_, _ = ParseOrthoDBSearch(raw, meta)
	_, _ = ParseOrthoDBOrthologs(raw, "742841at7742", meta)
	_, _ = ParseOrthoDBGroup(raw, meta)
}

func TestCheckerReportsLikeZod(t *testing.T) {
	cases := map[string]string{
		`[]`:                            "at (root): Invalid input: expected object, received array",
		`null`:                          "at (root): Invalid input: expected object, received null",
		`{}`:                            "at results: Invalid input: expected array, received undefined",
		`{"results":[null]}`:            "at results.0: Invalid input: expected object, received null",
		`{"results":[{}]}`:              "at results.0.entryType: Invalid input: expected string, received undefined",
		`{"results":[{"entryType":1}]}`: "at results.0.entryType: Invalid input: expected string, received number",
		`{"results":[{"entryType":"x","primaryAccession":"P04637","organism":null}]}`: "at results.0.organism: Invalid input: expected object, received null",
		`not json`: "at (root):",
	}
	for raw, want := range cases {
		_, err := ParseUniProtSearch([]byte(raw), meta)
		e := netclient.AsAppError(err)
		if err == nil || e.Kind != netclient.BadResponse || !strings.Contains(e.Message, want) {
			t.Errorf("%s: got %v, want message containing %q", raw, err, want)
		}
	}
	// Unknown fields are fine (the services add fields over time).
	if _, err := ParseUniProtSearch([]byte(`{"results":[],"extra":{"a":1}}`), meta); err != nil {
		t.Fatal(err)
	}
}

func TestOrthoDBAcceptsNullData(t *testing.T) {
	// OrthoDB answers data:null, bigdata:null when no group contains the protein.
	r, err := ParseOrthoDBSearch([]byte(`{"data":null,"bigdata":null}`), meta)
	if err != nil || len(r.Value) != 0 {
		t.Fatalf("got %v, %v", r, err)
	}
	if _, err := ParseOrthoDBSearch([]byte(`{"bigdata":null}`), meta); err == nil {
		t.Fatal("data is required (it may be null, but not absent)")
	}
}

func TestEmptyListsEncodeAsArrays(t *testing.T) {
	r, err := ParseNcbiGenes([]byte(`{"reports":[{"gene":{"gene_id":"1","symbol":"A","tax_id":"9606","taxname":"Homo sapiens","type":"PROTEIN_CODING"}}]}`), meta)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r)
	for _, f := range []string{`"chromosomes":[]`, `"locations":[]`, `"synonyms":[]`, `"go":[]`, `"warnings":[]`, `"swissProtAccessions":[]`} {
		if !strings.Contains(string(raw), f) {
			t.Errorf("missing %s in %s", f, raw)
		}
	}
}

// FuzzParsers feeds arbitrary bytes, seeded with the recorded responses, to every parser.
func FuzzParsers(f *testing.F) {
	dir := filepath.Join("..", "..", "..", "tests", "fixtures", "api")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") && e.Name() != "index.json" {
			if raw, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && len(raw) < 200_000 {
				f.Add(raw)
			}
		}
	}
	f.Add([]byte(`{"results":[null,{"entryType":"UniProtKB reviewed"}]}`))
	f.Fuzz(func(t *testing.T, raw []byte) { parseAll(raw) })
}

func TestInactiveDetectionUsesTheLastEntryType(t *testing.T) {
	inactive := `"primaryAccession":"P12345","inactiveReason":{"inactiveReasonType":"DELETED"}`
	for raw, want := range map[string]string{
		`{"entryType":"Inactive",` + inactive + `}`:                           "inactive",
		`{"a":[1,{"entryType":"x"}],"entryType":"Inactive",` + inactive + `}`: "inactive",
		`{"entryType":"Inactive","entryType":5,` + inactive + `}`:             "error",
		`{"entryType":5,"entryType":"Inactive",` + inactive + `}`:             "inactive",
		`{"x":{"entryType":"Inactive"},` + inactive + `}`:                     "error",
		`["entryType","Inactive"]`:                                            "error",
	} {
		r, err := ParseUniProtEntry([]byte(raw), meta)
		got := r.Kind
		if err != nil {
			got = "error"
		}
		if got != want {
			t.Errorf("%s: %s (%v)", raw, got, err)
		}
	}
}
