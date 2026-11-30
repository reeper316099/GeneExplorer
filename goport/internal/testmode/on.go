//go:build testmode

package testmode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/reeper316099/GeneExplorer/goport/internal/netclient"
)

// Built reports whether fixture mode was compiled in (true in this build).
const Built = true

// Read reads the test settings from the environment (getenv is os.Getenv in the app).
func Read(getenv func(string) string) Settings {
	s := Settings{
		Enabled:     getenv("GENEEXPLORER_TEST_MODE") == "1",
		FixturesDir: getenv("GENEEXPLORER_FIXTURES"),
		Background:  getenv("GENEEXPLORER_BACKGROUND") == "1",
		SaveDir:     getenv("GENEEXPLORER_TEST_SAVE_DIR"),
		DataDir:     getenv("GENEEXPLORER_DATA_DIR"),
	}
	if !s.Enabled {
		return Settings{}
	}
	if s.FixturesDir == "" {
		s.FixturesDir = filepath.Join("..", "tests", "fixtures", "api")
	}
	s.RateLimit = parseRateLimit(getenv("GENEEXPLORER_TEST_RATELIMIT"))
	return s
}

// parseRateLimit reads the optional 429 simulation; anything malformed is ignored.
func parseRateLimit(raw string) *RateLimitSim {
	if raw == "" {
		return nil
	}
	var r RateLimitSim
	if json.Unmarshal([]byte(raw), &r) != nil || r.URLIncludes == "" || r.Times < 1 || r.Times > 5 || len(r.RetryAfter) > 10 {
		return nil
	}
	return &r
}

// entry is one recorded response in index.json.
type entry struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	Status int    `json:"status"`
	File   string `json:"file"`
}

// normalize makes URLs comparable however they were written.
func normalize(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Host = strings.ToLower(u.Host)
	return u.String()
}

// fixtureDoer answers from the recorded files.
type fixtureDoer struct {
	dir     string
	entries map[string]entry // "METHOD url" -> entry
	sim     *RateLimitSim
	mu      sync.Mutex
	limited int
}

// FixtureDoer loads <dir>/index.json and returns a Doer that answers from it. Unknown URLs fail like
// a network error.
func FixtureDoer(dir string, sim *RateLimitSim) (netclient.Doer, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return nil, err
	}
	var idx struct {
		Entries []entry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, err
	}
	d := &fixtureDoer{dir: dir, entries: map[string]entry{}, sim: sim}
	for _, e := range idx.Entries {
		if e.Method != "GET" && e.Method != "POST" || filepath.Base(e.File) != e.File {
			return nil, fmt.Errorf("testmode: bad fixture entry %q", e.File)
		}
		d.entries[e.Method+" "+normalize(e.URL)] = e
	}
	return d, nil
}

// Do answers one request.
func (d *fixtureDoer) Do(r *http.Request) (*http.Response, error) {
	full := r.URL.String()
	if d.sim != nil && strings.Contains(full, d.sim.URLIncludes) {
		d.mu.Lock()
		hit := d.limited < d.sim.Times
		if hit {
			d.limited++
		}
		d.mu.Unlock()
		if hit {
			h := http.Header{}
			h.Set("Retry-After", d.sim.RetryAfter)
			return &http.Response{StatusCode: 429, Header: h, Body: io.NopCloser(strings.NewReader("rate limited")), ContentLength: -1}, nil
		}
	}
	e, ok := d.entries[r.Method+" "+normalize(full)]
	if !ok {
		return nil, fmt.Errorf("no fixture recorded for %s %s", r.Method, full)
	}
	body, err := os.ReadFile(filepath.Join(d.dir, e.File))
	if err != nil {
		return nil, err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return &http.Response{StatusCode: e.Status, Header: h, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}, nil
}
