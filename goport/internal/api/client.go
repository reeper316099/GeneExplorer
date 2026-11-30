package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// Fetcher runs one GET (the bridge's fetch path in the app: saved genes, cache, network; recorded
// fixtures in tests). requestID groups requests so the UI can cancel them together.
type Fetcher interface {
	Fetch(ctx context.Context, requestID, url string, kind netclient.FetchKind) (netclient.Result, error)
}

// Client is the Go version of the TypeScript GeneApi for one UI call: every request it makes uses
// the same request ID, and it remembers what it fetched so the UI can show it in the status bar and
// save it with the gene.
type Client struct {
	f         Fetcher
	ctx       context.Context
	requestID string

	mu      sync.Mutex
	fetched []Meta
}

// NewClient makes a client for one UI call.
func NewClient(ctx context.Context, f Fetcher, requestID string) *Client {
	return &Client{f: f, ctx: ctx, requestID: requestID}
}

// Fetched returns the metadata of every successful fetch so far, in order.
func (c *Client) Fetched() []Meta {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Meta{}, c.fetched...)
}

// get fetches one URL and records it.
func (c *Client) get(url string, kind netclient.FetchKind) (netclient.Result, error) {
	r, err := c.f.Fetch(c.ctx, c.requestID, url, kind)
	if err != nil {
		return r, netclient.AsAppError(err)
	}
	c.mu.Lock()
	c.fetched = append(c.fetched, r.Meta)
	c.mu.Unlock()
	return r, nil
}

// jsonCall fetches JSON and parses it.
func jsonCall[T any](c *Client, url string, parse func([]byte, Meta) (T, error)) (T, error) {
	r, err := c.get(url, netclient.JSON)
	if err != nil {
		var zero T
		return zero, err
	}
	return parse([]byte(r.Text), r.Meta)
}

// kindOf returns the app error kind of err ("" when it is not one).
func kindOf(err error) netclient.ErrorKind {
	var a *netclient.AppError
	if errors.As(err, &a) {
		return a.Kind
	}
	return ""
}

// ncbiNotFound presents NCBI's HTTP 400 for unknown IDs as not_found with a helpful message.
func ncbiNotFound(err error, what string) error {
	var a *netclient.AppError
	if err == nil || !errors.As(err, &a) {
		return err
	}
	if a.Kind == netclient.NotFound || (a.Kind == netclient.BadResponse && a.Status == 400) {
		e := *a
		e.Kind = netclient.NotFound
		e.Message = fmt.Sprintf("NCBI does not recognise %s. It may be discontinued, merged or mistyped.", what)
		return &e
	}
	return err
}

// GetUniProt looks up one UniProtKB entry (active, or inactive with replacements).
func (c *Client) GetUniProt(acc ids.UniProtAccession) (UniProtParsed, error) {
	return jsonCall(c, URLUniProtEntry(acc), ParseUniProtEntry)
}

// SearchUniProtText is a free-text UniProt search (taxon 0 = any species).
func (c *Client) SearchUniProtText(text string, taxon ids.TaxonID) (domain.Sourced[[]UniProtSearchHit], error) {
	return jsonCall(c, URLUniProtSearchText(text, taxon), ParseUniProtSearch)
}

// SearchUniProtSymbolAny searches an exact gene symbol in any species.
func (c *Client) SearchUniProtSymbolAny(symbol string) (domain.Sourced[[]UniProtSearchHit], error) {
	return jsonCall(c, URLUniProtSearchSymbolAny(symbol), ParseUniProtSearch)
}

// SearchUniProtGeneID finds UniProt entries that cross-reference an NCBI Gene ID.
func (c *Client) SearchUniProtGeneID(id ids.NcbiGeneID) (domain.Sourced[[]UniProtSearchHit], error) {
	return jsonCall(c, URLUniProtSearchGeneID(id), ParseUniProtSearch)
}

// SearchUniProtEnsembl finds UniProt entries that cross-reference an Ensembl gene.
func (c *Client) SearchUniProtEnsembl(id ids.EnsemblGeneID) (domain.Sourced[[]UniProtSearchHit], error) {
	return jsonCall(c, URLUniProtSearchEnsembl(id), ParseUniProtSearch)
}

// SearchUniProtSymbol searches an exact gene symbol in one taxon.
func (c *Client) SearchUniProtSymbol(symbol string, taxon ids.TaxonID) (domain.Sourced[[]UniProtSearchHit], error) {
	return jsonCall(c, URLUniProtSearchSymbol(symbol, taxon), ParseUniProtSearch)
}

// GetTranscripts returns a gene's transcripts and exons.
func (c *Client) GetTranscripts(id ids.NcbiGeneID) (domain.TranscriptSet, error) {
	return jsonCall(c, URLNcbiProductReport(id), func(raw []byte, m Meta) (domain.TranscriptSet, error) {
		return ParseNcbiProducts(raw, id, m)
	})
}

// GetSequenceInfo returns the length and kind of one genomic sequence (nil when NCBI does not list it).
func (c *Client) GetSequenceInfo(assembly, chromosome, accession string) (*domain.SequenceInfo, error) {
	return jsonCall(c, URLNcbiSequenceReport(assembly, chromosome), func(raw []byte, _ Meta) (*domain.SequenceInfo, error) {
		return ParseNcbiSequenceReport(raw, accession)
	})
}

// GetIsoformFasta downloads one isoform's FASTA text.
func (c *Client) GetIsoformFasta(isoform string) (netclient.Result, error) {
	return c.get(URLUniProtIsoformFasta(isoform), netclient.Text)
}

// SearchTaxa is species autocomplete (NCBI taxon_suggest).
func (c *Client) SearchTaxa(text string) (domain.Sourced[[]domain.TaxonCandidate], error) {
	return jsonCall(c, URLNcbiTaxonSuggest(jsnum.Trim(text)), ParseNcbiTaxonSuggest)
}

// SearchTaxaUniProt is species search through UniProt taxonomy.
func (c *Client) SearchTaxaUniProt(text string) (domain.Sourced[[]domain.TaxonCandidate], error) {
	return jsonCall(c, URLUniProtTaxonomySearch(text), ParseUniProtTaxonomy)
}

// GetNcbiGene looks up an NCBI gene by Gene ID.
func (c *Client) GetNcbiGene(id ids.NcbiGeneID) (NcbiGenesParsed, error) {
	r, err := jsonCall(c, URLNcbiGeneByID(id), ParseNcbiGenes)
	return r, ncbiNotFound(err, "Gene ID "+string(id))
}

// GetNcbiGeneBySymbol looks up genes by symbol in one species (alias matches included).
func (c *Client) GetNcbiGeneBySymbol(symbol string, taxon ids.TaxonID) (NcbiGenesParsed, error) {
	r, err := jsonCall(c, URLNcbiGeneBySymbol(symbol, taxon), ParseNcbiGenes)
	return r, ncbiNotFound(err, "symbol "+symbol+" in taxon "+taxon.String())
}

// GetNcbiGeneByAccession looks up genes by RefSeq accession.
func (c *Client) GetNcbiGeneByAccession(accession string) (NcbiGenesParsed, error) {
	r, err := jsonCall(c, URLNcbiGeneByAccession(accession), ParseNcbiGenes)
	return r, ncbiNotFound(err, "accession "+accession)
}

// GetNcbiOrthologs returns NCBI ortholog calls, limited to taxa when any are given.
func (c *Client) GetNcbiOrthologs(id ids.NcbiGeneID, taxa []ids.TaxonID) ([]domain.OrthologCall, error) {
	return jsonCall(c, URLNcbiOrthologs(id, taxa), ParseNcbiOrthologs)
}

// GetNcbiTaxon returns a taxonomy node with its lineage.
func (c *Client) GetNcbiTaxon(id ids.TaxonID) (NcbiTaxon, error) {
	return jsonCall(c, URLNcbiTaxon(id), func(raw []byte, _ Meta) (NcbiTaxon, error) { return ParseNcbiTaxon(raw) })
}

// Lineages maps taxon IDs to their ancestors, keeping the order NCBI answered in.
type Lineages struct {
	Order []ids.TaxonID
	ByID  map[ids.TaxonID][]ids.TaxonID
}

// GetTaxaLineages looks up lineages for many taxa: sorted and de-duplicated (so the same species
// list always makes the same requests), 100 per request, one request after another.
func (c *Client) GetTaxaLineages(taxa []ids.TaxonID) (Lineages, error) {
	unique := slices.Clone(taxa)
	slices.Sort(unique)
	unique = slices.Compact(unique)
	out := Lineages{Order: []ids.TaxonID{}, ByID: map[ids.TaxonID][]ids.TaxonID{}}
	for i := 0; i < len(unique); i += 100 {
		r, err := c.get(URLNcbiTaxa(unique[i:min(i+100, len(unique))]), netclient.JSON)
		if err != nil {
			return Lineages{}, err
		}
		order, by, err := ParseNcbiTaxa([]byte(r.Text))
		if err != nil {
			return Lineages{}, err
		}
		for _, id := range order {
			if _, seen := out.ByID[id]; !seen {
				out.Order = append(out.Order, id)
			}
			out.ByID[id] = by[id].LineageIDs
		}
	}
	return out, nil
}

// GetAlphaFoldModels lists every AlphaFold model of an accession; empty when AlphaFold has none.
func (c *Client) GetAlphaFoldModels(acc ids.UniProtAccession) ([]domain.StructureRecord, error) {
	r, err := jsonCall(c, URLAlphaFoldPrediction(acc), func(raw []byte, m Meta) ([]domain.StructureRecord, error) {
		return ParseAlphaFoldModels(raw, acc, m)
	})
	if kindOf(err) == netclient.NotFound {
		return []domain.StructureRecord{}, nil
	}
	return r, err
}

// GetAlphaFold returns the first AlphaFold model (fragment 1), or nil when there is none.
func (c *Client) GetAlphaFold(acc ids.UniProtAccession) (*domain.StructureRecord, error) {
	list, err := c.GetAlphaFoldModels(acc)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// GetStructureFile downloads an AlphaFold structure file; the URL comes from a StructureRecord.
func (c *Client) GetStructureFile(url string) (netclient.Result, error) {
	return c.get(url, netclient.Text)
}

// SearchOrthoDB searches OrthoDB groups containing an accession (species 0 = any).
func (c *Client) SearchOrthoDB(acc ids.UniProtAccession, species ids.TaxonID) (domain.Sourced[[]OrthoDBGroupHit], error) {
	return jsonCall(c, URLOrthoDBSearch(acc, species), ParseOrthoDBSearch)
}

// GetOrthoDBGroup returns one group's details.
func (c *Client) GetOrthoDBGroup(group ids.OrthoDBGroupID) (domain.Sourced[OrthoDBGroupInfo], error) {
	return jsonCall(c, URLOrthoDBGroup(group), ParseOrthoDBGroup)
}

// GetOrthoDBOrthologs returns a group's members, limited to species when any are given.
func (c *Client) GetOrthoDBOrthologs(group ids.OrthoDBGroupID, species []ids.TaxonID) ([]domain.OrthologCall, error) {
	return jsonCall(c, URLOrthoDBOrthologs(group, species), func(raw []byte, m Meta) ([]domain.OrthologCall, error) {
		return ParseOrthoDBOrthologs(raw, group, m)
	})
}
