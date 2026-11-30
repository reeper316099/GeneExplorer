package dashboard

import (
	"strings"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/folders"
	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
	"github.com/reeper316099/GeneExplorer/goport/internal/library"
)

// FolderOption is one folder in a picker ("Folders…" and "Move to…" dialogs).
type FolderOption struct {
	ID    folders.ID `json:"id"`
	Label string     `json:"label"` // full path, such as "Cancer / Tumour suppressors"
	Depth int        `json:"depth"`
}

// DeletePreview says what "delete folder and everything inside" would remove.
type DeletePreview struct {
	Subfolders int      `json:"subfolders"`
	Genes      []string `json:"genes"` // symbols of saved genes that are only inside this folder
}

// Remember adds a gene to the library (or updates its name and species) and marks it opened now.
// It is called when a gene page opens; its data is added with AddResponse as it downloads. A new
// gene's data time starts at now and moves back as older responses are added.
func (s *Service) Remember(e library.Entry) error {
	if !e.GeneID.Valid() {
		return folders.ErrBadGene
	}
	if _, err := tagOf(e); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	e.FetchedAt, e.LastOpenedAt = now, now
	if old, ok := s.lib[e.GeneID]; ok {
		e.FetchedAt = old.FetchedAt
	}
	next := library.Record(s.lib, e)
	if err := s.store.SaveLibrary(next); err != nil {
		return err
	}
	s.lib = next
	return nil
}

// AddResponse saves one downloaded response under a saved gene. fetchedAt is when it was downloaded;
// if it is older than the gene's data time, the card's "Saved …" time moves back to it.
func (s *Service) AddResponse(id genekey.GeneID, url string, body []byte, fetchedAt time.Time) error {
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
	if err := s.store.Put(tag, url, body, fetchedAt); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, still := s.lib[id]
	if !still { // deleted while the file was being written: remove it again
		return s.store.DeleteGene(tag)
	}
	s.saved[url] = id
	if fetchedAt.Before(cur.FetchedAt) {
		cur.FetchedAt = fetchedAt
		next := library.Record(s.lib, cur)
		if err := s.store.SaveLibrary(next); err != nil {
			return err
		}
		s.lib = next
	}
	return nil
}

// Saved returns a saved response for url, if any gene has it. Saved data is used whatever its age;
// Refresh is how it gets updated.
func (s *Service) Saved(url string) ([]byte, time.Time, bool) {
	s.mu.Lock()
	id, ok := s.saved[url]
	e, inLib := s.lib[id]
	s.mu.Unlock()
	if !ok || !inLib {
		return nil, time.Time{}, false
	}
	tag, err := tagOf(e)
	if err != nil {
		return nil, time.Time{}, false
	}
	body, at, err := s.store.Get(tag, url)
	if err != nil {
		return nil, time.Time{}, false
	}
	return body, at, true
}

// FindSaved finds the one saved gene with this symbol (any case) in this species. ok is false when
// none matches, or when several do (it never guesses between them).
func (s *Service) FindSaved(symbol, taxonID string) (genekey.GeneID, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found genekey.GeneID
	n := 0
	for id, e := range s.lib {
		if e.TaxonID == taxonID && strings.EqualFold(e.Symbol, symbol) {
			found, n = id, n+1
		}
	}
	return found, n == 1
}

// IsSaved reports whether a gene is in the library.
func (s *Service) IsSaved(id genekey.GeneID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.lib[id]
	return ok
}

// SetGeneFolders puts a saved gene in exactly these folders (none = top level only).
func (s *Service) SetGeneFolders(id genekey.GeneID, ids []folders.ID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.lib[id]; !ok {
		return ErrNotSaved
	}
	next, err := folders.SetGeneFolders(s.folders, id, ids)
	if err != nil {
		return err
	}
	return s.applyFolders(next)
}

// GeneFolders lists the folders a gene is in.
func (s *Service) GeneFolders(id genekey.GeneID) []folders.ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := folders.FoldersOfGene(s.folders, id)
	if out == nil {
		return []folders.ID{}
	}
	return out
}

// FolderOptions lists every folder with its full path, in tree order.
func (s *Service) FolderOptions() []FolderOption {
	s.mu.Lock()
	defer s.mu.Unlock()
	return options(folders.FlatList(s.folders, nil))
}

// options converts a flat folder list for the UI.
func options(flat []folders.Flat) []FolderOption {
	out := make([]FolderOption, 0, len(flat))
	for _, f := range flat {
		out = append(out, FolderOption{ID: f.Folder.ID, Label: f.Label, Depth: f.Depth})
	}
	return out
}

// MoveOptions is MoveTargets in the UI's shape.
func (s *Service) MoveOptions(id folders.ID) ([]FolderOption, bool) {
	targets, top := s.MoveTargets(id)
	return options(targets), top
}

// PreviewDelete says what deleting a folder with its contents would remove.
func (s *Service) PreviewDelete(id folders.ID) (DeletePreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, genes, err := folders.DeleteFolder(s.folders, id, true)
	if err != nil {
		return DeletePreview{}, err
	}
	p := DeletePreview{Subfolders: len(folders.Descendants(s.folders, id)), Genes: []string{}}
	for _, g := range genes {
		if e, ok := s.lib[g]; ok {
			p.Genes = append(p.Genes, e.Symbol)
		}
	}
	return p, nil
}

// DeleteAll deletes every saved gene and its files. Folders are kept (they are just labels).
func (s *Service) DeleteAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range library.IDs(s.lib) {
		if err := s.deleteGeneLocked(id); err != nil {
			return err
		}
	}
	return nil
}
