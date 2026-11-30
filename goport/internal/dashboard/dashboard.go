// Package dashboard ties the library list, the folder layout and the saved-data store together and
// builds what the home screen shows: breadcrumbs, the current folder's subfolders, and gene cards.
// Every change is saved to disk first and only then applied in memory, so memory never runs ahead of
// what was saved. A "Move to…" dialog and drag-and-drop both call the same folder methods.
package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/folders"
	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
	"github.com/reeper316099/GeneExplorer/goport/internal/library"
	"github.com/reeper316099/GeneExplorer/goport/internal/store"
)

// ErrNotSaved means the gene is not in the library.
var ErrNotSaved = errors.New("That gene is not saved.")

// Crumb is one step of the breadcrumb trail; the first is always the top level.
type Crumb struct {
	ID   folders.ID `json:"id"`
	Name string     `json:"name"`
}

// FolderCard is one subfolder shown in the current folder.
type FolderCard struct {
	ID         folders.ID `json:"id"`
	Name       string     `json:"name"`
	Genes      int        `json:"genes"`      // genes placed directly in it
	Subfolders int        `json:"subfolders"` // folders directly in it
	AllGenes   int        `json:"allGenes"`   // different genes in it or any folder inside it
	Bytes      int64      `json:"bytes"`      // saved data of those genes (each gene counted once)
}

// GeneCard is one saved gene shown in the current folder.
type GeneCard struct {
	GeneID       genekey.GeneID `json:"geneId"`
	Symbol       string         `json:"symbol"`
	Name         string         `json:"name"`
	Species      string         `json:"species"`
	Bytes        int64          `json:"bytes"` // saved data size (0 with Files 0 means nothing is saved on disk)
	Files        int            `json:"files"`
	FetchedAt    time.Time      `json:"fetchedAt"`
	LastOpenedAt time.Time      `json:"lastOpenedAt"`
	OutOfDate    bool           `json:"outOfDate"`
	InFolders    []string       `json:"inFolders"` // names of every folder the gene is in (a gene can be in several)
}

// View is everything the home screen needs for one folder.
type View struct {
	Current     folders.ID   `json:"current"`
	Breadcrumbs []Crumb      `json:"breadcrumbs"`
	Subfolders  []FolderCard `json:"subfolders"`
	Genes       []GeneCard   `json:"genes"`
	Sort        library.Sort `json:"sort"`
	TotalGenes  int          `json:"totalGenes"` // in the whole library, not just this folder
	TotalBytes  int64        `json:"totalBytes"`
}

// Service is the dashboard's state and the operations on it. Safe for concurrent use.
type Service struct {
	mu      sync.Mutex
	store   *store.Store
	lib     library.Library
	folders folders.State
	now     func() time.Time
	newID   func() folders.ID
	saved   map[string]genekey.GeneID // URL of every saved response -> the gene it is saved under
}

// New loads the library and folders from the store. Placements of genes that are no longer saved are
// dropped (and the cleaned layout saved). now and newID may be nil to use the clock and random IDs.
func New(st *store.Store, now func() time.Time, newID func() folders.ID) (*Service, error) {
	if now == nil {
		now = time.Now
	}
	if newID == nil {
		newID = folders.NewID
	}
	s := &Service{store: st, lib: st.LoadLibrary(), folders: st.LoadFolders(), now: now, newID: newID, saved: map[string]genekey.GeneID{}}
	for id, e := range s.lib {
		tag, err := tagOf(e)
		if err != nil {
			continue
		}
		urls, err := st.URLs(tag)
		if err != nil {
			return nil, err
		}
		for _, u := range urls {
			s.saved[u] = id
		}
	}
	pruned, changed := folders.PruneGenes(s.folders, library.IDs(s.lib))
	if changed {
		if err := st.SaveFolders(pruned); err != nil {
			return nil, err
		}
		s.folders = pruned
	}
	return s, nil
}

// tagOf is the file tag for a saved gene.
func tagOf(e library.Entry) (string, error) { return genekey.Tag(e.Symbol, e.GeneID) }

// View builds the screen for folder current (folders.Root = top level), sorted by `by`.
func (s *Service) View(current folders.ID, by library.Sort) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current != folders.Root {
		if _, ok := s.folders.Folders[current]; !ok {
			return View{}, folders.ErrFolderGone
		}
	}
	if !library.ValidSort(by) {
		by = library.SortRecent
	}
	usage, err := s.store.Usage()
	if err != nil {
		return View{}, fmt.Errorf("could not read saved data sizes: %w", err)
	}
	now := s.now()
	v := View{Current: current, Sort: by, Breadcrumbs: []Crumb{{ID: folders.Root, Name: "All genes"}},
		Subfolders: []FolderCard{}, Genes: []GeneCard{}, TotalGenes: len(s.lib)}
	for _, e := range s.lib {
		if tag, err := tagOf(e); err == nil {
			v.TotalBytes += usage[tag].Bytes
		}
	}
	for _, f := range folders.PathTo(s.folders, current) {
		v.Breadcrumbs = append(v.Breadcrumbs, Crumb{ID: f.ID, Name: f.Name})
	}
	all := library.IDs(s.lib)
	for _, f := range folders.Children(s.folders, current) {
		card := FolderCard{
			ID: f.ID, Name: f.Name,
			Genes:      len(folders.GenesIn(s.folders, f.ID, all)),
			Subfolders: len(folders.Children(s.folders, f.ID)),
		}
		inside := folders.Descendants(s.folders, f.ID)
		inside[f.ID] = true
		seen := map[genekey.GeneID]bool{}
		for id := range inside {
			for _, g := range folders.GenesIn(s.folders, id, all) {
				if seen[g] {
					continue
				}
				seen[g] = true
				if tag, err := tagOf(s.lib[g]); err == nil {
					card.Bytes += usage[tag].Bytes
				}
			}
		}
		card.AllGenes = len(seen)
		v.Subfolders = append(v.Subfolders, card)
	}
	shown := map[genekey.GeneID]bool{}
	for _, id := range folders.GenesIn(s.folders, current, all) {
		shown[id] = true
	}
	for _, e := range library.Sorted(s.lib, by) {
		if !shown[e.GeneID] {
			continue
		}
		card := GeneCard{GeneID: e.GeneID, Symbol: e.Symbol, Name: e.Name, Species: e.Species, FetchedAt: e.FetchedAt,
			LastOpenedAt: e.LastOpenedAt, OutOfDate: library.OutOfDate(e, now), InFolders: []string{}}
		if tag, err := tagOf(e); err == nil {
			card.Bytes, card.Files = usage[tag].Bytes, usage[tag].Files
		}
		for _, fid := range folders.FoldersOfGene(s.folders, e.GeneID) {
			card.InFolders = append(card.InFolders, s.folders.Folders[fid].Name)
		}
		v.Genes = append(v.Genes, card)
	}
	if by == library.SortSize { // stable, so equal sizes keep the recently-opened order
		slices.SortStableFunc(v.Genes, func(a, b GeneCard) int { return cmp.Compare(b.Bytes, a.Bytes) })
	}
	return v, nil
}

// SaveGene records a gene after its data was downloaded: each response is saved under the gene's tag
// and the library entry is added or updated. fetchedAt is the time of the OLDEST response.
func (s *Service) SaveGene(e library.Entry, responses map[string][]byte, fetchedAt time.Time) error {
	tag, err := tagOf(e)
	if err != nil {
		return err
	}
	for url, body := range responses {
		if err := s.store.Put(tag, url, body, fetchedAt); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for url := range responses {
		s.saved[url] = e.GeneID
	}
	e.FetchedAt, e.LastOpenedAt = fetchedAt, s.now()
	next := library.Record(s.lib, e)
	if err := s.store.SaveLibrary(next); err != nil {
		return err
	}
	s.lib = next
	return nil
}

// Opened marks a saved gene as opened now (for "recently opened" sorting).
func (s *Service) Opened(id genekey.GeneID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, ok := library.Touch(s.lib, id, s.now())
	if !ok {
		return ErrNotSaved
	}
	if err := s.store.SaveLibrary(next); err != nil {
		return err
	}
	s.lib = next
	return nil
}

// Refresh re-downloads one gene's saved responses with fetch. On failure the old data stays.
func (s *Service) Refresh(ctx context.Context, id genekey.GeneID, fetch store.Fetcher) error {
	s.mu.Lock()
	e, ok := s.lib[id]
	s.mu.Unlock()
	if !ok {
		return ErrNotSaved
	}
	tag, err := tagOf(e)
	if err != nil {
		return err
	}
	urls, err := s.store.URLs(tag)
	if err != nil {
		return err
	}
	at := s.now()
	if err := s.store.Refresh(ctx, tag, urls, fetch, at); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, still := s.lib[id]; still { // the gene may have been deleted during the download
		cur.FetchedAt = at
		next := library.Record(s.lib, cur)
		if err := s.store.SaveLibrary(next); err != nil {
			return err
		}
		s.lib = next
	}
	return nil
}

// deleteGeneLocked removes a gene's files, then its library entry and placements (caller holds mu).
// Files go first: if that fails, nothing else changes and the gene still shows with its size.
func (s *Service) deleteGeneLocked(id genekey.GeneID) error {
	e, ok := s.lib[id]
	if !ok {
		return ErrNotSaved
	}
	if tag, err := tagOf(e); err == nil {
		if err := s.store.DeleteGene(tag); err != nil {
			return fmt.Errorf("could not delete the saved files for %s: %w", e.Symbol, err)
		}
	}
	for url, owner := range s.saved {
		if owner == id {
			delete(s.saved, url)
		}
	}
	lib, _, _ := library.Remove(s.lib, id)
	fs := folders.RemoveGene(s.folders, id)
	if err := s.store.SaveLibrary(lib); err != nil {
		return err
	}
	if err := s.store.SaveFolders(fs); err != nil {
		return err
	}
	s.lib, s.folders = lib, fs
	return nil
}

// DeleteGene removes one gene's saved files, its library entry and its folder placements.
func (s *Service) DeleteGene(id genekey.GeneID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteGeneLocked(id)
}

// applyFolders saves a new folder layout and then keeps it (caller holds mu).
func (s *Service) applyFolders(next folders.State) error {
	if err := s.store.SaveFolders(next); err != nil {
		return err
	}
	s.folders = next
	return nil
}

// CreateFolder makes a folder inside parent (folders.Root = top level) and returns its ID.
func (s *Service) CreateFolder(name string, parent folders.ID) (folders.ID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, id, err := folders.CreateFolder(s.folders, name, parent, s.newID)
	if err != nil {
		return "", err
	}
	return id, s.applyFolders(next)
}

// RenameFolder renames a folder.
func (s *Service) RenameFolder(id folders.ID, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := folders.RenameFolder(s.folders, id, name)
	if err != nil {
		return err
	}
	return s.applyFolders(next)
}

// MoveFolder moves a folder (and everything in it) under to (folders.Root = top level).
func (s *Service) MoveFolder(id, to folders.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := folders.MoveFolder(s.folders, id, to)
	if err != nil {
		return err
	}
	return s.applyFolders(next)
}

// MoveGene moves a saved gene out of from and into to (either may be folders.Root).
func (s *Service) MoveGene(id genekey.GeneID, from, to folders.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.lib[id]; !ok {
		return ErrNotSaved
	}
	next, err := folders.MoveGene(s.folders, id, from, to)
	if err != nil {
		return err
	}
	return s.applyFolders(next)
}

// MoveTargets lists the folders that folder id may move into, for "Move to…" (itself, its subfolders,
// its current parent and too-deep or name-clashing spots are left out), and whether "top level" is allowed.
func (s *Service) MoveTargets(id folders.ID) (targets []folders.Flat, topLevel bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range folders.FlatList(s.folders, map[folders.ID]bool{id: true}) {
		if folders.MoveFolderError(s.folders, id, f.Folder.ID) == nil {
			targets = append(targets, f)
		}
	}
	return targets, folders.MoveFolderError(s.folders, id, folders.Root) == nil
}

// DeleteFolder deletes a folder. By default its genes and subfolders are kept (moved up). With
// withContents, genes that were only inside it are deleted too; it returns the genes it deleted and
// stops at the first gene whose files could not be removed (the folder is then left in place).
func (s *Service) DeleteFolder(id folders.ID, withContents bool) ([]genekey.GeneID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, toDelete, err := folders.DeleteFolder(s.folders, id, withContents)
	if err != nil {
		return nil, err
	}
	var deleted []genekey.GeneID
	for _, g := range toDelete {
		if _, saved := s.lib[g]; !saved {
			continue
		}
		if err := s.deleteGeneLocked(g); err != nil {
			return deleted, err
		}
		deleted = append(deleted, g)
	}
	// deleteGeneLocked changed s.folders (placements only); recompute from the current layout.
	next, _, err = folders.DeleteFolder(s.folders, id, withContents)
	if err != nil {
		return deleted, err
	}
	return deleted, s.applyFolders(next)
}
