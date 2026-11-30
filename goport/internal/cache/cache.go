// Package cache is the persistent HTTP response cache: one JSON file per request, a TTL per entry,
// a total size cap with least-recently-used eviction, and an integrity check on every read (a damaged
// file is deleted and treated as a miss, never returned or thrown). Port of electron/cache.ts; the
// on-disk entry format is the same.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Hit is a cached body. Fresh is false once the entry is past its TTL; stale entries are still
// returned so offline mode and network failures can fall back to them.
type Hit struct {
	Body     string
	StoredAt time.Time
	Fresh    bool
}

// Stats is what the status bar and the About page show.
type Stats struct {
	Entries          int    `json:"entries"`
	Bytes            int64  `json:"bytes"`
	MaxBytes         int64  `json:"maxBytes"`
	Hits             int64  `json:"hits"`
	Misses           int64  `json:"misses"`
	Evictions        int64  `json:"evictions"`
	CorruptDiscarded int64  `json:"corruptDiscarded"`
	OldestStoredAt   *int64 `json:"oldestStoredAt"` // ms since epoch, nil when empty
}

// Options configures a Cache.
type Options struct {
	Dir           string
	MaxBytes      int64            // total cap; least-recently-used entries are evicted beyond it
	MaxEntryBytes int64            // single bodies larger than this are not cached
	Now           func() time.Time // injectable clock for tests
}

// entry is one cache file. Times are ms since epoch, matching the Electron format.
type entry struct {
	Key      string  `json:"key"`
	URL      string  `json:"url"`
	StoredAt float64 `json:"storedAt"`
	TTLMs    float64 `json:"ttlMs"`
	Bytes    int64   `json:"bytes"`
	BodyHash string  `json:"bodyHash"`
	Body     *string `json:"body"`
}

// item is the in-memory index entry for one file.
type item struct {
	bytes      int64
	storedAt   time.Time
	lastAccess time.Time
}

// Cache is safe for use from several goroutines.
type Cache struct {
	opts                             Options
	mu                               sync.Mutex
	index                            map[string]*item
	total                            int64
	hits, misses, evictions, corrupt int64
}

// keyPattern is what Key produces; anything else never becomes a file name.
var keyPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ErrBadKey is returned for a key that Key could not have produced.
var ErrBadKey = errors.New("cache: malformed key")

// Key is SHA-256 over method, URL and body, so POSTs with different bodies never collide.
func Key(method, url, body string) string {
	sum := sha256.Sum256([]byte(method + " " + url + "\n" + body))
	return hex.EncodeToString(sum[:])
}

// hashText returns the hex SHA-256 of s.
func hashText(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ms converts a time to ms since epoch.
func ms(t time.Time) float64 { return float64(t.UnixNano()) / 1e6 }

// fromMs converts ms since epoch to a time.
func fromMs(v float64) time.Time { return time.Unix(0, int64(v*1e6)) }

// Open creates the directory if needed and indexes existing entries from file sizes and modification
// times only (no bodies are read). Leftover temp files from a crash are removed.
func Open(opts Options) (*Cache, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	c := &Cache{opts: opts, index: map[string]*item{}}
	names, err := os.ReadDir(opts.Dir)
	if err != nil {
		return nil, err
	}
	for _, d := range names {
		name := d.Name()
		if strings.HasSuffix(name, ".tmp") {
			_ = os.Remove(filepath.Join(opts.Dir, name))
			continue
		}
		key, ok := strings.CutSuffix(name, ".json")
		if !ok || !keyPattern.MatchString(key) {
			continue
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		c.index[key] = &item{bytes: info.Size(), storedAt: info.ModTime(), lastAccess: info.ModTime()}
		c.total += info.Size()
	}
	return c, nil
}

// file is the path of a key's entry.
func (c *Cache) file(key string) string { return filepath.Join(c.opts.Dir, key+".json") }

// drop removes a key from the index (caller holds the lock).
func (c *Cache) drop(key string) {
	if it, ok := c.index[key]; ok {
		c.total -= it.bytes
		delete(c.index, key)
	}
}

// Get returns the entry for key, or nil on a miss. A damaged file counts as a miss and is deleted.
func (c *Cache) Get(key string) *Hit {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, ok := c.index[key]
	if !ok {
		c.misses++
		return nil
	}
	e, err := c.read(key)
	if err != nil {
		c.corrupt++
		c.misses++
		c.drop(key)
		_ = os.Remove(c.file(key))
		return nil
	}
	now := c.opts.Now()
	it.lastAccess = now
	c.hits++
	stored := fromMs(e.StoredAt)
	return &Hit{Body: *e.Body, StoredAt: stored, Fresh: ms(now)-e.StoredAt < e.TTLMs}
}

// read loads and verifies one entry file.
func (c *Cache) read(key string) (entry, error) {
	raw, err := os.ReadFile(c.file(key))
	if err != nil {
		return entry{}, err
	}
	var e entry
	if err := json.Unmarshal(raw, &e); err != nil {
		return entry{}, err
	}
	if e.Body == nil || e.Key != key || hashText(*e.Body) != e.BodyHash || int64(len(*e.Body)) != e.Bytes {
		return entry{}, errors.New("integrity check failed")
	}
	return e, nil
}

// Put stores body under key. It returns false (and stores nothing) when the body is over the
// per-entry cap. Writes go to a temp file first, so a crash never leaves a half-written entry.
func (c *Cache) Put(key, url, body string, ttl time.Duration) (bool, error) {
	if !keyPattern.MatchString(key) {
		return false, ErrBadKey
	}
	if int64(len(body)) > c.opts.MaxEntryBytes {
		return false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.opts.Now()
	raw, err := json.Marshal(entry{
		Key: key, URL: url, StoredAt: ms(now), TTLMs: float64(ttl.Milliseconds()),
		Bytes: int64(len(body)), BodyHash: hashText(body), Body: &body,
	})
	if err != nil {
		return false, err
	}
	tmp := c.file(key) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, c.file(key)); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	c.drop(key)
	c.index[key] = &item{bytes: int64(len(raw)), storedAt: now, lastAccess: now}
	c.total += int64(len(raw))
	c.evict(key)
	return true, nil
}

// evict removes least-recently-used entries until under the cap, never the one just written
// (caller holds the lock).
func (c *Cache) evict(keep string) {
	for c.total > c.opts.MaxBytes {
		oldestKey := ""
		var oldest time.Time
		for k, v := range c.index {
			if k == keep {
				continue
			}
			if oldestKey == "" || v.lastAccess.Before(oldest) || (v.lastAccess.Equal(oldest) && k < oldestKey) {
				oldestKey, oldest = k, v.lastAccess
			}
		}
		if oldestKey == "" {
			return
		}
		c.drop(oldestKey)
		c.evictions++
		_ = os.Remove(c.file(oldestKey))
	}
}

// Clear deletes every cached entry.
func (c *Cache) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var first error
	for key := range c.index {
		if err := os.Remove(c.file(key)); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	c.index = map[string]*item{}
	c.total = 0
	return first
}

// Stats returns counters and sizes.
func (c *Cache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Stats{
		Entries: len(c.index), Bytes: c.total, MaxBytes: c.opts.MaxBytes,
		Hits: c.hits, Misses: c.misses, Evictions: c.evictions, CorruptDiscarded: c.corrupt,
	}
	for _, v := range c.index {
		t := v.storedAt.UnixMilli()
		if s.OldestStoredAt == nil || t < *s.OldestStoredAt {
			s.OldestStoredAt = &t
		}
	}
	return s
}
