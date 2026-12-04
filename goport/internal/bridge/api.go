package bridge

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/core"
	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// The data methods: the Go side of the TypeScript GeneApi, plus gene lookup, the gene page's slow
// panels, the comparison and the structure overlay. Each takes a request ID (so the UI can cancel
// it with Cancel) and returns APIResult: the finished value as the TypeScript code would have built
// it, or an error, plus the metadata of every fetch it made (for the status bar and saved genes).

// APIResult is {ok, value, error, fetched}. Value is already-encoded JSON of a typed Go value.
type APIResult struct {
	OK      bool                `json:"ok"`
	Value   json.RawMessage     `json:"value,omitempty"`
	Error   *netclient.AppError `json:"error,omitempty"`
	Fetched []netclient.Meta    `json:"fetched"`
}

// fetcher is the data methods' api.Fetcher. It is a separate type so that Fetch is not a method of
// Bridge (every exported Bridge method is callable from the UI).
type fetcher struct{ b *Bridge }

// Fetch implements api.Fetcher with the bridge's own fetch path: saved genes, then the cache and
// network, saving what a gene page loads.
func (f fetcher) Fetch(ctx context.Context, requestID, url string, kind netclient.FetchKind) (netclient.Result, error) {
	b := f.b
	req := netclient.Request{URL: url, Kind: kind, Priority: netclient.User}
	if res, ok := b.fromSaved(req); ok {
		return res, nil
	}
	res, err := b.net.Request(ctx, requestID, req)
	if err != nil {
		return res, err
	}
	b.keep(req, res)
	return res, nil
}

// call runs one data method with a client bound to the request ID.
func call[T any](b *Bridge, requestID string, run func(c *api.Client) (T, error)) APIResult {
	if !checkRequestID(requestID) {
		return APIResult{Error: invalid("Malformed request ID."), Fetched: []netclient.Meta{}}
	}
	c := api.NewClient(context.Background(), fetcher{b}, requestID)
	v, err := run(c)
	fetched := c.Fetched()
	if err != nil {
		return APIResult{Error: netclient.AsAppError(err), Fetched: fetched}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return APIResult{Error: netclient.AsAppError(err), Fetched: fetched}
	}
	return APIResult{OK: true, Value: raw, Fetched: fetched}
}

// badArg is the error for an argument that fails its ID check.
func badArg(what string) error { return invalid("Malformed " + what + ".") }

// accArg checks a UniProt accession from the UI.
func accArg(s string) (ids.UniProtAccession, error) {
	if a, ok := ids.ParseUniProtAccession(s); ok {
		return a, nil
	}
	return "", badArg("UniProt accession")
}

// geneIDArg checks an NCBI Gene ID from the UI.
func geneIDArg(s string) (ids.NcbiGeneID, error) {
	if g, ok := ids.ParseNcbiGeneID(s); ok {
		return g, nil
	}
	return "", badArg("NCBI Gene ID")
}

// taxonArg checks a taxon ID from the UI; 0 means "none" when optional is set.
func taxonArg(t int64, optional bool) (ids.TaxonID, error) {
	if optional && t == 0 {
		return 0, nil
	}
	if v, ok := ids.TaxonFromNumber(float64(t)); ok {
		return v, nil
	}
	return 0, badArg("taxon ID")
}

// taxaArg checks a list of taxon IDs.
func taxaArg(list []int64) ([]ids.TaxonID, error) {
	if len(list) > 5000 {
		return nil, badArg("taxon list")
	}
	out := make([]ids.TaxonID, 0, len(list))
	for _, t := range list {
		v, err := taxonArg(t, false)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// textArg limits free text from the UI.
func textArg(s string) error {
	if !shortText(s, 1000) {
		return badArg("text")
	}
	return nil
}

// Payload of a text download: the TypeScript FetchedPayload<string>.
type textPayload struct {
	Data string         `json:"data"`
	Meta netclient.Meta `json:"meta"`
}

// ApiGetUniProt looks up one UniProtKB entry.
func (b *Bridge) ApiGetUniProt(requestID, acc string) APIResult {
	return call(b, requestID, func(c *api.Client) (api.UniProtParsed, error) {
		a, err := accArg(acc)
		if err != nil {
			return api.UniProtParsed{}, err
		}
		return c.GetUniProt(a)
	})
}

// searchCall runs a UniProt search after checking its text.
func searchCall(b *Bridge, requestID, text string, run func(c *api.Client) (domain.Sourced[[]api.UniProtSearchHit], error)) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.Sourced[[]api.UniProtSearchHit], error) {
		if err := textArg(text); err != nil {
			return domain.Sourced[[]api.UniProtSearchHit]{}, err
		}
		return run(c)
	})
}

// ApiSearchUniProtText is a free-text UniProt search (taxon 0 = any species).
func (b *Bridge) ApiSearchUniProtText(requestID, text string, taxon int64) APIResult {
	return searchCall(b, requestID, text, func(c *api.Client) (domain.Sourced[[]api.UniProtSearchHit], error) {
		t, err := taxonArg(taxon, true)
		if err != nil {
			return domain.Sourced[[]api.UniProtSearchHit]{}, err
		}
		return c.SearchUniProtText(text, t)
	})
}

// ApiSearchUniProtSymbolAny searches a gene symbol in any species.
func (b *Bridge) ApiSearchUniProtSymbolAny(requestID, symbol string) APIResult {
	return searchCall(b, requestID, symbol, func(c *api.Client) (domain.Sourced[[]api.UniProtSearchHit], error) {
		return c.SearchUniProtSymbolAny(symbol)
	})
}

// ApiSearchUniProtGeneId finds UniProt entries that cross-reference an NCBI Gene ID.
func (b *Bridge) ApiSearchUniProtGeneId(requestID, geneID string) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.Sourced[[]api.UniProtSearchHit], error) {
		g, err := geneIDArg(geneID)
		if err != nil {
			return domain.Sourced[[]api.UniProtSearchHit]{}, err
		}
		return c.SearchUniProtGeneID(g)
	})
}

// ApiSearchUniProtEnsembl finds UniProt entries that cross-reference an Ensembl gene.
func (b *Bridge) ApiSearchUniProtEnsembl(requestID, ensemblID string) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.Sourced[[]api.UniProtSearchHit], error) {
		e, ok := ids.ParseEnsemblGeneID(ensemblID)
		if !ok {
			return domain.Sourced[[]api.UniProtSearchHit]{}, badArg("Ensembl gene ID")
		}
		return c.SearchUniProtEnsembl(e)
	})
}

// ApiSearchUniProtSymbol searches a gene symbol in one species.
func (b *Bridge) ApiSearchUniProtSymbol(requestID, symbol string, taxon int64) APIResult {
	return searchCall(b, requestID, symbol, func(c *api.Client) (domain.Sourced[[]api.UniProtSearchHit], error) {
		t, err := taxonArg(taxon, false)
		if err != nil {
			return domain.Sourced[[]api.UniProtSearchHit]{}, err
		}
		return c.SearchUniProtSymbol(symbol, t)
	})
}

// ApiGetTranscripts returns a gene's transcripts and exons.
func (b *Bridge) ApiGetTranscripts(requestID, geneID string) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.TranscriptSet, error) {
		g, err := geneIDArg(geneID)
		if err != nil {
			return domain.TranscriptSet{}, err
		}
		return c.GetTranscripts(g)
	})
}

// ApiGetSequenceInfo returns the length and kind of one genomic sequence (null when not listed).
func (b *Bridge) ApiGetSequenceInfo(requestID, assembly, chromosome, accession string) APIResult {
	return call(b, requestID, func(c *api.Client) (*domain.SequenceInfo, error) {
		for _, s := range []string{assembly, chromosome, accession} {
			if !shortText(s, 200) {
				return nil, badArg("sequence name")
			}
		}
		return c.GetSequenceInfo(assembly, chromosome, accession)
	})
}

// ApiGetIsoformFasta downloads one isoform's FASTA text.
func (b *Bridge) ApiGetIsoformFasta(requestID, isoform string) APIResult {
	return call(b, requestID, func(c *api.Client) (textPayload, error) {
		if !shortText(isoform, 40) {
			return textPayload{}, badArg("isoform ID")
		}
		r, err := c.GetIsoformFasta(isoform)
		return textPayload{Data: r.Text, Meta: r.Meta}, err
	})
}

// ApiSearchTaxa is species autocomplete through NCBI.
func (b *Bridge) ApiSearchTaxa(requestID, text string) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.Sourced[[]domain.TaxonCandidate], error) {
		if err := textArg(text); err != nil {
			return domain.Sourced[[]domain.TaxonCandidate]{}, err
		}
		return c.SearchTaxa(text)
	})
}

// ApiSearchTaxaUniProt is species search through UniProt taxonomy.
func (b *Bridge) ApiSearchTaxaUniProt(requestID, text string) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.Sourced[[]domain.TaxonCandidate], error) {
		if err := textArg(text); err != nil {
			return domain.Sourced[[]domain.TaxonCandidate]{}, err
		}
		return c.SearchTaxaUniProt(text)
	})
}

// ApiGetNcbiGene looks up an NCBI gene by Gene ID.
func (b *Bridge) ApiGetNcbiGene(requestID, geneID string) APIResult {
	return call(b, requestID, func(c *api.Client) (api.NcbiGenesParsed, error) {
		g, err := geneIDArg(geneID)
		if err != nil {
			return api.NcbiGenesParsed{}, err
		}
		return c.GetNcbiGene(g)
	})
}

// ApiGetNcbiGeneBySymbol looks up NCBI genes by symbol in one species.
func (b *Bridge) ApiGetNcbiGeneBySymbol(requestID, symbol string, taxon int64) APIResult {
	return call(b, requestID, func(c *api.Client) (api.NcbiGenesParsed, error) {
		t, err := taxonArg(taxon, false)
		if err != nil {
			return api.NcbiGenesParsed{}, err
		}
		if err := textArg(symbol); err != nil {
			return api.NcbiGenesParsed{}, err
		}
		return c.GetNcbiGeneBySymbol(symbol, t)
	})
}

// ApiGetNcbiGeneByAccession looks up NCBI genes by RefSeq accession.
func (b *Bridge) ApiGetNcbiGeneByAccession(requestID, accession string) APIResult {
	return call(b, requestID, func(c *api.Client) (api.NcbiGenesParsed, error) {
		if !shortText(accession, 40) {
			return api.NcbiGenesParsed{}, badArg("accession")
		}
		return c.GetNcbiGeneByAccession(accession)
	})
}

// ApiGetNcbiOrthologs returns NCBI ortholog calls, limited to the given species.
func (b *Bridge) ApiGetNcbiOrthologs(requestID, geneID string, taxa []int64) APIResult {
	return call(b, requestID, func(c *api.Client) ([]domain.OrthologCall, error) {
		g, err := geneIDArg(geneID)
		if err != nil {
			return nil, err
		}
		t, err := taxaArg(taxa)
		if err != nil {
			return nil, err
		}
		return c.GetNcbiOrthologs(g, t)
	})
}

// ApiGetNcbiTaxon returns a taxonomy node with its lineage.
func (b *Bridge) ApiGetNcbiTaxon(requestID string, taxon int64) APIResult {
	return call(b, requestID, func(c *api.Client) (api.NcbiTaxon, error) {
		t, err := taxonArg(taxon, false)
		if err != nil {
			return api.NcbiTaxon{}, err
		}
		return c.GetNcbiTaxon(t)
	})
}

// lineageEntry is one [taxon, lineage] pair; the UI turns the list into a Map in this order.
type lineageEntry struct {
	Taxon   ids.TaxonID
	Lineage []ids.TaxonID
}

// MarshalJSON writes [taxon, [ancestors...]].
func (l lineageEntry) MarshalJSON() ([]byte, error) {
	return json.Marshal([2]json.Marshaler{taxonJSON(l.Taxon), taxaJSON(l.Lineage)})
}

// taxonJSON encodes one taxon ID.
type taxonJSON ids.TaxonID

// MarshalJSON writes the number.
func (t taxonJSON) MarshalJSON() ([]byte, error) { return json.Marshal(int64(t)) }

// taxaJSON encodes a taxon ID list (never null).
type taxaJSON []ids.TaxonID

// MarshalJSON writes the list.
func (t taxaJSON) MarshalJSON() ([]byte, error) {
	if t == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]ids.TaxonID(t))
}

// ApiGetTaxaLineages looks up lineages for many taxa: [[taxon, lineage], ...].
func (b *Bridge) ApiGetTaxaLineages(requestID string, taxa []int64) APIResult {
	return call(b, requestID, func(c *api.Client) ([]lineageEntry, error) {
		t, err := taxaArg(taxa)
		if err != nil {
			return nil, err
		}
		l, err := c.GetTaxaLineages(t)
		if err != nil {
			return nil, err
		}
		out := make([]lineageEntry, len(l.Order))
		for i, id := range l.Order {
			out[i] = lineageEntry{Taxon: id, Lineage: l.ByID[id]}
		}
		return out, nil
	})
}

// ApiGetAlphaFold returns the first AlphaFold model, or null.
func (b *Bridge) ApiGetAlphaFold(requestID, acc string) APIResult {
	return call(b, requestID, func(c *api.Client) (*domain.StructureRecord, error) {
		a, err := accArg(acc)
		if err != nil {
			return nil, err
		}
		return c.GetAlphaFold(a)
	})
}

// ApiGetAlphaFoldModels lists every AlphaFold model of an accession.
func (b *Bridge) ApiGetAlphaFoldModels(requestID, acc string) APIResult {
	return call(b, requestID, func(c *api.Client) ([]domain.StructureRecord, error) {
		a, err := accArg(acc)
		if err != nil {
			return nil, err
		}
		return c.GetAlphaFoldModels(a)
	})
}

// ApiGetStructureFile downloads a structure file (the network layer checks the host).
func (b *Bridge) ApiGetStructureFile(requestID, url string) APIResult {
	return call(b, requestID, func(c *api.Client) (textPayload, error) {
		if url == "" || len(url) > maxURL {
			return textPayload{}, badArg("URL")
		}
		r, err := c.GetStructureFile(url)
		return textPayload{Data: r.Text, Meta: r.Meta}, err
	})
}

// ApiSearchOrthoDb searches OrthoDB groups for an accession (species 0 = any).
func (b *Bridge) ApiSearchOrthoDb(requestID, acc string, species int64) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.Sourced[[]api.OrthoDBGroupHit], error) {
		a, err := accArg(acc)
		if err != nil {
			return domain.Sourced[[]api.OrthoDBGroupHit]{}, err
		}
		t, err := taxonArg(species, true)
		if err != nil {
			return domain.Sourced[[]api.OrthoDBGroupHit]{}, err
		}
		return c.SearchOrthoDB(a, t)
	})
}

// groupArg checks an OrthoDB group ID.
func groupArg(s string) (ids.OrthoDBGroupID, error) {
	if g, ok := ids.ParseOrthoDBGroupID(s); ok {
		return g, nil
	}
	return "", badArg("OrthoDB group ID")
}

// ApiGetOrthoDbGroup returns one OrthoDB group's details.
func (b *Bridge) ApiGetOrthoDbGroup(requestID, group string) APIResult {
	return call(b, requestID, func(c *api.Client) (domain.Sourced[api.OrthoDBGroupInfo], error) {
		g, err := groupArg(group)
		if err != nil {
			return domain.Sourced[api.OrthoDBGroupInfo]{}, err
		}
		return c.GetOrthoDBGroup(g)
	})
}

// ApiGetOrthoDbOrthologs returns a group's members, limited to the given species.
func (b *Bridge) ApiGetOrthoDbOrthologs(requestID, group string, species []int64) APIResult {
	return call(b, requestID, func(c *api.Client) ([]domain.OrthologCall, error) {
		g, err := groupArg(group)
		if err != nil {
			return nil, err
		}
		t, err := taxaArg(species)
		if err != nil {
			return nil, err
		}
		return c.GetOrthoDBOrthologs(g, t)
	})
}

// Resolve turns a search (and an optional species, 0 = none) into linked gene and protein records.
func (b *Bridge) Resolve(requestID, input string, taxon int64) APIResult {
	return call(b, requestID, func(c *api.Client) (core.Resolution, error) {
		if err := textArg(input); err != nil {
			return core.Resolution{}, err
		}
		t, err := taxonArg(taxon, true)
		if err != nil {
			return core.Resolution{}, err
		}
		res, err := core.Resolve(c, input, t)
		if err != nil {
			if saved, ok := b.resolveSaved(c, input, t, err); ok {
				return saved, nil
			}
		}
		return res, err
	})
}

// resolveSaved is the offline fallback for a symbol search: without a connection, a symbol (with a
// species) that names exactly one saved gene opens that gene from its saved data, with a note saying
// so. The symbol lookup itself is not saved with a gene (only what its page loads is), so without
// this a saved gene could be opened offline from the dashboard but not by searching for it.
func (b *Bridge) resolveSaved(c *api.Client, input string, taxon ids.TaxonID, err error) (core.Resolution, bool) {
	if b.dash == nil || taxon == 0 {
		return core.Resolution{}, false
	}
	if k := netclient.AsAppError(err).Kind; k != netclient.NetworkDown && k != netclient.Timeout {
		return core.Resolution{}, false
	}
	q := core.ClassifyQuery(input)
	if q.Kind != "symbol" {
		return core.Resolution{}, false
	}
	id, ok := b.dash.FindSaved(q.Symbol, taxon.String())
	if !ok {
		return core.Resolution{}, false
	}
	res, err := core.Resolve(c, string(id), 0)
	if err != nil || res.Kind != "resolved" || (res.Gene == nil && res.Protein == nil) {
		return core.Resolution{}, false
	}
	record := "UniProt "
	if res.Gene != nil {
		record = "NCBI Gene "
	}
	res.Notes = append(res.Notes, "No connection: this is your saved copy of "+q.Symbol+" ("+record+string(id)+"), found by its symbol and species among your saved genes.")
	return res, true
}

// LoadStructure loads the AlphaFold models of a protein and the file of one fragment.
func (b *Bridge) LoadStructure(requestID, acc string, index int) APIResult {
	return call(b, requestID, func(c *api.Client) (core.Panel[core.StructureBundle], error) {
		a, err := accArg(acc)
		if err != nil {
			return core.Panel[core.StructureBundle]{}, err
		}
		p, err := core.LoadStructure(c, a, index)
		if err == nil && p.Ready {
			b.structures.put(p.Data.Models[index].Value.PdbURL, p.Data.Residues, p.Data.Pdb)
		}
		return p, err
	})
}

// LoadIsoformSequence fetches another isoform's sequence.
func (b *Bridge) LoadIsoformSequence(requestID, isoform string) APIResult {
	return call(b, requestID, func(c *api.Client) (string, error) {
		if !shortText(isoform, 40) {
			return "", badArg("isoform ID")
		}
		return core.LoadIsoformSequence(c, isoform)
	})
}

// LoadNcbiOrthologs loads NCBI's ortholog calls for a gene, with lineage groups.
func (b *Bridge) LoadNcbiOrthologs(requestID, geneID string) APIResult {
	return call(b, requestID, func(c *api.Client) (core.Panel[core.SourceResult], error) {
		g, err := geneIDArg(geneID)
		if err != nil {
			return core.Panel[core.SourceResult]{}, err
		}
		return core.LoadNcbiOrthologs(c, g)
	})
}

// LoadOrthoDb loads OrthoDB's groups for a protein and the members of one (wanted "" = default).
func (b *Bridge) LoadOrthoDb(requestID, acc, wanted string) APIResult {
	return call(b, requestID, func(c *api.Client) (core.Panel[core.OrthoDBResult], error) {
		a, err := accArg(acc)
		if err != nil {
			return core.Panel[core.OrthoDBResult]{}, err
		}
		var g ids.OrthoDBGroupID
		if wanted != "" {
			if g, err = groupArg(wanted); err != nil {
				return core.Panel[core.OrthoDBResult]{}, err
			}
		}
		return core.LoadOrthoDB(c, a, g)
	})
}

// maxCompareInput limits each side of a comparison (a protein record with its model and residues).
const maxCompareInput = 20_000_000

// Compare builds the comparison of two already-loaded proteins. The sides arrive as JSON (records the
// UI got from Go earlier) and are decoded here, which keeps generic record types out of the bindings.
func (b *Bridge) Compare(requestID string, sideA, sideB, options json.RawMessage) APIResult {
	return call(b, requestID, func(*api.Client) (core.CompareModel, error) {
		var a, bb core.CompareSide
		var o core.CompareOptions
		if len(sideA) > maxCompareInput || len(sideB) > maxCompareInput || len(options) > maxCompareInput ||
			json.Unmarshal(sideA, &a) != nil || json.Unmarshal(sideB, &bb) != nil ||
			(len(options) > 0 && string(options) != "null" && json.Unmarshal(options, &o) != nil) {
			return core.CompareModel{}, badArg("comparison input")
		}
		return core.BuildComparison(a, bb, o), nil
	})
}

// OverlayView is the overlay plus B's structure file moved onto A (when the overlay succeeded).
type OverlayView struct {
	Overlay core.OverlayResult `json:"overlay"`
	MovedB  string             `json:"movedB,omitempty"`
}

// Overlay superimposes model B onto model A through an alignment. The models are named by their
// structure-file URLs; they are read from memory, saved genes or the cache, so nothing large crosses
// the bridge on each change of the threshold.
func (b *Bridge) Overlay(requestID string, alignment *bio.Alignment, pdbURLA, pdbURLB string, threshold float64) APIResult {
	return call(b, requestID, func(c *api.Client) (OverlayView, error) {
		if pdbURLA == "" || pdbURLB == "" || len(pdbURLA) > maxURL || len(pdbURLB) > maxURL {
			return OverlayView{}, badArg("structure URL")
		}
		ra, _, err := b.structure(c, pdbURLA)
		if err != nil {
			return OverlayView{}, err
		}
		rb, pdbB, err := b.structure(c, pdbURLB)
		if err != nil {
			return OverlayView{}, err
		}
		o := core.BuildOverlay(alignment, ra, rb, threshold)
		v := OverlayView{Overlay: o}
		if o.OK {
			v.MovedB = bio.TransformPDB(pdbB, o.Superposition.Rotation, o.Superposition.Translation)
		}
		return v, nil
	})
}

// structure returns the residues and file text of a structure, from memory or by fetching it.
func (b *Bridge) structure(c *api.Client, url string) ([]bio.Residue, string, error) {
	if r, pdb, ok := b.structures.get(url); ok {
		return r, pdb, nil
	}
	file, err := c.GetStructureFile(url)
	if err != nil {
		return nil, "", err
	}
	residues, _, err := bio.ParseResidues(file.Text)
	if err != nil {
		return nil, "", &netclient.AppError{Kind: netclient.BadResponse, Message: "The structure file could not be read: " + err.Error()}
	}
	b.structures.put(url, residues, file.Text)
	return residues, file.Text, nil
}

// structureMemo keeps the last few parsed structures (the gene page and the comparison need at most
// three at once).
type structureMemo struct {
	mu      sync.Mutex
	entries []memoEntry
}

// memoEntry is one remembered structure.
type memoEntry struct {
	url      string
	residues []bio.Residue
	pdb      string
}

// maxMemo is how many structures are remembered.
const maxMemo = 6

// get returns a remembered structure.
func (m *structureMemo) get(url string) ([]bio.Residue, string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		if e.url == url {
			return e.residues, e.pdb, true
		}
	}
	return nil, "", false
}

// put remembers a structure, forgetting the oldest beyond maxMemo.
func (m *structureMemo) put(url string, residues []bio.Residue, pdb string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, e := range m.entries {
		if e.url == url {
			m.entries = append(m.entries[:i], m.entries[i+1:]...)
			break
		}
	}
	m.entries = append(m.entries, memoEntry{url, residues, pdb})
	if len(m.entries) > maxMemo {
		m.entries = m.entries[1:]
	}
}
