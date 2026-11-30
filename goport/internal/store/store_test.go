package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/folders"
	"github.com/reeper316099/GeneExplorer/goport/internal/library"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

const (
	urlA = "https://rest.uniprot.org/uniprotkb/P04637.json"
	urlB = "https://api.ncbi.nlm.nih.gov/datasets/v2/gene/id/7157"
)

// open makes a store in a fresh temp folder.
func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s, dir
}

// TestPutGetUsageDelete covers the basic life of one gene's data, including a second gene left alone.
func TestPutGetUsageDelete(t *testing.T) {
	s, dir := open(t)
	for _, put := range []struct{ tag, url, body string }{
		{"TP53_7157", urlA, `{"a":1}`}, {"TP53_7157", urlB, `{"b":22}`}, {"TRP53_22059", urlA, `{"m":1}`},
	} {
		if err := s.Put(put.tag, put.url, []byte(put.body), t0); err != nil {
			t.Fatal(err)
		}
	}
	body, at, err := s.Get("TP53_7157", urlB)
	if err != nil || string(body) != `{"b":22}` || !at.Equal(t0) {
		t.Fatalf("Get = %q %v %v", body, at, err)
	}
	if _, _, err := s.Get("TP53_7157", "https://example.org/x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	u, err := s.Usage()
	if err != nil || u["TP53_7157"].Files != 2 || u["TRP53_22059"].Files != 1 || u["TP53_7157"].Bytes == 0 {
		t.Fatalf("Usage = %v %v", u, err)
	}
	// Stray files in the folder are ignored, never counted or deleted.
	stray := filepath.Join(dir, dataDir, "notes.txt")
	os.WriteFile(stray, []byte("x"), 0o600)
	if err := s.DeleteGene("TP53_7157"); err != nil {
		t.Fatal(err)
	}
	u, _ = s.Usage()
	if _, ok := u["TP53_7157"]; ok || u["TRP53_22059"].Files != 1 {
		t.Errorf("after delete Usage = %v", u)
	}
	if _, err := os.Stat(stray); err != nil {
		t.Error("a stray file was deleted")
	}
	if err := s.DeleteGene("TP53_7157"); err != nil {
		t.Errorf("deleting again should be fine: %v", err)
	}
}

// TestBadTagsNeverReachTheDisk rejects tags that could form paths or break the naming rule.
func TestBadTagsNeverReachTheDisk(t *testing.T) {
	s, dir := open(t)
	for _, tag := range []string{"", "../TP53_7157", "TP53_7157/../../x", "tp53_7157", "TP53", "TP53_7157~x", "TP53_0"} {
		if err := s.Put(tag, urlA, []byte("x"), t0); !errors.Is(err, ErrBadTag) {
			t.Errorf("Put(%q) = %v", tag, err)
		}
		if err := s.DeleteGene(tag); !errors.Is(err, ErrBadTag) {
			t.Errorf("DeleteGene(%q) = %v", tag, err)
		}
		if _, err := s.URLs(tag); !errors.Is(err, ErrBadTag) {
			t.Errorf("URLs(%q) = %v", tag, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(dir, dataDir))
	if len(entries) != 0 {
		t.Errorf("files written: %v", entries)
	}
}

// TestCorruptFileIsReported: a damaged body fails its checksum instead of being trusted.
func TestCorruptFileIsReported(t *testing.T) {
	s, dir := open(t)
	if err := s.Put("TP53_7157", urlA, []byte(`{"a":1}`), t0); err != nil {
		t.Fatal(err)
	}
	name, _ := fileName("TP53_7157", urlA)
	path := filepath.Join(dir, dataDir, name)
	raw, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(raw), `{\"a\":1}`, `{\"a\":2}`, 1)), 0o600)
	if _, _, err := s.Get("TP53_7157", urlA); !errors.Is(err, ErrCorrupt) {
		t.Errorf("tampered body: %v", err)
	}
	os.WriteFile(path, []byte("{not json"), 0o600)
	if _, _, err := s.Get("TP53_7157", urlA); !errors.Is(err, ErrCorrupt) {
		t.Errorf("broken JSON: %v", err)
	}
}

// fakeFetch answers from a map and counts calls; a missing URL fails.
func fakeFetch(answers map[string]string, calls *int) Fetcher {
	return func(ctx context.Context, url string) ([]byte, error) {
		*calls++
		if body, ok := answers[url]; ok {
			return []byte(body), nil
		}
		return nil, errors.New("server error 503")
	}
}

// TestRefreshReplacesData downloads everything, then swaps it in and drops files no longer listed.
func TestRefreshReplacesData(t *testing.T) {
	s, _ := open(t)
	s.Put("TP53_7157", urlA, []byte("old A"), t0)
	s.Put("TP53_7157", urlB, []byte("old B"), t0)
	urls, err := s.URLs("TP53_7157")
	slices.Sort(urls)
	if err != nil || !slices.Equal(urls, []string{urlB, urlA}) {
		t.Fatalf("URLs = %v %v", urls, err)
	}
	calls := 0
	later := t0.Add(48 * time.Hour)
	if err := s.Refresh(context.Background(), "TP53_7157", []string{urlA}, fakeFetch(map[string]string{urlA: "new A"}, &calls), later); err != nil {
		t.Fatal(err)
	}
	body, at, _ := s.Get("TP53_7157", urlA)
	if string(body) != "new A" || !at.Equal(later) || calls != 1 {
		t.Errorf("after refresh: %q %v calls=%d", body, at, calls)
	}
	if _, _, err := s.Get("TP53_7157", urlB); !errors.Is(err, ErrNotFound) {
		t.Errorf("unlisted old file should be gone: %v", err)
	}
}

// TestRefreshFailureKeepsOldData: one failed download leaves every old file untouched.
func TestRefreshFailureKeepsOldData(t *testing.T) {
	s, _ := open(t)
	s.Put("TP53_7157", urlA, []byte("old A"), t0)
	s.Put("TP53_7157", urlB, []byte("old B"), t0)
	calls := 0
	err := s.Refresh(context.Background(), "TP53_7157", []string{urlA, urlB}, fakeFetch(map[string]string{urlA: "new A"}, &calls), t0.Add(time.Hour))
	if err == nil || !strings.Contains(err.Error(), "saved data kept") {
		t.Fatalf("err = %v", err)
	}
	for url, want := range map[string]string{urlA: "old A", urlB: "old B"} {
		if body, at, _ := s.Get("TP53_7157", url); string(body) != want || !at.Equal(t0) {
			t.Errorf("%s changed to %q", url, body)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = s.Refresh(ctx, "TP53_7157", []string{urlA}, fakeFetch(map[string]string{urlA: "new"}, &calls), t0)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled refresh: %v", err)
	}
	if body, _, _ := s.Get("TP53_7157", urlA); string(body) != "old A" {
		t.Error("cancelled refresh changed data")
	}
	if err := s.Refresh(context.Background(), "TP53_7157", nil, fakeFetch(nil, &calls), t0); err == nil {
		t.Error("refresh with no URLs should fail")
	}
}

// TestLibraryAndFoldersPersist round-trips both small files and survives damaged copies.
func TestLibraryAndFoldersPersist(t *testing.T) {
	s, dir := open(t)
	if got := s.LoadLibrary(); len(got) != 0 {
		t.Errorf("fresh library = %v", got)
	}
	lib := library.Record(library.Library{}, library.Entry{GeneID: "7157", Symbol: "TP53", TaxonID: "9606",
		Species: "Homo sapiens", FetchedAt: t0, LastOpenedAt: t0})
	if err := s.SaveLibrary(lib); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadLibrary(); len(got) != 1 || got["7157"].Symbol != "TP53" {
		t.Errorf("loaded %v", got)
	}
	st, id, err := folders.CreateFolder(folders.Empty(), "Cancer", folders.Root, folders.NewID)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = folders.MoveGene(st, "7157", folders.Root, id)
	if err := s.SaveFolders(st); err != nil {
		t.Fatal(err)
	}
	if got := s.LoadFolders(); got.Folders[id].Name != "Cancer" || len(got.Placement["7157"]) != 1 {
		t.Errorf("loaded %+v", got)
	}
	broken := folders.Empty()
	broken.Folders["f000000000001"] = folders.Folder{ID: "f000000000001", Name: "x", Parent: "f000000000001"}
	if err := s.SaveFolders(broken); err == nil {
		t.Error("a looped folder layout was saved")
	}
	os.WriteFile(filepath.Join(dir, foldersFile), []byte("garbage"), 0o600)
	os.WriteFile(filepath.Join(dir, libraryFile), []byte("garbage"), 0o600)
	if len(s.LoadFolders().Folders) != 0 || len(s.LoadLibrary()) != 0 {
		t.Error("damaged files were trusted")
	}
}

// TestConcurrentUse: parallel writers and readers do not race (run with -race).
func TestConcurrentUse(t *testing.T) {
	s, _ := open(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			url := urlA + "?n=" + string(rune('a'+i))
			if err := s.Put("TP53_7157", url, []byte("x"), t0); err != nil {
				t.Error(err)
			}
			_, _ = s.Usage()
		}()
	}
	wg.Wait()
	if u, _ := s.Usage(); u["TP53_7157"].Files != 20 {
		t.Errorf("files = %d", u["TP53_7157"].Files)
	}
}
