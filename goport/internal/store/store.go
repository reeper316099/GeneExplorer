// Package store keeps saved gene data on disk. Each downloaded response is one file named
// "<TAG>~<hash>.json" (for example "TP53_7157~3f9a….json"), so the dashboard can list, size and delete
// one gene's data from file names alone, without opening anything. The library list and the folder
// layout are two small JSON files beside the data. Every write is atomic (temp file, then rename).
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/folders"
	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
	"github.com/reeper316099/GeneExplorer/goport/internal/library"
)

const (
	dataDir     = "data"
	libraryFile = "library.json"
	foldersFile = "folders.json"
	hashLen     = 32 // hex characters of SHA-256(url) used in file names
)

// Errors callers can test for with errors.Is.
var (
	ErrNotFound = errors.New("not saved")
	ErrCorrupt  = errors.New("saved file is damaged")
	ErrBadTag   = errors.New("not a valid gene tag")
)

// Fetcher downloads one URL (the app passes its rate-limited, allowlisted network client).
type Fetcher func(ctx context.Context, url string) ([]byte, error)

// Usage is how much one gene's saved data takes.
type Usage struct {
	Bytes int64
	Files int
}

// Store is the on-disk saved data. Safe for use from several goroutines.
type Store struct {
	dir string
	mu  sync.Mutex
}

// record is the JSON written for each saved response.
type record struct {
	URL       string    `json:"url"`
	FetchedAt time.Time `json:"fetchedAt"`
	SHA256    string    `json:"sha256"`
	Body      string    `json:"body"`
}

// Open uses dir as the store, creating it (owner-only permissions) if needed.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, dataDir), 0o700); err != nil {
		return nil, fmt.Errorf("could not create the saved-data folder: %w", err)
	}
	return &Store{dir: dir}, nil
}

// fileName is the data file for a gene tag and URL; the tag is checked so it can never form a path.
func fileName(tag, url string) (string, error) {
	if !genekey.ValidTag(tag) {
		return "", fmt.Errorf("%w: %q", ErrBadTag, tag)
	}
	sum := sha256.Sum256([]byte(url))
	return tag + "~" + hex.EncodeToString(sum[:])[:hashLen] + ".json", nil
}

// tagOf returns the tag part of a data file name, or "" for files that are not ours.
func tagOf(name string) string {
	tag, rest, ok := strings.Cut(name, "~")
	if !ok || len(rest) != hashLen+len(".json") || !strings.HasSuffix(rest, ".json") || !genekey.ValidTag(tag) {
		return ""
	}
	return tag
}

// writeAtomic writes data to path through a temp file in the same folder, so a crash never leaves half a file.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// encode builds the file contents for one response.
func encode(url string, body []byte, fetchedAt time.Time) ([]byte, error) {
	sum := sha256.Sum256(body)
	return json.Marshal(record{URL: url, FetchedAt: fetchedAt.UTC(), SHA256: hex.EncodeToString(sum[:]), Body: string(body)})
}

// Put saves one downloaded response for a gene.
func (s *Store) Put(tag, url string, body []byte, fetchedAt time.Time) error {
	name, err := fileName(tag, url)
	if err != nil {
		return err
	}
	data, err := encode(url, body, fetchedAt)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(filepath.Join(s.dir, dataDir, name), data)
}

// read loads and verifies one data file.
func read(path string) (record, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return record{}, ErrNotFound
	}
	if err != nil {
		return record{}, err
	}
	var r record
	if json.Unmarshal(raw, &r) != nil {
		return record{}, ErrCorrupt
	}
	sum := sha256.Sum256([]byte(r.Body))
	if hex.EncodeToString(sum[:]) != r.SHA256 {
		return record{}, ErrCorrupt
	}
	return r, nil
}

// Get returns a saved response and when it was fetched. A file whose checksum fails gives ErrCorrupt.
func (s *Store) Get(tag, url string) ([]byte, time.Time, error) {
	name, err := fileName(tag, url)
	if err != nil {
		return nil, time.Time{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := read(filepath.Join(s.dir, dataDir, name))
	if err != nil {
		return nil, time.Time{}, err
	}
	if r.URL != url {
		return nil, time.Time{}, ErrCorrupt // a hash collision or a hand-edited file
	}
	return []byte(r.Body), r.FetchedAt, nil
}

// filesOf lists the data file names for one tag (caller holds the lock).
func (s *Store) filesOf(tag string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, dataDir))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && tagOf(e.Name()) == tag {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Usage returns the size of every gene's saved data, keyed by tag, from file names and sizes only.
func (s *Store) Usage() (map[string]Usage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, dataDir))
	if err != nil {
		return nil, err
	}
	out := map[string]Usage{}
	for _, e := range entries {
		tag := tagOf(e.Name())
		if tag == "" || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // deleted while listing
		}
		u := out[tag]
		u.Bytes += info.Size()
		u.Files++
		out[tag] = u
	}
	return out, nil
}

// DeleteGene removes every saved file for one tag. Deleting a gene with no files is not an error.
func (s *Store) DeleteGene(tag string) error {
	if !genekey.ValidTag(tag) {
		return fmt.Errorf("%w: %q", ErrBadTag, tag)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.filesOf(tag)
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range names {
		if err := os.Remove(filepath.Join(s.dir, dataDir, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// URLs lists the URLs saved for a tag (damaged files are skipped), so Refresh knows what to re-download.
func (s *Store) URLs(tag string) ([]string, error) {
	if !genekey.ValidTag(tag) {
		return nil, fmt.Errorf("%w: %q", ErrBadTag, tag)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	names, err := s.filesOf(tag)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range names {
		if r, err := read(filepath.Join(s.dir, dataDir, n)); err == nil {
			out = append(out, r.URL)
		}
	}
	return out, nil
}

// Refresh re-downloads one gene's data. Everything is downloaded first; if any download fails, the
// old files are left exactly as they were and the error is returned. On success the new files
// replace the old ones and any old file not in urls is removed.
func (s *Store) Refresh(ctx context.Context, tag string, urls []string, fetch Fetcher, now time.Time) error {
	if len(urls) == 0 {
		return errors.New("nothing to refresh: no saved downloads for this gene")
	}
	type item struct {
		name string
		data []byte
	}
	items := make([]item, 0, len(urls))
	for _, u := range urls {
		name, err := fileName(tag, u)
		if err != nil {
			return err
		}
		body, err := fetch(ctx, u)
		if err != nil {
			return fmt.Errorf("refresh stopped, saved data kept: %w", err)
		}
		data, err := encode(u, body, now)
		if err != nil {
			return err
		}
		items = append(items, item{name, data})
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("refresh cancelled, saved data kept: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	keep := map[string]bool{}
	for _, it := range items {
		if err := writeAtomic(filepath.Join(s.dir, dataDir, it.name), it.data); err != nil {
			return err
		}
		keep[it.name] = true
	}
	names, err := s.filesOf(tag)
	if err != nil {
		return err
	}
	for _, n := range names {
		if !keep[n] {
			_ = os.Remove(filepath.Join(s.dir, dataDir, n)) // a leftover old file only costs space
		}
	}
	return nil
}

// LoadLibrary reads the library list; a missing or damaged file gives what can be trusted (maybe empty).
func (s *Store) LoadLibrary() library.Library {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(s.dir, libraryFile))
	if err != nil {
		return library.Library{}
	}
	return library.Sanitize(raw)
}

// SaveLibrary writes the library list.
func (s *Store) SaveLibrary(lib library.Library) error {
	data, err := json.MarshalIndent(lib, "", " ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(filepath.Join(s.dir, libraryFile), data)
}

// LoadFolders reads the folder layout through the sanitizer (a missing or damaged file gives no folders).
func (s *Store) LoadFolders() folders.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(filepath.Join(s.dir, foldersFile))
	if err != nil {
		return folders.Empty()
	}
	return folders.Sanitize(raw)
}

// SaveFolders writes the folder layout; a state that breaks a rule is refused instead of saved.
func (s *Store) SaveFolders(st folders.State) error {
	if err := folders.Check(st); err != nil {
		return fmt.Errorf("refusing to save a broken folder layout: %w", err)
	}
	data, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeAtomic(filepath.Join(s.dir, foldersFile), data)
}
