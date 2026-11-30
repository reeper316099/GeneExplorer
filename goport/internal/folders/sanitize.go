package folders

import (
	"encoding/json"
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
)

// Sanitize turns bytes read from storage into a valid State. Stored data can be corrupted or edited
// by hand, so nothing is trusted: bad IDs, names and parents, loops, folders nested too deep, folders
// over the limit, and placements of unknown genes or folders are dropped. Unreadable input gives Empty.
// The result always satisfies Check, and Sanitize(json(Sanitize(x))) equals Sanitize(x).
func Sanitize(data []byte) State {
	out := Empty()
	var raw struct {
		Folders   map[string]json.RawMessage `json:"folders"`
		Placement map[string]json.RawMessage `json:"placement"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return out
	}
	candidates := map[ID]Folder{}
	for key, msg := range raw.Folders {
		var f struct {
			ID     *string `json:"id"`
			Name   *string `json:"name"`
			Parent *string `json:"parent"` // null and "" both mean the top level
		}
		if json.Unmarshal(msg, &f) != nil || f.ID == nil || f.Name == nil || *f.ID != key {
			continue
		}
		id, name, parent := ID(key), CleanName(*f.Name), Root
		if f.Parent != nil {
			parent = ID(*f.Parent)
		}
		if !ValidID(id) || name == "" || utf8.RuneCountInString(name) > MaxName {
			continue
		}
		if parent != Root && !ValidID(parent) {
			continue
		}
		candidates[id] = Folder{ID: id, Name: name, Parent: parent}
	}
	// Keep a folder only if following its parents reaches the top level within MaxDepth steps
	// (this drops loops, orphans and too-deep chains in one rule).
	reachesTop := func(id ID) bool {
		at, ok := candidates[id]
		for steps := 1; ok && steps <= MaxDepth; steps++ {
			if at.Parent == Root {
				return true
			}
			at, ok = candidates[at.Parent]
		}
		return false
	}
	// Shallow folders first, then by ID, so the MaxFolders cut never keeps a child without its parent.
	ids := make([]ID, 0, len(candidates))
	for id := range candidates {
		if reachesTop(id) {
			ids = append(ids, id)
		}
	}
	depth := func(id ID) int { return DepthOf(State{Folders: candidates}, id) }
	sort.Slice(ids, func(i, j int) bool {
		if di, dj := depth(ids[i]), depth(ids[j]); di != dj {
			return di < dj
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		if len(out.Folders) >= MaxFolders {
			break
		}
		f := candidates[id]
		if _, parentKept := out.Folders[f.Parent]; f.Parent != Root && !parentKept {
			continue
		}
		// Sibling names must be unique; a clash (possible only in edited files) keeps the first by ID.
		if NameError(out, f.Name, f.Parent, f.ID) != nil {
			continue
		}
		out.Folders[id] = f
	}
	for key, msg := range raw.Placement {
		gene := genekey.GeneID(key)
		var list []string
		if !gene.Valid() || json.Unmarshal(msg, &list) != nil {
			continue
		}
		var kept []ID
		for _, s := range list {
			if _, ok := out.Folders[ID(s)]; ok && !slices.Contains(kept, ID(s)) {
				kept = append(kept, ID(s))
			}
		}
		if len(kept) > 0 {
			out.Placement[gene] = kept
		}
	}
	return out
}

// Check reports the first broken rule in a state, or nil: valid IDs and names, parents that exist,
// no loops, depth within MaxDepth, unique sibling names, at most MaxFolders, placements that point at
// existing folders with no repeats. Used by tests and before saving.
func Check(s State) error {
	if len(s.Folders) > MaxFolders {
		return ErrTooMany
	}
	for key, f := range s.Folders {
		if key != f.ID || !ValidID(f.ID) {
			return ErrFolderGone
		}
		if NameError(s, f.Name, f.Parent, f.ID) != nil || CleanName(f.Name) != f.Name {
			return ErrNameTaken
		}
		if f.Parent != Root {
			if _, ok := s.Folders[f.Parent]; !ok {
				return ErrParentGone
			}
		}
		if d := DepthOf(s, f.ID); d > MaxDepth {
			return ErrTooDeep // DepthOf stops counting past MaxDepth+1, so a loop also lands here
		}
	}
	for gene, ids := range s.Placement {
		if !gene.Valid() || len(ids) == 0 {
			return ErrBadGene
		}
		for i, id := range ids {
			if _, ok := s.Folders[id]; !ok || slices.Contains(ids[:i], id) {
				return ErrFolderGone
			}
		}
	}
	return nil
}
