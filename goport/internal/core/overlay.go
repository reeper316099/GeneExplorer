package core

import (
	"encoding/json"
	"fmt"

	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
)

// Overlay limits: at least MinPairs confident pairs, and MinIdentity sequence identity.
const (
	MinPairs    = 10
	MinIdentity = 0.3
)

// OverlayPair is one aligned residue pair after B was moved onto A.
type OverlayPair struct {
	A        int     `json:"a"` // 1-based residue numbers
	B        int     `json:"b"`
	PlddtA   float64 `json:"plddtA"`
	PlddtB   float64 `json:"plddtB"`
	Used     bool    `json:"used"`     // both residues met the threshold, so the pair shaped the fit
	Distance float64 `json:"distance"` // Angstrom between the paired C-alpha atoms after the move
}

// OverlayResult is the structure overlay, or why none was made (reason: dissimilar,
// too_few_confident, no_alignment, no_structure).
type OverlayResult struct {
	OK                 bool
	Superposition      bio.Superposition
	Pairs              []OverlayPair
	Used               int
	Aligned            int
	WithoutCoordinates int
	Threshold          float64
	Caveats            []string
	Reason             string
	Message            string
	Identity           *float64
}

// MarshalJSON writes the success or the failure shape.
func (o OverlayResult) MarshalJSON() ([]byte, error) {
	if !o.OK {
		return json.Marshal(struct {
			OK       bool     `json:"ok"`
			Reason   string   `json:"reason"`
			Message  string   `json:"message"`
			Identity *float64 `json:"identity"`
			Used     int      `json:"used"`
			Aligned  int      `json:"aligned"`
		}{false, o.Reason, o.Message, o.Identity, o.Used, o.Aligned})
	}
	return json.Marshal(struct {
		OK                 bool              `json:"ok"`
		Superposition      bio.Superposition `json:"superposition"`
		Pairs              []OverlayPair     `json:"pairs"`
		Used               int               `json:"used"`
		Aligned            int               `json:"aligned"`
		WithoutCoordinates int               `json:"withoutCoordinates"`
		Threshold          float64           `json:"threshold"`
		Caveats            []string          `json:"caveats"`
	}{true, o.Superposition, o.Pairs, o.Used, o.Aligned, o.WithoutCoordinates, o.Threshold, o.Caveats})
}

// percent1 formats a fraction as a percentage with one decimal, like (x * 100).toFixed(1).
func percent1(x float64) string { return jsnum.ToFixed(x*100, 1) }

// BuildOverlay pairs residues through the alignment, keeps pairs confident (pLDDT >= threshold) in
// both models, moves B onto A, and reports RMSD with its counts. It refuses, with a reason, when the
// result would not mean anything. alignment nil means the sequences were not aligned.
func BuildOverlay(alignment *bio.Alignment, residuesA, residuesB []bio.Residue, threshold float64) OverlayResult {
	if alignment == nil {
		return OverlayResult{Reason: "no_alignment", Message: "The sequences have not been aligned (or could not be), so residues cannot be paired."}
	}
	identity := alignment.Identity.OverAligned
	if len(residuesA) == 0 || len(residuesB) == 0 {
		return OverlayResult{Reason: "no_structure", Message: "Both proteins need an AlphaFold model.", Identity: identity}
	}
	if identity == nil || *identity < MinIdentity {
		shown := "not defined"
		if identity != nil {
			shown = percent1(*identity) + "%"
		}
		return OverlayResult{
			Reason:   "dissimilar",
			Message:  "Sequence identity is " + shown + ", below the " + jsnum.String(MinIdentity*100) + "% needed for residue pairing to be meaningful. Below that, an alignment of two proteins does not show they share a fold, so no superposition is made.",
			Identity: identity, Aligned: alignment.Stats.AlignedColumns,
		}
	}
	byA, byB := byNumber(residuesA), byNumber(residuesB)
	type pair struct{ a, b bio.Residue }
	var paired []pair
	for _, p := range alignment.Pairs {
		ra, okA := byA[p[0]+1]
		rb, okB := byB[p[1]+1]
		if okA && okB {
			paired = append(paired, pair{ra, rb})
		}
	}
	withoutCoordinates := len(alignment.Pairs) - len(paired)
	var confident []pair
	for _, p := range paired {
		if p.a.Bfactor >= threshold && p.b.Bfactor >= threshold {
			confident = append(confident, p)
		}
	}
	if len(confident) < MinPairs {
		return OverlayResult{
			Reason: "too_few_confident",
			Message: fmt.Sprintf("Only %d of %d aligned positions have pLDDT of at least %s in both models; at least %d are needed. Lower the threshold (low-confidence regions are often disordered) or compare a different pair.",
				len(confident), len(paired), jsnum.String(threshold), MinPairs),
			Identity: identity, Used: len(confident), Aligned: len(paired),
		}
	}
	moving := make([]bio.Vec3, len(confident))
	fixed := make([]bio.Vec3, len(confident))
	used := map[int]bool{}
	for i, p := range confident {
		moving[i], fixed[i] = p.b.CA, p.a.CA
		used[p.a.Number] = true
	}
	sp, err := bio.Superpose(moving, fixed)
	if err != nil {
		return OverlayResult{Reason: "too_few_confident", Message: err.Error(), Identity: identity, Used: len(confident), Aligned: len(paired)}
	}
	pairs := make([]OverlayPair, len(paired))
	for i, p := range paired {
		m := bio.Apply(sp.Rotation, sp.Translation, p.b.CA)
		pairs[i] = OverlayPair{
			A: p.a.Number, B: p.b.Number, PlddtA: p.a.Bfactor, PlddtB: p.b.Bfactor, Used: used[p.a.Number],
			Distance: jsnum.Hypot(m[0]-p.a.CA[0], m[1]-p.a.CA[1], m[2]-p.a.CA[2]),
		}
	}
	caveats := []string{
		"RMSD depends on which residues are used: here only positions with pLDDT of at least " + jsnum.String(threshold) + " in both models.",
		"Flexible loops and low-confidence regions are left out on purpose, so the number describes the confident core, not the whole protein.",
		"This is a distance between two predictions, not an experimental measurement.",
	}
	lenA, lenB := len(residuesA), len(residuesB)
	if float64(max(lenA, lenB))/float64(min(lenA, lenB)) > 1.5 {
		caveats = append(caveats, fmt.Sprintf("The proteins differ a lot in length (%d vs %d residues); a single global RMSD can be misleading when only part of one protein matches the other.", lenA, lenB))
	}
	if *identity < 0.4 {
		caveats = append(caveats, "Sequence identity is only "+percent1(*identity)+"%; with domain rearrangements a single global RMSD is misleading.")
	}
	return OverlayResult{
		OK: true, Superposition: sp, Pairs: pairs, Used: len(confident), Aligned: len(paired),
		WithoutCoordinates: withoutCoordinates, Threshold: threshold, Caveats: caveats,
	}
}
