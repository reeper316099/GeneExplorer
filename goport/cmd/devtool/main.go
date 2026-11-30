// Command devtool holds the developer tools that use the network or the science code directly, so none of
// them needs Node:
//
//	go run ./cmd/devtool record [-only a,b] [-add name -url URL -note "..." [-ext pdb]]
//	    re-records tests/fixtures/api from the live services (the URL list is tests/fixtures/api/index.json)
//	go run ./cmd/devtool smoke
//	    LIVE smoke test: looks up the test genes through the app's own Go code and asks every source for its part
//	go run ./cmd/devtool spotcheck
//	    writes the facts the app shows for the test genes (scratch/spotcheck-app.json) for tools/spotcheck.py
//	go run ./cmd/devtool crosscheck <in.json> <out.json>
//	    runs the app's aligner and superposition on inputs prepared by tools/crosscheck.py
//	go run ./cmd/devtool records
//	    writes the Go parsers' output for a few recorded responses to tests/fixtures/records, for the
//	    UI's unit tests (no network)
//
// Run from goport/. Every request goes through the app's network client (allowlist, rate limits) with a
// generic User-Agent.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/core"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// fixtures is where the recorded responses live, relative to goport/.
var fixtures = filepath.Join("..", "tests", "fixtures", "api")

// main dispatches to a subcommand.
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: devtool record|smoke|spotcheck|crosscheck|records ...")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "record":
		err = record(os.Args[2:])
	case "smoke":
		err = smoke()
	case "spotcheck":
		err = spotcheck()
	case "crosscheck":
		err = crosscheck(os.Args[2:])
	case "records":
		err = records()
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "devtool:", err)
		os.Exit(1)
	}
}

// liveClient is the app's network client over the real network, without a cache.
func liveClient(agent string) *netclient.Client {
	return netclient.New(netclient.Options{Doer: netclient.NewHTTPDoer(), UserAgent: agent})
}

// liveFetcher adapts the network client to api.Fetcher and times each request.
type liveFetcher struct {
	net   *netclient.Client
	timed map[string][]time.Duration // per host
}

// Fetch implements api.Fetcher.
func (f *liveFetcher) Fetch(ctx context.Context, requestID, u string, kind netclient.FetchKind) (netclient.Result, error) {
	start := time.Now()
	r, err := f.net.Request(ctx, requestID, netclient.Request{URL: u, Kind: kind})
	if f.timed != nil {
		if pu, perr := url.Parse(u); perr == nil {
			f.timed[pu.Hostname()] = append(f.timed[pu.Hostname()], time.Since(start))
		}
	}
	return r, err
}

// ---------------------------------------------------------------- record

// indexEntry is one recorded response in index.json.
type indexEntry struct {
	Name       string `json:"name"`
	Method     string `json:"method"`
	URL        string `json:"url"`
	Status     int    `json:"status"`
	File       string `json:"file"`
	Bytes      int    `json:"bytes"`
	RecordedAt string `json:"recordedAt"`
	Note       string `json:"note"`
	Label      string `json:"label"`
}

// index is index.json.
type index struct {
	Tool    string       `json:"tool"`
	Note    string       `json:"note"`
	Entries []indexEntry `json:"entries"`
}

// record re-records the fixtures listed in index.json (or only some), and can add a new one.
func record(args []string) error {
	fs := flag.NewFlagSet("record", flag.ExitOnError)
	only := fs.String("only", "", "comma-separated fixture names to re-record (default: all)")
	add := fs.String("add", "", "name of a new fixture to add")
	addURL := fs.String("url", "", "URL of the new fixture")
	note := fs.String("note", "", "note for the new fixture")
	ext := fs.String("ext", "json", "file extension of the new fixture (json, or pdb/fasta for text)")
	_ = fs.Parse(args)

	path := filepath.Join(fixtures, "index.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var idx index
	if err := json.Unmarshal(raw, &idx); err != nil {
		return err
	}
	if *add != "" {
		if *addURL == "" || strings.ContainsAny(*add, `/\.`) {
			return errors.New("-add needs a plain name and -url")
		}
		idx.Entries = append(idx.Entries, indexEntry{Name: *add, Method: "GET", URL: *addURL, File: *add + "." + *ext, Note: *note, Label: "REAL recorded response"})
		*only = *add
	}
	want := map[string]bool{}
	for _, n := range strings.Split(*only, ",") {
		if n != "" {
			want[n] = true
		}
	}
	nc := liveClient("GeneExplorer-fixture-recorder")
	recorded := 0
	for i, e := range idx.Entries {
		if len(want) > 0 && !want[e.Name] {
			continue
		}
		kind := netclient.JSON
		if !strings.HasSuffix(e.File, ".json") {
			kind = netclient.Text
		}
		r, err := nc.Request(context.Background(), "record", netclient.Request{URL: e.URL, Kind: kind})
		if err != nil {
			fmt.Printf("FAILED   %s: %v\n", e.Name, err)
			continue
		}
		if filepath.Base(e.File) != e.File {
			return fmt.Errorf("bad file name %q", e.File)
		}
		if err := os.WriteFile(filepath.Join(fixtures, e.File), []byte(r.Text), 0o644); err != nil {
			return err
		}
		idx.Entries[i].Status, idx.Entries[i].Bytes = 200, r.Meta.Bytes
		idx.Entries[i].RecordedAt = time.UnixMilli(r.Meta.FetchedAt).UTC().Format("2006-01-02T15:04:05.000Z")
		recorded++
		fmt.Printf("recorded %s (%d B)\n", e.Name, r.Meta.Bytes)
	}
	idx.Tool = "goport/cmd/devtool record"
	out, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	fmt.Printf("%d fixtures in index (%d recorded now)\n", len(idx.Entries), recorded)
	return os.WriteFile(path, append(out, '\n'), 0o644)
}

// ---------------------------------------------------------------- smoke

// smokeGenes are the test genes: symbol and species.
var smokeGenes = []struct {
	q     string
	taxon ids.TaxonID
}{{"TP53", 9606}, {"Trp53", 10090}, {"tp53", 7955}, {"lacZ", 511145}, {"FLC", 3702}, {"wg", 7227}, {"CDC28", 559292}, {"rbcL", 3702}}

// verdict is PASS, FAIL or DRIFT (a response the checks rejected: the service changed its format).
func verdict(err error) string {
	if err == nil {
		return "PASS"
	}
	if netclient.AsAppError(err).Kind == netclient.BadResponse {
		return "DRIFT"
	}
	return "FAIL"
}

// smoke asks every source about every test gene and prints a table.
func smoke() error {
	cols := []string{"gene", "NCBI gene", "UniProt", "NCBI product", "NCBI orthologs", "AlphaFold", "OrthoDB", "latency ms (median per host)"}
	fmt.Printf("LIVE smoke test, started %s (network required; results are a snapshot of the services now)\n\n", time.Now().Format(time.RFC1123))
	fmt.Printf("| %s |\n|%s|\n", strings.Join(cols, " | "), strings.Repeat("---|", len(cols)))
	problems := 0
	var rows []map[string]string
	for _, g := range smokeGenes {
		f := &liveFetcher{net: liveClient("GeneExplorer-smoke-test"), timed: map[string][]time.Duration{}}
		c := api.NewClient(context.Background(), f, "smoke")
		row := map[string]string{"gene": fmt.Sprintf("%s (%d)", g.q, g.taxon)}
		res, err := core.Resolve(c, g.q, g.taxon)
		if err != nil {
			row["NCBI gene"] = verdict(err)
		} else {
			row["NCBI gene"], row["UniProt"] = "FAIL", "FAIL"
			if res.Gene != nil {
				row["NCBI gene"] = "PASS"
				_, err := c.GetTranscripts(res.Gene.Value.GeneID)
				row["NCBI product"] = verdict(err)
				_, err = c.GetNcbiOrthologs(res.Gene.Value.GeneID, []ids.TaxonID{9606})
				row["NCBI orthologs"] = verdict(err)
			}
			if res.Protein != nil {
				row["UniProt"] = "PASS"
				m, err := c.GetAlphaFoldModels(res.Protein.Value.Accession)
				row["AlphaFold"] = verdict(err)
				if err == nil && len(m) == 0 {
					row["AlphaFold"] = "PASS (no model)"
				}
				o, err := c.SearchOrthoDB(res.Protein.Value.Accession, 0)
				row["OrthoDB"] = verdict(err)
				if err == nil && len(o.Value) == 0 {
					row["OrthoDB"] = "PASS (no group)"
				}
			}
		}
		var lat []string
		for host, ds := range f.timed {
			slices.Sort(ds)
			lat = append(lat, fmt.Sprintf("%s=%d", strings.Split(host, ".")[0], ds[len(ds)/2].Milliseconds()))
		}
		slices.Sort(lat)
		row["latency ms (median per host)"] = strings.Join(lat, " ")
		cells := make([]string, len(cols))
		for i, col := range cols {
			cells[i] = row[col]
			if cells[i] == "" {
				cells[i] = "-"
			}
			if cells[i] == "FAIL" || cells[i] == "DRIFT" {
				problems++
			}
		}
		fmt.Printf("| %s |\n", strings.Join(cells, " | "))
		rows = append(rows, row)
	}
	if problems == 0 {
		fmt.Println("\nALL PASS; drift = a response the Go checks rejected.")
	} else {
		fmt.Printf("\n%d problem(s); drift = a response the Go checks rejected.\n", problems)
	}
	if err := writeScratch("smoke-live.json", map[string]any{"started": time.Now().UTC(), "rows": rows}); err != nil {
		return err
	}
	if problems > 0 {
		return fmt.Errorf("%d problem(s)", problems)
	}
	return nil
}

// writeScratch writes JSON into the repository's scratch folder.
func writeScratch(name string, v any) error {
	dir := filepath.Join("..", "scratch")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), out, 0o644)
}

// ---------------------------------------------------------------- spotcheck

// spotGenes are the spot-check genes: symbol, species, and the species whose ortholog is checked.
var spotGenes = []struct {
	q            string
	taxon, ortho ids.TaxonID
}{{"TP53", 9606, 10090}, {"CDK1", 9606, 10090}, {"Trp53", 10090, 9606}, {"tp53", 7955, 9606}, {"lacZ", 511145, 9606}, {"FLC", 3702, 9606}, {"wg", 7227, 9606}, {"CDC28", 559292, 9606}, {"rbcL", 3702, 9606}}

// spotcheck collects the facts the app shows for each spot-check gene.
func spotcheck() error {
	f := &liveFetcher{net: liveClient("GeneExplorer-spotcheck")}
	var out []map[string]any
	for _, g := range spotGenes {
		start := time.Now()
		c := api.NewClient(context.Background(), f, "spot")
		res, err := core.Resolve(c, g.q, g.taxon)
		if err != nil || res.Kind != "resolved" || res.Gene == nil {
			msg := res.Kind
			if err != nil {
				msg = netclient.AsAppError(err).Message
			}
			out = append(out, map[string]any{"query": g.q, "taxon": g.taxon, "error": msg})
			continue
		}
		gd := res.Gene.Value
		row := map[string]any{
			"query": g.q, "taxon": g.taxon, "orthologTaxon": g.ortho, "symbol": gd.Symbol, "name": gd.Description,
			"geneId": gd.GeneID, "organism": gd.Taxon.ScientificName, "chromosome": strings.Join(gd.Chromosomes, ","),
		}
		if gd.Nomenclature != nil {
			row["nomenclatureId"] = gd.Nomenclature.Identifier
		}
		if len(gd.Locations) > 0 {
			l := gd.Locations[0]
			row["sequence"], row["begin"], row["end"], row["strand"] = l.SequenceAccession, l.Begin, l.End, l.Strand
		}
		if tr, err := c.GetTranscripts(gd.GeneID); err == nil && len(tr.Value.Transcripts) > 0 {
			t := tr.Value.Transcripts[core.ChooseTranscript(tr.Value.Transcripts)]
			row["transcript"], row["proteinOnly"], row["exonsDisplayed"] = t.Accession, t.ProteinOnly, len(t.Exons)
		}
		if res.Protein != nil {
			row["accession"], row["proteinLength"] = res.Protein.Value.Accession, res.Protein.Value.SequenceLength
			if m, err := c.GetAlphaFoldModels(res.Protein.Value.Accession); err == nil && len(m) > 0 {
				row["meanPlddt"] = m[0].Value.MeanPlddt
			}
		}
		if calls, err := c.GetNcbiOrthologs(gd.GeneID, []ids.TaxonID{g.ortho}); err == nil {
			for _, call := range calls {
				if call.Value.GeneID == gd.GeneID {
					continue
				}
				o := map[string]any{"symbol": call.Value.Symbol, "taxon": call.Value.Taxon.ID, "geneId": call.Value.GeneID}
				if og, err := c.GetNcbiGene(call.Value.GeneID); err == nil && len(og.Genes) > 0 && og.Genes[0].Value.Nomenclature != nil {
					o["nomenclatureId"] = og.Genes[0].Value.Nomenclature.Identifier
				}
				row["ortholog"] = o
				break
			}
		}
		row["appMs"] = time.Since(start).Milliseconds()
		out = append(out, row)
	}
	fmt.Printf("app facts for %d genes written\n", len(out))
	return writeScratch("spotcheck-app.json", map[string]any{"at": time.Now().UTC(), "genes": out})
}

// ---------------------------------------------------------------- crosscheck

// crosscheck runs the aligner and superposition on tools/crosscheck.py's inputs.
func crosscheck(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: devtool crosscheck <in.json> <out.json>")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var in struct {
		Pairs      []struct{ Name, A, B string }
		Structures []struct {
			Name          string
			Moving, Fixed []bio.Vec3
		}
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	t0 := time.Now()
	var aligns []map[string]any
	for _, p := range in.Pairs {
		a, err := bio.AlignGlobal(context.Background(), p.A, p.B, bio.DefaultAlignOptions)
		if err != nil {
			aligns = append(aligns, map[string]any{"name": p.Name, "error": err.Error()})
			continue
		}
		aligns = append(aligns, map[string]any{"name": p.Name, "score": a.Score, "identities": a.Stats.Identities})
	}
	t1 := time.Now()
	var structs []map[string]any
	for _, s := range in.Structures {
		sp, err := bio.Superpose(s.Moving, s.Fixed)
		if err != nil {
			structs = append(structs, map[string]any{"name": s.Name, "error": err.Error()})
			continue
		}
		structs = append(structs, map[string]any{"name": s.Name, "rmsd": sp.RMSD, "n": sp.N})
	}
	out, err := json.Marshal(map[string]any{
		"alignments": aligns, "structures": structs,
		"alignMs": float64(t1.Sub(t0).Microseconds()) / 1000, "superposeMs": float64(time.Since(t1).Microseconds()) / 1000,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(args[1], out, 0o644)
}
