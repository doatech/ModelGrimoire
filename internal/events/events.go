// Package events is the in-process publish/subscribe hub behind the UI's event
// stream (docs/api.md, "Events").
//
// Every event gets the next sequence number of this run. Events carry the new
// state of a thing, not a change to it, so applying one twice is harmless; that
// is what lets the page load a snapshot and then apply events newer than it.
// Publishing never blocks: a subscriber whose buffer is full is dropped, and it
// reconnects and reloads.
package events

import (
	"encoding/json"
	"sync"
)

// Event is one published event, its data already encoded.
type Event struct {
	Seq  uint64          `json:"seq"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// Hub fans events out to subscribers.
type Hub struct {
	mu   sync.Mutex
	run  string
	seq  uint64
	subs map[*Subscription]struct{}
}

// New returns a hub for one run of the app; run identifies the run to pages,
// which reload everything when it changes.
func New(run string) *Hub {
	return &Hub{run: run, subs: map[*Subscription]struct{}{}}
}

// Run is the run id given to New.
func (h *Hub) Run() string { return h.run }

// Seq is the sequence number of the last event published.
func (h *Hub) Seq() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seq
}

// Publish encodes data and sends it to every subscriber. It must not be called
// with a lock held that a subscriber's reader might need, and it never logs, so
// the log may publish its own lines.
func (h *Hub) Publish(typ string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		// Event data is always our own types; failing to encode one is a bug.
		panic("events: encoding " + typ + ": " + err.Error())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	ev := Event{Seq: h.seq, Type: typ, Data: raw}
	for s := range h.subs {
		select {
		case s.c <- ev:
		default:
			h.drop(s)
		}
	}
}

// Subscription receives events published after it was made.
type Subscription struct {
	hub  *Hub
	c    chan Event
	seq  uint64
	once sync.Once
}

// Subscribe starts receiving events into a buffer of size events. The returned
// Seq is the last sequence number before the subscription: every later event
// arrives on C.
func (h *Hub) Subscribe(size int) *Subscription {
	s := &Subscription{hub: h, c: make(chan Event, size)}
	h.mu.Lock()
	defer h.mu.Unlock()
	s.seq = h.seq
	h.subs[s] = struct{}{}
	return s
}

// C delivers events. It is closed when the subscription ends: by Close, or
// because the subscriber fell behind (the reader should tell its page to
// reload).
func (s *Subscription) C() <-chan Event { return s.c }

// Seq is the hub's sequence number when the subscription started.
func (s *Subscription) Seq() uint64 { return s.seq }

// Close ends the subscription.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.drop(s)
}

// drop removes s; h.mu must be held.
func (h *Hub) drop(s *Subscription) {
	s.once.Do(func() {
		delete(h.subs, s)
		close(s.c)
	})
}
