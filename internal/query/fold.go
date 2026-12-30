// Package query is the library's query language (docs/spec.md, § 6
// "Searching"): it reads a query and compiles it to one SQL statement with
// parameters. It is pure: it takes text and values, never a database or a
// clock.
package query

import (
	"strings"
	"unicode"
)

// folds are letters with accents and their plain spellings. The standard
// library has no Unicode normalisation, so the table is ours: Latin
// letters, where most of people's model names have accents, and Greek and
// Cyrillic ones that are often typed without them. Anything not here is kept
// as it is, lower-cased.
var folds = func() map[rune]string {
	m := map[rune]string{}
	for plain, accented := range map[string]string{
		"a": "àáâãäåāăąǎ", "c": "çćĉċč", "d": "ďđð", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ",
		"i": "ìíîïĩīĭįıǐ", "j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņňŉ", "o": "òóôõöøōŏőǒ",
		"r": "ŕŗř", "s": "śŝşšș", "t": "ţťŧț", "u": "ùúûüũūŭůűųǔǖǘǚǜ", "w": "ŵ", "y": "ýÿŷ",
		"z": "źżž", "ss": "ß", "ae": "æ", "oe": "œ", "th": "þ",
		"α": "ά", "ε": "έ", "η": "ή", "ι": "ίϊΐ", "ο": "ό", "υ": "ύϋΰ", "ω": "ώ", "е": "ё",
	} {
		for _, r := range accented {
			m[r] = plain
		}
	}
	return m
}()

// Fold is s as plain words search it: lower case, without accents, and with
// every run of anything but letters and digits made one space, so
// "Moonlit_Lake-Ü.safetensors" and "moonlit lake u safetensors" are equal.
// The library folds what it stores in a model's search column, and a query
// folds its words, the same way.
func Fold(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		r = unicode.ToLower(r)
		if unicode.Is(unicode.Mn, r) {
			continue // a combining accent, as decomposed text has
		}
		if p, ok := folds[r]; ok {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(p)
			space = false
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		space = false
	}
	return b.String()
}
