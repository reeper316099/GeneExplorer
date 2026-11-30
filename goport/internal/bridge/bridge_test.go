package bridge

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
	"github.com/reeper316099/GeneExplorer/goport/internal/dashboard"
	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
	"github.com/reeper316099/GeneExplorer/goport/internal/store"
)

// fakeDesktop records dialog and browser calls.
type fakeDesktop struct {
	savePath string
	saveErr  error
	opened   []string
	asked    string
	mu       sync.Mutex
	progress []float64
	prints   int
}

// SaveDialog returns the preset answer.
func (f *fakeDesktop) SaveDialog(name string, _ []FileFilter) (string, error) {
	f.asked = name
	return f.savePath, f.saveErr
}

// OpenURL records the URL.
func (f *fakeDesktop) OpenURL(u string) { f.opened = append(f.opened, u) }

// Print records a print request.
func (f *fakeDesktop) Print() {
	f.mu.Lock()
	f.prints++
	f.mu.Unlock()
}

// Progress records progress reports.
func (f *fakeDesktop) Progress(_ string, fraction float64) {
	f.mu.Lock()
	f.progress = append(f.progress, fraction)
	f.mu.Unlock()
}

// doerFunc adapts a function to netclient.Doer.
type doerFunc func(*http.Request) (*http.Response, error)

// Do calls the function.
func (d doerFunc) Do(r *http.Request) (*http.Response, error) { return d(r) }

// newBridge wires a bridge to a fake network answering every URL with body.
func newBridge(t *testing.T, status int, body string) (*Bridge, *fakeDesktop) {
	t.Helper()
	c, err := cache.Open(cache.Options{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	nc := netclient.New(netclient.Options{
		Doer: doerFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}, nil
		}),
		Cache: c, UserAgent: "GeneExplorer/test",
	})
	d := &fakeDesktop{}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dash, err := dashboard.New(st, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(nc, c, dash, d, AppInfo{Name: "GeneExplorer", Version: "0.1.0"}, ""), d
}

// asJSON marshals v the way Wails sends it to the UI.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestFetchJSONShape(t *testing.T) {
	b, _ := newBridge(t, 200, `{"genes":[1,2]}`)
	r := b.FetchJSON("r1", FetchSpec{URL: "https://rest.uniprot.org/x"})
	got := asJSON(t, r)
	if !r.OK || !strings.Contains(got, `"data":{"genes":[1,2]}`) || !strings.Contains(got, `"meta":{"url":"https://rest.uniprot.org/x"`) ||
		strings.Contains(got, `"error"`) {
		t.Fatalf("%s", got)
	}
	// Second call comes from the cache.
	if r2 := b.FetchJSON("r2", FetchSpec{URL: "https://rest.uniprot.org/x"}); !r2.Value.Meta.FromCache {
		t.Fatal("not served from cache")
	}
	if b.CacheInfo().Stats.Entries != 1 {
		t.Fatal("cache info wrong")
	}
}

func TestFetchTextIsJSONString(t *testing.T) {
	b, _ := newBridge(t, 200, "ATOM 1\n\"quoted\"")
	r := b.FetchText("r", FetchSpec{URL: "https://alphafold.ebi.ac.uk/f.pdb"})
	var s string
	if !r.OK || json.Unmarshal(r.Value.Data, &s) != nil || s != "ATOM 1\n\"quoted\"" {
		t.Fatalf("%+v", r)
	}
}

func TestFetchErrorsAreData(t *testing.T) {
	b, _ := newBridge(t, 404, "")
	got := asJSON(t, b.FetchJSON("r", FetchSpec{URL: "https://rest.uniprot.org/x"}))
	if got != `{"ok":false,"error":{"kind":"not_found","message":"Not found.","status":404,"host":"rest.uniprot.org"}}` {
		t.Fatalf("%s", got)
	}
	got = asJSON(t, b.FetchJSON("r", FetchSpec{URL: "https://evil.example/x"}))
	if !strings.Contains(got, `"kind":"blocked_host"`) {
		t.Fatalf("%s", got)
	}
}

func TestMalformedFetchRejected(t *testing.T) {
	b, _ := newBridge(t, 200, "{}")
	long := strings.Repeat("x", maxBody+1)
	bad := []struct {
		id   string
		spec FetchSpec
	}{
		{"", FetchSpec{URL: "https://rest.uniprot.org/x"}},
		{strings.Repeat("i", 101), FetchSpec{URL: "https://rest.uniprot.org/x"}},
		{"r", FetchSpec{}},
		{"r", FetchSpec{URL: "https://rest.uniprot.org/" + strings.Repeat("a", maxURL)}},
		{"r", FetchSpec{URL: "https://rest.uniprot.org/x", Method: "DELETE"}},
		{"r", FetchSpec{URL: "https://rest.uniprot.org/x", Priority: "urgent"}},
		{"r", FetchSpec{URL: "https://rest.uniprot.org/x", Method: "POST", Body: &long}},
		{"r", FetchSpec{URL: "https://rest.uniprot.org/x", Headers: map[string]string{"accept": strings.Repeat("a", 1025)}}},
	}
	for i, c := range bad {
		r := b.FetchJSON(c.id, c.spec)
		if r.OK || r.Error.Kind != netclient.InvalidRequest {
			t.Errorf("case %d accepted: %+v", i, r)
		}
	}
}

func TestOpenExternal(t *testing.T) {
	b, d := newBridge(t, 200, "{}")
	if r := b.OpenExternal("https://www.ncbi.nlm.nih.gov/gene/7157"); !r.OK || len(d.opened) != 1 {
		t.Fatalf("%+v", r)
	}
	for _, u := range []string{"http://www.ncbi.nlm.nih.gov/", "https://evil.example/", "file:///etc/passwd"} {
		if r := b.OpenExternal(u); r.OK {
			t.Errorf("%q opened", u)
		}
	}
	if len(d.opened) != 1 {
		t.Fatal("blocked URL reached the browser")
	}
	if asJSON(t, b.OpenExternal("https://github.com/x")) != `{"ok":true,"value":true}` {
		t.Fatal("result shape")
	}
}

func TestSaveFile(t *testing.T) {
	b, d := newBridge(t, 200, "{}")
	dir := t.TempDir()
	d.savePath = filepath.Join(dir, "out.csv")
	r := b.SaveFile(SaveFileSpec{SuggestedName: "../../etc/TP53.csv", Data: "a,b\n", Encoding: "utf8"})
	if !r.OK || !r.Value.Saved || d.asked != "TP53.csv" {
		t.Fatalf("%+v asked %q", r, d.asked)
	}
	if raw, _ := os.ReadFile(d.savePath); string(raw) != "a,b\n" {
		t.Fatal("content")
	}
	d.savePath = filepath.Join(dir, "img.png")
	if r := b.SaveFile(SaveFileSpec{SuggestedName: "x.png", Data: "iVBORw0=", Encoding: "base64"}); !r.OK {
		t.Fatalf("%+v", r)
	}
	if raw, _ := os.ReadFile(d.savePath); len(raw) != 5 || raw[1] != 'P' {
		t.Fatalf("decoded %v", raw)
	}
	d.savePath = "" // cancelled
	if got := asJSON(t, b.SaveFile(SaveFileSpec{SuggestedName: "x.csv", Encoding: "utf8"})); got != `{"ok":true,"value":{"saved":false}}` {
		t.Fatalf("%s", got)
	}
	d.saveErr = errors.New("boom")
	if r := b.SaveFile(SaveFileSpec{SuggestedName: "x.csv", Encoding: "utf8"}); r.OK {
		t.Fatal("dialog error ignored")
	}
}

func TestSaveFileRejectsMalformed(t *testing.T) {
	b, _ := newBridge(t, 200, "{}")
	bad := []SaveFileSpec{
		{Encoding: "utf8"},
		{SuggestedName: strings.Repeat("n", 201), Encoding: "utf8"},
		{SuggestedName: "x", Encoding: "latin1"},
		{SuggestedName: "x", Encoding: "base64", Data: "not base64!"},
		{SuggestedName: "x", Encoding: "utf8", Data: "\xff\xfe"},
		{SuggestedName: "x", Encoding: "utf8", Filters: []FileFilter{{Name: "a", Extensions: []string{strings.Repeat("e", 11)}}}},
	}
	for i, s := range bad {
		if r := b.SaveFile(s); r.OK {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestSaveDirSkipsDialog(t *testing.T) {
	b, d := newBridge(t, 200, "{}")
	b.saveDir = t.TempDir()
	r := b.SaveFile(SaveFileSpec{SuggestedName: "a/b.txt", Data: "hi", Encoding: "utf8"})
	if !r.OK || r.Value.Path != filepath.Join(b.saveDir, "b.txt") || d.asked != "" {
		t.Fatalf("%+v", r)
	}
}

func TestSafeName(t *testing.T) {
	cases := map[string]string{
		"TP53.csv": "TP53.csv", "../x.csv": "x.csv", `..\..\win.csv`: "win.csv", "a/b/": "export",
		".hidden": "hidden", "a\x00b\nc.txt": "abc.txt", "C:evil.txt": "Cevil.txt", "  ": "export",
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestCancelAndClear(t *testing.T) {
	b, _ := newBridge(t, 200, "{}")
	b.Cancel("")                       // ignored, must not panic
	b.Cancel(strings.Repeat("x", 500)) // ignored
	b.FetchJSON("r", FetchSpec{URL: "https://rest.uniprot.org/x"})
	r := b.ClearCache()
	if !r.OK || r.Value.Entries != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestPrintReportOpensTheDialog(t *testing.T) {
	b, d := newBridge(t, 200, "{}")
	if r := b.PrintReport(); !r.OK {
		t.Fatalf("print = %+v", r)
	}
	if d.prints != 1 {
		t.Fatalf("print dialog opened %d times", d.prints)
	}
}
