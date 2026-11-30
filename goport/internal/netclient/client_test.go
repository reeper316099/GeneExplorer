package netclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/reeper316099/GeneExplorer/goport/internal/cache"
)

// fakeClock is a virtual clock. In auto mode Sleep returns at once and moves time forward to the
// wake-up time; in manual mode Sleep blocks until the test calls advance.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	manual  bool
	tick    chan struct{} // closed and replaced on every advance (manual mode)
	onSleep func(d time.Duration)
}

// Now returns the virtual time.
func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// Sleep waits until virtual time reaches now+d.
func (f *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.mu.Lock()
	hook := f.onSleep
	target := f.now.Add(d)
	f.mu.Unlock()
	if hook != nil {
		hook(d)
	}
	for {
		f.mu.Lock()
		if !f.manual {
			if target.After(f.now) {
				f.now = target
			}
			f.mu.Unlock()
			return ctx.Err()
		}
		if !f.now.Before(target) {
			f.mu.Unlock()
			return nil
		}
		tick := f.tick
		f.mu.Unlock()
		select {
		case <-tick:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// advance moves virtual time forward and wakes manual sleepers.
func (f *fakeClock) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	if f.tick != nil {
		close(f.tick)
		f.tick = make(chan struct{})
	}
	f.mu.Unlock()
}

// doerFunc adapts a function to Doer.
type doerFunc func(*http.Request) (*http.Response, error)

// Do calls the function.
func (d doerFunc) Do(r *http.Request) (*http.Response, error) { return d(r) }

// resp builds a response.
func resp(status int, body string, headers ...string) *http.Response {
	h := http.Header{}
	for i := 0; i+1 < len(headers); i += 2 {
		h.Set(headers[i], headers[i+1])
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}
}

// testPolicy is a host policy with simple numbers.
var testPolicy = HostPolicy{RatePerSec: 2, Burst: 2, MaxJSONBytes: 1000, MaxFileBytes: 5000, TTL: time.Hour, MaxConcurrent: 4}

// rig is a client wired to a fake network, a virtual clock and (optionally) a real disk cache.
type rig struct {
	c     *Client
	clock *fakeClock
	calls atomic.Int64
	cache *cache.Cache
}

// newRig builds a test client; handler answers every request.
func newRig(t *testing.T, policy HostPolicy, withCache bool, handler func(*http.Request) (*http.Response, error)) *rig {
	t.Helper()
	r := &rig{clock: &fakeClock{now: time.UnixMilli(1_000_000)}}
	o := Options{
		Doer: doerFunc(func(req *http.Request) (*http.Response, error) {
			r.calls.Add(1)
			return handler(req)
		}),
		UserAgent: "GeneExplorer/test", Clock: r.clock, Random: func() float64 { return 0 },
		Hosts: map[string]HostPolicy{"a.example": policy, "b.example": policy},
	}
	if withCache {
		cc, err := cache.Open(cache.Options{Dir: t.TempDir(), MaxBytes: 1 << 20, MaxEntryBytes: 1 << 20, Now: r.clock.Now})
		if err != nil {
			t.Fatal(err)
		}
		r.cache, o.Cache = cc, cc
	}
	r.c = New(o)
	return r
}

// get is a JSON GET.
func get(u string) Request { return Request{URL: u, Kind: JSON} }

// kindIs fails the test unless err has the given kind.
func kindIs(t *testing.T, err error, want ErrorKind) *AppError {
	t.Helper()
	if KindOf(err) != want {
		t.Fatalf("want %s, got %v", want, err)
	}
	return AsAppError(err)
}

// --- rate limiting -------------------------------------------------------------------------------

func TestBurstThenSpacedAtRate(t *testing.T) {
	r := newRig(t, HostPolicy{RatePerSec: 2, Burst: 2, MaxJSONBytes: 1000, MaxFileBytes: 1000, TTL: time.Hour, MaxConcurrent: 10},
		false, func(*http.Request) (*http.Response, error) { return resp(200, "{}"), nil })
	r.clock.manual, r.clock.tick = true, make(chan struct{})
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.c.Request(context.Background(), "r", get("https://a.example/"+strconv.Itoa(i))); err != nil {
				t.Error(err)
			}
		}()
	}
	// Two go at once (the burst), then one every 500 ms (2 per second).
	expectCalls := func(n int64) {
		t.Helper()
		waitFor(t, func() bool { return r.calls.Load() == n })
		time.Sleep(5 * time.Millisecond)
		if got := r.calls.Load(); got != n {
			t.Fatalf("calls %d, want %d", got, n)
		}
	}
	waitQueued(t, r.c, "a.example", 3)
	expectCalls(2)
	for _, n := range []int64{3, 4, 5} {
		r.clock.advance(499 * time.Millisecond)
		expectCalls(n - 1)
		r.clock.advance(time.Millisecond)
		expectCalls(n)
	}
	wg.Wait()
}

func TestUserBeforePrefetch(t *testing.T) {
	gate := make(chan struct{})
	var mu sync.Mutex
	var order []string
	r := newRig(t, HostPolicy{RatePerSec: 100, Burst: 100, MaxJSONBytes: 1000, MaxFileBytes: 1000, TTL: time.Hour, MaxConcurrent: 1},
		false, func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			order = append(order, req.URL.Path)
			mu.Unlock()
			if req.URL.Path == "/first" {
				<-gate
			}
			return resp(200, "{}"), nil
		})
	var wg sync.WaitGroup
	start := func(path string, p Priority) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = r.c.Request(context.Background(), path, Request{URL: "https://a.example" + path, Kind: JSON, Priority: p})
		}()
	}
	start("/first", User)
	waitFor(t, func() bool { return r.calls.Load() == 1 })
	start("/pre1", Prefetch)
	waitQueued(t, r.c, "a.example", 1)
	start("/pre2", Prefetch)
	waitQueued(t, r.c, "a.example", 2)
	start("/user", User)
	waitQueued(t, r.c, "a.example", 3)
	close(gate)
	wg.Wait()
	if got := strings.Join(order, ","); got != "/first,/user,/pre1,/pre2" {
		t.Fatalf("order %s", got)
	}
}

func TestConcurrencyCap(t *testing.T) {
	var cur, peak atomic.Int64
	r := newRig(t, HostPolicy{RatePerSec: 100, Burst: 100, MaxJSONBytes: 1000, MaxFileBytes: 1000, TTL: time.Hour, MaxConcurrent: 2},
		false, func(req *http.Request) (*http.Response, error) {
			n := cur.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			cur.Add(-1)
			return resp(200, "{}"), nil
		})
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = r.c.Request(context.Background(), "r", get("https://a.example/"+strconv.Itoa(i)))
		}()
	}
	wg.Wait()
	if peak.Load() != 2 {
		t.Fatalf("peak concurrency %d", peak.Load())
	}
}

// --- sharing and cancellation --------------------------------------------------------------------

func TestSharesIdenticalRequests(t *testing.T) {
	gate := make(chan struct{})
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		<-gate
		return resp(200, `{"x":1}`), nil
	})
	var wg sync.WaitGroup
	results := make([]string, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := r.c.Request(context.Background(), "id"+strconv.Itoa(i), get("https://a.example/same"))
			if err != nil {
				t.Error(err)
			}
			results[i] = res.Text
		}()
	}
	waitFor(t, func() bool { return subsOf(r.c) == 2 })
	close(gate)
	wg.Wait()
	if r.calls.Load() != 1 || results[0] != `{"x":1}` || results[1] != `{"x":1}` {
		t.Fatalf("calls %d results %v", r.calls.Load(), results)
	}
}

func TestPostsWithDifferentBodiesNotShared(t *testing.T) {
	r := newRig(t, testPolicy, false, func(req *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		return resp(200, `"`+string(b)+`"`), nil
	})
	a, b := "a", "b"
	ra, _ := r.c.Request(context.Background(), "1", Request{URL: "https://a.example/p", Method: "POST", Body: &a, Kind: JSON})
	rb, _ := r.c.Request(context.Background(), "2", Request{URL: "https://a.example/p", Method: "POST", Body: &b, Kind: JSON})
	if r.calls.Load() != 2 || ra.Text != `"a"` || rb.Text != `"b"` {
		t.Fatalf("calls %d %q %q", r.calls.Load(), ra.Text, rb.Text)
	}
}

func TestCancelOneSubscriberKeepsSharedRequest(t *testing.T) {
	gate := make(chan struct{})
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		<-gate
		return resp(200, "{}"), nil
	})
	errs := make(chan error, 2)
	for _, id := range []string{"keep", "drop"} {
		go func() {
			_, err := r.c.Request(context.Background(), id, get("https://a.example/s"))
			errs <- err
		}()
	}
	waitFor(t, func() bool { return subsOf(r.c) == 2 })
	r.c.Cancel("drop")
	kindIs(t, <-errs, Cancelled)
	close(gate)
	if err := <-errs; err != nil {
		t.Fatalf("remaining subscriber failed: %v", err)
	}
	if r.calls.Load() != 1 {
		t.Fatalf("calls %d", r.calls.Load())
	}
}

func TestCancelAllAbortsNetworkRequest(t *testing.T) {
	aborted := make(chan struct{})
	r := newRig(t, testPolicy, false, func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		close(aborted)
		return nil, req.Context().Err()
	})
	errs := make(chan error, 2)
	for _, id := range []string{"x", "y"} {
		go func() {
			_, err := r.c.Request(context.Background(), id, get("https://a.example/s"))
			errs <- err
		}()
	}
	waitFor(t, func() bool { return subsOf(r.c) == 2 })
	r.c.Cancel("x")
	kindIs(t, <-errs, Cancelled)
	select {
	case <-aborted:
		t.Fatal("aborted while a subscriber remained")
	case <-time.After(20 * time.Millisecond):
	}
	r.c.Cancel("y")
	kindIs(t, <-errs, Cancelled)
	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatal("network request not aborted")
	}
	waitFor(t, func() bool { return r.c.Status().InFlight == 0 })
}

func TestQueuedCancelledRequestNeverSent(t *testing.T) {
	gate := make(chan struct{})
	r := newRig(t, HostPolicy{RatePerSec: 100, Burst: 100, MaxJSONBytes: 1000, MaxFileBytes: 1000, TTL: time.Hour, MaxConcurrent: 1},
		false, func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/first" {
				<-gate
			}
			return resp(200, "{}"), nil
		})
	done := make(chan error, 2)
	go func() { _, err := r.c.Request(context.Background(), "1", get("https://a.example/first")); done <- err }()
	waitFor(t, func() bool { return r.calls.Load() == 1 })
	go func() { _, err := r.c.Request(context.Background(), "2", get("https://a.example/second")); done <- err }()
	waitQueued(t, r.c, "a.example", 1)
	r.c.Cancel("2")
	kindIs(t, <-done, Cancelled)
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if r.calls.Load() != 1 {
		t.Fatalf("cancelled request reached the network (%d calls)", r.calls.Load())
	}
}

func TestCallerContextCancels(t *testing.T) {
	r := newRig(t, testPolicy, false, func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		waitFor(t, func() bool { return subsOf(r.c) == 1 })
		cancel()
	}()
	_, err := r.c.Request(ctx, "x", get("https://a.example/s"))
	kindIs(t, err, Cancelled)
}

// --- retries -------------------------------------------------------------------------------------

func TestRetries503ThenSucceeds(t *testing.T) {
	var sends []time.Time
	var r *rig
	r = newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		sends = append(sends, r.clock.Now())
		if len(sends) < 3 {
			return resp(503, ""), nil
		}
		return resp(200, "{}"), nil
	})
	if _, err := r.c.Request(context.Background(), "r", get("https://a.example/x")); err != nil {
		t.Fatal(err)
	}
	// Random is 0, so the backoffs are 500*2^0*0.5 = 250 ms, then 500 ms.
	if len(sends) != 3 || sends[1].Sub(sends[0]) != 250*time.Millisecond || sends[2].Sub(sends[1]) != 500*time.Millisecond {
		t.Fatalf("sends %v", sends)
	}
}

func TestRetryAfterHonouredAndHostPaused(t *testing.T) {
	var sends []time.Time
	var r *rig
	r = newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		sends = append(sends, r.clock.Now())
		if len(sends) == 1 {
			return resp(429, "", "Retry-After", "2"), nil
		}
		return resp(200, "{}"), nil
	})
	if _, err := r.c.Request(context.Background(), "r", get("https://a.example/x")); err != nil {
		t.Fatal(err)
	}
	if len(sends) != 2 || sends[1].Sub(sends[0]) < 2*time.Second {
		t.Fatalf("sends %v", sends)
	}
	// The host stays paused for other requests too.
	r.c.limiter("a.example", testPolicy).mu.Lock()
	paused := r.c.limiters["a.example"].pausedUntil
	r.c.limiters["a.example"].mu.Unlock()
	if paused.Sub(sends[0]) != 2*time.Second {
		t.Fatalf("paused until %v", paused)
	}
}

func TestWaitShownInStatus(t *testing.T) {
	var seen []Wait
	var r *rig
	r = newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		if r.calls.Load() == 1 {
			return resp(429, "", "Retry-After", "5"), nil
		}
		return resp(200, "{}"), nil
	})
	r.clock.onSleep = func(d time.Duration) {
		if d == 5*time.Second && seen == nil {
			seen = r.c.Status().Waiting
		}
	}
	if _, err := r.c.Request(context.Background(), "r", get("https://a.example/x")); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0].Host != "a.example" || seen[0].Reason != "rate limited" ||
		seen[0].RetryAt != time.UnixMilli(1_000_000).Add(5*time.Second).UnixMilli() {
		t.Fatalf("status waiting %+v", seen)
	}
	if len(r.c.Status().Waiting) != 0 {
		t.Fatal("wait not cleared")
	}
}

func TestGivesUpRateLimited(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		return resp(429, "", "Retry-After", "1"), nil
	})
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	e := kindIs(t, err, RateLimited)
	if r.calls.Load() != 4 || e.Status != 429 || e.RetryAfterMs == nil || *e.RetryAfterMs != 1000 {
		t.Fatalf("calls %d err %+v", r.calls.Load(), e)
	}
}

func TestLongRetryAfterNotWaited(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		return resp(429, "", "Retry-After", "3600"), nil
	})
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	kindIs(t, err, RateLimited)
	if r.calls.Load() != 1 || r.clock.Now() != time.UnixMilli(1_000_000) {
		t.Fatalf("calls %d, clock moved to %v", r.calls.Load(), r.clock.Now())
	}
}

func TestNetworkFailuresRetriedThenNetworkDown(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	kindIs(t, err, NetworkDown)
	if r.calls.Load() != 4 {
		t.Fatalf("calls %d", r.calls.Load())
	}
}

func TestPostNeverRetried(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) { return resp(503, ""), nil })
	b := "{}"
	_, err := r.c.Request(context.Background(), "r", Request{URL: "https://a.example/x", Method: "POST", Body: &b, Kind: JSON})
	kindIs(t, err, ServerError)
	if r.calls.Load() != 1 {
		t.Fatalf("calls %d", r.calls.Load())
	}
}

// --- typed errors and size caps ------------------------------------------------------------------

func TestNotFoundNotRetried(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) { return resp(404, ""), nil })
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	if e := kindIs(t, err, NotFound); e.Status != 404 || e.Host != "a.example" || r.calls.Load() != 1 {
		t.Fatalf("%+v calls %d", e, r.calls.Load())
	}
}

func TestOther4xxKeepsStatus(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) { return resp(400, ""), nil })
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	if e := kindIs(t, err, BadResponse); e.Status != 400 || r.calls.Load() != 1 {
		t.Fatalf("%+v", e)
	}
}

func TestInvalidJSONNotCached(t *testing.T) {
	r := newRig(t, testPolicy, true, func(*http.Request) (*http.Response, error) { return resp(200, "{oops"), nil })
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	kindIs(t, err, BadResponse)
	if r.cache.Stats().Entries != 0 {
		t.Fatal("bad JSON was cached")
	}
	// The same body is fine as text.
	res, err := r.c.Request(context.Background(), "r", Request{URL: "https://a.example/x", Kind: Text})
	if err != nil || res.Text != "{oops" {
		t.Fatalf("%v %q", err, res.Text)
	}
}

func TestTimeout(t *testing.T) {
	r := newRig(t, testPolicy, false, func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	r.c.o.JSONTimeout = 10 * time.Millisecond
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	kindIs(t, err, Timeout)
	if r.calls.Load() != 4 {
		t.Fatalf("timeouts should be retried: %d calls", r.calls.Load())
	}
}

func TestDeclaredLengthOverCap(t *testing.T) {
	var read atomic.Bool
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		res := resp(200, "{}")
		res.ContentLength = 5000
		res.Body = io.NopCloser(readerFunc(func([]byte) (int, error) { read.Store(true); return 0, io.EOF }))
		return res, nil
	})
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	kindIs(t, err, TooLarge)
	if read.Load() {
		t.Fatal("body was read")
	}
}

func TestStreamedBodyOverCap(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) {
		return resp(200, `"`+strings.Repeat("x", 2000)+`"`), nil
	})
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	kindIs(t, err, TooLarge)
}

func TestFileCapLarger(t *testing.T) {
	body := strings.Repeat("A", 2000)
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) { return resp(200, body), nil })
	_, err := r.c.Request(context.Background(), "r", Request{URL: "https://a.example/x", Kind: Text})
	kindIs(t, err, TooLarge)
	res, err := r.c.Request(context.Background(), "r", Request{URL: "https://a.example/x", Kind: File})
	if err != nil || len(res.Text) != 2000 {
		t.Fatalf("%v %d", err, len(res.Text))
	}
}

// readerFunc adapts a function to io.Reader.
type readerFunc func([]byte) (int, error)

// Read calls the function.
func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// --- validation, headers, redirects --------------------------------------------------------------

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"5", 5 * time.Second, true}, {" 1.5 ", 1500 * time.Millisecond, true}, {"0", 0, true},
		{"Thu, 01 Jan 2026 00:00:10 GMT", 10 * time.Second, true},
		{"Wed, 31 Dec 2025 23:00:00 GMT", 0, true}, // past dates mean "now"
		{"", 0, false}, {"soon", 0, false}, {"-3", 0, false}, {"NaN", 0, false}, {"Inf", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseRetryAfter(c.in, now)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: got %v %v", c.in, got, ok)
		}
	}
}

func TestValidateURL(t *testing.T) {
	hosts := map[string]HostPolicy{"a.example": testPolicy}
	bad := map[string]ErrorKind{
		"not a url":                    InvalidRequest,
		"https:opaque":                 InvalidRequest,
		"/relative":                    InvalidRequest,
		"%zz":                          InvalidRequest,
		"http://a.example/x":           BlockedHost,
		"ftp://a.example/x":            BlockedHost,
		"https://u:p@a.example/x":      BlockedHost,
		"https://a.example:8443/x":     BlockedHost,
		"https://evil.example/x":       BlockedHost,
		"https://a.example.evil.com/x": BlockedHost,
	}
	for in, want := range bad {
		_, err := ValidateURL(in, hosts)
		if KindOf(err) != want {
			t.Errorf("%q: got %v, want %s", in, err, want)
		}
	}
	u, err := ValidateURL("https://A.EXAMPLE:443/x?q=1#frag", hosts)
	if err != nil || u.String() != "https://a.example/x?q=1" {
		t.Fatalf("%v %v", u, err)
	}
}

func TestRequestValidation(t *testing.T) {
	r := newRig(t, testPolicy, false, func(*http.Request) (*http.Response, error) { return resp(200, "{}"), nil })
	b := "x"
	_, err := r.c.Request(context.Background(), "r", Request{URL: "https://a.example/x", Body: &b, Kind: JSON})
	kindIs(t, err, InvalidRequest)
	_, err = r.c.Request(context.Background(), "r", Request{URL: "https://a.example/x", Method: "DELETE", Kind: JSON})
	kindIs(t, err, InvalidRequest)
	_, err = r.c.Request(context.Background(), "r", get("https://evil.example/x"))
	kindIs(t, err, BlockedHost)
	if r.calls.Load() != 0 {
		t.Fatal("invalid request reached the network")
	}
}

func TestHeaders(t *testing.T) {
	var got http.Header
	r := newRig(t, testPolicy, false, func(req *http.Request) (*http.Response, error) {
		got = req.Header.Clone()
		return resp(200, "{}"), nil
	})
	b := "{}"
	_, err := r.c.Request(context.Background(), "r", Request{
		URL: "https://a.example/x", Method: "POST", Body: &b, Kind: JSON,
		Headers: map[string]string{"Content-Type": "application/json", "User-Agent": "spoof", "Cookie": "x=1", "X-Custom": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("User-Agent") != "GeneExplorer/test" || got.Get("Content-Type") != "application/json" ||
		got.Get("Cookie") != "" || got.Get("X-Custom") != "" || got.Get("Accept") != "application/json" {
		t.Fatalf("headers %v", got)
	}
}

func TestRedirects(t *testing.T) {
	r := newRig(t, testPolicy, false, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Host + req.URL.Path {
		case "a.example/ok":
			return resp(302, "", "Location", "https://b.example/target"), nil
		case "b.example/target":
			return resp(200, `"moved"`), nil
		case "a.example/evil":
			return resp(302, "", "Location", "https://evil.example/x"), nil
		case "a.example/downgrade":
			return resp(301, "", "Location", "http://b.example/target"), nil
		case "a.example/loop":
			return resp(302, "", "Location", "/loop"), nil
		}
		return resp(500, ""), nil
	})
	res, err := r.c.Request(context.Background(), "r", get("https://a.example/ok"))
	if err != nil || res.Text != `"moved"` {
		t.Fatalf("%v %q", err, res.Text)
	}
	for _, path := range []string{"/evil", "/downgrade"} {
		_, err = r.c.Request(context.Background(), "r", get("https://a.example"+path))
		kindIs(t, err, BlockedHost)
	}
	_, err = r.c.Request(context.Background(), "r", get("https://a.example/loop"))
	kindIs(t, err, BadResponse)
}

func TestAllowlistPolicy(t *testing.T) {
	// Each host stays below its published or observed limit.
	limits := map[string]float64{"api.ncbi.nlm.nih.gov": 5, "rest.ensembl.org": 15}
	for host, p := range APIHosts {
		if p.RatePerSec <= 0 || p.Burst < 1 || p.MaxConcurrent < 1 || p.TTL <= 0 {
			t.Errorf("%s: bad policy %+v", host, p)
		}
		if l, ok := limits[host]; ok && p.RatePerSec >= l {
			t.Errorf("%s: %v req/s is not below %v", host, p.RatePerSec, l)
		}
	}
}

func TestCheckExternalURL(t *testing.T) {
	ok := []string{"https://www.ncbi.nlm.nih.gov/gene/7157", "https://github.com/reeper316099/GeneExplorer", "https://DOI.org/10.1/x"}
	bad := []string{"http://www.ncbi.nlm.nih.gov/", "https://evil.example/", "https://u:p@github.com/", "javascript:alert(1)",
		"file:///etc/passwd", "https://github.com:8443/", "https://github.com.evil.example/", "%zz", ""}
	for _, s := range ok {
		if _, err := CheckExternalURL(s); err != nil {
			t.Errorf("%q blocked: %v", s, err)
		}
	}
	for _, s := range bad {
		if _, err := CheckExternalURL(s); err == nil {
			t.Errorf("%q allowed", s)
		}
	}
}

// --- cache behaviour -----------------------------------------------------------------------------

func TestServedFromCache(t *testing.T) {
	r := newRig(t, testPolicy, true, func(*http.Request) (*http.Response, error) { return resp(200, `{"v":1}`), nil })
	first, _ := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	second, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	if err != nil || r.calls.Load() != 1 || first.Meta.FromCache || !second.Meta.FromCache || second.Text != `{"v":1}` {
		t.Fatalf("calls %d %+v %+v", r.calls.Load(), first.Meta, second.Meta)
	}
}

func TestRefetchAfterTTLAndForceRefresh(t *testing.T) {
	r := newRig(t, testPolicy, true, func(*http.Request) (*http.Response, error) { return resp(200, "{}"), nil })
	_, _ = r.c.Request(context.Background(), "r", get("https://a.example/x"))
	r.clock.advance(time.Hour + time.Millisecond)
	_, _ = r.c.Request(context.Background(), "r", get("https://a.example/x"))
	if r.calls.Load() != 2 {
		t.Fatalf("after TTL: calls %d", r.calls.Load())
	}
	req := get("https://a.example/x")
	req.ForceRefresh = true
	_, _ = r.c.Request(context.Background(), "r", req)
	if r.calls.Load() != 3 {
		t.Fatalf("force refresh: calls %d", r.calls.Load())
	}
}

func TestStaleWhenNetworkDown(t *testing.T) {
	var down atomic.Bool
	r := newRig(t, testPolicy, true, func(*http.Request) (*http.Response, error) {
		if down.Load() {
			return nil, errors.New("offline")
		}
		return resp(200, `"old"`), nil
	})
	_, _ = r.c.Request(context.Background(), "r", get("https://a.example/x"))
	r.clock.advance(2 * time.Hour)
	down.Store(true)
	res, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	if err != nil || res.Text != `"old"` || !res.Meta.Stale || !res.Meta.FromCache {
		t.Fatalf("%v %+v", err, res.Meta)
	}
}

func TestNotFoundNotHiddenByStale(t *testing.T) {
	var gone atomic.Bool
	r := newRig(t, testPolicy, true, func(*http.Request) (*http.Response, error) {
		if gone.Load() {
			return resp(404, ""), nil
		}
		return resp(200, "{}"), nil
	})
	_, _ = r.c.Request(context.Background(), "r", get("https://a.example/x"))
	r.clock.advance(2 * time.Hour)
	gone.Store(true)
	_, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	kindIs(t, err, NotFound)
}

func TestOfflineMode(t *testing.T) {
	r := newRig(t, testPolicy, true, func(*http.Request) (*http.Response, error) { return resp(200, `"c"`), nil })
	_, _ = r.c.Request(context.Background(), "r", get("https://a.example/x"))
	r.clock.advance(2 * time.Hour)
	r.c.SetOffline(true)
	res, err := r.c.Request(context.Background(), "r", get("https://a.example/x"))
	if err != nil || !res.Meta.Stale || r.calls.Load() != 1 {
		t.Fatalf("%v %+v calls %d", err, res.Meta, r.calls.Load())
	}
	_, err = r.c.Request(context.Background(), "r", get("https://a.example/uncached"))
	if e := kindIs(t, err, NetworkDown); !strings.Contains(e.Message, "Offline") {
		t.Fatalf("message %q", e.Message)
	}
	if !r.c.Status().Offline || r.calls.Load() != 1 {
		t.Fatal("offline mode touched the network")
	}
}

// --- helpers -------------------------------------------------------------------------------------

// waitFor polls cond for up to 2 s.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(time.Millisecond)
	}
}

// waitQueued waits until n requests are queued at the host's limiter.
func waitQueued(t *testing.T, c *Client, host string, n int) {
	t.Helper()
	waitFor(t, func() bool {
		c.mu.Lock()
		l := c.limiters[host]
		c.mu.Unlock()
		if l == nil {
			return false
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.queue) == n
	})
}

// subsOf counts callers attached to shared requests.
func subsOf(c *Client) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, f := range c.inflight {
		n += len(f.subs)
	}
	return n
}
