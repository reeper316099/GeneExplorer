package netclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// BenchmarkG1Request times the client's own overhead per request, answered in memory (same workload
// as tools/go-port-bench/g1.ts).
func BenchmarkG1Request(b *testing.B) {
	items := make([]map[string]any, 20)
	for i := range items {
		items[i] = map[string]any{"id": i, "name": "gene" + strconv.Itoa(i)}
	}
	raw, _ := json.Marshal(map[string]any{"items": items})
	payload := string(raw)
	c := New(Options{
		Doer: doerFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(payload)), ContentLength: -1}, nil
		}),
		UserAgent: "GeneExplorer/bench",
		Hosts:     map[string]HostPolicy{"a.example": {RatePerSec: 1e9, Burst: 1e9, MaxJSONBytes: 1e8, MaxFileBytes: 1e8, TTL: time.Hour, MaxConcurrent: 64}},
	})
	b.ResetTimer()
	for i := range b.N {
		if _, err := c.Request(context.Background(), "r", Request{URL: "https://a.example/q?i=" + strconv.Itoa(i), Kind: JSON}); err != nil {
			b.Fatal(err)
		}
	}
}
