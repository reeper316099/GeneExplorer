package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixture opens a cache in a temp dir with a controllable clock.
func fixture(t *testing.T, maxBytes, maxEntry int64) (*Cache, string, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	now := time.UnixMilli(1_000_000)
	c, err := Open(Options{Dir: dir, MaxBytes: maxBytes, MaxEntryBytes: maxEntry, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return c, dir, &now
}

// put stores an entry and fails the test on error.
func put(t *testing.T, c *Cache, key, url, body string, ttl time.Duration) bool {
	t.Helper()
	ok, err := c.Put(key, url, body, ttl)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestFreshUntilTTL(t *testing.T) {
	c, _, now := fixture(t, 1_000_000, 500_000)
	k := Key("GET", "https://x/y", "")
	if !put(t, c, k, "https://x/y", `{"a":1}`, time.Second) {
		t.Fatal("not stored")
	}
	h := c.Get(k)
	if h == nil || h.Body != `{"a":1}` || !h.Fresh || h.StoredAt.UnixMilli() != 1_000_000 {
		t.Fatalf("got %+v", h)
	}
	*now = now.Add(1001 * time.Millisecond)
	if h := c.Get(k); h == nil || h.Fresh || h.Body != `{"a":1}` {
		t.Fatalf("stale entry should still be returned: %+v", h)
	}
}

func TestKeysDiffer(t *testing.T) {
	keys := map[string]bool{
		Key("GET", "u", ""): true, Key("POST", "u", ""): true, Key("POST", "u", "a"): true,
		Key("POST", "u", "b"): true, Key("GET", "v", ""): true,
	}
	if len(keys) != 5 {
		t.Fatal("collision")
	}
}

func TestTamperedBodyDiscarded(t *testing.T) {
	c, dir, _ := fixture(t, 1_000_000, 500_000)
	k := Key("GET", "u", "")
	put(t, c, k, "u", "hello", time.Second)
	file := filepath.Join(dir, k+".json")
	var e map[string]any
	raw, _ := os.ReadFile(file)
	_ = json.Unmarshal(raw, &e)
	e["body"] = "tampered"
	raw, _ = json.Marshal(e)
	_ = os.WriteFile(file, raw, 0o600)
	if c.Get(k) != nil {
		t.Fatal("tampered entry returned")
	}
	if c.Stats().CorruptDiscarded != 1 {
		t.Fatal("not counted")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("file not removed")
	}
}

func TestGarbageAndSchemaInvalidDiscarded(t *testing.T) {
	c, dir, _ := fixture(t, 1_000_000, 500_000)
	k1, k2 := Key("GET", "1", ""), Key("GET", "2", "")
	put(t, c, k1, "1", "a", time.Second)
	put(t, c, k2, "2", "b", time.Second)
	_ = os.WriteFile(filepath.Join(dir, k1+".json"), []byte("{not json"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, k2+".json"), []byte(`{"key":"`+k2+`","body":5}`), 0o600)
	if c.Get(k1) != nil || c.Get(k2) != nil {
		t.Fatal("bad entries returned")
	}
	if s := c.Stats(); s.CorruptDiscarded != 2 || s.Entries != 0 {
		t.Fatalf("stats %+v", s)
	}
}

func TestMissingBodyIsCorrupt(t *testing.T) {
	c, dir, _ := fixture(t, 1_000_000, 500_000)
	k := Key("GET", "u", "")
	put(t, c, k, "u", "", time.Second)
	if h := c.Get(k); h == nil || h.Body != "" {
		t.Fatal("empty body should round-trip")
	}
	// Same hash as the empty string but no body field at all: must not be accepted.
	_ = os.WriteFile(filepath.Join(dir, k+".json"),
		[]byte(`{"key":"`+k+`","url":"u","storedAt":1,"ttlMs":1,"bytes":0,"bodyHash":"`+hashText("")+`"}`), 0o600)
	if c.Get(k) != nil {
		t.Fatal("entry without body accepted")
	}
}

func TestLRUEviction(t *testing.T) {
	c, _, now := fixture(t, 1500, 500_000)
	a, b, d := Key("GET", "a", ""), Key("GET", "b", ""), Key("GET", "d", "")
	body := strings.Repeat("x", 300)
	put(t, c, a, "a", body, time.Hour)
	*now = now.Add(10 * time.Millisecond)
	put(t, c, b, "b", body, time.Hour)
	*now = now.Add(10 * time.Millisecond)
	c.Get(a) // a is now more recent than b
	*now = now.Add(10 * time.Millisecond)
	put(t, c, d, "d", body, time.Hour)
	if c.Get(b) != nil {
		t.Fatal("b should have been evicted")
	}
	if c.Get(a) == nil || c.Get(d) == nil {
		t.Fatal("a and d should remain")
	}
	if s := c.Stats(); s.Evictions < 1 || s.Bytes > 1500 {
		t.Fatalf("stats %+v", s)
	}
}

func TestEntryCapAndBadKey(t *testing.T) {
	c, _, _ := fixture(t, 1_000_000, 100)
	if put(t, c, Key("GET", "big", ""), "big", strings.Repeat("x", 500), time.Second) {
		t.Fatal("oversize entry stored")
	}
	if c.Stats().Entries != 0 {
		t.Fatal("entry indexed")
	}
	if _, err := c.Put("../escape", "u", "x", time.Second); err != ErrBadKey {
		t.Fatalf("bad key accepted: %v", err)
	}
}

func TestRestartReindexesAndRemovesTemp(t *testing.T) {
	c1, dir, _ := fixture(t, 1_000_000, 500_000)
	k := Key("GET", "u", "")
	put(t, c1, k, "u", "persisted", time.Hour)
	_ = os.WriteFile(filepath.Join(dir, "junk.tmp"), []byte("half"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "notes.json"), []byte("{}"), 0o600) // not a cache key: ignored
	c2, err := Open(Options{Dir: dir, MaxBytes: 1_000_000, MaxEntryBytes: 500_000})
	if err != nil {
		t.Fatal(err)
	}
	if c2.Stats().Entries != 1 {
		t.Fatalf("entries %d", c2.Stats().Entries)
	}
	if h := c2.Get(k); h == nil || h.Body != "persisted" {
		t.Fatal("entry lost on restart")
	}
	if _, err := os.Stat(filepath.Join(dir, "junk.tmp")); !os.IsNotExist(err) {
		t.Fatal("temp file kept")
	}
}

func TestHitsMissesClear(t *testing.T) {
	c, dir, _ := fixture(t, 1_000_000, 500_000)
	k := Key("GET", "u", "")
	c.Get(k)
	put(t, c, k, "u", "v", time.Second)
	c.Get(k)
	s := c.Stats()
	if s.Hits != 1 || s.Misses != 1 || s.Entries != 1 || s.OldestStoredAt == nil {
		t.Fatalf("stats %+v", s)
	}
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	if s := c.Stats(); s.Entries != 0 || s.Bytes != 0 || s.OldestStoredAt != nil {
		t.Fatalf("after clear %+v", s)
	}
	left, _ := os.ReadDir(dir)
	if len(left) != 0 {
		t.Fatalf("%d files left", len(left))
	}
}

// TestReadsElectronFormat checks a file written by the Electron app is read back unchanged.
func TestReadsElectronFormat(t *testing.T) {
	dir := t.TempDir()
	k := Key("GET", "https://rest.uniprot.org/x", "")
	body := `{"ok":true}`
	raw := `{"key":"` + k + `","url":"https://rest.uniprot.org/x","storedAt":1700000000123.5,"ttlMs":604800000,` +
		`"bytes":11,"bodyHash":"` + hashText(body) + `","body":` + `"{\"ok\":true}"}`
	_ = os.WriteFile(filepath.Join(dir, k+".json"), []byte(raw), 0o600)
	c, err := Open(Options{Dir: dir, MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20,
		Now: func() time.Time { return time.UnixMilli(1_700_000_000_200) }})
	if err != nil {
		t.Fatal(err)
	}
	h := c.Get(k)
	if h == nil || h.Body != body || !h.Fresh || h.StoredAt.UnixMilli() != 1_700_000_000_123 {
		t.Fatalf("got %+v", h)
	}
}
