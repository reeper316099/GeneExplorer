//go:build testmode

package e2e

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/testmode"
)

// Cross-cutting checks: every identifier type, exports, a clean console, rate limits, the bridge's
// surface and its refusals, the content security policy, menu commands, zoom and progress events.
// Ported from tests/e2e/quality.spec.ts and shell.spec.ts; the menu, zoom and progress tests are new.

// search runs a search from the home form.
func search(p *Page, q string) {
	p.t.Helper()
	p.Home()
	p.Fill(Label("Search genes"), q)
	p.Click(RoleExact("button", "Search"))
}

func TestMainFlowsWithACleanConsole(t *testing.T) {
	t.Parallel()
	p := Open(t)
	var title string
	p.Eval("document.title", &title)
	if title != "GeneExplorer" {
		t.Errorf("title = %q", title)
	}

	// Every identifier type opens the gene.
	for _, q := range []string{"P04637", "7157", "GeneID: 7157", "NM_000546.6"} {
		search(p, q)
		p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "TP53 from "+q)
		p.WaitText(".geneheader", "NCBI Gene: 7157")
	}

	// A symbol without a species lists matches across species and needs an explicit choice.
	search(p, "TP53")
	p.Exists(Role("heading", `Genes named "TP53" in any species`))
	p.WaitText(".result", "UniProt")
	if p.Count(".geneheader") != 0 {
		t.Error("a gene opened by itself")
	}
	p.Click(RoleExact("button", "Why this order?"))
	p.WaitMatch(Toast, regexp.MustCompile(`reviewed \(curated Swiss-Prot\) entries first`))
	p.Click(Finder{`[...document.querySelectorAll('.result')].find((r) => r.innerText.includes('P04637')) ?? null`, "the P04637 result"})
	p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "TP53 from the list")

	// An Ensembl gene ID and a free-text name give match lists.
	search(p, "ENSG00000141510")
	p.Exists(Role("heading", "cross-referencing ENSG00000141510"))
	search(p, "tumor protein p53")
	p.Exists(Role("heading", `Matches for "tumor protein p53"`))

	// Exports go through the save path: JSON, FASTA, structure PNG, diagram PNG.
	p.OpenExample("TP53 · human", "TP53")
	p.Click(RoleExact("button", "Export JSON"))
	var rec struct {
		Gene    struct{ Source, RecordID string }
		Protein struct{ RecordID string }
	}
	if err := json.Unmarshal(p.WaitFile("TP53-record.json"), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Gene.Source != "NCBI" || rec.Gene.RecordID != "7157" || rec.Protein.RecordID != "P04637" {
		t.Errorf("record = %+v", rec)
	}
	p.Tab("Protein & Structure")
	p.Click(RoleExact("button", "Export FASTA", Panel))
	fa := string(p.WaitFile("P04637-1.fasta"))
	if !strings.HasPrefix(fa, ">P04637|P53_HUMAN") || len(strings.ReplaceAll(fa[strings.Index(fa, "\n")+1:], "\n", "")) != 393 {
		t.Errorf("FASTA = %.120s", fa)
	}
	p.WaitCount(Panel+" .viewer-wrap canvas", 1)
	p.Eval("new Promise((r) => setTimeout(r, 1500))", nil) // let the 3D view draw
	p.Click(RoleExact("button", "Save PNG", Panel))
	if png := p.WaitFile("P04637-alphafold.png"); !bytes.Equal(png[1:4], []byte("PNG")) {
		t.Error("the structure image is not a PNG")
	}
	p.Tab("Location")
	p.WaitCount(Panel+` svg[aria-label*="Gene structure"]`, 1)
	p.Click(RoleExact("button", "Save diagram as PNG", Panel))
	p.WaitFile("TP53-NM_000546.6-structure.png")

	if probs := p.Problems(); len(probs) > 0 {
		t.Errorf("console problems: %v", probs)
	}
}

func TestRateLimitIsRespectedAndShown(t *testing.T) {
	t.Parallel()
	p := Open(t, WithRateLimit(testmode.RateLimitSim{URLIncludes: "P04637.json", Times: 1, RetryAfter: "4"}))
	p.Click(RoleExact("button", "TP53 · human"))
	p.WaitMatch(".statusbar", regexp.MustCompile(`(?i)rate limited.*retrying rest\.uniprot\.org in \d+ s`))
	p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "TP53 after the wait")
}

func TestBridgeSurfaceAndNoNodeAccess(t *testing.T) {
	t.Parallel()
	p := Open(t)
	var r struct {
		Require, Process string
		Keys             []string
	}
	p.Eval(`({ Require: typeof window.require, Process: typeof window.process, Keys: Object.keys(window.geneExplorer).sort() })`, &r)
	if r.Require != "undefined" || r.Process != "undefined" {
		t.Errorf("Node globals in the page: require %s, process %s", r.Require, r.Process)
	}
	want := []string{"cacheInfo", "cancel", "clearCache", "getAppInfo", "goData", "library", "onMenuCommand", "openExternal", "printReport", "saveFile", "science"}
	if !slices.Equal(r.Keys, want) {
		t.Errorf("bridge functions = %v, want %v", r.Keys, want)
	}
}

func TestPageCannotFetchTheNetwork(t *testing.T) {
	t.Parallel()
	p := Open(t)
	var blocked bool
	p.Eval(`fetch('https://example.com').then(() => false, () => true)`, &blocked)
	if !blocked {
		t.Error("the content security policy let the page fetch another host")
	}
}

func TestGoSideRefusesBadRequests(t *testing.T) {
	t.Parallel()
	p := Open(t)
	var r map[string]string
	p.Eval(`(async () => {
	  const g = window.geneExplorer;
	  const kind = (x) => (x.ok ? 'ALLOWED' : x.error.kind);
	  return {
	    host: kind(await g.goData('ApiGetStructureFile', ['a', 'https://example.com/x.pdb'])),
	    http: kind(await g.goData('ApiGetStructureFile', ['b', 'http://alphafold.ebi.ac.uk/x.pdb'])),
	    malformed: kind(await g.goData('ApiGetUniProt', [5, 6])),
	    badId: kind(await g.goData('ApiGetUniProt', ['c', 'not an accession'])),
	    external: kind(await g.openExternal('https://evil.example.com/')),
	    fileUrl: kind(await g.openExternal('file:///etc/passwd')),
	  };
	})()`, &r)
	want := map[string]string{"host": "blocked_host", "http": "blocked_host", "malformed": "invalid_request", "badId": "invalid_request", "external": "blocked_host", "fileUrl": "blocked_host"}
	for k, v := range want {
		if r[k] != v {
			t.Errorf("%s: %s, want %s", k, r[k], v)
		}
	}
	if len(p.H.Opened()) != 0 {
		t.Errorf("links opened: %v", p.H.Opened())
	}
}

func TestMenuCommands(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.WaitJS("true", "")
	waitListening(t, p)
	p.H.Emit("menu:command", "show-about")
	p.WaitText("main", "not validated for clinical use")
	p.H.Emit("menu:command", "export-report") // no gene open: says so instead of failing
	p.WaitText(Toast, "Open a gene first")

	p.OpenExample("TP53 · human", "TP53")
	p.H.Emit("menu:command", "show-sources")
	p.WaitText(".drawer", "P04637")
	p.Click(RoleExact("button", "Close", ".drawer"))
	p.H.Emit("menu:command", "tab-4")
	p.WaitText(Panel, "NCBI Orthologs: method and coverage")
	p.H.Emit("menu:command", "export-csv")
	p.WaitFile("TP53-ncbi-orthologs.csv")
	p.H.Emit("menu:command", "export-report")
	p.WaitCount(".report-sheet", 1)
}

// waitListening waits until the page has connected to the harness's event stream.
func waitListening(t *testing.T, p *Page) {
	t.Helper()
	for range 200 {
		if p.H.Connected() > 0 {
			return
		}
		p.Eval("new Promise((r) => setTimeout(r, 20))", nil)
	}
	t.Fatal("the page never listened for events")
}

func TestZoomIsAppliedAndRemembered(t *testing.T) {
	t.Parallel()
	p := Open(t)
	waitListening(t, p)
	zoom := func() string {
		var z string
		p.Eval(`document.documentElement.style.zoom`, &z)
		return z
	}
	p.H.Emit("menu:command", "zoom-in")
	p.WaitJS(`document.documentElement.style.zoom === '1.1'`, "zoom 110%")
	p.H.Emit("menu:command", "zoom-in")
	p.WaitJS(`document.documentElement.style.zoom === '1.2'`, "zoom 120%")
	p.Reload()
	if z := zoom(); z != "1.2" {
		t.Errorf("zoom after reload = %q", z)
	}
	waitListening(t, p)
	p.H.Emit("menu:command", "zoom-reset")
	p.WaitJS(`document.documentElement.style.zoom === '1'`, "zoom back to 100%")
	for range 20 {
		p.H.Emit("menu:command", "zoom-out")
	}
	p.WaitJS(`document.documentElement.style.zoom === '0.5'`, "zoom to stop at 50%")
}

func TestAlignmentProgressReachesThePage(t *testing.T) {
	t.Parallel()
	p := Open(t)
	waitListening(t, p)
	var r struct {
		OK        bool
		Fractions []float64
	}
	p.Eval(`(async () => {
	  const s = window.geneExplorer.science;
	  const fractions = [];
	  const off = s.onAlignProgress((job, f) => { if (job === 'p1') fractions.push(f); });
	  const seq = 'ACDEFGHIKLMNPQRSTVWY'.repeat(100);
	  const res = await s.align('p1', seq, seq.slice(1));
	  await new Promise((r) => setTimeout(r, 200)); // events travel separately from the result
	  off();
	  return { OK: !!(res && res.ok), Fractions: fractions };
	})()`, &r)
	if !r.OK || len(r.Fractions) < 3 {
		t.Fatalf("align ok %v, %d progress events", r.OK, len(r.Fractions))
	}
	for i, f := range r.Fractions {
		if f <= 0 || f > 1 || (i > 0 && f < r.Fractions[i-1]) {
			t.Fatalf("progress not increasing within 0-1: %v", r.Fractions)
		}
	}
}

func TestZoomKeepsTheWholeAppInTheWindow(t *testing.T) {
	t.Parallel()
	p := Open(t)
	waitListening(t, p)
	p.OpenExample("TP53 · human", "TP53")
	for _, cmd := range []string{"zoom-in", "zoom-in", "zoom-in", "zoom-in", "zoom-in"} { // 150%
		p.H.Emit("menu:command", cmd)
	}
	p.WaitJS(`document.documentElement.style.zoom === '1.5'`, "zoom 150%")
	for _, z := range []string{"zoom-in", "zoom-out"} {
		var fit struct {
			StatusBottom, Window float64
			MainScrolls          bool
		}
		p.Eval(`(async () => {
		  await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
		  const s = document.querySelector('.statusbar').getBoundingClientRect();
		  const m = document.querySelector('main');
		  return { StatusBottom: s.bottom, Window: window.innerHeight, MainScrolls: m.scrollHeight > m.clientHeight };
		})()`, &fit)
		// The status bar (the last row of the app) is inside the window, and the gene page scrolls inside main.
		if fit.StatusBottom > fit.Window+1 || fit.StatusBottom < fit.Window-60 {
			t.Errorf("zoomed: status bar ends at %.0f px in a %.0f px window", fit.StatusBottom, fit.Window)
		}
		if !fit.MainScrolls {
			t.Error("zoomed: the gene page cannot scroll")
		}
		p.H.Emit("menu:command", z)
	}
}
