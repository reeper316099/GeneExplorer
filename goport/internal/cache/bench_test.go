package cache

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"
)

// BenchmarkG1CachePut writes ~10 KB entries (same workload as tools/go-port-bench/g1.ts).
func BenchmarkG1CachePut(b *testing.B) {
	c, err := Open(Options{Dir: b.TempDir(), MaxBytes: 1e12, MaxEntryBytes: 1e8})
	if err != nil {
		b.Fatal(err)
	}
	body := g1Body()
	b.ResetTimer()
	for i := range b.N {
		u := "https://x/" + strconv.Itoa(i)
		if _, err := c.Put(Key("GET", u, ""), u, body, time.Hour); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkG1CacheGet reads entries back with the integrity check.
func BenchmarkG1CacheGet(b *testing.B) {
	c, err := Open(Options{Dir: b.TempDir(), MaxBytes: 1e12, MaxEntryBytes: 1e8})
	if err != nil {
		b.Fatal(err)
	}
	body := g1Body()
	const n = 2000
	keys := make([]string, n)
	for i := range n {
		u := "https://x/" + strconv.Itoa(i)
		keys[i] = Key("GET", u, "")
		_, _ = c.Put(keys[i], u, body, time.Hour)
	}
	b.ResetTimer()
	for i := range b.N {
		if c.Get(keys[i%n]) == nil {
			b.Fatal("miss")
		}
	}
}

// g1Body is the ~10 KB JSON body used by the G1 benchmarks.
func g1Body() string {
	raw, _ := json.Marshal(map[string]string{"data": strings.Repeat("x", 10_000)})
	return string(raw)
}
