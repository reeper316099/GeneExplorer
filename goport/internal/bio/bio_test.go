package bio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
)

// --- shared helpers --------------------------------------------------------------------------------

// readJSON loads a JSON file into v.
func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}

// opts returns default options with the given gap scores.
func opts(open, ext int32) AlignOptions {
	o := DefaultAlignOptions
	o.GapOpen, o.GapExtend = open, ext
	return o
}

// mustAlign aligns and fails the test on refusal.
func mustAlign(t *testing.T, a, b string, o AlignOptions) Alignment {
	t.Helper()
	r, err := AlignGlobal(context.Background(), a, b, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// --- alignment vs Biopython ------------------------------------------------------------------------

type bioRef struct {
	Biopython string `json:"biopython"`
	Cases     []struct {
		Name         string `json:"name"`
		A, B         string
		GapOpen      int32  `json:"gapOpen"`
		GapExtend    int32  `json:"gapExtend"`
		Score        int32  `json:"score"`
		OptimalCount int    `json:"optimalCount"`
		AlignedA     string `json:"alignedA"`
		AlignedB     string `json:"alignedB"`
	} `json:"cases"`
}

func TestAlignMatchesBiopython(t *testing.T) {
	var refs bioRef
	readJSON(t, "../../../tests/fixtures/reference/align-refs.json", &refs)
	if refs.Biopython != "1.86" || len(refs.Cases) < 30 {
		t.Fatalf("reference file: biopython %s, %d cases", refs.Biopython, len(refs.Cases))
	}
	for _, c := range refs.Cases {
		o := opts(c.GapOpen, c.GapExtend)
		r := mustAlign(t, c.A, c.B, o)
		if r.Score != c.Score {
			t.Errorf("%s: score %d, Biopython %d", c.Name, r.Score, c.Score)
		}
		if strings.ReplaceAll(r.AlignedA, "-", "") != c.A || strings.ReplaceAll(r.AlignedB, "-", "") != c.B {
			t.Errorf("%s: alignment does not strip back to the inputs", c.Name)
		}
		if got := Rescore(r.AlignedA, r.AlignedB, o); got != c.Score {
			t.Errorf("%s: alignment re-scores to %d", c.Name, got)
		}
		if c.OptimalCount == 1 && (r.AlignedA != c.AlignedA || r.AlignedB != c.AlignedB) {
			t.Errorf("%s: Biopython found one optimal alignment and this is a different one", c.Name)
		}
	}
}

// --- identical to the TypeScript version -----------------------------------------------------------

type tsData struct {
	Align []struct {
		A, B      string
		GapOpen   int32           `json:"gapOpen"`
		GapExtend int32           `json:"gapExtend"`
		Result    json.RawMessage `json:"result"`
	} `json:"align"`
	PDBs []struct {
		File  string `json:"file"`
		Parse struct {
			OK      bool    `json:"ok"`
			Count   int     `json:"count"`
			Mean    float64 `json:"mean"`
			First   Residue `json:"first"`
			Last    Residue `json:"last"`
			SHA     string  `json:"sha"`
			Message string  `json:"message"`
		} `json:"parse"`
		TransformSHA string `json:"transformSha"`
	} `json:"pdbs"`
	Superpose []struct {
		Moving []Vec3 `json:"moving"`
		Fixed  []Vec3 `json:"fixed"`
		Result struct {
			OK    bool          `json:"ok"`
			Value Superposition `json:"value"`
		} `json:"result"`
	} `json:"superpose"`
}

// loadTS reads the TypeScript outputs (tools/go-port-bench/dump-ts-bio.ts).
func loadTS(t *testing.T) tsData {
	t.Helper()
	var d tsData
	readJSON(t, "testdata/ts-bio.json", &d)
	return d
}

// tsResult mirrors the TypeScript AlignResult JSON.
type tsResult struct {
	OK        bool       `json:"ok"`
	Alignment *Alignment `json:"alignment"`
	Reason    string     `json:"reason"`
	Message   string     `json:"message"`
}

func TestAlignIdenticalToTypeScript(t *testing.T) {
	d := loadTS(t)
	if len(d.Align) < 300 {
		t.Fatalf("only %d cases", len(d.Align))
	}
	for i, c := range d.Align {
		var want tsResult
		if err := json.Unmarshal(c.Result, &want); err != nil {
			t.Fatal(err)
		}
		got, err := AlignGlobal(context.Background(), c.A, c.B, opts(c.GapOpen, c.GapExtend))
		if !want.OK {
			var ae *AlignError
			if !errors.As(err, &ae) || string(ae.Reason) != want.Reason || ae.Message != want.Message {
				t.Errorf("case %d: want refusal %s %q, got %v", i, want.Reason, want.Message, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("case %d: %v", i, err)
			continue
		}
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want.Alignment)
		if string(g) != string(w) {
			t.Errorf("case %d (%d x %d, gaps %d/%d): Go and TypeScript differ\n go %s\n ts %s", i, len(c.A), len(c.B), c.GapOpen, c.GapExtend, short(g), short(w))
		}
	}
}

// short trims long output for error messages.
func short(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "…"
	}
	return string(b)
}

func TestPDBIdenticalToTypeScript(t *testing.T) {
	d := loadTS(t)
	if len(d.PDBs) == 0 {
		t.Fatal("no PDB files")
	}
	rot := [9]float64{0.36, 0.48, -0.8, -0.8, 0.6, 0, 0.48, 0.64, 0.6}
	for _, p := range d.PDBs {
		raw, err := os.ReadFile("../../../tests/fixtures/api/" + p.File)
		if err != nil {
			t.Fatal(err)
		}
		res, mean, err := ParseResidues(string(raw))
		if err != nil || !p.Parse.OK {
			t.Fatalf("%s: go %v, ts ok=%v", p.File, err, p.Parse.OK)
		}
		js, _ := json.Marshal(res)
		sum := sha256.Sum256(js)
		if len(res) != p.Parse.Count || mean != p.Parse.Mean || res[0] != p.Parse.First || res[len(res)-1] != p.Parse.Last || hex.EncodeToString(sum[:]) != p.Parse.SHA {
			t.Errorf("%s: residues differ (go %d, mean %v; ts %d, mean %v)", p.File, len(res), mean, p.Parse.Count, p.Parse.Mean)
		}
		moved := sha256.Sum256([]byte(TransformPDB(string(raw), rot, Vec3{12.3456, -0.0625, 7})))
		if hex.EncodeToString(moved[:]) != p.TransformSHA {
			t.Errorf("%s: transformed file differs from TypeScript", p.File)
		}
	}
}

func TestSuperposeMatchesTypeScript(t *testing.T) {
	d := loadTS(t)
	for i, c := range d.Superpose {
		got, err := Superpose(c.Moving, c.Fixed)
		if err != nil || !c.Result.OK {
			t.Fatalf("case %d: %v", i, err)
		}
		w := c.Result.Value
		if math.Abs(got.RMSD-w.RMSD) > 1e-9 {
			t.Errorf("case %d: rmsd %v vs %v", i, got.RMSD, w.RMSD)
		}
		for k := range 9 {
			if math.Abs(got.Rotation[k]-w.Rotation[k]) > 1e-9 {
				t.Errorf("case %d: rotation[%d] %v vs %v", i, k, got.Rotation[k], w.Rotation[k])
			}
		}
		for k := range 3 {
			if math.Abs(got.Translation[k]-w.Translation[k]) > 1e-7 {
				t.Errorf("case %d: translation[%d] %v vs %v", i, k, got.Translation[k], w.Translation[k])
			}
		}
	}
}

// --- superposition vs Biopython --------------------------------------------------------------------

func TestSuperposeMatchesBiopython(t *testing.T) {
	var refs struct {
		Cases []struct {
			Name        string     `json:"name"`
			Moving      []Vec3     `json:"moving"`
			Fixed       []Vec3     `json:"fixed"`
			Rotation    [9]float64 `json:"rotation"`
			Translation Vec3       `json:"translation"`
			RMSD        float64    `json:"rmsd"`
		} `json:"cases"`
	}
	readJSON(t, "../../../tests/fixtures/reference/superpose-refs.json", &refs)
	if len(refs.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range refs.Cases {
		r, err := Superpose(c.Moving, c.Fixed)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		if math.Abs(r.RMSD-c.RMSD) > 1e-6 {
			t.Errorf("%s: rmsd %v, Biopython %v", c.Name, r.RMSD, c.RMSD)
		}
		moved := make([]Vec3, len(c.Moving))
		for i, p := range c.Moving {
			moved[i] = Apply(r.Rotation, r.Translation, p)
		}
		if math.Abs(RMSD(moved, c.Fixed)-c.RMSD) > 1e-6 {
			t.Errorf("%s: applying the transform gives a different rmsd", c.Name)
		}
		// Rotation is not unique for planar sets and mirror images; elsewhere it must match.
		if !strings.HasPrefix(c.Name, "planar") && !strings.HasPrefix(c.Name, "mirror") && len(c.Moving) > 3 {
			for k := range 9 {
				if math.Abs(r.Rotation[k]-c.Rotation[k]) > 1e-5 {
					t.Errorf("%s: rotation[%d] %v, Biopython %v", c.Name, k, r.Rotation[k], c.Rotation[k])
				}
			}
			for k := range 3 {
				if math.Abs(r.Translation[k]-c.Translation[k]) > 1e-4 {
					t.Errorf("%s: translation[%d] %v, Biopython %v", c.Name, k, r.Translation[k], c.Translation[k])
				}
			}
		}
	}
}

// det3 is the determinant of a row-major 3x3 matrix.
func det3(r [9]float64) float64 {
	return r[0]*(r[4]*r[8]-r[5]*r[7]) - r[1]*(r[3]*r[8]-r[5]*r[6]) + r[2]*(r[3]*r[7]-r[4]*r[6])
}

func TestSuperposeIsAlwaysAProperRotation(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for trial := range 300 {
		n := 4 + rng.IntN(30)
		a, b := make([]Vec3, n), make([]Vec3, n)
		for i := range n {
			a[i] = Vec3{rng.Float64()*100 - 50, rng.Float64()*100 - 50, rng.Float64()*100 - 50}
			b[i] = Vec3{-a[i][0], a[i][1], a[i][2]} // a mirror image: the best answer must still not mirror
			if trial%2 == 0 {
				b[i] = Vec3{rng.Float64()*100 - 50, rng.Float64()*100 - 50, rng.Float64()*100 - 50}
			}
		}
		r, err := Superpose(a, b)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(det3(r.Rotation)-1) > 1e-9 {
			t.Fatalf("trial %d: determinant %v", trial, det3(r.Rotation))
		}
		if r.RMSD > RMSD(a, b)+1e-9 {
			t.Fatalf("trial %d: worse than not moving", trial)
		}
	}
	if _, err := Superpose(make([]Vec3, 3), make([]Vec3, 4)); err != ErrLengthMismatch {
		t.Error(err)
	}
	if _, err := Superpose(make([]Vec3, 2), make([]Vec3, 2)); err != ErrTooFewPoints {
		t.Error(err)
	}
	bad := []Vec3{{0, 0, 0}, {1, 0, 0}, {0, math.NaN(), 0}}
	if _, err := Superpose(bad, bad); err != ErrNotFinite {
		t.Error(err)
	}
}

// --- alignment properties --------------------------------------------------------------------------

// bruteForce is the best score over every possible alignment (tiny inputs only).
func bruteForce(a, b string, open, ext int32) int32 {
	best := int32(math.MinInt32)
	var walk func(i, j int, gap int, score int32)
	walk = func(i, j int, gap int, score int32) {
		if i == len(a) && j == len(b) {
			best = max(best, score)
			return
		}
		if i < len(a) && j < len(b) {
			walk(i+1, j+1, 0, score+Score(a[i], b[j]))
		}
		if i < len(a) {
			c := open
			if gap == 1 {
				c = ext
			}
			walk(i+1, j, 1, score+c)
		}
		if j < len(b) {
			c := open
			if gap == 2 {
				c = ext
			}
			walk(i, j+1, 2, score+c)
		}
	}
	walk(0, 0, 0, 0)
	return best
}

func TestAlignEqualsBruteForce(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	const aa = "ACDEFGHIKLMNPQRSTVWY"
	seq := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = aa[rng.IntN(len(aa))]
		}
		return string(b)
	}
	for trial := range 400 {
		a, b := seq(1+rng.IntN(6)), seq(1+rng.IntN(6))
		open, ext := int32(-11), int32(-1)
		if trial%2 == 1 {
			open, ext = -2, -1 // cheap gaps, so gaps really get used
		}
		r := mustAlign(t, a, b, opts(open, ext))
		if want := bruteForce(a, b, open, ext); r.Score != want {
			t.Fatalf("%s vs %s (gaps %d/%d): %d, brute force %d", a, b, open, ext, r.Score, want)
		}
		if Rescore(r.AlignedA, r.AlignedB, opts(open, ext)) != r.Score {
			t.Fatalf("%s vs %s: re-score differs", a, b)
		}
		if rev := mustAlign(t, b, a, opts(open, ext)); rev.Score != r.Score {
			t.Fatalf("%s vs %s: not symmetric", a, b)
		}
		for k := 1; k < len(r.Pairs); k++ {
			if r.Pairs[k][0] <= r.Pairs[k-1][0] || r.Pairs[k][1] <= r.Pairs[k-1][1] {
				t.Fatal("pairs not increasing")
			}
		}
	}
}

func TestAlignStatsLimitsAndCancel(t *testing.T) {
	r := mustAlign(t, "MKV", "MKVLL", DefaultAlignOptions)
	if r.Stats.Identities != 3 || r.Stats.AlignedColumns != 3 || r.Stats.Columns != 5 ||
		*r.Identity.OverAligned != 1 || math.Abs(*r.Identity.OverColumns-0.6) > 1e-12 || *r.Identity.OverShorter != 1 {
		t.Fatalf("%+v", r)
	}
	if mustAlign(t, "mk v", "MKV", DefaultAlignOptions).AlignedA != "MKV" {
		t.Fatal("case and whitespace")
	}
	if _, err := AlignGlobal(context.Background(), "MKUV", "MKXV", DefaultAlignOptions); err != nil {
		t.Fatal("rare letters should score as X")
	}
	self := strings.Repeat("ACDEFGHIKLMNPQRSTVWY", 75)
	if s := mustAlign(t, self, self, DefaultAlignOptions); s.Stats.Identities != 1500 || s.Stats.GapPositions != 0 {
		t.Fatal("self alignment")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var ae *AlignError
	if _, err := AlignGlobal(ctx, self, self, DefaultAlignOptions); !errors.As(err, &ae) || ae.Reason != Cancelled {
		t.Fatalf("cancel: %v", err)
	}
	calls := 0
	o := DefaultAlignOptions
	o.Progress = func(float64) { calls++ }
	mustAlign(t, self[:640], self[:640], o)
	if calls != 20 {
		t.Fatalf("progress called %d times, want 20", calls)
	}
}

// --- PDB edge cases --------------------------------------------------------------------------------

// atom builds a PDB ATOM line with fixed columns.
func atom(name, alt, res, chain string, num int, x, y, z, b float64) string {
	return "ATOM  " + "    1" + " " + padR(name, 4) + alt + padR(res, 3) + " " + chain + padL(itoa(num), 4) + "    " +
		padL(f3(x), 8) + padL(f3(y), 8) + padL(f3(z), 8) + "  1.00" + padL(f2(b), 6)
}

// padR, padL, itoa, f3 and f2 are tiny formatting helpers for atom().
func padR(s string, n int) string { return s + strings.Repeat(" ", max(0, n-len(s))) }
func padL(s string, n int) string { return strings.Repeat(" ", max(0, n-len(s))) + s }
func itoa(n int) string           { b, _ := json.Marshal(n); return string(b) }
func f3(v float64) string         { return toFixed3(v) }
func f2(v float64) string         { s := toFixed3(v); return s[:len(s)-1] }

func TestParseResiduesEdgeCases(t *testing.T) {
	text := strings.Join([]string{
		"HEADER    TEST",
		atom(" N  ", " ", "MET", "A", 1, 1, 2, 3, 90),
		atom(" CA ", " ", "MET", "A", 1, 1.5, 2.5, 3.5, 91),
		atom(" CA ", "A", "LYS", "A", 2, 4, 5, 6, 60),
		atom(" CA ", "B", "LYS", "A", 2, 9, 9, 9, 10), // alternate location B: skipped
		atom(" CA ", " ", "UNK", " ", 3, 7, 8, 9, 30),
	}, "\n")
	res, mean, err := ParseResidues(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || res[0].Code != "M" || res[1].Code != "K" || res[2].Code != "X" || res[2].Chain != "A" ||
		res[0].CA != (Vec3{1.5, 2.5, 3.5}) || math.Abs(mean-(91+60+30)/3.0) > 1e-12 {
		t.Fatalf("%+v mean %v", res, mean)
	}
	if _, _, err := ParseResidues("HEADER only\n"); err != ErrNoCA {
		t.Fatalf("no CA: %v", err)
	}
	broken := atom(" CA ", " ", "ALA", "A", 1, 1, 2, 3, 50)
	broken = broken[:30] + "  abc.de" + broken[38:]
	if _, _, err := ParseResidues(broken); err == nil || !strings.HasPrefix(err.Error(), "Malformed ATOM record") {
		t.Fatalf("malformed: %v", err)
	}
	for _, tc := range []struct {
		p    float64
		band string
	}{{95, "very_high"}, {90, "confident"}, {70.1, "confident"}, {70, "low"}, {50, "very_low"}} {
		if PlddtBand(tc.p) != tc.band {
			t.Errorf("pLDDT %v: %s", tc.p, PlddtBand(tc.p))
		}
	}
}

func TestToFixed3MatchesJavaScript(t *testing.T) {
	// Expected values printed by Node 22: (v).toFixed(3).
	cases := map[float64]string{
		0.0625: "0.063", -0.0625: "-0.063", -0.0001: "-0.000", 0: "0.000", 2.5: "2.500", 1.0005: "1.000",
		0.0005: "0.001", 12.3455: "12.345", -7.0625: "-7.063", 123456.0625: "123456.063", 0.1875: "0.188",
		-0.3125: "-0.313", 99999.9995: "100000.000",
	}
	for v, want := range cases {
		if got := toFixed3(v); got != want {
			t.Errorf("toFixed3(%v) = %q, JavaScript gives %q", v, got, want)
		}
	}
	if toFixed3(math.Copysign(0, -1)) != "0.000" {
		t.Error("negative zero")
	}
}

// --- fuzzing ---------------------------------------------------------------------------------------

func FuzzParseResidues(f *testing.F) {
	f.Add(atom(" CA ", " ", "ALA", "A", 1, 1, 2, 3, 50))
	f.Add("ATOM        CA ")
	f.Fuzz(func(t *testing.T, text string) {
		res, _, err := ParseResidues(text)
		if err == nil && len(res) == 0 {
			t.Fatal("success with no residues")
		}
		_ = TransformPDB(text, [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1}, Vec3{})
	})
}

func FuzzAlign(f *testing.F) {
	f.Add("MKV", "MKVLL")
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a)*len(b) > 20000 {
			return
		}
		r, err := AlignGlobal(context.Background(), a, b, DefaultAlignOptions)
		if err != nil {
			return
		}
		if Rescore(r.AlignedA, r.AlignedB, DefaultAlignOptions) != r.Score {
			t.Fatal("re-score differs")
		}
	})
}
