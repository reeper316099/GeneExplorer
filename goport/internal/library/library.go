// Package library is the small list of saved genes that drives the dashboard cards. The downloaded
// data itself lives in the store, tagged per gene; this list only remembers what the cards show
// (symbol, species, when it was opened and when its data was fetched). Functions are pure.
package library

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
)

// OutOfDateAfter is how old saved data gets before the card says "Out of date". Old data is never
// deleted because of its age; the label only tells the person a Refresh would download newer data.
const OutOfDateAfter = 7 * 24 * time.Hour

const maxText = 200 // longest symbol or species name kept from storage

// Entry is one saved gene. GeneID is the key (symbols repeat across species).
type Entry struct {
	GeneID       genekey.GeneID `json:"geneId"`
	Symbol       string         `json:"symbol"`
	Name         string         `json:"name,omitempty"` // full gene name, such as "tumor protein p53"
	TaxonID      string         `json:"taxonId"`
	Species      string         `json:"species"`
	FetchedAt    time.Time      `json:"fetchedAt"`    // when the OLDEST piece of its data was downloaded
	LastOpenedAt time.Time      `json:"lastOpenedAt"` // drives "recently opened" sorting
}

// Library maps each saved gene to its entry.
type Library map[genekey.GeneID]Entry

// Sort orders the dashboard cards.
type Sort string

const (
	SortRecent Sort = "recent" // last opened first
	SortName   Sort = "name"   // symbol A to Z, then species
	SortOldest Sort = "oldest" // oldest data first
	SortSize   Sort = "size"   // biggest first; needs file sizes, so the dashboard applies it on top of SortRecent
)

// ValidSort reports whether by is one of the known sorts.
func ValidSort(by Sort) bool {
	return by == SortRecent || by == SortName || by == SortOldest || by == SortSize
}

// Record adds or updates a gene after it was opened, returning a new Library.
func Record(lib Library, e Entry) Library {
	next := make(Library, len(lib)+1)
	for k, v := range lib {
		next[k] = v
	}
	next[e.GeneID] = e
	return next
}

// Touch marks a gene as opened now without changing its data time; false if it is not saved.
func Touch(lib Library, id genekey.GeneID, now time.Time) (Library, bool) {
	e, ok := lib[id]
	if !ok {
		return lib, false
	}
	e.LastOpenedAt = now
	return Record(lib, e), true
}

// Remove drops a gene from the list and returns the removed entry so the caller can delete its data.
func Remove(lib Library, id genekey.GeneID) (Library, Entry, bool) {
	e, ok := lib[id]
	if !ok {
		return lib, Entry{}, false
	}
	next := make(Library, len(lib))
	for k, v := range lib {
		if k != id {
			next[k] = v
		}
	}
	return next, e, true
}

// IDs returns every saved gene ID, sorted, for code that needs a stable list.
func IDs(lib Library) []genekey.GeneID {
	out := make([]genekey.GeneID, 0, len(lib))
	for id := range lib {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// OutOfDate reports whether the entry's oldest data is older than OutOfDateAfter.
func OutOfDate(e Entry, now time.Time) bool { return now.Sub(e.FetchedAt) > OutOfDateAfter }

// Sorted returns the entries in the chosen order (unknown sorts fall back to SortRecent). Ties are
// broken by gene ID so the order is always the same.
func Sorted(lib Library, by Sort) []Entry {
	out := make([]Entry, 0, len(lib))
	for _, e := range lib {
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Entry) int {
		if by == SortName {
			if c := strings.Compare(strings.ToLower(a.Symbol), strings.ToLower(b.Symbol)); c != 0 {
				return c
			}
			if c := strings.Compare(strings.ToLower(a.Species), strings.ToLower(b.Species)); c != 0 {
				return c
			}
		} else if by == SortOldest {
			if c := a.FetchedAt.Compare(b.FetchedAt); c != 0 {
				return c
			}
		} else if c := b.LastOpenedAt.Compare(a.LastOpenedAt); c != 0 {
			return c
		}
		return strings.Compare(string(a.GeneID), string(b.GeneID))
	})
	return out
}

// Sanitize turns bytes read from storage into a valid Library; bad or unreadable entries are dropped.
func Sanitize(data []byte) Library {
	out := Library{}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return out
	}
	for key, msg := range raw {
		var e Entry
		if json.Unmarshal(msg, &e) != nil || string(e.GeneID) != key || !e.GeneID.Valid() {
			continue
		}
		if !textOK(e.Symbol) || !textOK(e.Species) || e.FetchedAt.IsZero() || e.LastOpenedAt.IsZero() {
			continue
		}
		if e.Name != "" && !textOK(e.Name) { // a bad name is dropped, the gene is kept
			e.Name = ""
		}
		if e.TaxonID != "" && !genekey.GeneID(e.TaxonID).Valid() { // taxon IDs have the same digit shape
			continue
		}
		out[e.GeneID] = e
	}
	return out
}

// textOK accepts non-empty, valid UTF-8 text without control characters, up to maxText characters.
func textOK(s string) bool {
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxText {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}
