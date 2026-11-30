package core

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/reeper316099/GeneExplorer/goport/internal/bio"
	"github.com/reeper316099/GeneExplorer/goport/internal/domain"
	"github.com/reeper316099/GeneExplorer/goport/internal/jsnum"
)

// AlignResult is the TypeScript AlignResult: {ok:true, alignment} or {ok:false, reason, message}.
type AlignResult struct {
	OK        bool           `json:"ok"`
	Alignment *bio.Alignment `json:"alignment,omitempty"`
	Reason    string         `json:"reason,omitempty"`
	Message   string         `json:"message,omitempty"`
}

// AlignDefault aligns two sequences with the default settings.
func AlignDefault(a, b string) AlignResult {
	aln, err := bio.AlignGlobal(context.Background(), a, b, bio.DefaultAlignOptions)
	if err != nil {
		var ae *bio.AlignError
		if errors.As(err, &ae) {
			return AlignResult{Reason: string(ae.Reason), Message: ae.Message}
		}
		return AlignResult{Reason: string(bio.TooLarge), Message: err.Error()}
	}
	return AlignResult{OK: true, Alignment: &aln}
}

// CompareSide is one protein of a comparison, with its AlphaFold model and residues when loaded.
type CompareSide struct {
	Protein   domain.ProteinRecord    `json:"protein"`
	Structure *domain.StructureRecord `json:"structure,omitempty"`
	Residues  []bio.Residue           `json:"residues,omitempty"`
}

// MappedFeature is a feature of one protein carried through the alignment onto the other.
type MappedFeature struct {
	Feature  domain.ProteinFeature `json:"feature"`
	Mapped   *domain.Range         `json:"mapped"` // nil when no residue of the feature is aligned
	Coverage float64               `json:"coverage"`
}

// StructureComparison is {ok:true, superposition, pairsUsed, pairsAligned, plddtCutoff} or {ok:false, reason}.
type StructureComparison struct {
	OK            bool
	Superposition bio.Superposition
	PairsUsed     int
	PairsAligned  int
	PlddtCutoff   float64
	Reason        string
}

// MarshalJSON writes the shape of the outcome.
func (s StructureComparison) MarshalJSON() ([]byte, error) {
	if !s.OK {
		return json.Marshal(struct {
			OK     bool   `json:"ok"`
			Reason string `json:"reason"`
		}{false, s.Reason})
	}
	return json.Marshal(struct {
		OK            bool              `json:"ok"`
		Superposition bio.Superposition `json:"superposition"`
		PairsUsed     int               `json:"pairsUsed"`
		PairsAligned  int               `json:"pairsAligned"`
		PlddtCutoff   float64           `json:"plddtCutoff"`
	}{true, s.Superposition, s.PairsUsed, s.PairsAligned, s.PlddtCutoff})
}

// Orthology says whether a loaded ortholog call links the two proteins. Kind: reported or not_reported.
type Orthology struct {
	Kind  string                `json:"kind"`
	Calls []domain.OrthologCall `json:"calls,omitempty"`
	Text  string                `json:"text"`
}

// CompareModel is the full comparison of two proteins.
type CompareModel struct {
	Alignment   AlignResult         `json:"alignment"`
	SameSpecies bool                `json:"sameSpecies"`
	Orthology   Orthology           `json:"orthology"`
	FeaturesOfA []MappedFeature     `json:"featuresOfA"`
	FeaturesOfB []MappedFeature     `json:"featuresOfB"`
	Structure   StructureComparison `json:"structure"`
	Warnings    []string            `json:"warnings"`
}

// CompareOptions are the ortholog calls already loaded, the pLDDT cut-off (default 70) and a finished
// alignment (computed here when nil).
type CompareOptions struct {
	OrthologCalls []domain.OrthologCall `json:"orthologCalls,omitempty"`
	PlddtCutoff   *float64              `json:"plddtCutoff,omitempty"`
	Alignment     *AlignResult          `json:"alignment,omitempty"`
}

// MapFeature maps a feature range through aligned pairs (0-based) onto the other sequence; from is 0
// when the feature belongs to the first sequence.
func MapFeature(f domain.ProteinFeature, pairs [][2]int, from int) MappedFeature {
	to := 1 - from
	hits := 0
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, p := range pairs {
		pos := float64(p[from] + 1)
		if pos >= f.Start && pos <= f.End {
			hits++
			t := float64(p[to] + 1)
			lo, hi = math.Min(lo, t), math.Max(hi, t)
		}
	}
	if hits == 0 {
		return MappedFeature{Feature: f, Mapped: nil, Coverage: 0}
	}
	return MappedFeature{Feature: f, Mapped: &domain.Range{Start: lo, End: hi}, Coverage: float64(hits) / (f.End - f.Start + 1)}
}

// BuildComparison compares two proteins: alignment, feature mapping, optional superposition, and the
// cautions the UI must show. It never claims orthology unless a loaded call reports it.
func BuildComparison(a, b CompareSide, o CompareOptions) CompareModel {
	cutoff := 70.0
	if o.PlddtCutoff != nil {
		cutoff = *o.PlddtCutoff
	}
	pa, pb := a.Protein.Value, b.Protein.Value
	var alignment AlignResult
	if o.Alignment != nil {
		alignment = *o.Alignment
	} else {
		alignment = AlignDefault(pa.Sequence, pb.Sequence)
	}
	m := CompareModel{Alignment: alignment, SameSpecies: pa.Taxon.ID == pb.Taxon.ID, Warnings: []string{}}

	var reported []domain.OrthologCall
	var sources []string
	for _, c := range o.OrthologCalls {
		if c.Value.UniprotAccession == pa.Accession || c.Value.UniprotAccession == pb.Accession {
			reported = append(reported, c)
			if !containsString(sources, string(c.Source)) {
				sources = append(sources, string(c.Source))
			}
		}
	}
	if len(reported) > 0 {
		m.Orthology = Orthology{Kind: "reported", Calls: reported, Text: strings.Join(sources, " and ") + " lists these as orthologs. Orthology is inferred from sequence similarity, not directly observed."}
	} else {
		m.Orthology = Orthology{Kind: "not_reported", Text: "No ortholog call linking these two proteins was found in the loaded data. This page compares two sequences; it does not show they share an ancestor."}
		if !m.SameSpecies {
			m.Warnings = append(m.Warnings, "The two proteins come from different species and no loaded source calls them orthologs.")
		}
	}
	for _, s := range []CompareSide{a, b} {
		p := s.Protein.Value
		if !p.Reviewed {
			m.Warnings = append(m.Warnings, string(p.Accession)+" is unreviewed (UniProt TrEMBL): its annotation is automatic, not curated.")
		}
		if s.Structure != nil && s.Structure.Value.MeanPlddt < 70 {
			m.Warnings = append(m.Warnings, "The AlphaFold model for "+string(p.Accession)+" has low overall confidence (mean pLDDT "+jsnum.ToFixed(s.Structure.Value.MeanPlddt, 1)+").")
		}
		if s.Structure != nil && s.Structure.Value.Sequence != p.Sequence {
			m.Warnings = append(m.Warnings, "The AlphaFold model for "+string(p.Accession)+" was built from a different sequence than the current UniProt entry.")
		}
	}
	if !alignment.OK {
		m.Warnings = append(m.Warnings, alignment.Message)
	} else if id := alignment.Alignment.Identity.OverAligned; id != nil && *id < 0.3 {
		m.Warnings = append(m.Warnings, "Identity is below 30%: in this range sequence similarity alone cannot show that two proteins are related.")
	}

	var pairs [][2]int
	if alignment.OK {
		pairs = alignment.Alignment.Pairs
	}
	m.FeaturesOfA = make([]MappedFeature, len(pa.Features))
	for i, f := range pa.Features {
		m.FeaturesOfA[i] = MapFeature(f, pairs, 0)
	}
	m.FeaturesOfB = make([]MappedFeature, len(pb.Features))
	for i, f := range pb.Features {
		m.FeaturesOfB[i] = MapFeature(f, pairs, 1)
	}

	m.Structure = StructureComparison{Reason: "No AlphaFold model loaded for one or both proteins."}
	if !alignment.OK {
		m.Structure = StructureComparison{Reason: "The sequences could not be aligned, so residues cannot be paired."}
	} else if a.Residues != nil && b.Residues != nil {
		byA, byB := byNumber(a.Residues), byNumber(b.Residues)
		var usedA, usedB []bio.Vec3
		for _, p := range pairs {
			ra, okA := byA[p[0]+1]
			rb, okB := byB[p[1]+1]
			if okA && okB && ra.Bfactor >= cutoff && rb.Bfactor >= cutoff {
				usedA = append(usedA, ra.CA)
				usedB = append(usedB, rb.CA)
			}
		}
		sp, err := bio.Superpose(usedA, usedB)
		if err != nil {
			m.Structure = StructureComparison{Reason: "Not enough confident aligned residues to superpose (pLDDT >= " + jsnum.String(cutoff) + "): " + err.Error()}
		} else {
			m.Structure = StructureComparison{OK: true, Superposition: sp, PairsUsed: len(usedA), PairsAligned: len(pairs), PlddtCutoff: cutoff}
		}
	}
	return m
}

// byNumber indexes residues by number; a later residue with the same number wins, as in a JS Map.
func byNumber(rs []bio.Residue) map[int]bio.Residue {
	m := make(map[int]bio.Residue, len(rs))
	for _, r := range rs {
		m[r.Number] = r
	}
	return m
}

// containsString reports whether list holds s.
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
