package core

import (
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/api"
	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// The loaders are the network part of the gene page's slow panels (src/core/loaders.ts): each one
// returns a finished panel result, "ready" with data or "empty" with a reason, or an error.

// now is the clock for results that have no fetch time (replaceable in tests).
var now = func() int64 { return time.Now().UnixMilli() }

// Panel is a ready or empty panel result. JSON: {status:"ready", data, fetchedAt, fromCache} or
// {status:"empty", reason}.
type Panel[T any] struct {
	Ready     bool
	Data      T
	FetchedAt int64
	FromCache bool
	Reason    string
}

// MarshalJSON writes the ready or the empty shape.
func (p Panel[T]) MarshalJSON() ([]byte, error) {
	if !p.Ready {
		return json.Marshal(struct {
			Status string `json:"status"`
			Reason string `json:"reason"`
		}{"empty", p.Reason})
	}
	return json.Marshal(struct {
		Status    string `json:"status"`
		Data      T      `json:"data"`
		FetchedAt int64  `json:"fetchedAt"`
		FromCache bool   `json:"fromCache"`
	}{"ready", p.Data, p.FetchedAt, p.FromCache})
}

// empty builds an empty panel.
func empty[T any](reason string) Panel[T] { return Panel[T]{Reason: reason} }

// StructureBundle is the structure panel's data: the AlphaFold fragments, the one shown, its file
// and its C-alpha residues.
type StructureBundle struct {
	Models   []domain.StructureRecord `json:"models"`
	Selected int                      `json:"selected"`
	Pdb      string                   `json:"pdb"`
	Residues []bio.Residue            `json:"residues"`
}

// LoadStructure loads the AlphaFold models of a protein and the structure file of one fragment.
func LoadStructure(c *api.Client, acc ids.UniProtAccession, index int) (Panel[StructureBundle], error) {
	list, err := c.GetAlphaFoldModels(acc)
	if err != nil {
		return Panel[StructureBundle]{}, err
	}
	if index < 0 || index >= len(list) {
		return empty[StructureBundle]("AlphaFold DB has no predicted model for " + string(acc) + ". It does not cover every protein (very large proteins are a common gap)."), nil
	}
	file, err := c.GetStructureFile(list[index].Value.PdbURL)
	if err != nil {
		return Panel[StructureBundle]{}, err
	}
	residues, _, err := bio.ParseResidues(file.Text)
	if err != nil {
		return Panel[StructureBundle]{}, &netclient.AppError{Kind: netclient.BadResponse, Message: "The structure file could not be read: " + err.Error()}
	}
	return Panel[StructureBundle]{
		Ready:     true,
		Data:      StructureBundle{Models: list, Selected: index, Pdb: file.Text, Residues: residues},
		FetchedAt: file.Meta.FetchedAt,
		FromCache: file.Meta.FromCache,
	}, nil
}

// fastaSeqRE accepts residue letters and the stop sign.
var fastaSeqRE = regexp.MustCompile(`^[A-Za-z*]+$`)

// ParseFasta pulls the residue letters out of a FASTA text ("" when it is not FASTA).
func ParseFasta(text string) string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) < 2 || !strings.HasPrefix(lines[0], ">") {
		return ""
	}
	seq := strings.Map(func(r rune) rune {
		if jsnum.IsSpace(r) {
			return -1
		}
		return r
	}, strings.Join(lines[1:], ""))
	if !fastaSeqRE.MatchString(seq) {
		return ""
	}
	return strings.ToUpper(seq)
}

// LoadIsoformSequence fetches the sequence of another isoform.
func LoadIsoformSequence(c *api.Client, isoform string) (string, error) {
	r, err := c.GetIsoformFasta(isoform)
	if err != nil {
		return "", err
	}
	seq := ParseFasta(r.Text)
	if seq == "" {
		return "", &netclient.AppError{Kind: netclient.BadResponse, Message: "The isoform file was not valid FASTA."}
	}
	return seq, nil
}

// SourceResult is one ortholog source's table.
type SourceResult struct {
	Rows      []OrthologRow `json:"rows"`
	FetchedAt int64         `json:"fetchedAt"`
	// LineageMissing is true when lineages could not be fetched, so groups may read "Unclassified".
	LineageMissing bool `json:"lineageMissing"`
}

// rowsFor looks up the lineages of the species in a call list; a failure leaves them unclassified.
func rowsFor(c *api.Client, calls []domain.OrthologCall) ([]OrthologRow, bool) {
	var taxa []ids.TaxonID
	seen := map[ids.TaxonID]bool{}
	for _, call := range calls {
		if !seen[call.Value.Taxon.ID] {
			seen[call.Value.Taxon.ID] = true
			taxa = append(taxa, call.Value.Taxon.ID)
		}
	}
	l, err := c.GetTaxaLineages(taxa)
	if err != nil {
		return BuildRows(calls, nil), true
	}
	return BuildRows(calls, l.ByID), false
}

// firstFetched is the fetch time of the first call, or now when there are none.
func firstFetched(calls []domain.OrthologCall) int64 {
	if len(calls) > 0 {
		return calls[0].FetchedAt
	}
	return now()
}

// LoadNcbiOrthologs loads NCBI's ortholog calls for a gene, with lineage groups.
func LoadNcbiOrthologs(c *api.Client, gene ids.NcbiGeneID) (Panel[SourceResult], error) {
	all, err := c.GetNcbiOrthologs(gene, nil)
	if err != nil {
		return Panel[SourceResult]{}, err
	}
	// NCBI lists the query gene itself for some species; it is not an ortholog of itself.
	calls := []domain.OrthologCall{}
	for _, call := range all {
		if call.Value.GeneID != gene {
			calls = append(calls, call)
		}
	}
	rows, missing := rowsFor(c, calls)
	at := firstFetched(all)
	return Panel[SourceResult]{Ready: true, Data: SourceResult{Rows: rows, FetchedAt: at, LineageMissing: missing}, FetchedAt: at}, nil
}

// OrthoDBResult is the OrthoDB table plus the groups offered and the one shown.
type OrthoDBResult struct {
	SourceResult
	Groups   []api.OrthoDBGroupHit                 `json:"groups"`
	Selected ids.OrthoDBGroupID                    `json:"selected"`
	Info     *domain.Sourced[api.OrthoDBGroupInfo] `json:"info"`
}

// DefaultMaxGroupGenes is the largest group loaded by default (bigger groups are several MB).
const DefaultMaxGroupGenes = 1500

// ChooseDefaultGroup picks the broadest group with at most DefaultMaxGroupGenes genes, else the
// smallest group offered. ok is false when there are no groups.
func ChooseDefaultGroup(groups []api.OrthoDBGroupHit) (api.OrthoDBGroupHit, bool) {
	if len(groups) == 0 {
		return api.OrthoDBGroupHit{}, false
	}
	value := func(p *float64, missing float64) float64 {
		if p == nil {
			return missing
		}
		return *p
	}
	inf := math.Inf(1) // a missing gene count counts as Infinity, as in TypeScript
	var fits []api.OrthoDBGroupHit
	for _, g := range groups {
		if value(g.GeneCount, inf) <= DefaultMaxGroupGenes {
			fits = append(fits, g)
		}
	}
	if len(fits) > 0 {
		best := fits[0]
		for _, g := range fits[1:] {
			if value(g.SpeciesCount, 0) > value(best.SpeciesCount, 0) {
				best = g
			}
		}
		return best, true
	}
	best := groups[0]
	for _, g := range groups[1:] {
		if value(g.GeneCount, inf) < value(best.GeneCount, inf) {
			best = g
		}
	}
	return best, true
}

// LoadOrthoDB searches OrthoDB for a protein's groups, then loads the members of the wanted group
// (or the default one) with lineage groups. The group details are optional: a failure leaves them out.
func LoadOrthoDB(c *api.Client, acc ids.UniProtAccession, wanted ids.OrthoDBGroupID) (Panel[OrthoDBResult], error) {
	s, err := c.SearchOrthoDB(acc, 0)
	if err != nil {
		return Panel[OrthoDBResult]{}, err
	}
	groups := s.Value
	var chosen api.OrthoDBGroupHit
	found := false
	for _, g := range groups {
		if g.ID == wanted {
			chosen, found = g, true
			break
		}
	}
	if !found {
		chosen, found = ChooseDefaultGroup(groups)
	}
	if !found {
		return empty[OrthoDBResult]("OrthoDB has no orthologous group containing " + string(acc) + ". That is not evidence the gene is unique to this species."), nil
	}
	type infoResult struct {
		v   domain.Sourced[api.OrthoDBGroupInfo]
		err error
	}
	infoCh := make(chan infoResult, 1)
	go func() {
		v, err := c.GetOrthoDBGroup(chosen.ID)
		infoCh <- infoResult{v, err}
	}()
	members, err := c.GetOrthoDBOrthologs(chosen.ID, nil)
	info := <-infoCh
	if err != nil {
		return Panel[OrthoDBResult]{}, err
	}
	rows, missing := rowsFor(c, members)
	at := firstFetched(members)
	res := OrthoDBResult{SourceResult: SourceResult{Rows: rows, FetchedAt: at, LineageMissing: missing}, Groups: groups, Selected: chosen.ID}
	if info.err == nil {
		res.Info = &info.v
	}
	return Panel[OrthoDBResult]{Ready: true, Data: res, FetchedAt: at}, nil
}

// ChooseTranscript is the default transcript: MANE Select, then RefSeq Select, then the longest with
// exon data, then the first listed (the same rule as the UI's chooseTranscript). It returns the index.
func ChooseTranscript(list []domain.Transcript) int {
	for _, want := range []string{"MANE_SELECT", "REFSEQ_SELECT"} {
		for i, t := range list {
			if t.SelectCategory == want {
				return i
			}
		}
	}
	best, length := -1, -1.0
	for i, t := range list {
		l := 0.0
		if t.Length != nil {
			l = *t.Length
		}
		if len(t.Exons) > 0 && l > length {
			best, length = i, l
		}
	}
	if best >= 0 {
		return best
	}
	return 0
}
