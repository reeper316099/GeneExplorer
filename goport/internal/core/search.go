// Package core is the gene logic of src/core in Go: what a search means, how a gene and protein are
// linked, lineage groups, the gene page's slow panels, ortholog loading, and the comparison and
// structure overlay. Results serialise to exactly the JSON the TypeScript functions return.
package core

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/reeper316099/GeneExplorer/goport/internal/ids"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
)

// MaxQueryLength is the longest search the app accepts (in UTF-16 units, like JavaScript).
const MaxQueryLength = 100

// Query is what the user typed, classified. JSON: {kind, ...} with only the fields of that kind.
type Query struct {
	Kind      string               `json:"kind"`
	Max       int                  `json:"max,omitempty"`
	Isoform   ids.UniProtIsoformID `json:"isoform,omitempty"`
	Accession string               `json:"accession,omitempty"` // UniProt or RefSeq accession
	GeneID    ids.NcbiGeneID       `json:"geneId,omitempty"`
	ID        string               `json:"id,omitempty"` // Ensembl, HGNC or OrthoDB ID
	Symbol    string               `json:"symbol,omitempty"`
	Text      string               `json:"text,omitempty"`
}

var (
	refseqRE   = regexp.MustCompile(`(?i)^(?:NM|NR|XM|XR|NP|XP|WP|YP|NC|NG)_[0-9]+(?:\.[0-9]+)?$`)
	symbolRE   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,29}$`)
	prefixedRE = regexp.MustCompile(`(?i)^(?:GeneID|Gene ID|NCBI) *: *([0-9]+)$`)
	hgncRE     = regexp.MustCompile(`(?i)^HGNC *: *([0-9]+)$`)
	digitsRE   = regexp.MustCompile(`^[0-9]+$`)
)

// cleanQuery normalises Unicode (NFKC), turns control characters into spaces, collapses whitespace
// and trims. After this every whitespace run is one ASCII space, so the patterns above only need " ".
func cleanQuery(input string) string {
	t := norm.NFKC.String(input)
	t = strings.Map(func(r rune) rune {
		if r <= 0x1f || r == 0x7f {
			return ' '
		}
		return r
	}, t)
	return jsnum.Trim(jsnum.CollapseSpace(t))
}

// ClassifyQuery decides what kind of thing was typed, as src/core/search.ts does.
func ClassifyQuery(input string) Query {
	text := cleanQuery(input)
	if text == "" {
		return Query{Kind: "empty"}
	}
	if jsnum.Len(text) > MaxQueryLength {
		return Query{Kind: "too_long", Max: MaxQueryLength}
	}
	geneText := text
	m := prefixedRE.FindStringSubmatch(text)
	if m != nil {
		geneText = m[1]
	}
	if id, ok := ids.ParseNcbiGeneID(geneText); ok && (m != nil || digitsRE.MatchString(text)) {
		return Query{Kind: "ncbi_gene", GeneID: id}
	}
	if h := hgncRE.FindStringSubmatch(text); h != nil {
		return Query{Kind: "hgnc", ID: "HGNC:" + h[1]}
	}
	if g, ok := ids.ParseOrthoDBGroupID(text); ok {
		return Query{Kind: "orthodb_group", ID: string(g)}
	}
	if iso, acc, ok := ids.ParseUniProtIsoformID(text); ok {
		return Query{Kind: "uniprot_isoform", Isoform: iso, Accession: string(acc)}
	}
	if acc, ok := ids.ParseUniProtAccession(text); ok {
		return Query{Kind: "uniprot", Accession: string(acc)}
	}
	if e, ok := ids.ParseEnsemblGeneID(text); ok {
		return Query{Kind: "ensembl_gene", ID: string(e)}
	}
	if refseqRE.MatchString(text) {
		return Query{Kind: "refseq", Accession: jsnum.Upper(text)}
	}
	if symbolRE.MatchString(text) {
		return Query{Kind: "symbol", Symbol: text}
	}
	return Query{Kind: "free_text", Text: text}
}
