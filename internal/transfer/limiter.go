package transfer

import (
	"context"
	"math"
	"sync"
	"time"
)

// Limiter is the speed limit: one token bucket shared by every connection of
// every transfer. A connection takes bytes before
// each read. A new rate applies at once, to reads already waiting too.
type Limiter struct {
	mu     sync.Mutex
	rate   float64 // bytes per second; 0 is no limit
	tokens float64
	last   time.Time
	change chan struct{} // closed and replaced when the rate changes
	users  int           // connections reading through it now, of every transfer
}

// NewLimiter returns a limiter with no limit.
func NewLimiter() *Limiter {
	return &Limiter{change: make(chan struct{})}
}

// SetRate sets the limit in bytes per second; 0 or less removes it.
func (l *Limiter) SetRate(rate int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if float64(max(rate, 0)) == l.rate {
		return
	}
	l.rate = float64(max(rate, 0))
	l.tokens = 0
	l.last = time.Now()
	close(l.change)
	l.change = make(chan struct{})
}

// join and leave count the connections sharing the limit, so each knows
// its share.
func (l *Limiter) join() {
	l.mu.Lock()
	l.users++
	l.mu.Unlock()
}

func (l *Limiter) leave() {
	l.mu.Lock()
	l.users--
	l.mu.Unlock()
}

// share is each connection's fair part of the limit, 0 when there is none:
// never 0 under a limit, however many share it, as that would say there is
// none.
func (l *Limiter) share() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rate == 0 {
		return 0
	}
	return max(int64(l.rate)/int64(max(l.users, 1)), 1)
}

// slice is how much one Take hands out: a fiftieth of a second's worth and at
// least 16 KiB, so many connections share the limit in small, fair slices;
// but never more than a connection's share of one second. Each connection's
// turn then comes within a second however low the limit is for their number:
// one that waited longer than the monitor's window for its turn would read
// nothing in it, and be dropped as slow or idle for keeping to the limit.
func (l *Limiter) slice() float64 {
	return math.Floor(max(min(max(l.rate/50, 16<<10), l.rate/float64(max(l.users, 1))), 1))
}

// burst is what an idle limiter saves up: a tenth of a second's worth.
func (l *Limiter) burst() float64 { return max(l.rate/10, l.slice()) }

// Take waits until it may read up to want bytes, and answers how many. A
// slice is taken at once and paid for by waiting: the bucket may go into
// debt, so a connection that wakes late delays the others rather than
// losing bytes the limit allowed, and over time the limit holds exactly. A
// Take that ends before its wait does read nothing, and gives its slice back.
func (l *Limiter) Take(ctx context.Context, want int) (int, error) {
	l.mu.Lock()
	if l.rate == 0 {
		l.mu.Unlock()
		return want, nil
	}
	now := time.Now()
	l.tokens = min(l.tokens+now.Sub(l.last).Seconds()*l.rate, l.burst())
	l.last = now
	n := min(float64(want), l.slice())
	l.tokens -= n
	var wait time.Duration
	if l.tokens < 0 {
		wait = time.Duration(-l.tokens / l.rate * float64(time.Second))
	}
	change := l.change
	l.mu.Unlock()
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-ctx.Done():
			l.mu.Lock()
			if l.change == change { // a new limit started the bucket afresh
				l.tokens += n
			}
			l.mu.Unlock()
			return 0, context.Cause(ctx)
		case <-change: // a new limit applies at once
		case <-t.C:
		}
	}
	return int(n), nil
}
