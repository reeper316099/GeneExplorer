package bridge

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAlignShapeProgressAndRefusals(t *testing.T) {
	b, d := newBridge(t, 200, "{}")
	seq := strings.Repeat("ACDEFGHIKLMNPQRSTVWY", 10)
	r := b.Align("job1", seq, seq[:180])
	if !r.OK || r.Alignment.Stats.Identities != 180 {
		t.Fatalf("%+v", r)
	}
	raw, _ := json.Marshal(r)
	for _, key := range []string{`"ok":true`, `"alignedA"`, `"pairs":[[`, `"identity":{"overAligned":1`, `"gapOpenings"`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("missing %s in %s", key, raw[:200])
		}
	}
	if len(d.progress) == 0 {
		t.Error("no progress reported")
	}
	if r := b.Align("job2", "", "MK"); r.OK || r.Reason != "empty_sequence" {
		t.Fatalf("%+v", r)
	}
	if r := b.Align("", "MK", "MK"); r.OK {
		t.Fatal("empty job ID accepted")
	}
	if r := b.Align("job3", strings.Repeat("M", maxSequence+1), "M"); r.OK {
		t.Fatal("oversized sequence accepted")
	}
}

func TestAlignCancel(t *testing.T) {
	b, _ := newBridge(t, 200, "{}")
	seq := strings.Repeat("ACDEFGHIKLMNPQRSTVWY", 100) // 2000 x 2000 would be refused; 2000 x 1900 is allowed
	var wg sync.WaitGroup
	var res AlignResult
	wg.Add(1)
	go func() {
		defer wg.Done()
		res = b.Align("slow", seq, seq[:1900])
	}()
	for {
		b.mu.Lock()
		_, running := b.jobs["slow"]
		b.mu.Unlock()
		if running {
			break
		}
		time.Sleep(time.Millisecond)
	}
	b.AlignCancel("slow")
	wg.Wait()
	if res.OK && res.Reason == "" {
		t.Skip("alignment finished before the cancel arrived")
	}
	if res.Reason != "cancelled" {
		t.Fatalf("%+v", res)
	}
	b.AlignCancel("unknown") // no-op
}
