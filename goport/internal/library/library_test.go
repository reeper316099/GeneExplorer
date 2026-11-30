package library

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
)

var t0 = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// entry builds a test entry opened `opened` and fetched `fetched` before t0.
func entry(id, symbol, species string, opened, fetched time.Duration) Entry {
	return Entry{GeneID: genekey.GeneID(id), Symbol: symbol, TaxonID: "9606", Species: species,
		FetchedAt: t0.Add(-fetched), LastOpenedAt: t0.Add(-opened)}
}

// sample is a small library with the same symbol in two species.
func sample() Library {
	lib := Library{}
	lib = Record(lib, entry("7157", "TP53", "Homo sapiens", 3*time.Hour, 8*24*time.Hour))
	lib = Record(lib, entry("22059", "Trp53", "Mus musculus", time.Hour, time.Hour))
	lib = Record(lib, entry("945006", "lacZ", "Escherichia coli", 2*time.Hour, time.Hour))
	lib = Record(lib, entry("100000", "TP53", "Danio rerio", 5*time.Hour, time.Hour))
	return lib
}

// ids lists the gene IDs of entries in order.
func ids(es []Entry) []genekey.GeneID {
	var out []genekey.GeneID
	for _, e := range es {
		out = append(out, e.GeneID)
	}
	return out
}

// TestSorted covers recent and name order, the species tie-break, and the fallback.
func TestSorted(t *testing.T) {
	lib := sample()
	if got := ids(Sorted(lib, SortRecent)); !slices.Equal(got, []genekey.GeneID{"22059", "945006", "7157", "100000"}) {
		t.Errorf("recent = %v", got)
	}
	if got := ids(Sorted(lib, SortName)); !slices.Equal(got, []genekey.GeneID{"945006", "100000", "7157", "22059"}) {
		t.Errorf("name = %v", got) // lacZ, TP53 (Danio), TP53 (Homo), Trp53
	}
	if !reflect.DeepEqual(Sorted(lib, "bogus"), Sorted(lib, SortRecent)) {
		t.Error("unknown sort should fall back to recent")
	}
}

// TestOutOfDate labels data older than 7 days, never at exactly 7 days.
func TestOutOfDate(t *testing.T) {
	if !OutOfDate(sample()["7157"], t0) || OutOfDate(sample()["22059"], t0) {
		t.Error("wrong out-of-date labels")
	}
	edge := Entry{FetchedAt: t0.Add(-OutOfDateAfter)}
	if OutOfDate(edge, t0) || !OutOfDate(edge, t0.Add(time.Second)) {
		t.Error("boundary wrong")
	}
}

// TestRecordTouchRemoveArePure: each returns a new library and leaves the input alone.
func TestRecordTouchRemoveArePure(t *testing.T) {
	lib := sample()
	before := Library{}
	for k, v := range lib {
		before[k] = v
	}
	touched, ok := Touch(lib, "7157", t0)
	if !ok || !touched["7157"].LastOpenedAt.Equal(t0) || touched["7157"].FetchedAt != lib["7157"].FetchedAt {
		t.Error("Touch wrong")
	}
	if _, ok := Touch(lib, "1", t0); ok {
		t.Error("Touch of unsaved gene succeeded")
	}
	removed, e, ok := Remove(lib, "945006")
	if !ok || e.Symbol != "lacZ" || len(removed) != 3 {
		t.Error("Remove wrong")
	}
	if _, _, ok := Remove(lib, "1"); ok {
		t.Error("Remove of unsaved gene succeeded")
	}
	if !reflect.DeepEqual(lib, before) {
		t.Error("input library was edited")
	}
	if got := IDs(lib); !slices.Equal(got, []genekey.GeneID{"100000", "22059", "7157", "945006"}) {
		t.Errorf("IDs = %v", got)
	}
}

// TestSanitize keeps good entries, drops bad ones, and round-trips.
func TestSanitize(t *testing.T) {
	lib := sample()
	data, _ := json.Marshal(lib)
	if got := Sanitize(data); !reflect.DeepEqual(got, lib) {
		t.Errorf("round trip changed the library")
	}
	bad := `{
	  "7157": {"geneId": "7157", "symbol": "TP53", "taxonId": "9606", "species": "Homo sapiens", "fetchedAt": "2026-11-20T00:00:00Z", "lastOpenedAt": "2026-11-21T00:00:00Z"},
	  "1": {"geneId": "2", "symbol": "X", "species": "s", "fetchedAt": "2026-11-20T00:00:00Z", "lastOpenedAt": "2026-11-21T00:00:00Z"},
	  "../a": {"geneId": "../a", "symbol": "X", "species": "s", "fetchedAt": "2026-11-20T00:00:00Z", "lastOpenedAt": "2026-11-21T00:00:00Z"},
	  "3": {"geneId": "3", "symbol": "", "species": "s", "fetchedAt": "2026-11-20T00:00:00Z", "lastOpenedAt": "2026-11-21T00:00:00Z"},
	  "4": {"geneId": "4", "symbol": "A\u0007", "species": "s", "fetchedAt": "2026-11-20T00:00:00Z", "lastOpenedAt": "2026-11-21T00:00:00Z"},
	  "5": {"geneId": "5", "symbol": "A", "species": "s", "lastOpenedAt": "2026-11-21T00:00:00Z"},
	  "6": {"geneId": "6", "symbol": "A", "species": "s", "taxonId": "x", "fetchedAt": "2026-11-20T00:00:00Z", "lastOpenedAt": "2026-11-21T00:00:00Z"},
	  "7": "junk"
	}`
	if got := IDs(Sanitize([]byte(bad))); !slices.Equal(got, []genekey.GeneID{"7157"}) {
		t.Errorf("kept %v", got)
	}
	for _, junk := range []string{"", "null", "[]", "{", `"x"`} {
		if got := Sanitize([]byte(junk)); got == nil || len(got) != 0 {
			t.Errorf("Sanitize(%q) = %v", junk, got)
		}
	}
}

// FuzzSanitize: any stored bytes give a library that survives its own round trip.
func FuzzSanitize(f *testing.F) {
	data, _ := json.Marshal(sample())
	f.Add(data)
	f.Add([]byte(`{"1":{}}`))
	f.Fuzz(func(t *testing.T, in []byte) {
		lib := Sanitize(in)
		for k, e := range lib {
			if k != e.GeneID || !k.Valid() {
				t.Fatalf("bad key %q", k)
			}
		}
		again, err := json.Marshal(lib)
		if err != nil {
			t.Fatal(err)
		}
		if got := Sanitize(again); len(got) != len(lib) {
			t.Fatalf("round trip lost entries: %d -> %d", len(lib), len(got))
		}
	})
}

func TestOldestSortAndName(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	lib := Library{
		"1": {GeneID: "1", Symbol: "B", Species: "x", FetchedAt: t0.Add(time.Hour), LastOpenedAt: t0},
		"2": {GeneID: "2", Symbol: "A", Species: "x", FetchedAt: t0, LastOpenedAt: t0.Add(time.Hour)},
	}
	if got := Sorted(lib, SortOldest); got[0].GeneID != "2" {
		t.Fatalf("oldest first: %v", got)
	}
	if !ValidSort(SortSize) || ValidSort("bogus") {
		t.Fatal("ValidSort")
	}
	raw := []byte(`{"7157":{"geneId":"7157","symbol":"TP53","name":"bad\u0007name","species":"Homo sapiens","fetchedAt":"2026-01-01T00:00:00Z","lastOpenedAt":"2026-01-01T00:00:00Z"}}`)
	got := Sanitize(raw)
	if e, ok := got["7157"]; !ok || e.Name != "" {
		t.Fatalf("bad name should be dropped, gene kept: %+v", got)
	}
}
