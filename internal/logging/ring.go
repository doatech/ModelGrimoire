package logging

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Entry is one log line as the Log panel shows it.
type Entry struct {
	Seq       uint64            `json:"seq"`
	Time      time.Time         `json:"time"`
	Level     string            `json:"level"`
	Component string            `json:"component,omitempty"`
	Message   string            `json:"message"`
	Attrs     map[string]string `json:"attrs,omitempty"`
}

// Ring keeps the last lines of the log, already redacted, for the Log panel.
type Ring struct {
	mu       sync.Mutex
	entries  []Entry
	next     int  // where the next entry goes
	full     bool // entries has wrapped
	seq      uint64
	onAppend func(Entry)
}

// NewRing keeps the last size lines.
func NewRing(size int) *Ring { return &Ring{entries: make([]Entry, size)} }

// OnAppend sets a function called with each new entry, under the ring's lock so
// entries leave in sequence order (the page drops one older than what it has).
// The app uses it to publish log lines as events. It must not log or block.
func (r *Ring) OnAppend(fn func(Entry)) {
	r.mu.Lock()
	r.onAppend = fn
	r.mu.Unlock()
}

func (r *Ring) add(e Entry) {
	r.mu.Lock()
	r.seq++
	e.Seq = r.seq
	r.entries[r.next] = e
	r.next = (r.next + 1) % len(r.entries)
	if r.next == 0 {
		r.full = true
	}
	if r.onAppend != nil {
		r.onAppend(e)
	}
	r.mu.Unlock()
}

// After returns the kept entries with a sequence number above seq, oldest
// first.
func (r *Ring) After(seq uint64) []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Entry
	start, n := 0, r.next
	if r.full {
		start, n = r.next, len(r.entries)
	}
	for i := range n {
		e := r.entries[(start+i)%len(r.entries)]
		if e.Seq > seq {
			out = append(out, e)
		}
	}
	return out
}

// handler returns a slog handler that records into the ring.
func (r *Ring) handler(level slog.Level) slog.Handler {
	return &ringHandler{ring: r, level: level}
}

type ringHandler struct {
	ring   *Ring
	level  slog.Level
	attrs  []slog.Attr
	groups []string
}

func (h *ringHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.level }

func (h *ringHandler) Handle(_ context.Context, rec slog.Record) error {
	// UTC with milliseconds, as the API sends every time (docs/api.md).
	e := Entry{Time: rec.Time.UTC().Truncate(time.Millisecond), Level: strings.ToLower(rec.Level.String()), Message: rec.Message}
	add := func(a slog.Attr) {
		key := a.Key
		if len(h.groups) > 0 {
			key = strings.Join(h.groups, ".") + "." + key
		}
		if key == "component" {
			e.Component = a.Value.String()
			return
		}
		if e.Attrs == nil {
			e.Attrs = map[string]string{}
		}
		e.Attrs[key] = a.Value.String()
	}
	for _, a := range h.attrs {
		add(a)
	}
	rec.Attrs(func(a slog.Attr) bool { add(a); return true })
	h.ring.add(e)
	return nil
}

func (h *ringHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	out := *h
	out.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	return &out
}

func (h *ringHandler) WithGroup(name string) slog.Handler {
	out := *h
	out.groups = append(append([]string(nil), h.groups...), name)
	return &out
}
