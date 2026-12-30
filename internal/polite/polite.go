// Package polite paces the requests made to services' APIs, so Model
// Grimoire stays a good guest (docs/spec.md, § 4 "Being polite to services").
//
// Each service has a number of requests that may be under way at once and a
// gap between their starts. A 429 or 503 answer pauses every request to that
// service: for Retry-After, or Hugging Face's RateLimit reset, or else 5, 15,
// 45, then 120 s. Downloads from a CDN aren't paced; a service says which of
// its requests are its own API's.
package polite

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
)

// Limit is how hard one service may be asked.
type Limit struct {
	AtOnce int           // requests under way at once
	Gap    time.Duration // between the starts of two requests
}

// services is every service that is paced, in the order the page shows them:
// its id (package source's constant), its name for people and its limit.
// Hosts and the pacer's table are built from it, so a service added here is
// paced, named and shown.
var services = []struct {
	id, name string
	limit    Limit
}{
	{"civitai", "Civitai", Limit{AtOnce: 2, Gap: 500 * time.Millisecond}},
	{"huggingface", "Hugging Face", Limit{AtOnce: 4, Gap: 250 * time.Millisecond}},
	{"modelscope", "ModelScope", Limit{AtOnce: 4, Gap: 250 * time.Millisecond}},
}

// backoff is how long a service is left alone after it asks us to slow down
// without saying for how long: 5, 15, 45 s, then every 120 s.
var backoff = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second, 120 * time.Second}

// tries is how often a request the service turned away is sent in all.
const tries = 3

// Host is what the page shows of a service: requests in use against its
// limit, and the end of a pause (docs/api.md, "Events": host.changed).
type Host struct {
	Host      string     `json:"host"`
	InUse     int        `json:"inUse"`
	Limit     int        `json:"limit"`
	WaitUntil *time.Time `json:"waitUntil"`
}

// Pacer paces every service's requests.
type Pacer struct {
	publish func(event string, data any)

	mu    sync.Mutex
	hosts map[string]*host
}

type host struct {
	name    string // the service's id
	label   string // its name for people
	limit   Limit
	slots   chan struct{} // capacity AtOnce: a request holds one while under way
	inUse   int
	next    time.Time // the earliest the next request may start
	paused  time.Time // no request starts before this
	strikes int       // turned away in a row, for the back-off
}

// New returns a pacer that announces each change of a service's state
// through publish (the event hub's Publish), or nothing when it is nil.
func New(publish func(event string, data any)) *Pacer {
	if publish == nil {
		publish = func(string, any) {}
	}
	p := &Pacer{publish: publish, hosts: map[string]*host{}}
	for _, s := range services {
		p.hosts[s.id] = &host{name: s.id, label: s.name, limit: s.limit, slots: make(chan struct{}, s.limit.AtOnce)}
	}
	return p
}

// Hosts says how each service stands, for GET /api/hosts.
func (p *Pacer) Hosts() []Host {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Host, 0, len(p.hosts))
	for _, s := range services {
		out = append(out, p.state(p.hosts[s.id], time.Now()))
	}
	return out
}

// state is h as the page sees it; p.mu is held.
func (p *Pacer) state(h *host, now time.Time) Host {
	s := Host{Host: h.name, InUse: h.inUse, Limit: h.limit.AtOnce}
	if h.paused.After(now) {
		t := h.paused.UTC()
		s.WaitUntil = &t
	}
	return s
}

// announce publishes h's state; p.mu is held.
func (p *Pacer) announce(h *host) {
	p.publish("host.changed", p.state(h, time.Now()))
}

// Client is c for service: the requests own says are the service's API's are
// paced, the rest (its CDN) go straight through. A service with no limits is
// not paced at all.
func (p *Pacer) Client(service string, own func(*url.URL) bool, c httpx.Doer) httpx.Doer {
	h := p.hosts[service]
	if h == nil {
		return c
	}
	return client{p: p, h: h, own: own, next: c}
}

type client struct {
	p    *Pacer
	h    *host
	own  func(*url.URL) bool
	next httpx.Doer
}

// Do sends req when the service may be asked. Turned away with a 429 or 503,
// it pauses the service and tries again after the pause, up to 3 times in
// all; then the last answer is the caller's. A wait longer than ctx allows
// fails at once with apperr.Busy, which may pass by itself.
func (c client) Do(req *http.Request) (*http.Response, error) {
	if !c.own(req.URL) || req.Body != nil && req.Body != http.NoBody {
		return c.next.Do(req)
	}
	for try := 1; ; try++ {
		if err := c.p.take(req.Context(), c.h); err != nil {
			return nil, err
		}
		resp, err := c.next.Do(req)
		turnedAway := err == nil && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable)
		c.p.give(c.h, resp, turnedAway)
		if !turnedAway || try == tries {
			return resp, err
		}
		resp.Body.Close()
	}
}

// take waits out a pause, then for a free slot and the service's next turn,
// and holds the slot. A slot is never held through a pause: a request that
// can't wait as long must find one free to say the service is busy.
func (p *Pacer) take(ctx context.Context, h *host) error {
	for {
		if err := p.waitPause(ctx, h); err != nil {
			return err
		}
		select {
		case h.slots <- struct{}{}:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
		for {
			now := time.Now()
			p.mu.Lock()
			if h.paused.After(now) { // paused while this waited: wait again, without the slot
				p.mu.Unlock()
				<-h.slots
				break
			}
			if !h.next.After(now) {
				h.next = now.Add(h.limit.Gap)
				h.inUse++
				p.announce(h)
				p.mu.Unlock()
				return nil
			}
			at := h.next
			p.mu.Unlock()
			if err := sleep(ctx, at.Sub(now)); err != nil {
				<-h.slots
				return err
			}
		}
	}
}

// waitPause waits until h isn't paused; a pause that outlasts ctx's deadline
// fails at once with apperr.Busy, which may pass by itself.
func (p *Pacer) waitPause(ctx context.Context, h *host) error {
	for {
		now := time.Now()
		p.mu.Lock()
		at := h.paused
		p.mu.Unlock()
		if !at.After(now) {
			return nil
		}
		if d, ok := ctx.Deadline(); ok && d.Before(at) {
			return apperr.New(apperr.Busy, fmt.Sprintf("%s asked Model Grimoire to slow down. Trying again in %d s.",
				h.label, int(math.Ceil(at.Sub(now).Seconds()))))
		}
		if err := sleep(ctx, at.Sub(now)); err != nil {
			return err
		}
	}
}

// sleep waits d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// give hands back the slot, and pauses the service when it turned the request
// away, or clears its strikes when it didn't. Requests turned away during a
// pause were sent with the one that began it: they count as one strike, so a
// burst doesn't climb the back-off at once. One answered meanwhile clears the
// strikes, and one turned away after it is the first again.
func (p *Pacer) give(h *host, resp *http.Response, turnedAway bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	h.inUse--
	<-h.slots
	now := time.Now()
	if turnedAway {
		if !h.paused.After(now) || h.strikes == 0 {
			h.strikes++
		}
		wait, ok := waitFor(resp.Header, now)
		if !ok {
			wait = backoff[min(h.strikes-1, len(backoff)-1)]
		}
		if until := now.Add(wait); until.After(h.paused) {
			h.paused = until
		}
	} else if resp != nil {
		h.strikes = 0
	}
	// The page ends a pause by itself at waitUntil: no event marks its end.
	p.announce(h)
}

// rateLimit reads the reset of Hugging Face's RateLimit header:
// `"api";r=0;t=55` is 55 s.
var rateLimit = regexp.MustCompile(`(?:^|;)\s*t=(\d{1,6})\s*(?:;|$)`)

// waitFor is how long an answer asks to be left alone: Retry-After, else
// RateLimit's reset. At most a day, whatever it says.
func waitFor(h http.Header, now time.Time) (time.Duration, bool) {
	if d, ok := httpx.RetryAfter(h, now); ok {
		return min(d, 24*time.Hour), true
	}
	if m := rateLimit.FindStringSubmatch(h.Get("RateLimit")); m != nil {
		s, _ := strconv.Atoi(m[1])
		return min(time.Duration(s)*time.Second, 24*time.Hour), true
	}
	return 0, false
}
