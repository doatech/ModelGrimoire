package query

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// matchText says how typed text matches text, as Search asks it.
func matchText(typed, text string) (Match, bool) {
	return NewText(text).Match(NewTyped(typed))
}

// The page ranks actions and the server models, collections and folders;
// both pass the same cases (core/match.js, test/match.test.js).
func TestMatchingAsThePageDoes(t *testing.T) {
	b, err := os.ReadFile("../../web/static/js/test/match-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Query, Text string
		Rank        *int
		At          int
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		m, ok := matchText(c.Query, c.Text)
		switch {
		case c.Rank == nil && ok:
			t.Errorf("%q in %q: %+v, want no match", c.Query, c.Text, m)
		case c.Rank != nil && (!ok || m.Rank != *c.Rank || m.At != c.At):
			t.Errorf("%q in %q: %+v %v, want rank %d at %d", c.Query, c.Text, m, ok, *c.Rank, c.At)
		}
	}
}

// A word starting past 64 KiB isn't a word start, but is still found.
func TestAWordFarIntoALongTextIsFoundAnywhere(t *testing.T) {
	text := strings.Repeat("x", 70000) + " moon"
	if m, ok := matchText("moon", text); !ok || m.Rank != Anywhere || m.At != 70001 {
		t.Fatalf("%+v %v", m, ok)
	}
	if m, ok := matchText("moon", "lake moon"); !ok || m.Rank != Start || m.At != 5 {
		t.Fatalf("%+v %v", m, ok)
	}
}
