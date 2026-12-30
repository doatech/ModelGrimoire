package transfer

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// Source gives transfer the link to a file's bytes. It is how transfer stays
// apart from services (docs/architecture.md, "Packages"): queue hands it one
// backed by a service, which resolves the service's redirects by hand.
type Source interface {
	// Link answers a fresh link that serves the bytes directly, with the
	// headers to send to it (a token only for the service's own host).
	Link(ctx context.Context) (Link, error)
}

// Link is where to fetch the bytes from.
type Link struct {
	URL    string
	Header http.Header
	// expires is when the link stops working, as its query says (expiry);
	// zero when it doesn't. Tests set it to a link's life.
	expires time.Time
}

// expiry reads when a signed link stops working, from its query: S3's
// X-Amz-Date and X-Amz-Expires, CloudFront's Expires, exp, or Azure's se.
// The zero time means it doesn't say.
func expiry(raw string) time.Time {
	u, err := url.Parse(raw)
	if err != nil {
		return time.Time{}
	}
	q := u.Query()
	get := func(k string) string {
		for key, v := range q {
			if strings.EqualFold(key, k) && len(v) > 0 {
				return v[0]
			}
		}
		return ""
	}
	if d := get("X-Amz-Date"); d != "" {
		t, err := time.Parse("20060102T150405Z", d)
		secs, err2 := strconv.Atoi(get("X-Amz-Expires"))
		if err == nil && err2 == nil {
			return t.Add(time.Duration(secs) * time.Second)
		}
	}
	for _, k := range []string{"Expires", "exp"} {
		if v := get(k); v != "" {
			if secs, err := strconv.ParseInt(v, 10, 64); err == nil && secs > 1e9 {
				return time.Unix(secs, 0)
			}
		}
	}
	if v := get("se"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return t
		}
	}
	return time.Time{}
}

// renewAhead is how long before a link expires it is renewed: a minute, or a
// quarter of its life for short ones.
func renewAhead(got, expires time.Time) time.Duration {
	return min(time.Minute, expires.Sub(got)/4)
}

// links holds the current link. One connection renews it while the others
// wait for the answer and reuse it (docs/spec.md, § 4).
type links struct {
	src     Source
	backoff func(n int) time.Duration // the wait after the nth failed renewal in a row

	mu      sync.Mutex
	cur     Link
	got     time.Time // when cur was fetched
	gen     int       // rises with every renewal
	renewal chan struct{}
	err     error     // the last renewal's failure, for those who waited on it
	fails   int       // renewals failed in a row
	retryAt time.Time // a link due isn't renewed again before this, after a failure
	fetched int       // fetches finished, so a connection that slept knows one failed meanwhile

	// The download's count of failed renewals (docs/spec.md, § 4): max in a
	// row, with no byte arriving meanwhile, end it. 0 for no limit.
	max     int
	arrived func() int64 // the download's bytes read so far
	run     int          // renewals failed since the run began
	since   int64        // arrived when it began
}

// get returns the current link and its generation, fetching the first.
func (l *links) get(ctx context.Context) (Link, int, error) {
	l.mu.Lock()
	if l.gen > 0 && l.renewal == nil {
		defer l.mu.Unlock()
		return l.cur, l.gen, nil
	}
	l.mu.Unlock()
	return l.renew(ctx, 0)
}

// renew fetches a fresh link, unless one newer than gen has been fetched
// meanwhile. Callers pass the generation of the link that failed them.
func (l *links) renew(ctx context.Context, gen int) (Link, int, error) {
	l.mu.Lock()
	for {
		if l.gen > gen && l.renewal == nil {
			defer l.mu.Unlock()
			return l.cur, l.gen, nil
		}
		if l.renewal == nil {
			// After a failure the service is asked again only after its
			// backoff, however many connections want a link: the count is
			// spent as slowly at 64 connections as at 1.
			d := time.Until(l.retryAt)
			if d <= 0 {
				break
			}
			seen := l.fetched
			l.mu.Unlock()
			timer := time.NewTimer(d)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return Link{}, 0, context.Cause(ctx)
			}
			l.mu.Lock()
			// Another connection asked meanwhile and failed: that failure is
			// this one's too, not a reason to sleep through the next backoff.
			if l.fetched != seen && l.err != nil && l.gen <= gen {
				err := l.err
				l.mu.Unlock()
				return Link{}, 0, err
			}
			continue
		}
		wait := l.renewal
		l.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return Link{}, 0, context.Cause(ctx)
		}
		l.mu.Lock()
		if l.err != nil && l.gen <= gen {
			err := l.err
			l.mu.Unlock()
			return Link{}, 0, err
		}
	}
	done := make(chan struct{})
	l.renewal = done
	l.mu.Unlock()

	link, err := l.src.Link(ctx)
	if err == nil && link.expires.IsZero() {
		link.expires = expiry(link.URL)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.renewal = nil
	l.fetched++
	close(done)
	l.err = err
	if err != nil {
		if ctx.Err() == nil {
			l.fails++
			l.retryAt = time.Now().Add(l.backoff(l.fails))
			if l.spent() {
				err = apperr.Wrap(err, CodeKeptFailing, "The service kept failing to give a link to the file, so the download stopped. Model Grimoire will try again later.")
				l.err = err
			}
		}
		return Link{}, 0, err
	}
	l.cur, l.got = link, time.Now()
	// One that says it expired before it came was signed by a clock this
	// one is ahead of: when it stops working can't be told from here, and
	// it is renewed when it fails, not on every tick of the monitor.
	if !l.cur.expires.After(l.got) {
		l.cur.expires = time.Time{}
	}
	l.gen++
	l.fails, l.retryAt, l.run = 0, time.Time{}, 0
	return l.cur, l.gen, nil
}

// spent counts a failed renewal and reports whether the download has spent
// its attempts: max in a row with no byte arriving since the first. A byte
// means the download is progressing, and the count starts again.
func (l *links) spent() bool {
	if l.max <= 0 {
		return false
	}
	var now int64
	if l.arrived != nil {
		now = l.arrived()
	}
	if l.run == 0 || now != l.since {
		l.run, l.since = 0, now
	}
	l.run++
	return l.run >= l.max
}

// due reports whether the current link expires soon enough to renew now,
// and a renewal that failed has waited its backoff: the service is asked
// again after Backoff, not on every tick of the monitor.
func (l *links) due(now time.Time) (int, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.gen == 0 || l.renewal != nil || l.cur.expires.IsZero() || now.Before(l.retryAt) {
		return l.gen, false
	}
	return l.gen, now.After(l.cur.expires.Add(-renewAhead(l.got, l.cur.expires)))
}

// renewedAt is when the link in use was fetched.
func (l *links) renewedAt() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.got
}
