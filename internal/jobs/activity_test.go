package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func (f *fixture) activity(t *testing.T, before int64, limit int) []Entry {
	t.Helper()
	got, err := f.r.Activity(context.Background(), before, limit)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f *fixture) note(t *testing.T, text string, ref Ref) Entry {
	t.Helper()
	e, err := f.r.AddActivity(context.Background(), "test", text, ref)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func texts(entries []Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Text)
	}
	return out
}

func TestActivityKeepsThirtyDaysAndAThousandEntries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		for i := range keepMax + 5 {
			f.note(t, fmt.Sprintf("entry %d", i+1), nil)
		}
		got := f.activity(t, 0, keepMax)
		if len(got) != keepMax || got[0].Text != "entry 1005" || got[keepMax-1].Text != "entry 6" {
			t.Fatalf("%d entries, from %q to %q", len(got), got[0].Text, got[len(got)-1].Text)
		}
		if older := f.activity(t, got[keepMax-1].ID, 10); len(older) != 0 {
			t.Fatalf("entries beyond %d kept: %q", keepMax, texts(older))
		}

		time.Sleep(20 * 24 * time.Hour)
		f.note(t, "day 20", nil)
		time.Sleep(11 * 24 * time.Hour)
		f.note(t, "day 31", nil)
		if got := texts(f.activity(t, 0, keepMax)); len(got) != 2 || got[0] != "day 31" || got[1] != "day 20" {
			t.Fatalf("after 31 days: %q", got)
		}
	})
}

func TestActivityPagesNewestFirstAndIsAnnounced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		f.note(t, "one", nil)
		two := f.note(t, "two", Ref{"download": 12})
		f.note(t, "three", nil)

		page := f.activity(t, 0, 2)
		if got := texts(page); len(got) != 2 || got[0] != "three" || got[1] != "two" {
			t.Fatalf("first page %q", got)
		}
		if page[1].Ref["download"] != 12 || page[0].Ref != nil || !page[1].Time.Equal(two.Time) {
			t.Fatalf("entries %+v", page)
		}
		if got := texts(f.activity(t, page[1].ID, 2)); len(got) != 1 || got[0] != "one" {
			t.Fatalf("next page %q", got)
		}

		var announced []string
		for range 3 {
			ev := <-f.sub.C()
			if ev.Type != "activity.added" {
				t.Fatalf("event %s", ev.Type)
			}
			announced = append(announced, string(ev.Data))
		}
		var e Entry
		if err := json.Unmarshal([]byte(announced[1]), &e); err != nil || e.ID != two.ID || e.Text != "two" {
			t.Fatalf("event %s", announced[1])
		}
		if want := `"ref":{"download":12}`; !strings.Contains(announced[1], want) || !strings.Contains(announced[0], `"ref":null`) {
			t.Fatalf("events %q", announced)
		}
	})
}

func TestActivityNeedsAKindAndAText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := start(t)
		if _, err := f.r.AddActivity(context.Background(), "", "text", nil); err == nil {
			t.Error("an entry without a kind was added")
		}
		if _, err := f.r.AddActivity(context.Background(), "test", "", nil); err == nil {
			t.Error("an entry without a text was added")
		}
	})
}
