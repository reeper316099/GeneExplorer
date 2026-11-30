// Package folders is the nested-folder model for the saved-genes dashboard. A folder is only a label:
// it never moves or copies gene data, so deleting a folder cannot lose a gene unless the caller asks
// for its contents to go too. A gene with no placement sits at the top level, and a gene may be in
// several folders at once. Every function is pure: it returns a new State and never edits its input.
package folders

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
)

const (
	MaxDepth   = 6   // how many folders deep you can nest (top level = depth 1)
	MaxName    = 40  // longest folder name, in characters
	MaxFolders = 200 // most folders in total
)

// ID identifies a folder, such as "f3a9c0d41b7e". Root ("") means the top level.
type ID string

// Root is the top level (no folder).
const Root ID = ""

var idPattern = regexp.MustCompile(`^f[0-9a-f]{12}$`)

// Folder is one label. Parent is Root for a top-level folder.
type Folder struct {
	ID     ID     `json:"id"`
	Name   string `json:"name"`
	Parent ID     `json:"parent"`
}

// State is every folder plus which folders each saved gene is in.
type State struct {
	Folders   map[ID]Folder           `json:"folders"`
	Placement map[genekey.GeneID][]ID `json:"placement"`
}

// Errors a caller can show to the person as they are (and test for with errors.Is).
var (
	ErrFolderGone   = errors.New("That folder is gone.")
	ErrParentGone   = errors.New("That parent folder is gone.")
	ErrDestGone     = errors.New("That destination is gone.")
	ErrEmptyName    = errors.New("Type a name for the folder.")
	ErrNameTooLong  = fmt.Errorf("Use %d characters or fewer.", MaxName)
	ErrNameTaken    = errors.New("A folder with that name already exists here.")
	ErrTooMany      = fmt.Errorf("You can have at most %d folders.", MaxFolders)
	ErrTooDeep      = fmt.Errorf("Folders can only be nested %d levels deep.", MaxDepth)
	ErrIntoItself   = errors.New("A folder cannot go inside itself.")
	ErrAlreadyThere = errors.New("It is already there.")
	ErrBadGene      = errors.New("That is not a valid NCBI Gene ID.")
)

// Empty returns a state with no folders (every gene at the top level).
func Empty() State {
	return State{Folders: map[ID]Folder{}, Placement: map[genekey.GeneID][]ID{}}
}

// NewID makes a random folder ID such as "f3a9c0d41b7e".
func NewID() ID {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err)) // the OS random source is broken; nothing sensible to do
	}
	return ID("f" + hex.EncodeToString(b[:]))
}

// ValidID reports whether text has the shape of a folder ID.
func ValidID(id ID) bool { return idPattern.MatchString(string(id)) }

// clone deep-copies a state so a change never edits the one passed in.
func clone(s State) State {
	out := Empty()
	for k, f := range s.Folders {
		out.Folders[k] = f
	}
	for g, ids := range s.Placement {
		out.Placement[g] = slices.Clone(ids)
	}
	return out
}

// CleanName tidies a typed folder name: collapses runs of whitespace and trims the ends.
func CleanName(name string) string { return strings.Join(strings.Fields(name), " ") }

// NameError says why a name cannot be used beside the folders in parent (empty, too long, or taken),
// or nil. ignore is a folder to leave out of the clash check (the folder being renamed or moved).
func NameError(s State, name string, parent ID, ignore ID) error {
	clean := CleanName(name)
	if clean == "" {
		return ErrEmptyName
	}
	if utf8.RuneCountInString(clean) > MaxName {
		return ErrNameTooLong
	}
	for _, f := range s.Folders {
		if f.ID != ignore && f.Parent == parent && strings.EqualFold(f.Name, clean) {
			return ErrNameTaken
		}
	}
	return nil
}

// DepthOf counts the folder plus its ancestors (a top-level folder is 1, Root is 0).
func DepthOf(s State, id ID) int {
	depth := 0
	for at, ok := s.Folders[id]; ok && depth <= MaxDepth+1; at, ok = s.Folders[at.Parent] {
		depth++
	}
	return depth
}

// Descendants returns every folder inside id (children, grandchildren, ...), not id itself.
func Descendants(s State, id ID) map[ID]bool {
	found := map[ID]bool{}
	queue := []ID{id}
	for len(queue) > 0 {
		at := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, f := range s.Folders {
			if f.Parent == at && !found[f.ID] {
				found[f.ID] = true
				queue = append(queue, f.ID)
			}
		}
	}
	return found
}

// heightOf is how many levels a folder and everything inside it span (no subfolders = 1).
func heightOf(s State, id ID) int {
	best := 0
	for _, c := range Children(s, id) {
		best = max(best, heightOf(s, c.ID))
	}
	return 1 + best
}

// Children returns the folders directly inside parent (Root = top level), A to Z.
func Children(s State, parent ID) []Folder {
	var out []Folder
	for _, f := range s.Folders {
		if f.Parent == parent {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// PathTo returns the folders from the top level down to id, for breadcrumbs (empty for Root).
func PathTo(s State, id ID) []Folder {
	var path []Folder
	for at, ok := s.Folders[id]; ok && len(path) <= MaxDepth; at, ok = s.Folders[at.Parent] {
		path = append([]Folder{at}, path...)
	}
	return path
}

// Flat is one row of a folder picker.
type Flat struct {
	Folder Folder
	Depth  int
	Label  string // full path, such as "Cancer / Tumour suppressors"
}

// FlatList lists every folder depth-first for a "Move to…" picker; folders in skip (and everything
// inside them) are left out, so a folder is never offered as a destination inside itself.
func FlatList(s State, skip map[ID]bool) []Flat {
	var out []Flat
	var walk func(parent ID, depth int)
	walk = func(parent ID, depth int) {
		for _, f := range Children(s, parent) {
			if skip[f.ID] {
				continue
			}
			names := make([]string, 0, depth)
			for _, p := range PathTo(s, f.ID) {
				names = append(names, p.Name)
			}
			out = append(out, Flat{Folder: f, Depth: depth, Label: strings.Join(names, " / ")})
			walk(f.ID, depth+1)
		}
	}
	walk(Root, 1)
	return out
}

// GenesIn returns the saved genes shown inside folder (Root = genes in no folder), keeping input order.
func GenesIn(s State, folder ID, genes []genekey.GeneID) []genekey.GeneID {
	var out []genekey.GeneID
	for _, g := range genes {
		placed := s.Placement[g]
		if (folder == Root && len(placed) == 0) || (folder != Root && slices.Contains(placed, folder)) {
			out = append(out, g)
		}
	}
	return out
}

// FoldersOfGene returns the folders a gene is placed in.
func FoldersOfGene(s State, gene genekey.GeneID) []ID {
	var out []ID
	for _, id := range s.Placement[gene] {
		if _, ok := s.Folders[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// CreateFolder makes a folder inside parent (Root = top level) and returns the new state and its ID.
// newID is injectable so tests are deterministic; pass NewID in the app.
func CreateFolder(s State, name string, parent ID, newID func() ID) (State, ID, error) {
	if parent != Root {
		if _, ok := s.Folders[parent]; !ok {
			return s, "", ErrParentGone
		}
	}
	if err := NameError(s, name, parent, Root); err != nil {
		return s, "", err
	}
	if len(s.Folders) >= MaxFolders {
		return s, "", ErrTooMany
	}
	if parent != Root && DepthOf(s, parent) >= MaxDepth {
		return s, "", ErrTooDeep
	}
	id := newID()
	if _, taken := s.Folders[id]; taken || !ValidID(id) {
		return s, "", fmt.Errorf("could not make a new folder ID (%q); try again", string(id))
	}
	next := clone(s)
	next.Folders[id] = Folder{ID: id, Name: CleanName(name), Parent: parent}
	return next, id, nil
}

// RenameFolder renames a folder; the new name must be free beside it.
func RenameFolder(s State, id ID, name string) (State, error) {
	f, ok := s.Folders[id]
	if !ok {
		return s, ErrFolderGone
	}
	if err := NameError(s, name, f.Parent, id); err != nil {
		return s, err
	}
	next := clone(s)
	f.Name = CleanName(name)
	next.Folders[id] = f
	return next, nil
}

// MoveFolderError says why folder id cannot move under to (Root = top level), or nil.
func MoveFolderError(s State, id ID, to ID) error {
	f, ok := s.Folders[id]
	if !ok {
		return ErrFolderGone
	}
	if to != Root {
		if _, ok := s.Folders[to]; !ok {
			return ErrDestGone
		}
	}
	if to == f.Parent {
		return ErrAlreadyThere
	}
	if to == id || (to != Root && Descendants(s, id)[to]) {
		return ErrIntoItself
	}
	if DepthOf(s, to)+heightOf(s, id) > MaxDepth {
		return ErrTooDeep
	}
	return NameError(s, f.Name, to, id)
}

// MoveFolder moves a folder, with everything inside it, under another folder or to the top level.
func MoveFolder(s State, id ID, to ID) (State, error) {
	if err := MoveFolderError(s, id, to); err != nil {
		return s, err
	}
	next := clone(s)
	f := next.Folders[id]
	f.Parent = to
	next.Folders[id] = f
	return next, nil
}

// freeName finds a name free beside parent's folders by adding " (2)", " (3)", ...
func freeName(s State, name string, parent ID, ignore ID) string {
	if NameError(s, name, parent, ignore) == nil {
		return name
	}
	runes := []rune(name)
	for n := 2; ; n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		keep := min(len(runes), MaxName-utf8.RuneCountInString(suffix))
		candidate := CleanName(string(runes[:keep])) + suffix
		if NameError(s, candidate, parent, ignore) == nil {
			return candidate
		}
	}
}

// DeleteFolder deletes a folder. By default only the folder goes: its subfolders move up one level
// (renamed "Name (2)" if that clashes) and its genes simply leave it, so no gene is lost. With
// withContents its subfolders go too, and the returned list names the genes that were in no folder
// outside the deleted ones; the caller deletes their saved data. The list is sorted.
func DeleteFolder(s State, id ID, withContents bool) (State, []genekey.GeneID, error) {
	f, ok := s.Folders[id]
	if !ok {
		return s, nil, ErrFolderGone
	}
	next := clone(s)
	gone := map[ID]bool{id: true}
	if withContents {
		for d := range Descendants(s, id) {
			gone[d] = true
		}
	}
	for g := range gone {
		delete(next.Folders, g) // first, so a child may take the deleted folder's own name
	}
	if !withContents {
		for _, child := range Children(s, id) {
			moved := child
			moved.Parent = f.Parent
			delete(next.Folders, child.ID) // so the child's old name never clashes with itself
			moved.Name = freeName(next, child.Name, f.Parent, child.ID)
			next.Folders[child.ID] = moved
		}
	}
	var toDelete []genekey.GeneID
	for gene, ids := range next.Placement {
		rest := slices.DeleteFunc(slices.Clone(ids), func(i ID) bool { return gone[i] })
		if len(rest) == len(ids) {
			continue
		}
		if len(rest) > 0 {
			next.Placement[gene] = rest
			continue
		}
		delete(next.Placement, gene)
		if withContents {
			toDelete = append(toDelete, gene)
		}
	}
	slices.Sort(toDelete)
	return next, toDelete, nil
}

// SetGeneFolders sets exactly which folders a gene is in (none = top level). Unknown folders are ignored.
func SetGeneFolders(s State, gene genekey.GeneID, ids []ID) (State, error) {
	if !gene.Valid() {
		return s, ErrBadGene
	}
	next := clone(s)
	var kept []ID
	for _, id := range ids {
		if _, ok := next.Folders[id]; ok && !slices.Contains(kept, id) {
			kept = append(kept, id)
		}
	}
	if len(kept) > 0 {
		next.Placement[gene] = kept
	} else {
		delete(next.Placement, gene)
	}
	return next, nil
}

// MoveGene takes a gene out of from (Root = it was at the top level) and puts it in to (Root = just
// take it out). Folders the gene was in besides from keep it. Drag-and-drop and "Move to…" both call this.
func MoveGene(s State, gene genekey.GeneID, from ID, to ID) (State, error) {
	if to != Root {
		if _, ok := s.Folders[to]; !ok {
			return s, ErrFolderGone
		}
	}
	ids := slices.DeleteFunc(slices.Clone(s.Placement[gene]), func(i ID) bool { return i == from })
	if to != Root && !slices.Contains(ids, to) {
		ids = append(ids, to)
	}
	return SetGeneFolders(s, gene, ids)
}

// RemoveGene forgets a gene's folders (used when the gene itself is deleted).
func RemoveGene(s State, gene genekey.GeneID) State {
	next := clone(s)
	delete(next.Placement, gene)
	return next
}

// PruneGenes drops placements of genes that are no longer saved, and reports whether anything changed.
func PruneGenes(s State, saved []genekey.GeneID) (State, bool) {
	next := clone(s)
	changed := false
	for gene := range next.Placement {
		if !slices.Contains(saved, gene) {
			delete(next.Placement, gene)
			changed = true
		}
	}
	return next, changed
}
