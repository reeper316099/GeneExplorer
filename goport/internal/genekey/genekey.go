// Package genekey validates gene identifiers before they are used in storage keys or file names.
// GeneExplorer covers every species, so a symbol alone is never a key (TP53 exists in many species):
// saved genes are keyed by NCBI Gene ID, or by UniProt accession for a protein with no NCBI gene
// record, and the symbol is only added to file tags when it is safe. The two never collide: gene IDs are
// digits and accessions start with a letter.
package genekey

import (
	"fmt"
	"regexp"
	"strings"
)

// GeneID is the key of a saved gene: an NCBI Gene ID (digits, no leading zero) or a UniProt accession.
type GeneID string

// The two key shapes: an NCBI Gene ID, and the official UniProt accession pattern.
const (
	numberShape    = `[1-9][0-9]{0,11}`
	accessionShape = `[OPQ][0-9][A-Z0-9]{3}[0-9]|[A-NR-Z][0-9](?:[A-Z][A-Z0-9]{2}[0-9]){1,2}`
	keyShape       = `(?:` + numberShape + `|` + accessionShape + `)`
)

var (
	numberPattern = regexp.MustCompile(`^` + numberShape + `$`)
	geneIDPattern = regexp.MustCompile(`^` + keyShape + `$`)
	symbolPattern = regexp.MustCompile(`^[A-Z0-9-]{1,20}$`)
	tagPattern    = regexp.MustCompile(`^(?:[A-Z0-9-]{1,20}|GENE)_` + keyShape + `$`)
)

// ParseGeneID checks that text is a saved-gene key and returns it typed.
func ParseGeneID(text string) (GeneID, error) {
	if !geneIDPattern.MatchString(text) {
		return "", fmt.Errorf("%q is not an NCBI Gene ID or UniProt accession", text)
	}
	return GeneID(text), nil
}

// Valid reports whether the ID still has the shape ParseGeneID accepts (for values read from storage).
func (id GeneID) Valid() bool { return geneIDPattern.MatchString(string(id)) }

// SymbolTag turns a symbol into its storage form ("tp53" -> "TP53"), or "" if it is not letters,
// numbers and hyphens up to 20 characters (for example fly symbols such as "Su(H)").
func SymbolTag(symbol string) string {
	tag := strings.ToUpper(symbol)
	if !symbolPattern.MatchString(tag) {
		return ""
	}
	return tag
}

// Tag is the label that groups one gene's saved files, such as "TP53_7157". A symbol that fails the
// check is replaced by "GENE" ("GENE_43852"), so unsafe text never reaches a file name.
func Tag(symbol string, id GeneID) (string, error) {
	if !id.Valid() {
		return "", fmt.Errorf("%q is not an NCBI Gene ID or UniProt accession", string(id))
	}
	s := SymbolTag(symbol)
	if s == "" {
		s = "GENE"
	}
	return s + "_" + string(id), nil
}

// ValidTag reports whether text is a tag that Tag could have produced.
func ValidTag(text string) bool { return tagPattern.MatchString(text) }

// ValidNumber reports whether text is a plain positive number, the shape of NCBI Gene and taxonomy IDs.
func ValidNumber(text string) bool { return numberPattern.MatchString(text) }
