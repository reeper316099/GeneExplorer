package genekey

import "testing"

// TestParseGeneID accepts NCBI Gene IDs and rejects everything else.
func TestParseGeneID(t *testing.T) {
	for _, ok := range []string{"7157", "1", "945006", "123456789012", "H8WR56", "P04637", "A0A024R161"} {
		if _, err := ParseGeneID(ok); err != nil {
			t.Errorf("ParseGeneID(%q) failed: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "0", "0123", "12a", "-1", "1234567890123", "h8wr56", "H8WR5", "P04637-1", " 7157", "7157\n", "../7157"} {
		if _, err := ParseGeneID(bad); err == nil {
			t.Errorf("ParseGeneID(%q) accepted a bad ID", bad)
		}
	}
}

// TestSymbolTag keeps letters, numbers and hyphens up to 20 characters, upper-cased.
func TestSymbolTag(t *testing.T) {
	cases := map[string]string{
		"tp53": "TP53", "MT-CO1": "MT-CO1", "lacZ": "LACZ", "Trp53": "TRP53",
		"ABCDEFGHIJKLMNOPQRST": "ABCDEFGHIJKLMNOPQRST", "ABCDEFGHIJKLMNOPQRSTU": "",
		"Su(H)": "", "": "", "a b": "", "../x": "", "TP53~1": "", "ß": "", "tp53.1": "",
	}
	for in, want := range cases {
		if got := SymbolTag(in); got != want {
			t.Errorf("SymbolTag(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestTag builds safe file tags and falls back to GENE for unsafe symbols.
func TestTag(t *testing.T) {
	got, err := Tag("tp53", "7157")
	if err != nil || got != "TP53_7157" {
		t.Fatalf("Tag = %q, %v", got, err)
	}
	if got, _ := Tag("Su(H)", "34881"); got != "GENE_34881" {
		t.Errorf("unsafe symbol: got %q", got)
	}
	if _, err := Tag("TP53", "abc"); err == nil {
		t.Error("bad gene ID accepted")
	}
	for _, tag := range []string{"TP53_7157", "GENE_34881", "MT-CO1_4512", "RBCL_H8WR56"} {
		if !ValidTag(tag) {
			t.Errorf("ValidTag(%q) = false", tag)
		}
	}
	for _, tag := range []string{"", "TP53", "tp53_7157", "TP53_0", "../TP53_7157", "TP53_7157/x", "TP53_7157~a"} {
		if ValidTag(tag) {
			t.Errorf("ValidTag(%q) = true", tag)
		}
	}
}
