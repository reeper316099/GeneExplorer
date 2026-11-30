//go:build testmode

package e2e

import (
	"regexp"
	"testing"
)

// Gene page, search and navigation. Ported from the Electron Playwright suite (tests/e2e/gene.spec.ts).

func TestHomeOffersDiverseExamples(t *testing.T) {
	t.Parallel()
	p := Open(t)
	for _, chip := range []string{"TP53 · human", "Trp53 · mouse", "tp53 · zebrafish", "lacZ · E. coli", "FLC · Arabidopsis", "rbcL · Arabidopsis"} {
		p.Exists(RoleExact("button", chip))
	}
	p.WaitText("main", "Educational use only")
}

func TestGeneHeaderIdentifiersAndIdentityEvidence(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	for _, want := range []string{"tumor protein p53", "Homo sapiens", "UniProt reviewed (curated)", "Gene–protein link: confirmed", "NCBI Gene: 7157", "UniProt: P04637"} {
		p.WaitText(".geneheader", want)
	}
	var tip string
	p.Eval(`document.querySelector('[role=tabpanel] .src')?.getAttribute('title') ?? ''`, &tip)
	if !regexp.MustCompile(`Source: (NCBI|UniProt) · record .* · fetched `).MatchString(tip) {
		t.Errorf("provenance tooltip = %q", tip)
	}
	p.WaitText(Panel, "How the gene and protein records are linked")
	p.WaitText(Panel, "never by gene symbol alone")
}

func TestSourcesDrawer(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Click(RoleExact("button", "Sources"))
	for _, want := range []string{"NCBI", "7157", "UniProt", "P04637"} {
		p.WaitText(".drawer", want)
	}
	p.Click(RoleExact("button", "Close", ".drawer"))
	p.WaitCount(".drawer", 0)
}

func TestLocationTab(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Location")
	for _, want := range []string{"7,668,421 – 7,687,490", "17p13.1", "minus (reverse)", "1-based, inclusive"} {
		p.WaitText(Panel, want)
	}
	p.WaitCount(Panel+` svg[aria-label*="Chromosome"]`, 1)
	p.WaitText(Panel, "83,257,441 bp")
	p.WaitCount(Panel+` svg[aria-label*="Gene structure"]`, 1)
	p.WaitText(Panel, "11 exons")
	p.WaitText(Panel, "MANE Select")
	p.Click(Role("", "Exon coordinates as a table", Panel)) // a <summary>: matched by text
	p.WaitCount(Panel+" table tbody tr", 11)
}

func TestProteinTab(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Protein & Structure")
	for _, want := range []string{"P04637", "393 amino acids", "Reviewed (Swiss-Prot)", "Computed prediction (AlphaFold)", "not for clinical use", "mean pLDDT 75.1", "pLDDT >90 very high"} {
		p.WaitText(Panel, want)
	}
	p.WaitText(Panel+" select[aria-label=Isoform]", "P04637-1 · 1 · canonical")
	p.WaitCount(Panel+` .track svg[aria-label*="feature track"]`, 1)
	p.WaitCount(Panel+" .viewer-wrap canvas", 1)
}

func TestFeatureSelectionHighlightsResidues(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Protein & Structure")
	p.Click(CSS(Panel + " .track g[role=button]"))
	p.WaitJS(`__t.count('[role=tabpanel] .seq .sel') > 0`, "selected residues")
	p.WaitText(Panel+" .track [aria-live]", "Selected")
	p.Click(RoleExact("button", "Clear selection", Panel))
	p.WaitCount(Panel+" .seq .sel", 0)
}

func TestGoTermsFilter(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Protein & Structure")
	p.WaitText(Panel, "GO terms (UniProt)")
	p.Fill(Label("Filter GO terms", Panel), "chromatin")
	p.WaitText(Panel, "chromatin binding")
	p.WaitJS(`!__t.text('[role=tabpanel]').includes('14-3-3 protein binding')`, "the filter to hide other terms")
}

func TestTabsWorkWithTheKeyboard(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Focus(RoleExact("tab", "Overview"))
	p.Key(ArrowRight, false)
	p.WaitJS(`__t.byRole('tab', 'Location', true, '').getAttribute('aria-selected') === 'true'`, "Location to be selected")
	p.Key(ArrowRight, false)
	p.WaitJS(`__t.byRole('tab', 'Protein & Structure', true, '').getAttribute('aria-selected') === 'true'`, "Protein to be selected")
}

func TestAliasOnlySymbolNeedsAChoice(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.Home()
	p.Click(RoleExact("button", "COX1 · human"))
	p.Exists(Role("heading", "Which gene do you mean?"))
	p.WaitText(".result", "PTGS1")
	p.WaitText(".result", "matched via alias")
	if p.Count(".geneheader") != 0 {
		t.Error("a gene opened by itself")
	}
}

func TestObsoleteAccessionShowsReplacements(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.Home()
	p.Fill(Label("Search genes"), "P0CG05")
	p.Click(RoleExact("button", "Search"))
	p.Exists(Role("heading", "P0CG05 is no longer an active UniProt entry"))
	p.WaitText("main", "split into several entries")
	p.Exists(RoleExact("button", "P0DOY2"))
}

func TestFailedLookupIsFriendlyAndRecoverable(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.Home()
	p.Click(RoleExact("button", "Trp53 · mouse")) // no fixture recorded for this lookup: behaves like no connection
	p.WaitMatch(".notice.error", regexp.MustCompile(`No connection|not in the offline cache|could not`))
	p.Exists(RoleExact("button", "Try again"))
	p.Home()
	p.WaitText("main", "Try an example")
}

func TestFavoritesRecentsAndThemeSurviveAReload(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Click(RoleExact("button", "Favorite"))
	p.WaitJS(`__t.byRole('button', 'Favorite', true, '').getAttribute('aria-pressed') === 'true'`, "the star")
	p.Click(Role("button", "Theme (toggle dark mode)"))
	var theme string
	p.Eval(`document.documentElement.getAttribute('data-theme')`, &theme)
	if theme != "dark" && theme != "light" {
		t.Fatalf("theme = %q", theme)
	}
	p.Reload()
	p.WaitText(".rail", "TP53")
	p.WaitText(".rail section", "TP53")
	var after string
	p.Eval(`document.documentElement.getAttribute('data-theme')`, &after)
	if after != theme {
		t.Errorf("theme after reload = %q, want %q", after, theme)
	}
}

func TestBackForwardAndBrandGoesHome(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Key(ArrowLeft, true)
	p.WaitText("main", "Pick any gene in any organism")
	p.Key(ArrowRight, true)
	p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "TP53 again")
	p.Click(Role("button", "GeneExplorer home"))
	p.WaitText("main", "Pick any gene in any organism")
	p.Key(ArrowLeft, true)
	p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "TP53 after going back")
}

func TestAboutPage(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.Click(Role("button", "About & limits"))
	for _, want := range []string{"Educational use only", "Highly accurate protein structure prediction with AlphaFold", "not validated for clinical use", "CC BY 4.0"} {
		p.WaitText("main", want)
	}
	p.Exists(RoleExact("button", "Clear cache", "main"))
}

func TestStatusBarAndCache(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.WaitMatch(".statusbar", regexp.MustCompile(`Fetched live|Loaded from cache`))
	p.Home()
	p.Click(RoleExact("button", "TP53 · human"))
	p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "TP53 again")
	p.WaitMatch(".statusbar", regexp.MustCompile(`Loaded from cache|saved`))
}

func TestOfflineUsesSavedAndCachedData(t *testing.T) {
	t.Parallel()
	p := Open(t)
	p.OpenExample("TP53 · human", "TP53")
	p.Tab("Protein & Structure")
	p.WaitCount(Panel+" .viewer-wrap canvas", 1) // every panel has loaded (and the gene is saved)
	// Clearing the cache must not affect saved genes (the About page and Help → Clear cache say so).
	if err := p.H.Cache.Clear(); err != nil {
		t.Fatal(err)
	}
	p.H.Net.SetOffline(true)
	p.Home()
	p.Click(RoleExact("button", "TP53 · human")) // a symbol search: found among the saved genes
	p.WaitJS(`__t.text('.geneheader h2') === 'TP53'`, "TP53 offline")
	p.WaitText(".statusbar", "Offline (cache only)")
	p.Tab("Protein & Structure")
	p.WaitCount(Panel+" .viewer-wrap canvas", 1)
	p.Home()
	p.Click(RoleExact("button", "lacZ · E. coli")) // never opened: fails politely
	p.Exists(CSS(".notice.error"))
}
