// Package jsnum copies the JavaScript string and number rules the TypeScript code relies on
// (Number(), String.trim, toUpperCase, toFixed, encodeURIComponent, string length in UTF-16 units),
// so the Go port gives exactly the same answers for the same input.
package jsnum

import (
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// IsSpace reports whether r is JavaScript whitespace (what \s, trim() and Number() skip): the
// Unicode space separators, the ASCII controls tab..CR, NEL is NOT included, plus U+FEFF.
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// Trim is String.prototype.trim.
func Trim(s string) string { return strings.TrimFunc(s, IsSpace) }

// CollapseSpace is s.replace(/\s+/g, ' ').
func CollapseSpace(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if IsSpace(r) {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// Len is s.length: the number of UTF-16 code units.
func Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// upper does JavaScript's locale-independent full case mapping (ß becomes SS).
var upper = cases.Upper(language.Und)

// Upper is String.prototype.toUpperCase.
func Upper(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return upper.String(s)
		}
	}
	return strings.ToUpper(s)
}

// Lower is String.prototype.toLowerCase.
func Lower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return cases.Lower(language.Und).String(s)
		}
	}
	return strings.ToLower(s)
}

// decimal is the StrDecimalLiteral grammar of Number() (no hex here; handled separately).
var decimal = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

// Number is JavaScript's Number(string): whitespace around is ignored, "" is 0, 0x/0o/0b prefixes
// are allowed, Infinity is spelled out, and anything else is NaN.
func Number(s string) float64 {
	s = Trim(s)
	if s == "" {
		return 0
	}
	switch s {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			n, ok := new(big.Int).SetString(s[2:], base)
			if !ok || strings.ContainsAny(s[2:], "_+-") {
				return math.NaN()
			}
			f, _ := new(big.Float).SetInt(n).Float64()
			return f
		}
	}
	if !decimal.MatchString(s) {
		return math.NaN()
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil && !math.IsInf(v, 0) { // out of range is ±Infinity in JavaScript too
		return math.NaN()
	}
	return v
}

// IsFinite is Number.isFinite.
func IsFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// String is String(number) for the values the app formats (integers and ordinary decimals).
func String(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Infinity"
	case math.IsInf(v, -1):
		return "-Infinity"
	case v == 0:
		return "0"
	}
	abs := math.Abs(v)
	if abs >= 1e21 || abs < 1e-6 {
		s := strconv.FormatFloat(v, 'e', -1, 64)
		s = strings.Replace(s, "e-0", "e-", 1)
		s = strings.Replace(s, "e+0", "e+", 1)
		return s
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// ToFixed is Number.prototype.toFixed(digits) for finite values below 1e21: exact halves round
// away from zero (Go's formatter would round them to even), and a negative value keeps its sign.
func ToFixed(v float64, digits int) string {
	if !IsFinite(v) || math.Abs(v) >= 1e21 {
		return String(v)
	}
	abs := math.Abs(v)
	s := strconv.FormatFloat(abs, 'f', digits, 64)
	// Exact check for a tie: abs*10^digits has a fractional part of exactly one half.
	x := new(big.Float).SetPrec(2048).SetFloat64(abs)
	x.Mul(x, new(big.Float).SetPrec(2048).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)))
	floor, _ := x.Int(nil)
	frac := new(big.Float).SetPrec(2048).Sub(x, new(big.Float).SetPrec(2048).SetInt(floor))
	if frac.Cmp(big.NewFloat(0.5)) == 0 {
		floor.Add(floor, big.NewInt(1))
		d := floor.String()
		if digits > 0 {
			for len(d) <= digits {
				d = "0" + d
			}
			d = d[:len(d)-digits] + "." + d[len(d)-digits:]
		}
		s = d
	}
	if v < 0 {
		return "-" + s
	}
	return s
}

// uriUnreserved are the characters encodeURIComponent leaves alone.
const uriUnreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()"

// EncodeURIComponent is JavaScript's encodeURIComponent (UTF-8 percent-encoding, upper-case hex).
func EncodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(uriUnreserved, c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
	}
	return b.String()
}

// IsLetterOrNumber is the \p{L} / \p{N} test of a /u regular expression.
func IsLetterOrNumber(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// SafeInteger reports Number.isSafeInteger.
func SafeInteger(v float64) bool {
	return IsFinite(v) && v == math.Trunc(v) && math.Abs(v) <= 9007199254740991
}

// Hypot is V8's Math.hypot: scaled by the largest magnitude and summed with Kahan compensation, so
// the result matches JavaScript to the last bit.
func Hypot(vals ...float64) float64 {
	maxV := 0.0
	nan := false
	for _, v := range vals {
		a := math.Abs(v)
		if math.IsInf(a, 0) {
			return math.Inf(1)
		}
		if math.IsNaN(a) {
			nan = true
		} else if a > maxV {
			maxV = a
		}
	}
	if nan {
		return math.NaN()
	}
	if maxV == 0 {
		return 0
	}
	sum, comp := 0.0, 0.0
	for _, v := range vals {
		n := math.Abs(v) / maxV
		summand := float64(n*n) - comp
		prelim := sum + summand
		comp = (prelim - sum) - summand
		sum = prelim
	}
	return math.Sqrt(sum) * maxV
}
