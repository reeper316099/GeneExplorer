package folders

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
)

// seqIDs returns an ID maker that hands out f000000000001, f000000000002, ... so tests are deterministic.
func seqIDs() func() ID {
	n := 0
	return func() ID { n++; return ID(fmt.Sprintf("f%012x", n)) }
}

// must returns a checker that fails the test on an error or a broken rule, else returns the state.
// Use it as must(t)(SomeOperation(...)).
func must(t *testing.T) func(State, error) State {
	return func(s State, err error) State {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cerr := Check(s); cerr != nil {
			t.Fatalf("state broke a rule: %v", cerr)
		}
		return s
	}
}

// create makes a folder or fails the test.
func create(t *testing.T, s State, name string, parent ID, ids func() ID) (State, ID) {
	t.Helper()
	next, id, err := CreateFolder(s, name, parent, ids)
	return must(t)(next, err), id
}

// chain builds n nested folders "L1/L2/..." and returns the state and their IDs, top first.
func chain(t *testing.T, n int, ids func() ID) (State, []ID) {
	t.Helper()
	s, parent := Empty(), Root
	var out []ID
	for i := 1; i <= n; i++ {
		var id ID
		s, id = create(t, s, fmt.Sprintf("L%d", i), parent, ids)
		out, parent = append(out, id), id
	}
	return s, out
}

// TestCleanNameAndNameError covers trimming, length (in characters, not bytes) and sibling clashes.
func TestCleanNameAndNameError(t *testing.T) {
	if got := CleanName("  Tumour \t  suppressors \n"); got != "Tumour suppressors" {
		t.Errorf("CleanName = %q", got)
	}
	s, a := create(t, Empty(), "Cancer", Root, seqIDs())
	cases := []struct {
		name   string
		parent ID
		want   error
	}{
		{"", Root, ErrEmptyName},
		{"   ", Root, ErrEmptyName},
		{strings.Repeat("x", MaxName+1), Root, ErrNameTooLong},
		{strings.Repeat("é", MaxName), Root, nil}, // 40 characters, 80 bytes
		{"cancer", Root, ErrNameTaken},            // case-insensitive
		{"  CANCER ", Root, ErrNameTaken},
		{"Cancer", a, nil}, // same name is fine in a different parent
	}
	for _, c := range cases {
		if got := NameError(s, c.name, c.parent, Root); !errors.Is(got, c.want) && got != c.want {
			t.Errorf("NameError(%q) = %v, want %v", c.name, got, c.want)
		}
	}
	if err := NameError(s, "cancer", Root, a); err != nil {
		t.Errorf("renaming a folder to its own name (other case) should be allowed: %v", err)
	}
}

// TestCreateFolder covers parents, names, the depth limit and the folder limit.
func TestCreateFolder(t *testing.T) {
	ids := seqIDs()
	s, top := create(t, Empty(), " Cancer  genes ", Root, ids)
	if s.Folders[top].Name != "Cancer genes" || s.Folders[top].Parent != Root {
		t.Fatalf("folder stored wrong: %+v", s.Folders[top])
	}
	if _, _, err := CreateFolder(s, "x", "f0000000000ff", ids); !errors.Is(err, ErrParentGone) {
		t.Errorf("missing parent: %v", err)
	}
	if _, _, err := CreateFolder(s, "cancer GENES", Root, ids); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate name: %v", err)
	}
	deep, levels := chain(t, MaxDepth, seqIDs())
	if _, _, err := CreateFolder(deep, "too deep", levels[MaxDepth-1], seqIDs()); !errors.Is(err, ErrTooDeep) {
		t.Errorf("depth %d: %v", MaxDepth+1, err)
	}
	if _, _, err := CreateFolder(deep, "fine", levels[MaxDepth-2], func() ID { return "f0000000000ff" }); err != nil {
		t.Errorf("depth %d should be allowed: %v", MaxDepth, err)
	}
	full, many := Empty(), seqIDs()
	for i := range MaxFolders {
		full, _ = create(t, full, fmt.Sprintf("F%d", i), Root, many)
	}
	if _, _, err := CreateFolder(full, "one more", Root, many); !errors.Is(err, ErrTooMany) {
		t.Errorf("folder limit: %v", err)
	}
	if _, _, err := CreateFolder(Empty(), "x", Root, func() ID { return "bad" }); err == nil {
		t.Error("an invalid generated ID was accepted")
	}
	if _, _, err := CreateFolder(s, "x", Root, func() ID { return top }); err == nil {
		t.Error("a duplicate generated ID was accepted")
	}
}

// TestRenameFolder renames, rejects clashes, and leaves the input untouched.
func TestRenameFolder(t *testing.T) {
	ids := seqIDs()
	s, a := create(t, Empty(), "A", Root, ids)
	s, _ = create(t, s, "B", Root, ids)
	before := clone(s)
	next := must(t)(RenameFolder(s, a, "  Alpha "))
	if next.Folders[a].Name != "Alpha" || !reflect.DeepEqual(s, before) {
		t.Errorf("rename wrong or input changed")
	}
	if _, err := RenameFolder(s, a, "b"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("clash: %v", err)
	}
	if _, err := RenameFolder(s, "f0000000000ff", "x"); !errors.Is(err, ErrFolderGone) {
		t.Errorf("missing: %v", err)
	}
}

// TestMoveFolder blocks loops, depth overflow and name clashes, and moves whole subtrees.
func TestMoveFolder(t *testing.T) {
	ids := seqIDs()
	s, l := chain(t, 3, ids) // L1 > L2 > L3
	s, other := create(t, s, "Other", Root, ids)
	if _, err := MoveFolder(s, l[0], l[2]); !errors.Is(err, ErrIntoItself) {
		t.Errorf("into own grandchild: %v", err)
	}
	if _, err := MoveFolder(s, l[0], l[0]); !errors.Is(err, ErrIntoItself) {
		t.Errorf("into itself: %v", err)
	}
	if _, err := MoveFolder(s, l[1], l[0]); !errors.Is(err, ErrAlreadyThere) {
		t.Errorf("same parent: %v", err)
	}
	if _, err := MoveFolder(s, l[1], "f0000000000ff"); !errors.Is(err, ErrDestGone) {
		t.Errorf("missing destination: %v", err)
	}
	moved := must(t)(MoveFolder(s, l[1], other)) // L2 (with L3 inside) goes under Other
	if moved.Folders[l[1]].Parent != other || moved.Folders[l[2]].Parent != l[1] || DepthOf(moved, l[2]) != 3 {
		t.Errorf("subtree not moved intact")
	}
	back := must(t)(MoveFolder(moved, l[1], Root))
	if back.Folders[l[1]].Parent != Root {
		t.Errorf("move to top level failed")
	}
	// Depth: a 3-level subtree cannot go under a folder at depth 4 (4 + 3 > 6) but can under depth 3.
	d, deep := chain(t, 4, seqIDs())
	d, sub := create(t, d, "S1", Root, func() ID { return "f0000000000a1" })
	d, sub2 := create(t, d, "S2", sub, func() ID { return "f0000000000a2" })
	d, _ = create(t, d, "S3", sub2, func() ID { return "f0000000000a3" })
	if _, err := MoveFolder(d, sub, deep[3]); !errors.Is(err, ErrTooDeep) {
		t.Errorf("too deep: %v", err)
	}
	must(t)(MoveFolder(d, sub, deep[2]))
	// Name clash at the destination.
	c, x := create(t, Empty(), "Same", Root, seqIDs())
	c, y := create(t, c, "Box", Root, func() ID { return "f0000000000b1" })
	c, _ = create(t, c, "same", y, func() ID { return "f0000000000b2" })
	if _, err := MoveFolder(c, x, y); !errors.Is(err, ErrNameTaken) {
		t.Errorf("clash: %v", err)
	}
}

// TestDeleteFolderKeepsGenesByDefault promotes subfolders and never drops a gene.
func TestDeleteFolderKeepsGenesByDefault(t *testing.T) {
	ids := seqIDs()
	s, parent := create(t, Empty(), "Parent", Root, ids)
	s, child := create(t, s, "Kids", parent, ids)
	s, _ = create(t, s, "Kids", Root, ids) // clashes with the child once it moves up
	s, keep := create(t, s, "Keep", Root, ids)
	s = must(t)(MoveGene(s, "7157", Root, parent))
	s = must(t)(MoveGene(s, "22059", Root, child))
	s = must(t)(MoveGene(s, "945006", Root, parent))
	s = must(t)(MoveGene(s, "945006", Root, keep)) // in two folders
	next, toDelete, err := DeleteFolder(s, parent, false)
	next = must(t)(next, err)
	if len(toDelete) != 0 {
		t.Errorf("default delete wants to delete genes: %v", toDelete)
	}
	if _, ok := next.Folders[parent]; ok {
		t.Error("folder still there")
	}
	if got := next.Folders[child]; got.Parent != Root || got.Name != "Kids (2)" {
		t.Errorf("child not promoted and renamed: %+v", got)
	}
	if len(next.Placement["7157"]) != 0 || !slices.Equal(next.Placement["945006"], []ID{keep}) {
		t.Errorf("placements wrong: %v", next.Placement)
	}
	if !slices.Equal(GenesIn(next, Root, []genekey.GeneID{"7157", "22059", "945006"}), []genekey.GeneID{"7157"}) {
		t.Errorf("7157 should now be at the top level")
	}
	// A child may take its deleted parent's name.
	s2, p := create(t, Empty(), "Same", Root, seqIDs())
	s2, k := create(t, s2, "Same", p, func() ID { return "f0000000000c1" })
	n2, _, err := DeleteFolder(s2, p, false)
	if must(t)(n2, err).Folders[k].Name != "Same" {
		t.Errorf("child renamed for no reason: %q", n2.Folders[k].Name)
	}
}

// TestDeleteFolderWithContents lists only genes that were in no surviving folder.
func TestDeleteFolderWithContents(t *testing.T) {
	ids := seqIDs()
	s, parent := create(t, Empty(), "Parent", Root, ids)
	s, child := create(t, s, "Child", parent, ids)
	s, keep := create(t, s, "Keep", Root, ids)
	s = must(t)(MoveGene(s, "7157", Root, child))
	s = must(t)(MoveGene(s, "22059", Root, parent))
	s = must(t)(MoveGene(s, "945006", Root, child))
	s = must(t)(MoveGene(s, "945006", Root, keep))
	s = must(t)(MoveGene(s, "830878", Root, keep))
	next, toDelete, err := DeleteFolder(s, parent, true)
	next = must(t)(next, err)
	if !slices.Equal(toDelete, []genekey.GeneID{"22059", "7157"}) {
		t.Errorf("toDelete = %v", toDelete)
	}
	if len(next.Folders) != 1 || !slices.Equal(next.Placement["945006"], []ID{keep}) {
		t.Errorf("state wrong: %+v", next)
	}
	if _, _, err := DeleteFolder(s, "f0000000000ff", true); !errors.Is(err, ErrFolderGone) {
		t.Errorf("missing folder: %v", err)
	}
}

// TestMoveGene covers from/to combinations, several folders, and bad input.
func TestMoveGene(t *testing.T) {
	ids := seqIDs()
	s, a := create(t, Empty(), "A", Root, ids)
	s, b := create(t, s, "B", Root, ids)
	s = must(t)(MoveGene(s, "7157", Root, a))
	s = must(t)(MoveGene(s, "7157", Root, b)) // copy-style: now in A and B
	if !slices.Equal(FoldersOfGene(s, "7157"), []ID{a, b}) {
		t.Fatalf("folders = %v", FoldersOfGene(s, "7157"))
	}
	s = must(t)(MoveGene(s, "7157", a, b)) // out of A; already in B, so no duplicate
	if !slices.Equal(s.Placement["7157"], []ID{b}) {
		t.Errorf("after move: %v", s.Placement["7157"])
	}
	s = must(t)(MoveGene(s, "7157", b, Root)) // back to the top
	if _, ok := s.Placement["7157"]; ok {
		t.Errorf("gene should have no placement")
	}
	if _, err := MoveGene(s, "7157", Root, "f0000000000ff"); !errors.Is(err, ErrFolderGone) {
		t.Errorf("missing folder: %v", err)
	}
	if _, err := MoveGene(s, "../x", Root, a); !errors.Is(err, ErrBadGene) {
		t.Errorf("bad gene ID: %v", err)
	}
	s2, err := SetGeneFolders(s, "7157", []ID{a, a, "f0000000000ff", b})
	if must(t)(s2, err); !slices.Equal(s2.Placement["7157"], []ID{a, b}) {
		t.Errorf("SetGeneFolders = %v", s2.Placement["7157"])
	}
	if _, ok := RemoveGene(s2, "7157").Placement["7157"]; ok {
		t.Error("RemoveGene kept the gene")
	}
	pruned, changed := PruneGenes(s2, []genekey.GeneID{"22059"})
	if !changed || len(pruned.Placement) != 0 {
		t.Errorf("PruneGenes: %v %v", changed, pruned.Placement)
	}
	if _, changed := PruneGenes(s2, []genekey.GeneID{"7157"}); changed {
		t.Error("PruneGenes changed a saved gene")
	}
}

// TestNavigationHelpers covers Children order, PathTo, FlatList and its skip rule.
func TestNavigationHelpers(t *testing.T) {
	ids := seqIDs()
	s, z := create(t, Empty(), "zebrafish", Root, ids)
	s, a := create(t, s, "Animals", Root, ids)
	s, m := create(t, s, "Mammals", a, ids)
	s, _ = create(t, s, "Mice", m, ids)
	names := func(fs []Folder) []string {
		var out []string
		for _, f := range fs {
			out = append(out, f.Name)
		}
		return out
	}
	if got := names(Children(s, Root)); !slices.Equal(got, []string{"Animals", "zebrafish"}) {
		t.Errorf("Children = %v", got)
	}
	if got := names(PathTo(s, m)); !slices.Equal(got, []string{"Animals", "Mammals"}) {
		t.Errorf("PathTo = %v", got)
	}
	if len(PathTo(s, Root)) != 0 {
		t.Error("PathTo(Root) should be empty")
	}
	var labels []string
	for _, f := range FlatList(s, nil) {
		labels = append(labels, fmt.Sprintf("%d:%s", f.Depth, f.Label))
	}
	want := []string{"1:Animals", "2:Animals / Mammals", "3:Animals / Mammals / Mice", "1:zebrafish"}
	if !slices.Equal(labels, want) {
		t.Errorf("FlatList = %v", labels)
	}
	if got := FlatList(s, map[ID]bool{m: true}); len(got) != 2 || got[1].Folder.ID != z {
		t.Errorf("skip should hide Mammals and Mice: %v", got)
	}
}

// TestRandomOperationsKeepEveryRule applies thousands of random operations and checks, after each
// one, that the result obeys every rule and that the input state was never edited.
func TestRandomOperationsKeepEveryRule(t *testing.T) {
	genes := []genekey.GeneID{"7157", "22059", "945006", "830878", "844754", "43852"}
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(seed, 99))
		s, ids := Empty(), seqIDs()
		pick := func() ID {
			if len(s.Folders) == 0 || r.IntN(5) == 0 {
				return Root
			}
			keys := make([]ID, 0, len(s.Folders))
			for k := range s.Folders {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			return keys[r.IntN(len(keys))]
		}
		for step := range 300 {
			before := clone(s)
			var next State
			var err error
			switch r.IntN(7) {
			case 0, 1:
				next, _, err = CreateFolder(s, fmt.Sprintf("n%d", r.IntN(6)), pick(), ids)
			case 2:
				next, err = MoveFolder(s, pick(), pick())
			case 3:
				next, err = RenameFolder(s, pick(), fmt.Sprintf("n%d", r.IntN(6)))
			case 4:
				var toDelete []genekey.GeneID
				target := pick()
				withContents := r.IntN(2) == 0
				next, toDelete, err = DeleteFolder(s, target, withContents)
				for _, g := range toDelete {
					for _, id := range FoldersOfGene(next, g) {
						t.Fatalf("seed %d step %d: gene %s to delete is still in %s", seed, step, g, id)
					}
				}
			default:
				next, err = MoveGene(s, genes[r.IntN(len(genes))], pick(), pick())
			}
			if !reflect.DeepEqual(s, before) {
				t.Fatalf("seed %d step %d: input state was edited", seed, step)
			}
			if err != nil {
				continue
			}
			if cerr := Check(next); cerr != nil {
				t.Fatalf("seed %d step %d: %v\n%+v", seed, step, cerr, next)
			}
			s = next
		}
	}
}

// TestDefaultDeleteNeverLosesGenes: deleting folders one by one (default mode) keeps every gene saved.
func TestDefaultDeleteNeverLosesGenes(t *testing.T) {
	ids := seqIDs()
	s, l := chain(t, 5, ids)
	genes := []genekey.GeneID{"1", "2", "3", "4", "5"}
	for i, g := range genes {
		s = must(t)(MoveGene(s, g, Root, l[i]))
	}
	for len(s.Folders) > 0 {
		var id ID
		for k := range s.Folders {
			id = k
			break
		}
		next, toDelete, err := DeleteFolder(s, id, false)
		s = must(t)(next, err)
		if len(toDelete) != 0 {
			t.Fatalf("default delete asked to delete %v", toDelete)
		}
	}
	if got := GenesIn(s, Root, genes); !slices.Equal(got, genes) {
		t.Errorf("genes at top level = %v", got)
	}
}

// TestSanitizeDropsBadData feeds hand-made corrupt states through Sanitize.
func TestSanitizeDropsBadData(t *testing.T) {
	in := `{
	  "folders": {
	    "f000000000001": {"id": "f000000000001", "name": "  Good  ", "parent": null},
	    "f000000000002": {"id": "f000000000002", "name": "Child", "parent": "f000000000001"},
	    "f000000000003": {"id": "f000000000099", "name": "Wrong id", "parent": null},
	    "nothex0000004": {"id": "nothex0000004", "name": "Bad id", "parent": null},
	    "f000000000005": {"id": "f000000000005", "name": "", "parent": null},
	    "f000000000006": {"id": "f000000000006", "name": "Orphan", "parent": "f0000000000ff"},
	    "f00000000000a": {"id": "f00000000000a", "name": "LoopA", "parent": "f00000000000b"},
	    "f00000000000b": {"id": "f00000000000b", "name": "LoopB", "parent": "f00000000000a"},
	    "f000000000007": {"id": "f000000000007", "name": 12, "parent": null},
	    "f000000000008": "not an object",
	    "f000000000009": {"id": "f000000000009", "name": "good", "parent": ""}
	  },
	  "placement": {
	    "7157": ["f000000000001", "f000000000001", "f0000000000ff"],
	    "22059": ["f00000000000a"],
	    "../etc": ["f000000000001"],
	    "945006": "nope",
	    "830878": [7, "f000000000002"]
	  }
	}`
	s := Sanitize([]byte(in))
	if err := Check(s); err != nil {
		t.Fatalf("sanitized state breaks a rule: %v", err)
	}
	var got []string
	for id := range s.Folders {
		got = append(got, string(id))
	}
	slices.Sort(got)
	// "good" clashes with "Good" (case-insensitive); the lower ID wins.
	if want := []string{"f000000000001", "f000000000002"}; !slices.Equal(got, want) {
		t.Errorf("kept folders %v, want %v", got, want)
	}
	if s.Folders["f000000000001"].Name != "Good" {
		t.Errorf("name not cleaned")
	}
	if !slices.Equal(s.Placement["7157"], []ID{"f000000000001"}) || len(s.Placement) != 1 {
		t.Errorf("placement = %v", s.Placement)
	}
	for _, junk := range []string{"", "null", "[]", "{", `{"folders": 5}`, `"x"`, `{"folders": null, "placement": null}`} {
		if got := Sanitize([]byte(junk)); len(got.Folders) != 0 || len(got.Placement) != 0 || got.Folders == nil {
			t.Errorf("Sanitize(%q) = %+v", junk, got)
		}
	}
}

// TestSanitizeDepthAndLimit drops folders nested deeper than MaxDepth and keeps at most MaxFolders.
func TestSanitizeDepthAndLimit(t *testing.T) {
	folders := map[string]map[string]any{}
	parent := any(nil)
	for i := 1; i <= MaxDepth+2; i++ {
		id := fmt.Sprintf("f%012x", i)
		folders[id] = map[string]any{"id": id, "name": "L", "parent": parent}
		parent = id
	}
	for i := 0; i < MaxFolders+20; i++ {
		id := fmt.Sprintf("f%012x", 0x1000+i)
		folders[id] = map[string]any{"id": id, "name": fmt.Sprintf("T%d", i), "parent": nil}
	}
	data, _ := json.Marshal(map[string]any{"folders": folders})
	s := Sanitize(data)
	if err := Check(s); err != nil {
		t.Fatal(err)
	}
	if len(s.Folders) != MaxFolders {
		t.Errorf("kept %d folders, want %d", len(s.Folders), MaxFolders)
	}
	if _, ok := s.Folders[ID(fmt.Sprintf("f%012x", MaxDepth+1))]; ok {
		t.Error("a folder deeper than MaxDepth was kept")
	}
}

// TestSanitizeRoundTrip: saving a valid state and loading it back gives the same state.
func TestSanitizeRoundTrip(t *testing.T) {
	ids := seqIDs()
	s, a := create(t, Empty(), "A", Root, ids)
	s, b := create(t, s, "B", a, ids)
	s = must(t)(MoveGene(s, "7157", Root, b))
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if got := Sanitize(data); !reflect.DeepEqual(got, s) {
		t.Errorf("round trip changed the state:\n got %+v\nwant %+v", got, s)
	}
}

// FuzzSanitize: whatever bytes come from storage, the result obeys every rule and is stable.
func FuzzSanitize(f *testing.F) {
	f.Add([]byte(`{"folders":{"f000000000001":{"id":"f000000000001","name":"A","parent":null}},"placement":{"7157":["f000000000001"]}}`))
	f.Add([]byte(`{"folders":{"f00000000000a":{"id":"f00000000000a","name":"x","parent":"f00000000000b"},"f00000000000b":{"id":"f00000000000b","name":"y","parent":"f00000000000a"}}}`))
	f.Add([]byte(`null`))
	f.Fuzz(func(t *testing.T, data []byte) {
		s := Sanitize(data)
		if err := Check(s); err != nil {
			t.Fatalf("Sanitize output breaks a rule: %v", err)
		}
		again, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(Sanitize(again), s) {
			t.Fatal("Sanitize is not stable on its own output")
		}
	})
}
