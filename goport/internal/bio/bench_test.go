package bio

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

// g3Inputs loads the same inputs as tools/go-port-bench/g3.ts.
func g3Inputs(b *testing.B) (refs bioRef, laczA, laczB string, pdbs []string) {
	b.Helper()
	raw, err := os.ReadFile("../../../tests/fixtures/reference/align-refs.json")
	if err != nil {
		b.Fatal(err)
	}
	if err := json.Unmarshal(raw, &refs); err != nil {
		b.Fatal(err)
	}
	for _, c := range refs.Cases {
		if c.Name == "real P00722 vs P06864" {
			laczA, laczB = c.A, c.B
		}
	}
	entries, _ := os.ReadDir("../../../tests/fixtures/api")
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".pdb") {
			p, _ := os.ReadFile("../../../tests/fixtures/api/" + e.Name())
			pdbs = append(pdbs, string(p))
		}
	}
	return refs, laczA, laczB, pdbs
}

// cloud makes the same deterministic point cloud as the TypeScript benchmark.
func cloud(n int, k float64) []Vec3 {
	out := make([]Vec3, n)
	for i := range n {
		out[i] = Vec3{math.Sin(float64(i)*k) * 30, math.Cos(float64(i)*1.3*k) * 30, float64(i%17) - 8}
	}
	return out
}

// BenchmarkG3AllReferenceCases aligns all 38 Biopython reference pairs.
func BenchmarkG3AllReferenceCases(b *testing.B) {
	refs, _, _, _ := g3Inputs(b)
	for range b.N {
		for _, c := range refs.Cases {
			_, _ = AlignGlobal(context.Background(), c.A, c.B, opts(c.GapOpen, c.GapExtend))
		}
	}
}

// BenchmarkG3LacZ aligns the two lacZ proteins (1024 x 1030).
func BenchmarkG3LacZ(b *testing.B) {
	_, a, c, _ := g3Inputs(b)
	for range b.N {
		_, _ = AlignGlobal(context.Background(), a, c, DefaultAlignOptions)
	}
}

// BenchmarkG3Largest aligns 2000 x 1999 residues, close to the 4,000,000-cell limit.
func BenchmarkG3Largest(b *testing.B) {
	big := strings.Repeat("ACDEFGHIKLMNPQRSTVWY", 100)
	for range b.N {
		_, _ = AlignGlobal(context.Background(), big, big[1:], DefaultAlignOptions)
	}
}

// BenchmarkG3PDB parses and transforms the four recorded AlphaFold models.
func BenchmarkG3PDB(b *testing.B) {
	_, _, _, pdbs := g3Inputs(b)
	rot := [9]float64{0.36, 0.48, -0.8, -0.8, 0.6, 0, 0.48, 0.64, 0.6}
	for range b.N {
		for _, p := range pdbs {
			_, _, _ = ParseResidues(p)
			_ = TransformPDB(p, rot, Vec3{1, 2, 3})
		}
	}
}

// BenchmarkG3Superpose superposes 1,000 point pairs 100 times.
func BenchmarkG3Superpose(b *testing.B) {
	moving, fixed := cloud(1000, 1), cloud(1000, 1.01)
	for range b.N {
		for range 100 {
			_, _ = Superpose(moving, fixed)
		}
	}
}
