package bio

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// Residue is one C-alpha atom read from a structure file. AlphaFold stores pLDDT (0-100) in the
// B-factor column.
type Residue struct {
	Chain   string     `json:"chain"`
	Number  int        `json:"number"`
	Code    string     `json:"code"` // one-letter amino-acid code ("X" when unknown)
	CA      [3]float64 `json:"ca"`
	Bfactor float64    `json:"bfactor"`
}

// threeToOne maps residue names to one-letter codes (MSE, selenomethionine, counts as M).
var threeToOne = map[string]string{
	"ALA": "A", "ARG": "R", "ASN": "N", "ASP": "D", "CYS": "C", "GLN": "Q", "GLU": "E", "GLY": "G",
	"HIS": "H", "ILE": "I", "LEU": "L", "LYS": "K", "MET": "M", "PHE": "F", "PRO": "P", "SER": "S",
	"THR": "T", "TRP": "W", "TYR": "Y", "VAL": "V", "SEC": "U", "PYL": "O", "MSE": "M",
}

// column returns line[from:to], clipped to the line like JavaScript's slice.
func column(line string, from, to int) string {
	if from >= len(line) {
		return ""
	}
	return line[from:min(to, len(line))]
}

// jsNumber reads a number the way JavaScript's Number() does for PDB columns: surrounding spaces are
// ignored, an empty column is 0, and anything else that is not a decimal number is NaN.
func jsNumber(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if strings.ContainsAny(strings.ToLower(s), "_xp") { // Go accepts hex floats and underscores; JavaScript does not
		return math.NaN()
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// jsParseInt reads a leading integer the way JavaScript's parseInt(s, 10) does; ok is false for NaN.
func jsParseInt(s string) (int, bool) {
	s = strings.TrimLeft(s, " \t\r\n\v\f")
	end := 0
	if end < len(s) && (s[end] == '+' || s[end] == '-') {
		end++
	}
	start := end
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == start {
		return 0, false
	}
	v, err := strconv.Atoi(s[:end])
	return v, err == nil
}

// finite reports whether every value is a finite number.
func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// ErrNoCA means the file had no C-alpha atoms.
var ErrNoCA = errors.New("No C-alpha atoms found in the structure file.")

// ParseResidues reads C-alpha residues from PDB text (fixed-column ATOM records). Alternate locations
// other than A are skipped. A line that does not parse cleanly fails the whole file. It also returns
// the mean B-factor (pLDDT for AlphaFold models).
func ParseResidues(text string) ([]Residue, float64, error) {
	var out []Residue
	sum := 0.0
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "ATOM  ") || strings.TrimSpace(column(line, 12, 16)) != "CA" {
			continue
		}
		if alt := column(line, 16, 17); alt != " " && alt != "A" { // a line too short for this column is skipped too
			continue
		}
		x, y, z := jsNumber(column(line, 30, 38)), jsNumber(column(line, 38, 46)), jsNumber(column(line, 46, 54))
		b := jsNumber(column(line, 60, 66))
		number, ok := jsParseInt(column(line, 22, 26))
		if !finite(x, y, z, b) || !ok {
			return nil, 0, errors.New(`Malformed ATOM record: "` + column(line, 0, 54) + `"`)
		}
		chain := strings.TrimSpace(column(line, 21, 22))
		if chain == "" {
			chain = "A"
		}
		code, known := threeToOne[strings.ToUpper(strings.TrimSpace(column(line, 17, 20)))]
		if !known {
			code = "X"
		}
		out = append(out, Residue{Chain: chain, Number: number, Code: code, CA: [3]float64{x, y, z}, Bfactor: b})
		sum += b
	}
	if len(out) == 0 {
		return nil, 0, ErrNoCA
	}
	return out, sum / float64(len(out)), nil
}

// PlddtBand is AlphaFold's confidence band for a pLDDT value (cut-offs 90 / 70 / 50).
func PlddtBand(plddt float64) string {
	switch {
	case plddt > 90:
		return "very_high"
	case plddt > 70:
		return "confident"
	case plddt > 50:
		return "low"
	default:
		return "very_low"
	}
}

// toFixed3 formats like JavaScript's v.toFixed(3): exact halves round away from zero, and zero is
// never printed as "-0.000".
func toFixed3(v float64) string {
	if v == 0 {
		return "0.000"
	}
	// A number exactly halfway between two 3-decimal values is (2k+1)/2000, which is only exactly
	// representable when v*16 is an odd integer (multiplying by 16 is exact).
	if t := math.Abs(v) * 16; t == math.Trunc(t) && math.Mod(t, 2) == 1 {
		n := math.Floor(math.Abs(v)*1000 + 0.5)
		return strconv.FormatFloat(math.Copysign(n/1000, v), 'f', 3, 64)
	}
	return strconv.FormatFloat(v, 'f', 3, 64)
}

// TransformPDB applies a rigid transform (row-major rotation, then translation) to every ATOM and
// HETATM coordinate, keeping every other column unchanged.
func TransformPDB(text string, rotation [9]float64, translation [3]float64) string {
	lines := strings.Split(text, "\n")
	r := rotation
	for i, line := range lines {
		if !strings.HasPrefix(line, "ATOM  ") && !strings.HasPrefix(line, "HETATM") {
			continue
		}
		x, y, z := jsNumber(column(line, 30, 38)), jsNumber(column(line, 38, 46)), jsNumber(column(line, 46, 54))
		if !finite(x, y, z) {
			continue
		}
		// float64(...) around each product stops the compiler fusing multiply-add (FMA), so the result is
		// rounded exactly as in JavaScript and the file matches the TypeScript output byte for byte.
		nx := float64(r[0]*x) + float64(r[1]*y) + float64(r[2]*z) + translation[0]
		ny := float64(r[3]*x) + float64(r[4]*y) + float64(r[5]*z) + translation[1]
		nz := float64(r[6]*x) + float64(r[7]*y) + float64(r[8]*z) + translation[2]
		pad := func(v float64) string { s := toFixed3(v); return strings.Repeat(" ", max(0, 8-len(s))) + s }
		lines[i] = column(line, 0, 30) + pad(nx) + pad(ny) + pad(nz) + column(line, 54, len(line))
	}
	return strings.Join(lines, "\n")
}
