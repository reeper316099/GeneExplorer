// Package bio is the science code: global protein alignment (Needleman-Wunsch with affine gaps,
// Gotoh 1982) scored with BLOSUM62, a PDB C-alpha reader, and optimal rigid superposition (Horn 1987
// quaternion method). It is a port of src/bio/*.ts and gives the same results: the alignment is
// identical column for column (same tie-breaking), and everything is checked against the same
// Biopython reference files.
package bio

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

// AlignOptions are the scoring and safety settings.
type AlignOptions struct {
	GapOpen   int32 // score of the first gap position (negative)
	GapExtend int32 // score of each further gap position (negative)
	MaxCells  int   // refuse inputs whose DP table would be larger (memory guard)
	// Progress, if set, is called about every 32 rows with the fraction done (0-1).
	Progress func(fraction float64)
}

// DefaultAlignOptions matches the TypeScript defaults (and Biopython's usual protein settings).
var DefaultAlignOptions = AlignOptions{GapOpen: -11, GapExtend: -1, MaxCells: 4_000_000}

// Stats counts what an alignment contains.
type Stats struct {
	Columns        int `json:"columns"`        // total alignment columns
	AlignedColumns int `json:"alignedColumns"` // columns where neither sequence has a gap
	Identities     int `json:"identities"`
	Positives      int `json:"positives"` // aligned columns with a positive BLOSUM62 score (includes identities)
	GapPositions   int `json:"gapPositions"`
	GapOpenings    int `json:"gapOpenings"` // separate gap runs
}

// Identity is sequence identity under three denominators (nil when the denominator is 0).
type Identity struct {
	OverAligned *float64 `json:"overAligned"` // identities / aligned non-gap columns (headline)
	OverColumns *float64 `json:"overColumns"` // identities / all columns (gaps count against identity)
	OverShorter *float64 `json:"overShorter"` // identities / length of the shorter sequence
}

// Alignment is a finished global alignment.
type Alignment struct {
	Score    int32    `json:"score"`
	AlignedA string   `json:"alignedA"`
	AlignedB string   `json:"alignedB"`
	Pairs    [][2]int `json:"pairs"` // 0-based residue indices for every aligned non-gap column, in order
	Stats    Stats    `json:"stats"`
	Identity Identity `json:"identity"`
}

// FailReason says why an alignment was refused.
type FailReason string

// The reasons, matching the TypeScript AlignResult.
const (
	EmptySequence FailReason = "empty_sequence"
	TooLarge      FailReason = "too_large"
	BadCharacter  FailReason = "bad_character"
	Cancelled     FailReason = "cancelled"
)

// AlignError is a refused alignment with a message for people.
type AlignError struct {
	Reason  FailReason
	Message string
}

// Error implements error.
func (e *AlignError) Error() string { return e.Message }

const neg int32 = -(1 << 29)

// xIndex is where rare letters (U, O, J, ...) score: the X row.
var xIndex = strings.IndexByte(Letters, 'X')

// letterIndex maps an uppercase letter to its BLOSUM62 row; rare letters score as X.
func letterIndex(c byte) int {
	if i := strings.IndexByte(Letters, c); i >= 0 {
		return i
	}
	return xIndex
}

// Normalize removes whitespace and upper-cases a sequence. It returns false unless only A-Z and '*'
// remain.
func Normalize(seq string) (string, bool) {
	var b strings.Builder
	b.Grow(len(seq))
	for _, r := range seq {
		switch {
		case unicode.IsSpace(r):
		case r >= 'a' && r <= 'z':
			b.WriteByte(byte(r - 'a' + 'A'))
		case (r >= 'A' && r <= 'Z') || r == '*':
			b.WriteByte(byte(r))
		default:
			return "", false
		}
	}
	return b.String(), true
}

// Score returns the BLOSUM62 score for two residue letters.
func Score(a, b byte) int32 { return Blosum62[letterIndex(a)][letterIndex(b)] }

// fraction returns num/den, or nil when den is 0.
func fraction(num, den int) *float64 {
	if den <= 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

// Identities computes identity under the three denominators.
func Identities(s Stats, lenA, lenB int) Identity {
	return Identity{
		OverAligned: fraction(s.Identities, s.AlignedColumns),
		OverColumns: fraction(s.Identities, s.Columns),
		OverShorter: fraction(s.Identities, min(lenA, lenB)),
	}
}

// Rescore scores a finished alignment from scratch (independent of the DP; used by tests).
func Rescore(alignedA, alignedB string, o AlignOptions) int32 {
	var score int32
	inA, inB := false, false
	for k := 0; k < len(alignedA); k++ {
		a, b := alignedA[k], alignedB[k]
		switch {
		case a == '-':
			if inA {
				score += o.GapExtend
			} else {
				score += o.GapOpen
			}
			inA, inB = true, false
		case b == '-':
			if inB {
				score += o.GapExtend
			} else {
				score += o.GapOpen
			}
			inB, inA = true, false
		default:
			score += Score(a, b)
			inA, inB = false, false
		}
	}
	return score
}

// CountStats counts identities, positives and gaps of two equal-length gapped strings.
func CountStats(alignedA, alignedB string) Stats {
	s := Stats{Columns: len(alignedA)}
	prev := byte(0)
	for k := 0; k < len(alignedA); k++ {
		a, b := alignedA[k], alignedB[k]
		if a == '-' || b == '-' {
			s.GapPositions++
			kind := byte('b')
			if a == '-' {
				kind = 'a'
			}
			if prev != kind {
				s.GapOpenings++
			}
			prev = kind
			continue
		}
		s.AlignedColumns++
		if a == b {
			s.Identities++
		}
		if Score(a, b) > 0 {
			s.Positives++
		}
		prev = 'm'
	}
	return s
}

// groupThousands writes n with comma separators ("4,000,000"), like the TypeScript message.
func groupThousands(n int) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// AlignGlobal aligns two protein sequences globally. Ties are broken diagonal > gap in B (up) > gap
// in A (left), exactly like the TypeScript version. ctx cancels a long alignment (checked every 32 rows).
func AlignGlobal(ctx context.Context, seqA, seqB string, o AlignOptions) (Alignment, error) {
	a, okA := Normalize(seqA)
	b, okB := Normalize(seqB)
	if !okA || !okB {
		return Alignment{}, &AlignError{BadCharacter, "Sequences may contain letters only."}
	}
	m, n := len(a), len(b)
	if m == 0 || n == 0 {
		return Alignment{}, &AlignError{EmptySequence, "Cannot align an empty sequence."}
	}
	if m*n > o.MaxCells {
		return Alignment{}, &AlignError{TooLarge, fmt.Sprintf(
			"These sequences (%d x %d residues) are too long to align inside the app (limit %s cells).", m, n, groupThousands(o.MaxCells))}
	}
	gOpen, gExt := o.GapOpen, o.GapExtend
	w := n + 1
	size := (m + 1) * w
	// M: last column is a residue pair. X: gap in B (consumes a residue of A). Y: gap in A.
	M := make([]int32, size)
	X := make([]int32, size)
	Y := make([]int32, size)
	for k := range size {
		M[k], X[k], Y[k] = neg, neg, neg
	}
	ai := make([]uint8, m)
	bi := make([]uint8, n)
	for i := range m {
		ai[i] = uint8(letterIndex(a[i]))
	}
	for j := range n {
		bi[j] = uint8(letterIndex(b[j]))
	}
	M[0] = 0
	for j := 1; j <= n; j++ {
		Y[j] = gOpen + int32(j-1)*gExt
	}
	for i := 1; i <= m; i++ {
		X[i*w] = gOpen + int32(i-1)*gExt
	}

	for i := 1; i <= m; i++ {
		if i%32 == 0 {
			if ctx.Err() != nil {
				return Alignment{}, &AlignError{Cancelled, "Alignment cancelled."}
			}
			if o.Progress != nil {
				o.Progress(float64(i) / float64(m))
			}
		}
		row := &Blosum62[ai[i-1]]
		base := i * w
		for j := 1; j <= n; j++ {
			k := base + j
			d, up, left := k-w-1, k-w, k-1
			M[k] = row[bi[j-1]] + max(M[d], X[d], Y[d])
			X[k] = max(M[up]+gOpen, X[up]+gExt, Y[up]+gOpen)
			Y[k] = max(M[left]+gOpen, Y[left]+gExt, X[left]+gOpen)
		}
	}

	end := m*w + n
	score := max(M[end], X[end], Y[end])
	state := byte('Y')
	if M[end] == score {
		state = 'M'
	} else if X[end] == score {
		state = 'X'
	}

	outA := make([]byte, 0, m+n)
	outB := make([]byte, 0, m+n)
	pairs := make([][2]int, 0, min(m, n))
	i, j := m, n
	for i > 0 || j > 0 {
		k := i*w + j
		switch state {
		case 'M':
			target := M[k] - Score(a[i-1], b[j-1])
			outA = append(outA, a[i-1])
			outB = append(outB, b[j-1])
			pairs = append(pairs, [2]int{i - 1, j - 1})
			d := k - w - 1
			i--
			j--
			switch {
			case M[d] == target:
				state = 'M'
			case X[d] == target:
				state = 'X'
			default:
				state = 'Y'
			}
		case 'X':
			target := X[k]
			outA = append(outA, a[i-1])
			outB = append(outB, '-')
			up := k - w
			i--
			if i == 0 && j == 0 {
				break
			}
			switch {
			case M[up]+gOpen == target:
				state = 'M'
			case X[up]+gExt == target:
				state = 'X'
			default:
				state = 'Y'
			}
		default:
			target := Y[k]
			outA = append(outA, '-')
			outB = append(outB, b[j-1])
			left := k - 1
			j--
			if i == 0 && j == 0 {
				break
			}
			switch {
			case M[left]+gOpen == target:
				state = 'M'
			case Y[left]+gExt == target:
				state = 'Y'
			default:
				state = 'X'
			}
		}
	}
	reverse(outA)
	reverse(outB)
	for l, r := 0, len(pairs)-1; l < r; l, r = l+1, r-1 {
		pairs[l], pairs[r] = pairs[r], pairs[l]
	}
	alignedA, alignedB := string(outA), string(outB)
	stats := CountStats(alignedA, alignedB)
	return Alignment{Score: score, AlignedA: alignedA, AlignedB: alignedB, Pairs: pairs, Stats: stats, Identity: Identities(stats, m, n)}, nil
}

// reverse reverses a byte slice in place.
func reverse(s []byte) {
	for l, r := 0, len(s)-1; l < r; l, r = l+1, r-1 {
		s[l], s[r] = s[r], s[l]
	}
}
