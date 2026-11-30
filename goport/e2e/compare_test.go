//go:build testmode

package e2e

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Species and Compare tabs, exports, the report and the structure overlay. Ported from the Electron
// Playwright suite (tests/e2e/compare.spec.ts); the report is now a preview with a print button.

func TestNcbiOrthologTable(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Species")
	p.WaitText(Panel, "Orthology is inferred, not observed")
	p.WaitJS(`__t.byRole('tab', 'NCBI Orthologs', true, '[role=tabpanel]').getAttribute('aria-selected') === 'true'`, "the NCBI source")
	for _, want := range []string{"NCBI Orthologs: method and coverage", "species with a call in this source", "Mammals", "Ray-finned fishes", "does not provide paralogs", "human call in this source"} {
		p.WaitText(Panel, want)
	}
	p.WaitCount(Panel+` svg[aria-label^="Species per lineage group"]`, 1)
	before := p.Count(Panel + " tbody tr")
	p.Fill(Label("Lineage group filter", Panel), "fish")
	p.WaitJS(`__t.text('[role=tabpanel] tbody tr td:nth-child(4)') === 'Ray-finned fishes'`, "fish rows")
	if fish := p.Count(Panel + " tbody tr"); fish <= 10 || fish > before {
		t.Errorf("fish rows = %d (all %d)", fish, before)
	}
	p.Fill(Label("Lineage group filter", Panel), "")
	p.Fill(Label("Search the table", Panel), "mus musculus")
	p.WaitCount(Panel+" tbody tr", 1)
	p.WaitText(Panel+" tbody tr", "Trp53")
	p.Fill(Label("Search the table", Panel), "")
	p.Click(RoleExact("button", "Export table (CSV)", Panel))
	csv := string(p.WaitFile("TP53-ncbi-orthologs.csv"))
	if !strings.Contains(strings.Split(csv, "\r\n")[0], "NCBI Orthologs") || !strings.Contains(csv, "Fetched:") || !strings.Contains(csv, "GeneExplorer") || !strings.Contains(csv, "Trp53") {
		t.Errorf("CSV = %.300s", csv)
	}
}

func TestOrthoDBIsASeparateSource(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Species")
	p.Click(RoleExact("tab", "OrthoDB", Panel))
	p.WaitText(Panel, "OrthoDB: method and coverage")
	p.WaitJS(`__t.byLabel('OrthoDB group', '[role=tabpanel]').innerText.includes('Eukaryota')`, "the group picker")
	p.WaitText(Panel, "4289813at2759")
	p.NoText(Panel, "NCBI Orthologs: method")
	p.Click(RoleExact("tab", "NCBI Orthologs", Panel))
	p.WaitText(Panel, "NCBI Orthologs: method and coverage")
	p.NoText(Panel, "OrthoDB: method")
}

func TestNoOrthologCallsIsNotAbsence(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("lacZ · E. coli", "lacZ")
	p.Tab("Species")
	p.WaitText(Panel, "returned no ortholog calls")
	p.WaitText(Panel, "not the same as")
	// OrthoDB's members were not recorded for this gene: that source fails alone, with Retry.
	p.Click(RoleExact("tab", "OrthoDB", Panel))
	p.Exists(CSS(Panel + " .notice.error"))
	p.Exists(RoleExact("button", "Retry", Panel))
}

func TestCompareClosePair(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Compare")
	p.Fill(Label("Species of gene B", Panel), "mouse")
	p.Click(Role("option", "", Panel))
	p.WaitCount(Panel+" [role=option]", 0)
	p.Click(RoleExact("button", "Find ortholog in this species", Panel))
	p.WaitCount(Panel+" .result", 1)
	p.WaitText(Panel+" .result", "Trp53")
	p.WaitText(Panel, "lists one gene")
	p.Click(CSS(Panel + " .result"))
	p.WaitText(Panel, "Orthology reported")
	p.WaitText(Panel, "Orthology is inferred. Differences may reflect real biology")
	row := func(name, want string) {
		p.WaitJS(`[...document.querySelectorAll('[role=tabpanel] tbody tr')].some((r) => r.innerText.includes(`+js(name)+`) && r.innerText.includes(`+js(want)+`))`, name+" row with "+want)
	}
	row("Gene type", "same")
	row("Chromosome", "different")
	row("Protein length", "393")
	row("Protein length", "390")
	row("Review status", "same")
	p.WaitMatch(Panel, regexp.MustCompile(`Identity \d+\.\d%`))
	for _, want := range []string{"over all", "over the shorter sequence", "Match line", "GO term comparison", "Jaccard"} {
		p.WaitText(Panel, want)
	}
	p.WaitCount(Panel+` svg[aria-label^="Alignment overview"]`, 1)
	p.WaitCount(Panel+` svg[aria-label^="Gene structure"]`, 2)
	p.WaitCount(Panel+" .viewer-wrap canvas", 3) // two structure viewers plus the overlay viewer
	p.Click(Label("common scale", Panel))
	p.WaitCount(Panel+` svg[aria-label^="Gene structure"]`, 2)
	p.Click(RoleExact("button", "Export alignment (FASTA)", Panel))
	if fasta := p.WaitFile("alignment.fasta"); bytes.Count(fasta, []byte("\n>"))+1 != 2 || fasta[0] != '>' {
		t.Errorf("FASTA = %.200s", fasta)
	}
	p.Click(RoleExact("button", "Export table (CSV)", Panel))
	p.WaitJS("true", "")
	waitSaved(t, p, func(name string) bool { return strings.HasSuffix(name, ".csv") && strings.Contains(name, "vs") })
}

// waitSaved waits until some saved file name passes the test.
func waitSaved(t *testing.T, p *Page, ok func(string) bool) {
	t.Helper()
	p.WaitJS("true", "")
	for range 600 {
		entries, _ := os.ReadDir(p.H.SaveDir)
		for _, e := range entries {
			if ok(e.Name()) {
				return
			}
		}
		p.Eval("new Promise((r) => setTimeout(r, 50))", nil)
	}
	t.Fatal("the expected file was not saved")
}

func TestCompareDistantPairWarns(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Compare")
	p.Fill(Label("Gene B symbol or ID", Panel), "945006")
	p.Click(RoleExact("button", "Use this gene as B", Panel))
	for _, want := range []string{"No ortholog call found", "does not show they share an ancestor", "different species"} {
		p.WaitText(Panel, want)
	}
	p.WaitMatch(Panel, regexp.MustCompile(`Identity \d+\.\d%`))
	p.WaitText(Panel, "Identity is below 30%")
	p.WaitJS(`[...document.querySelectorAll('[role=tabpanel] tbody tr')].some((r) => r.innerText.includes('Review status') && r.innerText.includes('reviewed'))`, "review status row")
}

func TestAlignmentCanBeCancelledAndRerun(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Compare")
	p.Fill(Label("Gene B symbol or ID", Panel), "945006")
	p.Click(RoleExact("button", "Use this gene as B", Panel))
	var cancelled bool
	p.Eval(`(() => { const b = __t.byRole('button', 'Cancel', true, '[role=tabpanel]'); if (!b) return false; b.click(); return true; })()`, &cancelled)
	if cancelled {
		p.WaitText(Panel, "Alignment cancelled")
		p.Click(RoleExact("button", "Run again", Panel))
	}
	p.WaitMatch(Panel, regexp.MustCompile(`Identity \d+\.\d%`))
}

func TestReportPreviewAndPrintDialog(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Species")
	p.WaitText(Panel, "NCBI Orthologs: method and coverage")
	p.Tab("Protein & Structure")
	p.WaitCount(Panel+" .viewer-wrap canvas", 1)
	p.Click(RoleExact("button", "Export report"))
	p.WaitJS(`document.body.classList.contains('report-open') && __t.count('.report-sheet') === 1`, "the report preview")
	for _, want := range []string{"TP53", "Educational use only", "AlphaFold"} {
		p.WaitText(".report-sheet", want)
	}
	if p.Count("#app") != 0 {
		t.Error("the app should be hidden behind the report")
	}
	p.Click(RoleExact("button", "Print or save as PDF…", ".report-bar"))
	p.WaitJS("true", "")
	for range 100 {
		if p.H.Prints() == 1 {
			break
		}
		p.Eval("new Promise((r) => setTimeout(r, 20))", nil)
	}
	if n := p.H.Prints(); n != 1 {
		t.Fatalf("print dialog opened %d times", n)
	}
	// The report stays until it is closed (the print dialog may still be open).
	p.WaitCount(".report-sheet", 1)
	p.Click(RoleExact("button", "Close report", ".report-bar"))
	p.WaitJS(`!document.body.classList.contains('report-open') && !document.querySelector('.report-sheet')`, "the report to close")
	p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "the gene page again")
	// Escape closes it too.
	p.Click(RoleExact("button", "Export report"))
	p.WaitCount(".report-sheet", 1)
	p.Key(Escape, false)
	p.WaitJS(`!document.querySelector('.report-sheet')`, "Escape to close the report")
}

func TestStructureOverlayClosePair(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Compare")
	p.Fill(Label("Gene B symbol or ID", Panel), "22059")
	p.Click(RoleExact("button", "Use this gene as B", Panel))
	live := Panel + " p[aria-live=polite]"
	used := func() int {
		m := p.WaitMatch(Panel, regexp.MustCompile(`RMSD \d+\.\d\d Å over (\d+) of \d+ aligned positions`))
		n, _ := strconv.Atoi(m[1])
		return n
	}
	at70 := used()
	if at70 != 228 {
		t.Errorf("used at 70 = %d, want 228 (the Go and TypeScript result)", at70)
	}
	p.Fill(Label("pLDDT threshold", Panel), "90")
	p.WaitJS(`/over 194 of/.test(__t.text('[role=tabpanel]'))`, "fewer pairs at 90")
	p.Fill(Label("pLDDT threshold", Panel), "50")
	p.WaitJS(`(() => { const m = /over (\d+) of \d+ aligned/.exec(__t.text('[role=tabpanel]')); return m && Number(m[1]) > 228; })()`, "more pairs at 50")
	_ = live
	for _, want := range []string{"Flexible loops and low-confidence regions are left out on purpose", "not an experimental measurement", "B (orange, moved onto A)"} {
		p.WaitText(Panel, want)
	}
	p.WaitCount(Panel+` svg[aria-label^="Distance between paired"]`, 1)
	p.WaitCount(Panel+" .viewer-wrap canvas", 3)
	p.Click(RoleExact("button", "Export aligned positions (CSV)", Panel))
	if csv := string(p.WaitFile("aligned-positions.csv")); !strings.Contains(csv, "RMSD") || !strings.Contains(csv, "used_for_superposition") {
		t.Errorf("CSV = %.300s", csv)
	}
	p.Fill(Label("pLDDT threshold", Panel), "100")
	p.WaitText(Panel, "No overlay made")
	p.WaitText(Panel, "Lower the threshold")
}

func TestStructureOverlayRefusesADissimilarPair(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Compare")
	p.Fill(Label("Gene B symbol or ID", Panel), "945006")
	p.Click(RoleExact("button", "Use this gene as B", Panel))
	p.WaitText(Panel, "No overlay made")
	p.WaitText(Panel, "below the 30% needed")
	p.WaitMatch(Panel, regexp.MustCompile(`Sequence identity \(aligned positions\): \d+\.\d%`))
}
