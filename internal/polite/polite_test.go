package polite

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// fake answers each request after a while with the next status it is given
// (200 once they run out), noting when each started.
type fake struct {
	mu       sync.Mutex
	took     time.Duration
	answers  []*http.Response
	starts   []time.Time
	inFlight int
	most     int
}

func (f *fake) Do(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.starts = append(f.starts, time.Now())
	f.inFlight++
	f.most = max(f.most, f.inFlight)
	resp := &http.Response{StatusCode: 200, Header: http.Header{}}
	if len(f.answers) > 0 {
		resp, f.answers = f.answers[0], f.answers[1:]
	}
	f.mu.Unlock()
	time.Sleep(f.took)
	f.mu.Lock()
	f.inFlight--
	f.mu.Unlock()
	resp.Body = io.NopCloser(strings.NewReader(""))
	return resp, nil
}

func answer(status int, header ...string) *http.Response {
	h := http.Header{}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return &http.Response{StatusCode: status, Header: h}
}

func all(*url.URL) bool { return true }

func get(t *testing.T, ctx context.Context, c interface {
	Do(*http.Request) (*http.Response, error)
}) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.example/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err == nil {
		resp.Body.Close()
	}
	return resp, err
}

func TestEachServiceIsPacedToItsLimits(t *testing.T) {
	for _, svc := range services {
		service, want := svc.id, svc.limit
		t.Run(service, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fake{took: 2 * time.Second}
				c := New(nil).Client(service, all, f)
				var wg sync.WaitGroup
				for range 10 {
					wg.Go(func() { get(t, t.Context(), c) })
				}
				wg.Wait()
				if f.most != want.AtOnce {
					t.Errorf("%d requests at once, want %d", f.most, want.AtOnce)
				}
				for i := 1; i < len(f.starts); i++ {
					if gap := f.starts[i].Sub(f.starts[i-1]); gap < want.Gap {
						t.Errorf("request %d started %v after the one before, want ≥ %v", i, gap, want.Gap)
					}
				}
			})
		})
	}
}

// A service is one line of the table: paced, named for the "slow down"
// message, and shown by Hosts once, in the table's order.
func TestEveryPacedServiceIsNamedAndShownOnce(t *testing.T) {
	p := New(nil)
	hosts := p.Hosts()
	if len(hosts) != len(services) || len(p.hosts) != len(services) {
		t.Fatalf("%d services, %d paced, %d shown", len(services), len(p.hosts), len(hosts))
	}
	for i, svc := range services {
		if svc.id == "" || svc.name == "" || svc.limit.AtOnce < 1 || svc.limit.Gap <= 0 {
			t.Errorf("service %d is %+v: it needs an id, a name and a limit", i, svc)
		}
		h := p.hosts[svc.id]
		if h == nil || h.label != svc.name || h.limit != svc.limit {
			t.Errorf("%s is paced as %+v", svc.id, h)
		}
		if hosts[i].Host != svc.id || hosts[i].Limit != svc.limit.AtOnce {
			t.Errorf("Hosts()[%d] = %+v, want %s with %d at once", i, hosts[i], svc.id, svc.limit.AtOnce)
		}
	}
	// The order Settings and the status bar show, and the pace of each.
	want := []Host{{Host: "civitai", Limit: 2}, {Host: "huggingface", Limit: 4}, {Host: "modelscope", Limit: 4}}
	if !slices.Equal(hosts, want) {
		t.Errorf("Hosts() = %+v, want %+v", hosts, want)
	}
}

func TestOnlyTheServicesOwnRequestsArePaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{}
		c := New(nil).Client("civitai", func(u *url.URL) bool { return u.Host == "civitai.com" }, f)
		start := time.Now()
		for range 5 {
			get(t, t.Context(), c) // api.example: a CDN, as far as Civitai is concerned
		}
		if time.Since(start) != 0 {
			t.Fatalf("a CDN's requests waited %v", time.Since(start))
		}
		if got := New(nil).Client("direct", all, f); got != f {
			t.Fatal("a service without limits should not be paced")
		}
	})
}

func TestBeingTurnedAwayPausesTheService(t *testing.T) {
	date := time.Date(2000, 1, 1, 0, 0, 40, 0, time.UTC) // synctest's clock starts at 2000-01-01 00:00 UTC
	for _, tc := range []struct {
		name  string
		first *http.Response
		pause time.Duration
	}{
		{"Retry-After seconds", answer(429, "Retry-After", "30"), 30 * time.Second},
		{"Retry-After date", answer(503, "Retry-After", date.Format(http.TimeFormat)), 40 * time.Second},
		{"RateLimit reset", answer(429, "RateLimit", `"api";r=0;t=55`), 55 * time.Second},
		{"no word: 5 s", answer(429), 5 * time.Second},
		{"503: 5 s", answer(503), 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var events []Host
				var mu sync.Mutex
				p := New(func(name string, data any) {
					mu.Lock()
					defer mu.Unlock()
					if name != "host.changed" {
						t.Errorf("event %q", name)
					}
					events = append(events, data.(Host))
				})
				f := &fake{answers: []*http.Response{tc.first}}
				c := p.Client("huggingface", all, f)
				start := time.Now()
				resp, err := get(t, t.Context(), c)
				if err != nil || resp.StatusCode != 200 {
					t.Fatalf("%v %v", resp, err)
				}
				if len(f.starts) != 2 || f.starts[1].Sub(start) != tc.pause {
					t.Fatalf("tried again after %v, want %v", f.starts[len(f.starts)-1].Sub(start), tc.pause)
				}
				waited := false
				for _, e := range events {
					if e.WaitUntil != nil && e.WaitUntil.Equal(start.Add(tc.pause)) && e.Host == "huggingface" && e.Limit == 4 {
						waited = true
					}
				}
				if !waited {
					t.Fatalf("no event told of the wait: %+v", events)
				}
				if h := p.Hosts(); h[1].Host != "huggingface" || h[1].WaitUntil != nil || h[1].InUse != 0 {
					t.Fatalf("after the pause: %+v", h)
				}
			})
		})
	}
}

func TestThePauseHoldsEveryRequestToTheService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := New(nil)
		f := &fake{took: time.Second, answers: []*http.Response{answer(429, "Retry-After", "20")}}
		c := p.Client("civitai", all, f)
		other := &fake{}
		hf := p.Client("huggingface", all, other)
		start := time.Now()
		var wg sync.WaitGroup
		wg.Go(func() { get(t, t.Context(), c) })
		time.Sleep(1500 * time.Millisecond) // the first was turned away at 1 s
		wg.Go(func() { get(t, t.Context(), c) })
		time.Sleep(200 * time.Millisecond)
		get(t, t.Context(), hf)
		if other.starts[0].Sub(start) > 2*time.Second {
			t.Fatal("another service was held up")
		}
		wg.Wait()
		for i, s := range f.starts[1:] {
			if s.Sub(start) < 21*time.Second {
				t.Fatalf("request %d started %v in, during the pause", i+2, s.Sub(start))
			}
		}
	})
}

func TestTheBackOffGrows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var answers []*http.Response
		for range 6 {
			answers = append(answers, answer(429))
		}
		f := &fake{answers: answers}
		c := New(nil).Client("modelscope", all, f)
		resp, err := get(t, t.Context(), c)
		if err != nil || resp.StatusCode != 429 {
			t.Fatalf("after %d tries: %v %v; want the 429", tries, resp, err)
		}
		resp, _ = get(t, t.Context(), c)
		if resp.StatusCode != 429 {
			t.Fatal(resp.StatusCode)
		}
		var gaps []time.Duration
		for i := 1; i < len(f.starts); i++ {
			gaps = append(gaps, f.starts[i].Sub(f.starts[i-1]))
		}
		want := []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second, 120 * time.Second, 120 * time.Second}
		if len(gaps) != len(want) {
			t.Fatalf("gaps %v, want %v", gaps, want)
		}
		for i := range want {
			if gaps[i] != want[i] {
				t.Fatalf("gaps %v, want %v", gaps, want)
			}
		}
	})
}

func TestAWaitPastTheDeadlineIsBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{answers: []*http.Response{answer(429, "Retry-After", "120")}}
		c := New(nil).Client("civitai", all, f)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		start := time.Now()
		_, err := get(t, ctx, c)
		if !apperr.Is(err, apperr.Busy) || !strings.Contains(apperr.From(err).Message, "Civitai") {
			t.Fatalf("got %v, want busy", err)
		}
		if time.Since(start) != 0 {
			t.Fatalf("waited %v before saying so", time.Since(start))
		}
		// A request that can wait does.
		resp, err := get(t, t.Context(), c)
		if err != nil || resp.StatusCode != 200 || time.Since(start) != 120*time.Second {
			t.Fatalf("%v %v after %v", resp, err, time.Since(start))
		}
	})
}

func TestACancelledWaitLetsGoOfItsSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{answers: []*http.Response{answer(429, "Retry-After", "60")}}
		p := New(nil)
		c := p.Client("civitai", all, f)
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			time.Sleep(10 * time.Second)
			cancel()
		}()
		if _, err := get(t, ctx, c); err == nil {
			t.Fatal("a cancelled wait answered")
		}
		synctest.Wait()
		if h := p.Hosts()[0]; h.InUse != 0 || len(p.hosts["civitai"].slots) != 0 {
			t.Fatalf("slots held after a cancel: %+v", h)
		}
	})
}

// Requests under way when the service turns one away are turned away too:
// the burst is one strike, not four, so the pause is the first step's.
func TestABurstTurnedAwayIsOneStrike(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{took: time.Second, answers: []*http.Response{answer(429), answer(429), answer(429), answer(429)}}
		c := New(nil).Client("huggingface", all, f)
		start := time.Now()
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() { get(t, t.Context(), c) })
		}
		wg.Wait()
		// The four tries again start once the burst's pause ends: about 5 s
		// after the first was turned away, not 120.
		for i, s := range f.starts[4:] {
			if in := s.Sub(start); in < 6*time.Second || in > 10*time.Second {
				t.Fatalf("try again %d started %v in; want about 6 s", i+1, in)
			}
		}
	})
}

// Requests waiting out a long pause hold no slot, so a lookup that can't
// wait as long finds one and says the service is busy at once.
func TestALookupDuringAPauseIsBusyAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &fake{answers: []*http.Response{answer(429, "Retry-After", "120"), answer(429, "Retry-After", "120")}}
		p := New(nil)
		c := p.Client("civitai", all, f) // two at once
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { get(t, t.Context(), c) }) // no deadline: they wait
		}
		time.Sleep(time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		start := time.Now()
		if _, err := get(t, ctx, c); !apperr.Is(err, apperr.Busy) || time.Since(start) != 0 {
			t.Fatalf("got %v after %v; want busy at once", err, time.Since(start))
		}
		if h := p.Hosts()[0]; h.InUse != 0 || len(p.hosts["civitai"].slots) != 0 {
			t.Fatalf("slots held through the pause: %+v", h)
		}
		wg.Wait()
	})
}

// An answer during a pause, to a request sent before it began, clears the
// strikes; one turned away after it starts them again at one. It found
// none, and read the back-off's step before the first (index -1), a panic
// in whatever goroutine asked, a transfer's among them.
func TestATurnAwayAfterAnAnswerDuringAPauseIsAStrike(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Sent 250 ms apart, answered a second later, in this order.
		f := &fake{took: time.Second, answers: []*http.Response{answer(503), answer(200), answer(503)}}
		c := New(nil).Client("huggingface", all, f)
		codes := make([]int, 3)
		var wg sync.WaitGroup
		for i := range 3 {
			wg.Go(func() {
				if resp, err := get(t, t.Context(), c); err == nil {
					codes[i] = resp.StatusCode
				}
			})
		}
		wg.Wait()
		if !slices.Equal(codes, []int{200, 200, 200}) {
			t.Fatalf("answers %v, want each 200 once tried again", codes)
		}
	})
}
