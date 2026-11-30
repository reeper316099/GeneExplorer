package netclient

import (
	"context"
	"math"
	"sync"
	"time"
)

// Priority orders queued requests: user requests go before prefetch requests.
type Priority string

// The two priorities.
const (
	User     Priority = "user"
	Prefetch Priority = "prefetch"
)

// Clock is the time source; tests swap in a virtual clock.
type Clock interface {
	Now() time.Time
	// Sleep waits d, or returns ctx.Err() early if ctx ends.
	Sleep(ctx context.Context, d time.Duration) error
}

// realClock is the wall clock.
type realClock struct{}

// Now returns the wall-clock time.
func (realClock) Now() time.Time { return time.Now() }

// Sleep waits d or until ctx ends.
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// waiter is one queued request.
type waiter struct {
	priority Priority
	seq      uint64
	ready    chan struct{} // closed when the request may start
}

// limiter is the token bucket, concurrency cap and two-level priority queue for one host.
type limiter struct {
	policy HostPolicy
	clock  Clock

	mu          sync.Mutex
	tokens      float64
	lastRefill  time.Time
	active      int
	pumping     bool
	seq         uint64
	pausedUntil time.Time
	queue       []*waiter
}

// newLimiter starts with a full bucket.
func newLimiter(p HostPolicy, c Clock) *limiter {
	return &limiter{policy: p, clock: c, tokens: p.Burst, lastRefill: c.Now()}
}

// acquire blocks until a token and a concurrency slot are free, then returns the release function.
func (l *limiter) acquire(ctx context.Context, p Priority) (func(), error) {
	if ctx.Err() != nil {
		return nil, errCancelled()
	}
	w := &waiter{priority: p, ready: make(chan struct{})}
	l.mu.Lock()
	w.seq = l.seq
	l.seq++
	l.queue = append(l.queue, w)
	l.kick()
	l.mu.Unlock()

	select {
	case <-w.ready:
		return l.release, nil
	case <-ctx.Done():
		l.mu.Lock()
		select {
		case <-w.ready: // started at the same moment: hand the slot straight back
			l.mu.Unlock()
			l.release()
		default:
			l.remove(w)
			l.mu.Unlock()
		}
		return nil, errCancelled()
	}
}

// release frees a concurrency slot.
func (l *limiter) release() {
	l.mu.Lock()
	l.active--
	l.kick()
	l.mu.Unlock()
}

// pauseFor stops all sends to this host for d (the server asked us to back off).
func (l *limiter) pauseFor(d time.Duration) {
	l.mu.Lock()
	if until := l.clock.Now().Add(d); until.After(l.pausedUntil) {
		l.pausedUntil = until
	}
	l.mu.Unlock()
}

// remove drops a waiter from the queue (caller holds the lock).
func (l *limiter) remove(w *waiter) {
	for i, q := range l.queue {
		if q == w {
			l.queue = append(l.queue[:i], l.queue[i+1:]...)
			return
		}
	}
}

// next pops the first user request, else the oldest prefetch (caller holds the lock).
func (l *limiter) next() *waiter {
	best := -1
	for i, w := range l.queue {
		if best < 0 {
			best = i
			continue
		}
		b := l.queue[best]
		if (w.priority == User && b.priority != User) || (w.priority == b.priority && w.seq < b.seq) {
			best = i
		}
	}
	w := l.queue[best]
	l.queue = append(l.queue[:best], l.queue[best+1:]...)
	return w
}

// kick starts the pump goroutine if it is not running (caller holds the lock).
func (l *limiter) kick() {
	if !l.pumping {
		l.pumping = true
		go l.pump()
	}
}

// pump hands out tokens to queued requests until the queue is empty or the concurrency cap is hit.
func (l *limiter) pump() {
	l.mu.Lock()
	for len(l.queue) > 0 && l.active < l.policy.MaxConcurrent {
		now := l.clock.Now()
		if now.Before(l.pausedUntil) {
			d := l.pausedUntil.Sub(now)
			l.mu.Unlock()
			_ = l.clock.Sleep(context.Background(), d)
			l.mu.Lock()
			continue
		}
		// Refill: tokens += elapsed seconds * rate, capped at the burst size.
		l.tokens = math.Min(l.policy.Burst, l.tokens+now.Sub(l.lastRefill).Seconds()*l.policy.RatePerSec)
		l.lastRefill = now
		if l.tokens < 1 {
			d := time.Duration(math.Ceil((1 - l.tokens) / l.policy.RatePerSec * float64(time.Second)))
			l.mu.Unlock()
			_ = l.clock.Sleep(context.Background(), d)
			l.mu.Lock()
			continue
		}
		w := l.next()
		l.tokens--
		l.active++
		close(w.ready)
	}
	l.pumping = false
	l.mu.Unlock()
}
