// Package netclient is THE ONLY network code in the app (port of electron/net.ts). Every request
// passes through Client, which enforces: https plus a host allowlist, a header allowlist, a per-host
// token-bucket rate limit and concurrency cap, a priority queue, sharing of identical in-flight
// requests, cancellation, timeouts, size caps, retries with backoff and Retry-After, and the disk cache.
package netclient

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
)

// FetchKind says what is expected back; it picks the size cap, timeout and Accept header.
type FetchKind string

// The fetch kinds.
const (
	JSON FetchKind = "json"
	Text FetchKind = "text"
	File FetchKind = "file"
)

// Request is one fetch. Body is only allowed on POST.
type Request struct {
	URL          string
	Method       string // "GET" (default) or "POST"
	Headers      map[string]string
	Body         *string
	Priority     Priority // default User
	Kind         FetchKind
	ForceRefresh bool // skip the cache read (the fresh result is still written)
}

// Meta accompanies every payload; it feeds provenance and the status bar.
type Meta struct {
	URL       string `json:"url"`
	FetchedAt int64  `json:"fetchedAt"` // ms since epoch
	FromCache bool   `json:"fromCache"`
	Stale     bool   `json:"stale"` // past its TTL, served because the network was unavailable
	Bytes     int    `json:"bytes"`
}

// Result is a fetched body and its metadata.
type Result struct {
	Text string
	Meta Meta
}

// Wait is a host currently waiting out a Retry-After or backoff.
type Wait struct {
	Host    string `json:"host"`
	RetryAt int64  `json:"retryAt"` // ms since epoch
	Reason  string `json:"reason"`
}

// Status is the live network state for the status bar.
type Status struct {
	Offline  bool   `json:"offline"`
	Waiting  []Wait `json:"waiting"`
	InFlight int    `json:"inFlight"`
}

// Doer sends one HTTP request without following redirects.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Cache is what the client needs from the disk cache (tests can pass an in-memory fake).
type Cache interface {
	Get(key string) *cache.Hit
	Put(key, url, body string, ttl time.Duration) (bool, error)
}

// Options configures a Client. Zero values get the production defaults.
type Options struct {
	Doer          Doer
	Cache         Cache // nil disables caching
	UserAgent     string
	Clock         Clock
	Random        func() float64
	Hosts         map[string]HostPolicy
	MaxRetries    int // default 3; GET only, POST is never retried
	BaseBackoff   time.Duration
	MaxRetryAfter time.Duration // a longer Retry-After is not waited out
	JSONTimeout   time.Duration
	FileTimeout   time.Duration
}

// flight is one network request shared by every caller that asked for the same thing.
type flight struct {
	done   chan struct{}
	cancel context.CancelFunc
	subs   map[uint64]bool
	text   string
	err    error
}

// Client is safe for use from several goroutines.
type Client struct {
	o Options

	mu       sync.Mutex
	limiters map[string]*limiter
	inflight map[string]*flight
	hooks    map[string]map[uint64]context.CancelFunc // request ID -> callers to cancel
	waiting  map[uint64]Wait
	seq      uint64
	offline  bool
}

// NewHTTPDoer is the production transport: redirects are returned to the client, which re-checks
// each hop against the allowlist.
func NewHTTPDoer() Doer {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// New fills in defaults and returns a client.
func New(o Options) *Client {
	if o.Doer == nil {
		o.Doer = NewHTTPDoer()
	}
	if o.Clock == nil {
		o.Clock = realClock{}
	}
	if o.Random == nil {
		o.Random = rand.Float64
	}
	if o.Hosts == nil {
		o.Hosts = APIHosts
	}
	if o.MaxRetries == 0 {
		o.MaxRetries = 3
	}
	if o.BaseBackoff == 0 {
		o.BaseBackoff = 500 * time.Millisecond
	}
	if o.MaxRetryAfter == 0 {
		o.MaxRetryAfter = time.Minute
	}
	if o.JSONTimeout == 0 {
		o.JSONTimeout = 30 * time.Second
	}
	if o.FileTimeout == 0 {
		o.FileTimeout = time.Minute
	}
	return &Client{
		o: o, limiters: map[string]*limiter{}, inflight: map[string]*flight{},
		hooks: map[string]map[uint64]context.CancelFunc{}, waiting: map[uint64]Wait{},
	}
}

// SetOffline turns "work offline" on or off.
func (c *Client) SetOffline(v bool) {
	c.mu.Lock()
	c.offline = v
	c.mu.Unlock()
}

// Status reports offline mode, hosts waiting to retry, and the number of shared requests in flight.
func (c *Client) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Status{Offline: c.offline, Waiting: []Wait{}, InFlight: len(c.inflight)}
	for _, w := range c.waiting {
		s.Waiting = append(s.Waiting, w)
	}
	sort.Slice(s.Waiting, func(i, j int) bool { return s.Waiting[i].RetryAt < s.Waiting[j].RetryAt })
	return s
}

// Cancel cancels every call made with this request ID. A shared network request is aborted only
// when no other caller still wants it.
func (c *Client) Cancel(requestID string) {
	c.mu.Lock()
	hooks := c.hooks[requestID]
	delete(c.hooks, requestID)
	c.mu.Unlock()
	for _, cancel := range hooks {
		cancel()
	}
}

// ValidateURL checks the rules: https only, no credentials, no custom port, allowlisted host. It
// returns the normalised URL.
func ValidateURL(raw string, hosts map[string]HostPolicy) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Opaque != "" || u.Host == "" {
		return nil, fail(InvalidRequest, "Not a valid URL.")
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" {
		return nil, fail(BlockedHost, "Only https URLs are allowed.").onHost(host)
	}
	if u.User != nil {
		return nil, fail(BlockedHost, "URLs with credentials are not allowed.").onHost(host)
	}
	if p := u.Port(); p != "" && p != "443" {
		return nil, fail(BlockedHost, "Custom ports are not allowed.").onHost(host)
	}
	if _, ok := hosts[host]; !ok {
		return nil, fail(BlockedHost, fmt.Sprintf("Host %s is not on the allowlist.", host)).onHost(host)
	}
	u.Host = host // drops an explicit :443 so equal URLs share a cache key
	u.Fragment = ""
	return u, nil
}

// CheckExternalURL decides whether a link may open in the system browser.
func CheckExternalURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fail(InvalidRequest, "Not a valid URL.")
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme != "https" || u.User != nil || u.Opaque != "" || !ExternalHosts[host] || (u.Port() != "" && u.Port() != "443") {
		name := host
		if name == "" {
			name = raw
		}
		return nil, fail(BlockedHost, "Not allowed to open "+name+".").onHost(host)
	}
	return u, nil
}

// Normalize returns the form of a URL that results and saved data are filed under, or an error if
// the URL would be refused.
func (c *Client) Normalize(raw string) (string, error) {
	u, err := ValidateURL(raw, c.o.Hosts)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// sanitizeHeaders keeps only allowlisted headers, lower-cased.
func sanitizeHeaders(h map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		if lk := strings.ToLower(k); allowedHeaders[lk] {
			out[lk] = v
		}
	}
	return out
}

// ParseRetryAfter reads a Retry-After header: delta-seconds or an HTTP date.
func ParseRetryAfter(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if secs, err := strconv.ParseFloat(value, 64); err == nil {
		if math.IsInf(secs, 0) || math.IsNaN(secs) || secs < 0 {
			return 0, false
		}
		return time.Duration(math.Round(secs*1000)) * time.Millisecond, true
	}
	if t, err := http.ParseTime(value); err == nil {
		return max(0, t.Sub(now)), true
	}
	return 0, false
}

// limiter returns the host's limiter, creating it on first use.
func (c *Client) limiter(host string, p HostPolicy) *limiter {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.limiters[host]
	if !ok {
		l = newLimiter(p, c.o.Clock)
		c.limiters[host] = l
	}
	return l
}

// meta builds the metadata for a result.
func (c *Client) meta(u string, at time.Time, fromCache, stale bool, text string) Meta {
	return Meta{URL: u, FetchedAt: at.UnixMilli(), FromCache: fromCache, Stale: stale, Bytes: len(text)}
}

// Request is the main entry point: cache, then sharing, then a rate-limited fetch with retries,
// then a cache write. requestID lets the UI cancel this call later.
func (c *Client) Request(ctx context.Context, requestID string, req Request) (Result, error) {
	u, err := ValidateURL(req.URL, c.o.Hosts)
	if err != nil {
		return Result{}, err
	}
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		return Result{}, fail(InvalidRequest, "Only GET and POST are allowed.")
	}
	if method == http.MethodGet && req.Body != nil {
		return Result{}, fail(InvalidRequest, "GET requests cannot have a body.")
	}
	policy := c.o.Hosts[u.Hostname()]
	full := u.String()
	body := ""
	if req.Body != nil {
		body = *req.Body
	}
	key := cache.Key(method, full, body)

	var cached *cache.Hit
	if c.o.Cache != nil && !req.ForceRefresh {
		cached = c.o.Cache.Get(key)
	}
	if cached != nil && cached.Fresh {
		return Result{Text: cached.Body, Meta: c.meta(full, cached.StoredAt, true, false, cached.Body)}, nil
	}

	c.mu.Lock()
	if c.offline {
		c.mu.Unlock()
		if cached != nil {
			return Result{Text: cached.Body, Meta: c.meta(full, cached.StoredAt, true, true, cached.Body)}, nil
		}
		return Result{}, fail(NetworkDown, "Offline mode is on and this item is not in the cache.").onHost(u.Hostname())
	}
	f, ok := c.inflight[key]
	if !ok {
		fctx, cancel := context.WithCancel(context.Background())
		f = &flight{done: make(chan struct{}), cancel: cancel, subs: map[uint64]bool{}}
		c.inflight[key] = f
		go c.run(fctx, f, key, u, method, req, policy)
	}
	c.seq++
	me := c.seq
	f.subs[me] = true
	myCtx, myCancel := context.WithCancel(ctx)
	if c.hooks[requestID] == nil {
		c.hooks[requestID] = map[uint64]context.CancelFunc{}
	}
	c.hooks[requestID][me] = myCancel
	c.mu.Unlock()

	defer func() {
		myCancel()
		c.mu.Lock()
		delete(f.subs, me)
		if h := c.hooks[requestID]; h != nil {
			delete(h, me)
			if len(h) == 0 {
				delete(c.hooks, requestID)
			}
		}
		select {
		case <-f.done:
		default:
			if len(f.subs) == 0 { // nobody wants it any more: abort the network request
				f.cancel()
				if c.inflight[key] == f {
					delete(c.inflight, key)
				}
			}
		}
		c.mu.Unlock()
	}()

	select {
	case <-f.done:
		err = f.err
	case <-myCtx.Done():
		err = errCancelled()
	}
	if err == nil {
		return Result{Text: f.text, Meta: c.meta(full, c.o.Clock.Now(), false, false, f.text)}, nil
	}
	// Serve a stale cache entry when the network (not the user) is the problem.
	switch KindOf(err) {
	case NetworkDown, Timeout, ServerError, RateLimited:
		if cached != nil {
			return Result{Text: cached.Body, Meta: c.meta(full, cached.StoredAt, true, true, cached.Body)}, nil
		}
	}
	return Result{}, err
}

// run performs a shared request and stores a successful result in the cache.
func (c *Client) run(ctx context.Context, f *flight, key string, u *url.URL, method string, req Request, p HostPolicy) {
	text, err := c.execute(ctx, u, method, req, p)
	if err == nil && c.o.Cache != nil {
		_, _ = c.o.Cache.Put(key, u.String(), text, p.TTL)
	}
	c.mu.Lock()
	f.text, f.err = text, err
	if c.inflight[key] == f {
		delete(c.inflight, key)
	}
	close(f.done)
	c.mu.Unlock()
	f.cancel()
}

// attempt is one HTTP response.
type attempt struct {
	status     int
	retryAfter time.Duration
	hasRetry   bool
	text       string
}

// backoff is base * 2^n * [0.5, 1).
func (c *Client) backoff(n int) time.Duration {
	return time.Duration(math.Round(float64(c.o.BaseBackoff) * math.Pow(2, float64(n)) * (0.5 + c.o.Random()/2)))
}

// execute is the retry loop. Only GET is retried; each attempt takes a rate-limit token.
func (c *Client) execute(ctx context.Context, u *url.URL, method string, req Request, p HostPolicy) (string, error) {
	host := u.Hostname()
	lim := c.limiter(host, p)
	maxRetries := c.o.MaxRetries
	if method != http.MethodGet {
		maxRetries = 0
	}
	priority := req.Priority
	if priority == "" {
		priority = User
	}
	for n := 0; ; n++ {
		release, err := lim.acquire(ctx, priority)
		if err != nil {
			return "", err
		}
		a, err := c.once(ctx, u, method, req, p)
		release()
		if err != nil {
			if ctx.Err() != nil || KindOf(err) == Cancelled {
				return "", errCancelled()
			}
			k := KindOf(err)
			if (k != NetworkDown && k != Timeout) || n >= maxRetries {
				return "", err
			}
			if err := c.wait(ctx, host, c.backoff(n), "retrying"); err != nil {
				return "", err
			}
			continue
		}

		if a.status >= 200 && a.status < 300 {
			if req.Kind == JSON && !json.Valid([]byte(a.text)) {
				e := fail(BadResponse, "The server did not return valid JSON.").onHost(host)
				e.Status = a.status
				return "", e
			}
			return a.text, nil
		}
		if a.status == http.StatusNotFound {
			e := fail(NotFound, "Not found.").onHost(host)
			e.Status = a.status
			return "", e
		}
		retryable := a.status == 429 || a.status == 500 || a.status == 502 || a.status == 503 || a.status == 504
		if !retryable {
			e := fail(BadResponse, fmt.Sprintf("Unexpected HTTP status %d.", a.status)).onHost(host)
			e.Status = a.status
			return "", e
		}
		if n >= maxRetries {
			kind, msg := ServerError, fmt.Sprintf("Server error (HTTP %d).", a.status)
			if a.status == 429 {
				kind, msg = RateLimited, "Rate limited by the server."
			}
			e := fail(kind, msg).onHost(host)
			e.Status = a.status
			if a.hasRetry {
				v := a.retryAfter.Milliseconds()
				e.RetryAfterMs = &v
			}
			return "", e
		}
		if a.hasRetry && a.retryAfter > c.o.MaxRetryAfter {
			e := fail(RateLimited, "The server asked us to wait too long; try again later.").onHost(host)
			e.Status = a.status
			v := a.retryAfter.Milliseconds()
			e.RetryAfterMs = &v
			return "", e
		}
		delay := c.backoff(n)
		if a.hasRetry {
			delay = a.retryAfter
		}
		if a.status == 429 || a.hasRetry {
			lim.pauseFor(delay)
		}
		reason := "server busy"
		if a.status == 429 {
			reason = "rate limited"
		}
		if err := c.wait(ctx, host, delay, reason); err != nil {
			return "", err
		}
	}
}

// wait sleeps before a retry and shows the wait in Status meanwhile.
func (c *Client) wait(ctx context.Context, host string, d time.Duration, reason string) error {
	c.mu.Lock()
	c.seq++
	id := c.seq
	c.waiting[id] = Wait{Host: host, RetryAt: c.o.Clock.Now().Add(d).UnixMilli(), Reason: reason}
	c.mu.Unlock()
	err := c.o.Clock.Sleep(ctx, d)
	c.mu.Lock()
	delete(c.waiting, id)
	c.mu.Unlock()
	if err != nil {
		return errCancelled()
	}
	return nil
}

// once makes one HTTP attempt: redirects re-checked against the allowlist, a timeout, and a
// streamed size cap.
func (c *Client) once(outer context.Context, u *url.URL, method string, req Request, p HostPolicy) (attempt, error) {
	timeout, limit := c.o.JSONTimeout, p.MaxJSONBytes
	if req.Kind == File {
		timeout, limit = c.o.FileTimeout, p.MaxFileBytes
	}
	ctx, cancel := context.WithTimeout(outer, timeout)
	defer cancel()
	host := u.Hostname()
	classify := func() error {
		switch {
		case outer.Err() != nil:
			return errCancelled()
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return fail(Timeout, "The server took too long to respond.").onHost(host)
		default:
			return fail(NetworkDown, "Could not reach the server.").onHost(host)
		}
	}
	accept := "*/*"
	if req.Kind == JSON {
		accept = "application/json"
	}
	current := u
	for hop := 0; hop < 4; hop++ {
		var body io.Reader
		if method == http.MethodPost && req.Body != nil {
			body = strings.NewReader(*req.Body)
		}
		hr, err := http.NewRequestWithContext(ctx, method, current.String(), body)
		if err != nil {
			return attempt{}, fail(InvalidRequest, "Could not build the request.")
		}
		hr.Header.Set("accept", accept)
		for k, v := range sanitizeHeaders(req.Headers) {
			hr.Header.Set(k, v)
		}
		hr.Header.Set("user-agent", c.o.UserAgent) // always ours; the UI cannot override it
		res, err := c.o.Doer.Do(hr)
		if err != nil {
			return attempt{}, classify()
		}
		if loc := res.Header.Get("Location"); res.StatusCode >= 300 && res.StatusCode < 400 && loc != "" {
			_ = res.Body.Close()
			next, err := current.Parse(loc)
			if err != nil {
				return attempt{}, fail(BadResponse, "Bad redirect.").onHost(host)
			}
			if current, err = ValidateURL(next.String(), c.o.Hosts); err != nil {
				return attempt{}, err
			}
			continue
		}
		ra, hasRA := ParseRetryAfter(res.Header.Get("Retry-After"), c.o.Clock.Now())
		if res.ContentLength > limit {
			_ = res.Body.Close()
			return attempt{}, fail(TooLarge, fmt.Sprintf("Response is larger than the %d byte limit.", limit)).onHost(host)
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		_ = res.Body.Close()
		if err != nil {
			return attempt{}, classify()
		}
		if int64(len(raw)) > limit {
			return attempt{}, fail(TooLarge, fmt.Sprintf("Response is larger than the %d byte limit.", limit)).onHost(host)
		}
		if raw, err = unwrapGzip(raw, limit); err != nil {
			return attempt{}, fail(TooLarge, fmt.Sprintf("Response is larger than the %d byte limit.", limit)).onHost(host)
		}
		return attempt{status: res.StatusCode, retryAfter: ra, hasRetry: hasRA, text: string(raw)}, nil
	}
	return attempt{}, fail(BadResponse, "Too many redirects.").onHost(host)
}

// errUnwrappedTooLarge means a body that was gzip-compressed twice unpacked past the size limit.
var errUnwrappedTooLarge = errors.New("unpacked body too large")

// unwrapGzip undoes a second layer of gzip. Go's transport already removes the compression it asked
// for, but UniProt (since its November 2026 deployment) compresses gzip responses twice, so the body
// still starts with the gzip signature. JSON, PDB and FASTA text never start with those bytes, so a
// body that does and unpacks cleanly is unpacked once more, within the same size limit; anything
// else is returned unchanged.
func unwrapGzip(raw []byte, limit int64) ([]byte, error) {
	if len(raw) < 2 || raw[0] != 0x1f || raw[1] != 0x8b {
		return raw, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return raw, nil
	}
	out, err := io.ReadAll(io.LimitReader(zr, limit+1))
	if err != nil {
		return raw, nil
	}
	if int64(len(out)) > limit {
		return nil, errUnwrappedTooLarge
	}
	return out, nil
}
