package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
)

// The UI's unit tests (Vitest, in CI) need real records, but parsing now happens in Go. `devtool
// records` writes the Go parsers' output for a few recorded responses to tests/fixtures/records, and
// TestRecordsAreUpToDate fails when those files no longer match what Go produces.

// recordsDir is where the parsed records go, relative to goport/.
var recordsDir = filepath.Join("..", "tests", "fixtures", "records")

// recordMeta is the fixed fetch metadata the UI tests expect (tests/helpers/fixtures.ts meta()).
var recordMeta = api.Meta{URL: "https://example.test/fixture", FetchedAt: 1_700_000_000_000}

// buildRecords returns every record file's name and its JSON.
func buildRecords() (map[string][]byte, error) {
	read := func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(fixtures, name)) }
	type job struct {
		out   string
		input string
		parse func([]byte) (any, error)
	}
	wrap := func(v any, err error) (any, error) { return v, err }
	jobs := []job{
		{"uniprot-tp53-entry", "uniprot-tp53-entry.json", func(r []byte) (any, error) { return wrap(api.ParseUniProtEntry(r, recordMeta)) }},
		{"uniprot-entry-mouse-p53", "uniprot-entry-mouse-p53.json", func(r []byte) (any, error) { return wrap(api.ParseUniProtEntry(r, recordMeta)) }},
		{"ncbi-gene-human-tp53", "ncbi-gene-human-tp53.json", func(r []byte) (any, error) { return wrap(api.ParseNcbiGenes(r, recordMeta)) }},
		{"ncbi-gene-mouse-trp53", "ncbi-gene-mouse-trp53.json", func(r []byte) (any, error) { return wrap(api.ParseNcbiGenes(r, recordMeta)) }},
		{"ncbi-orthologs-tp53", "ncbi-orthologs-tp53.json", func(r []byte) (any, error) { return wrap(api.ParseNcbiOrthologs(r, recordMeta)) }},
		{"ncbi-orthologs-tp53-all", "ncbi-orthologs-tp53-all.json", func(r []byte) (any, error) { return wrap(api.ParseNcbiOrthologs(r, recordMeta)) }},
		{"ncbi-product-tp53", "ncbi-product-tp53.json", func(r []byte) (any, error) { return wrap(api.ParseNcbiProducts(r, "7157", recordMeta)) }},
		{"ncbi-taxon-human", "ncbi-taxon-human.json", func(r []byte) (any, error) { return wrap(api.ParseNcbiTaxon(r)) }},
		{"orthodb-orthologs-tp53-all", "orthodb-orthologs-tp53-all.json", func(r []byte) (any, error) {
			return wrap(api.ParseOrthoDBOrthologs(r, "4289813at2759", recordMeta))
		}},
		{"alphafold-insulin", "alphafold-insulin.json", func(r []byte) (any, error) { return wrap(api.ParseAlphaFoldModels(r, "P01308", recordMeta)) }},
		{"alphafold-insulin-residues", "alphafold-insulin-model.pdb", func(r []byte) (any, error) {
			res, mean, err := bio.ParseResidues(string(r))
			return map[string]any{"residues": res, "meanBfactor": mean}, err
		}},
	}
	for i := range 7 {
		name := fmt.Sprintf("ncbi-taxa-tp53-batch%d", i)
		jobs = append(jobs, job{name, name + ".json", func(r []byte) (any, error) {
			order, by, err := api.ParseNcbiTaxa(r)
			pairs := make([][2]any, len(order))
			for j, id := range order {
				pairs[j] = [2]any{id, by[id]}
			}
			return pairs, err
		}})
	}
	out := map[string][]byte{}
	for _, j := range jobs {
		raw, err := read(j.input)
		if err != nil {
			return nil, err
		}
		v, err := j.parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", j.out, err)
		}
		if out[j.out+".json"], err = indent(v); err != nil {
			return nil, err
		}
	}
	aln, err := bio.AlignGlobal(context.Background(), "MKTAYIAKQRQISFVKSHFSRQ", "MKTAYIAQRQISFSHFSRQLL", bio.DefaultAlignOptions)
	if err != nil {
		return nil, err
	}
	if out["alignment-small.json"], err = indent(map[string]any{"ok": true, "alignment": aln}); err != nil {
		return nil, err
	}
	return out, nil
}

// indent encodes v as indented JSON with a final newline.
func indent(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	err := enc.Encode(v)
	return buf.Bytes(), err
}

// records writes the record files.
func records() error {
	files, err := buildRecords()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(recordsDir, 0o755); err != nil {
		return err
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(recordsDir, name), data, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%d record files written to %s\n", len(files), recordsDir)
	return nil
}
