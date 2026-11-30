package folders

import (
	"encoding/json"
	"fmt"
	"strconv"
	"testing"

	"github.com/reeper316099/GeneExplorer/goport/internal/genekey"
)

// g5Workload is the same workload as tools/go-port-bench/g5-folders.mjs: 150 folders, 1,000 genes in
// two folders each, 300 folder moves, 300 dashboard reads, a picker list, and 20 sanitize passes.
func g5Workload() int {
	n := 0
	newID := func() ID { n++; return ID(fmt.Sprintf("f%012x", n)) }
	s := Empty()
	ids := make([]ID, 0, 150)
	for i := range 150 {
		parent := Root
		if i >= 10 {
			parent = ids[i%10]
		}
		next, id, err := CreateFolder(s, "F"+strconv.Itoa(i), parent, newID)
		if err != nil {
			panic(err)
		}
		s = next
		ids = append(ids, id)
	}
	genes := make([]genekey.GeneID, 0, 1000)
	for i := range 1000 {
		g := genekey.GeneID(strconv.Itoa(i + 1))
		genes = append(genes, g)
		s, _ = SetGeneFolders(s, g, []ID{ids[i%150], ids[(i*13)%150]})
	}
	for k := range 300 {
		if next, err := MoveFolder(s, ids[10+k%140], ids[(k*3)%10]); err == nil {
			s = next
		}
	}
	sum := 0
	for k := range 300 {
		f := ids[k%150]
		sum += len(Children(s, f)) + len(GenesIn(s, f, genes)) + len(PathTo(s, f))
	}
	sum += len(FlatList(s, nil))
	raw, _ := json.Marshal(s)
	for range 20 {
		sum += len(Sanitize(raw).Folders)
	}
	return sum
}

// BenchmarkG5Folders runs the shared folder workload.
func BenchmarkG5Folders(b *testing.B) {
	for range b.N {
		g5Workload()
	}
}

// TestG5WorkloadMatchesJavaScript checks the benchmark does the same work as the JavaScript version
// (tools/go-port-bench/g5-folders.mjs prints the same checksum with VariantScope's folders.js).
func TestG5WorkloadMatchesJavaScript(t *testing.T) {
	if got := g5Workload(); got != 7930 {
		t.Fatalf("checksum %d, want 7930", got)
	}
}
