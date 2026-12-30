package query

// Matching typed text for Search (docs/spec.md § 12, "Search"),
// as the page's core/match.js matches actions, so the two rank alike: the
// text at the start of a word first, then as the initials of words, then
// anywhere. Both are tested on web/static/js/test/match-cases.json.

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// How text matches, best first.
const (
	Start = iota
	Initials
	Anywhere
)

// Match is how typed text matches a text: its rank and where the match
// starts, in characters.
type Match struct {
	Rank int
	At   int
}

func isWordChar(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }

// wordStarts lists where each word of s begins, in bytes: after anything that
// isn't a letter or digit. A word starting past 64 KiB is left out (a name is
// never that long): it can still be matched anywhere.
func wordStarts(s string) []uint16 {
	var out []uint16
	in := false
	for i, r := range s {
		if w := isWordChar(r); w && !in && i <= math.MaxUint16 {
			out = append(out, uint16(i))
			in = true
		} else {
			in = w
		}
	}
	return out
}

// find matches one piece of typed text, at a word's start or anywhere.
func find(q string, x Text) (Match, bool) {
	for _, i := range x.starts {
		if strings.HasPrefix(x.s[i:], q) {
			return Match{Start, x.at(int(i))}, true
		}
	}
	if i := strings.Index(x.s, q); i >= 0 {
		return Match{Anywhere, x.at(i)}, true
	}
	return Match{}, false
}

// Text is a text made ready to be matched many times: lower-cased, its word
// starts found. Search keeps one for every model's name, so it holds the
// text once and each start in two bytes.
type Text struct {
	s      string   // lower-cased, valid UTF-8 (strings.ToLower makes it so)
	starts []uint16 // where its words start, in bytes
}

// NewText makes s ready to be matched.
func NewText(s string) Text {
	t := strings.ToLower(s)
	return Text{t, wordStarts(t)}
}

// Lower is the text, lower-cased.
func (x Text) Lower() string { return x.s }

// at is where byte i is, in characters.
func (x Text) at(i int) int { return utf8.RuneCountInString(x.s[:i]) }

// Typed is typed text made ready to match many texts.
type Typed struct {
	q       string
	letters []rune
	parts   []string
}

// NewTyped makes typed text ready to match.
func NewTyped(typed string) Typed {
	q := strings.ToLower(strings.TrimSpace(typed))
	y := Typed{q: q, letters: []rune(strings.Join(strings.Fields(q), ""))}
	if fields := strings.Fields(q); len(fields) > 1 {
		y.parts = fields
	}
	return y
}

// Empty says nothing was typed: everything matches.
func (y Typed) Empty() bool { return len(y.q) == 0 }

// Match says how typed text matches x.
func (x Text) Match(y Typed) (Match, bool) {
	if len(y.q) == 0 {
		return Match{Start, 0}, true
	}
	whole, ok := find(y.q, x)
	if ok && whole.Rank == Start {
		return whole, true
	}
	// The initials of words, in order: "ml" is "Moonlit Lake".
	if len(y.letters) > 1 {
		n, at := 0, -1
		for _, i := range x.starts {
			if r, _ := utf8.DecodeRuneInString(x.s[i:]); n < len(y.letters) && r == y.letters[n] {
				if n == 0 {
					at = int(i)
				}
				n++
			}
		}
		if n == len(y.letters) {
			return Match{Initials, x.at(at)}, true
		}
	}
	if ok {
		return whole, true
	}
	// Several words typed: each must be found, and the match ranks as its
	// worst.
	if len(y.parts) == 0 {
		return Match{}, false
	}
	m := Match{Rank: Start, At: math.MaxInt}
	for _, p := range y.parts {
		f, ok := find(p, x)
		if !ok {
			return Match{}, false
		}
		m.Rank, m.At = max(m.Rank, f.Rank), min(m.At, f.At)
	}
	return m, true
}
