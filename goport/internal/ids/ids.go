// Package ids checks database identifiers, like src/shared/ids.ts: each parser accepts only the
// documented format and returns ok=false for anything else, so a malformed ID never enters the app.
package ids

import (
	"regexp"
	"strconv"

	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
)

// Distinct string types keep one kind of ID from being passed where another is expected.
type (
	UniProtAccession string
	UniProtIsoformID string
	NcbiGeneID       string
	OrthoDBGroupID   string
	EnsemblGeneID    string
	TaxonID          int64
)

var (
	// The official UniProt accession pattern (https://www.uniprot.org/help/accession_numbers).
	uniprotRE = regexp.MustCompile(`^(?:[OPQ][0-9][A-Z0-9]{3}[0-9]|[A-NR-Z][0-9](?:[A-Z][A-Z0-9]{2}[0-9]){1,2})$`)
	isoformRE = regexp.MustCompile(`^([A-Z0-9]+)-([1-9][0-9]*)$`)
	geneIDRE  = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
	digitsRE  = regexp.MustCompile(`^[0-9]+$`)
	orthodbRE = regexp.MustCompile(`^[0-9]+at[0-9]+$`)
	ensemblRE = regexp.MustCompile(`^((?:ENS[A-Z]{0,6})?G[0-9]{11})(?:\.[0-9]+)?$`)
)

// ParseUniProtAccession checks an accession such as P04637 (any case in, upper case out).
func ParseUniProtAccession(s string) (UniProtAccession, bool) {
	v := jsnum.Upper(jsnum.Trim(s))
	if !uniprotRE.MatchString(v) {
		return "", false
	}
	return UniProtAccession(v), true
}

// ParseUniProtIsoformID checks an isoform ID such as P04637-2 and returns it with its accession.
func ParseUniProtIsoformID(s string) (UniProtIsoformID, UniProtAccession, bool) {
	m := isoformRE.FindStringSubmatch(jsnum.Upper(jsnum.Trim(s)))
	if m == nil {
		return "", "", false
	}
	acc, ok := ParseUniProtAccession(m[1])
	if !ok {
		return "", "", false
	}
	return UniProtIsoformID(string(acc) + "-" + m[2]), acc, true
}

// ParseNcbiGeneID checks an NCBI Gene ID: a positive integer of up to 10 digits, kept as text.
func ParseNcbiGeneID(s string) (NcbiGeneID, bool) {
	v := jsnum.Trim(s)
	if !geneIDRE.MatchString(v) {
		return "", false
	}
	return NcbiGeneID(v), true
}

// TaxonFromNumber checks a taxonomy ID given as a JSON number: a positive safe integer.
func TaxonFromNumber(v float64) (TaxonID, bool) {
	if !jsnum.SafeInteger(v) || v <= 0 {
		return 0, false
	}
	return TaxonID(v), true
}

// TaxonFromString checks a taxonomy ID given as text: digits only, a positive safe integer.
func TaxonFromString(s string) (TaxonID, bool) {
	t := jsnum.Trim(s)
	if !digitsRE.MatchString(t) {
		return 0, false
	}
	return TaxonFromNumber(jsnum.Number(t))
}

// ParseOrthoDBGroupID checks an OrthoDB group ID such as 742841at7742.
func ParseOrthoDBGroupID(s string) (OrthoDBGroupID, bool) {
	v := jsnum.Trim(s)
	if !orthodbRE.MatchString(v) {
		return "", false
	}
	return OrthoDBGroupID(v), true
}

// ParseEnsemblGeneID checks an Ensembl gene ID; a version suffix (.12) is dropped.
func ParseEnsemblGeneID(s string) (EnsemblGeneID, bool) {
	m := ensemblRE.FindStringSubmatch(jsnum.Upper(jsnum.Trim(s)))
	if m == nil {
		return "", false
	}
	return EnsemblGeneID(m[1]), true
}

// String formats a taxon ID the way JavaScript prints the number.
func (t TaxonID) String() string { return strconv.FormatInt(int64(t), 10) }
