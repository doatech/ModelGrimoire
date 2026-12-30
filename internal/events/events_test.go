package events

import (
	"sync"
	"testing"
)

func TestSubscribersGetLaterEventsInOrder(t *testing.T) {
	h := New("run1")
	h.Publish("before", 0)
	s := h.Subscribe(8)
	defer s.Close()
	if s.Seq() != 1 {
		t.Fatalf("subscription seq = %d, want 1", s.Seq())
	}
	h.Publish("a", map[string]int{"id": 1})
	h.Publish("b", map[string]int{"id": 2})
	for i, want := range []string{"a", "b"} {
		ev := <-s.C()
		if ev.Type != want || ev.Seq != uint64(i+2) {
			t.Fatalf("event %d = %+v", i, ev)
		}
	}
	select {
	case ev := <-s.C():
		t.Fatalf("unexpected event %+v", ev)
	default:
	}
	if h.Seq() != 3 || h.Run() != "run1" {
		t.Fatalf("seq = %d, run = %q", h.Seq(), h.Run())
	}
}

func TestSlowSubscriberIsDroppedNotWaitedFor(t *testing.T) {
	h := New("r")
	slow := h.Subscribe(2)
	fast := h.Subscribe(16)
	for i := range 5 {
		h.Publish("tick", i)
	}
	n := 0
	for range slow.C() {
		n++
	}
	if n != 2 {
		t.Fatalf("slow subscriber got %d events before being dropped, want 2", n)
	}
	if len(fast.C()) != 5 {
		t.Fatalf("fast subscriber has %d events, want 5", len(fast.C()))
	}
	fast.Close()
	fast.Close() // closing twice is fine
}

func TestEncodesData(t *testing.T) {
	h := New("r")
	s := h.Subscribe(1)
	h.Publish("download.progress", struct {
		ID        int   `json:"id"`
		DoneBytes int64 `json:"doneBytes"`
	}{12, 4620000000})
	if got := string((<-s.C()).Data); got != `{"id":12,"doneBytes":4620000000}` {
		t.Fatalf("data = %s", got)
	}
}

func TestPublishUnencodableDataPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want a panic")
		}
	}()
	New("r").Publish("bad", make(chan int))
}

func TestConcurrentPublishAndSubscribe(t *testing.T) {
	h := New("r")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 200 {
				h.Publish("x", i)
			}
		})
		wg.Go(func() {
			for range 50 {
				s := h.Subscribe(4)
				s.Close()
			}
		})
	}
	wg.Wait()
	if h.Seq() != 800 {
		t.Fatalf("seq = %d, want 800", h.Seq())
	}
}
