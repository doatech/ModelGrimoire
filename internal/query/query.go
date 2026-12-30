package query

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxLength is the longest query read, in characters.
const MaxLength = 2000

// MaxTerms is the most words and filters a query holds: each is a condition
// ANDed in, and SQLite's expression depth has a limit.
const MaxTerms = 100

// Options are what compiling needs beside the text: the time "now" is, and
// how kinds and base models are named (the library's vocabulary, kept out of
// this package so it stays pure).
type Options struct {
	Now  time.Time
	Kind func(name string) (id string, ok bool) // a kind as a person names it
	Base func(name string) []string             // the base labels a spelling matches; none for one that says nothing
}

// Compiled is a query as SQL over the models table: a condition and an order,
// with every value from the text a parameter.
type Compiled struct {
	Where string // a boolean expression over models' columns; "1" for every model
	Args  []any  // one for each ? in Where, then in Order
	Order string // what ORDER BY takes
	Sort  string // the sort, as the query named it ("-added" when it named none)
}

// Error says what is wrong with a query and where: the place is in UTF-16
// units, as the page counts the text it marks.
type Error struct {
	Message string
	Start   int
	Length  int
}

func (e *Error) Error() string { return fmt.Sprintf("query at %d: %s", e.Start, e.Message) }

// Keys are the filters, in the order the error for an unknown one lists them.
var Keys = []string{"kind", "base", "path", "root", "state", "source", "format", "prec", "size", "dim", "used",
	"added", "unused", "collection", "is", "has", "hash", "sort"}

// Sorts are the fields sort: takes.
var Sorts = []string{"name", "added", "size", "used", "lastused", "version", "kind", "base"}

// span is a part of the text: byte offsets.
type span struct{ from, to int }

// term is one part of a query: a word, a phrase or a filter, perhaps
// excluded.
type term struct {
	neg    bool
	key    string // "" for a word or phrase
	keyAt  span
	vals   []value
	whole  span
	phrase bool
}

type value struct {
	text   string
	at     span
	quoted bool
}

// compiler holds what Compile is building.
type compiler struct {
	text  string
	opts  Options
	where []string
	args  []any
	sort  string
	sorts int
}

// Compile reads a query (docs/spec.md, § 6 "Searching") and compiles it. A
// query that can't be read is an *Error and compiles to nothing: it is never
// half-applied.
func Compile(text string, opts Options) (Compiled, error) {
	c := &compiler{text: text, opts: opts, sort: "-added"}
	if n := utf8.RuneCountInString(text); n > MaxLength {
		return Compiled{}, c.errAt(span{0, len(text)}, fmt.Sprintf("A query can be at most %d characters long.", MaxLength))
	}
	if !utf8.ValidString(text) {
		return Compiled{}, c.errAt(span{0, len(text)}, "The query contains characters that aren't text.")
	}
	terms, err := c.lex()
	if err != nil {
		return Compiled{}, err
	}
	if len(terms) > MaxTerms {
		over := span{terms[MaxTerms].whole.from, terms[len(terms)-1].whole.to}
		return Compiled{}, c.errAt(over, fmt.Sprintf("A query can have at most %d words and filters.", MaxTerms))
	}
	for _, t := range terms {
		if err := c.term(t); err != nil {
			return Compiled{}, err
		}
	}
	out := Compiled{Where: "1", Args: c.args, Sort: c.sort}
	if len(c.where) > 0 {
		out.Where = strings.Join(c.where, " AND ")
	}
	out.Order = order(c.sort)
	return out, nil
}

// errAt is an *Error for s, placed in UTF-16 units.
func (c *compiler) errAt(s span, msg string) *Error {
	return &Error{Message: msg, Start: units(c.text[:s.from]), Length: units(c.text[s.from:s.to])}
}

func units(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// lex splits the text into terms: words, "quoted phrases" and key:value
// filters, each perhaps after a "-".
func (c *compiler) lex() ([]term, error) {
	s := c.text
	var out []term
	i := 0
	for {
		for i < len(s) && isSpace(s[i:]) {
			_, n := utf8.DecodeRuneInString(s[i:])
			i += n
		}
		if i >= len(s) {
			return out, nil
		}
		t := term{whole: span{from: i}}
		if s[i] == '-' && i+1 < len(s) && !isSpace(s[i+1:]) {
			t.neg = true
			i++
		}
		if s[i] == '"' {
			v, next, err := c.quoted(i)
			if err != nil {
				return nil, err
			}
			t.vals, t.phrase, i = []value{v}, true, next
			if i < len(s) && !isSpace(s[i:]) {
				return nil, c.errAt(span{i, i + 1}, "Leave a space after a quoted phrase.")
			}
			t.whole.to = i
			out = append(out, t)
			continue
		}
		start := i
		for i < len(s) && !isSpace(s[i:]) && s[i] != ':' && s[i] != '"' {
			i++
		}
		if i < len(s) && s[i] == ':' && i > start && isKey(s[start:i]) {
			t.key, t.keyAt = strings.ToLower(s[start:i]), span{start, i}
			i++
			vals, next, err := c.values(i, t.keyAt)
			if err != nil {
				return nil, err
			}
			t.vals, i = vals, next
		} else {
			for i < len(s) && !isSpace(s[i:]) {
				if s[i] == '"' {
					return nil, c.errAt(span{i, i + 1}, "Put a space before the quote that starts a phrase.")
				}
				i++
			}
			t.vals = []value{{text: s[start:i], at: span{start, i}}}
		}
		t.whole.to = i
		out = append(out, t)
	}
}

// isKey says whether a word before a colon is a key's spelling: letters only.
// "C:" or "12:30" is a word.
func isKey(s string) bool {
	for i := 0; i < len(s); i++ {
		if !('a' <= s[i] && s[i] <= 'z' || 'A' <= s[i] && s[i] <= 'Z') {
			return false
		}
	}
	return len(s) > 1
}

func isSpace(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r)
}

// quoted reads "…" starting at the quote at i.
func (c *compiler) quoted(i int) (value, int, error) {
	end := strings.IndexByte(c.text[i+1:], '"')
	if end < 0 {
		return value{}, 0, c.errAt(span{i, len(c.text)}, "A quote isn't closed.")
	}
	to := i + 1 + end
	return value{text: c.text[i+1 : to], at: span{i, to + 1}, quoted: true}, to + 1, nil
}

// values reads a filter's values from i: a|b|"c d", up to a space.
func (c *compiler) values(i int, key span) ([]value, int, error) {
	s := c.text
	var out []value
	for {
		var v value
		switch {
		case i < len(s) && s[i] == '"':
			var err error
			if v, i, err = c.quoted(i); err != nil {
				return nil, 0, err
			}
		default:
			start := i
			for i < len(s) && !isSpace(s[i:]) && s[i] != '|' {
				if s[i] == '"' {
					return nil, 0, c.errAt(span{i, i + 1}, "Quote a whole value: key:\"two words\".")
				}
				i++
			}
			v = value{text: s[start:i], at: span{start, i}}
		}
		if strings.TrimSpace(v.text) == "" {
			at := v.at
			if at.from == at.to {
				at = span{key.from, i}
			}
			name := strings.ToLower(s[key.from:key.to])
			return nil, 0, c.errAt(at, fmt.Sprintf("%s: needs a value%s.", name, example(name)))
		}
		out = append(out, v)
		if i < len(s) && s[i] == '|' {
			i++
			continue
		}
		if i < len(s) && !isSpace(s[i:]) {
			return nil, 0, c.errAt(span{i, i + 1}, "Leave a space after a quoted value.")
		}
		return out, i, nil
	}
}

// examples show each key's values.
var examples = map[string]string{
	"kind": "kind:lora", "base": "base:sdxl", "path": "path:loras/SDXL", "root": "root:Main", "state": "state:missing",
	"source": "source:civitai", "format": "format:gguf", "prec": "prec:fp16", "size": "size:>4gb", "dim": "dim:>=64",
	"used": "used:0", "added": "added:<7d", "unused": "unused:90d", "collection": `collection:"portrait set"`,
	"is": "is:favourite", "has": "has:note", "hash": "hash:9f2c41e0", "sort": "sort:-added",
}

func example(key string) string {
	if e, ok := examples[key]; ok {
		return ", such as " + e
	}
	return ""
}

// term adds one term's condition.
func (c *compiler) term(t term) error {
	if t.key == "" {
		w := Fold(t.vals[0].text)
		if w == "" {
			return nil // punctuation alone says nothing
		}
		cond := "search LIKE ? ESCAPE '\\'"
		if t.neg {
			cond = "search NOT LIKE ? ESCAPE '\\'"
		}
		c.where = append(c.where, cond)
		c.args = append(c.args, "%"+escapeLike(w)+"%")
		return nil
	}
	if t.key == "sort" {
		return c.sortBy(t)
	}
	var alts []string
	var args []any
	for _, v := range t.vals {
		cond, a, err := c.filter(t.key, t.keyAt, v)
		if err != nil {
			return err
		}
		alts = append(alts, cond)
		args = append(args, a...)
	}
	cond := anyOf(alts)
	if t.neg {
		// NULLs count as not matching, so excluding keeps them.
		cond = "NOT coalesce(" + cond + ", 0)"
	}
	c.where = append(c.where, cond)
	c.args = append(c.args, args...)
	return nil
}

func (c *compiler) sortBy(t term) error {
	if t.neg {
		return c.errAt(t.whole, "sort: can't be excluded; sort:-field sorts the other way.")
	}
	if c.sorts++; c.sorts > 1 {
		return c.errAt(t.whole, "Sort by one field at a time.")
	}
	if len(t.vals) > 1 {
		return c.errAt(t.whole, "Sort by one field at a time.")
	}
	v := t.vals[0]
	field := strings.ToLower(strings.TrimPrefix(v.text, "-"))
	for _, s := range Sorts {
		if s == field {
			c.sort = strings.ToLower(v.text)
			return nil
		}
	}
	return c.errAt(v.at, fmt.Sprintf("sort: takes %s, with a - to sort the other way.", strings.Join(Sorts, ", ")))
}

// order is the ORDER BY for a sort, the id last so equal rows keep one order.
func order(sort string) string {
	desc := strings.HasPrefix(sort, "-")
	dir := " ASC"
	if desc {
		dir = " DESC"
	}
	var cols []string
	switch strings.TrimPrefix(sort, "-") {
	case "name":
		cols = []string{"coalesce(nullif(title, ''), name) COLLATE NOCASE" + dir, "name COLLATE NOCASE" + dir}
	case "added":
		cols = []string{"added_ms" + dir}
	case "size":
		cols = []string{"size" + dir}
	case "used":
		cols = []string{"used_count" + dir, "last_used_ms" + dir}
	case "lastused":
		// Its newest picture's time; a model never used comes last either way.
		cols = []string{"last_used_ms IS NULL", "last_used_ms" + dir}
	case "version":
		cols = []string{"version_num IS NULL", "version_num" + dir, "version_name COLLATE NOCASE" + dir}
	case "kind":
		cols = []string{"kind" + dir, "coalesce(nullif(title, ''), name) COLLATE NOCASE"}
	case "base":
		cols = []string{"base = ''", "base COLLATE NOCASE" + dir, "coalesce(nullif(title, ''), name) COLLATE NOCASE"}
	}
	return strings.Join(append(cols, "id"+dir), ", ")
}

// filter is one value of a filter as a condition.
func (c *compiler) filter(key string, keyAt span, v value) (string, []any, error) {
	text := strings.TrimSpace(v.text)
	lower := strings.ToLower(text)
	bad := func(what string) error { return c.errAt(v.at, what) }
	one := func(options ...string) error {
		return bad(fmt.Sprintf("%s: takes %s.", key, strings.Join(options, ", ")))
	}
	switch key {
	case "kind":
		if c.opts.Kind != nil {
			if id, ok := c.opts.Kind(text); ok {
				return "kind = ?", []any{id}, nil
			}
		}
		return "", nil, bad(fmt.Sprintf("“%s” isn't a kind of model.", text))
	case "base":
		var labels []string
		if c.opts.Base != nil {
			labels = c.opts.Base(text)
		}
		if len(labels) == 0 {
			return "", nil, bad(fmt.Sprintf("“%s” isn't a base model.", text))
		}
		args := make([]any, len(labels))
		for i, l := range labels {
			args[i] = l
		}
		return "base COLLATE NOCASE IN (" + strings.TrimSuffix(strings.Repeat("?, ", len(labels)), ", ") + ")", args, nil
	case "path":
		p := strings.Trim(strings.ReplaceAll(text, "\\", "/"), "/")
		if p == "" || strings.Contains(p, "//") {
			return "", nil, bad("path: takes a folder inside a library folder, such as path:loras/SDXL.")
		}
		return "rel_path LIKE ? ESCAPE '\\'", []any{escapeLike(p) + "/%"}, nil
	case "root":
		return "root_id IN (SELECT id FROM roots WHERE label = ?)", []any{text}, nil
	case "state":
		// Literals of our own, not the text: the update index is partial, and
		// SQLite uses one only for a value it can see.
		switch lower {
		case "update":
			return "update_state = 'update'", nil, nil
		case "gone":
			return "update_state = 'gone'", nil, nil
		case "missing":
			return "(state = 'missing' AND offloaded_ms IS NULL)", nil, nil
		case "offloaded":
			return "(state = 'missing' AND offloaded_ms IS NOT NULL)", nil, nil
		case "present":
			return "state = 'present'", nil, nil
		case "unidentified":
			return "(identity IS NULL AND linked IS NULL)", nil, nil
		case "linked":
			// A page the person keeps for it by hand.
			return "linked IS NOT NULL", nil, nil
		}
		return "", nil, one("update", "missing", "offloaded", "unidentified", "linked", "gone", "present")
	case "source":
		switch lower {
		case "civitai", "huggingface", "modelscope", "direct":
			return "source = ?", []any{lower}, nil
		case "none":
			return "source = ''", nil, nil
		}
		return "", nil, one("civitai", "huggingface", "modelscope", "direct", "none")
	case "format":
		switch lower {
		case "safetensors", "gguf", "pickle", "onnx":
			return "format = ?", []any{lower}, nil
		}
		return "", nil, one("safetensors", "gguf", "pickle", "onnx")
	case "prec":
		if !wordish(lower) {
			return "", nil, bad("prec: takes a precision, such as fp16, bf16, fp8, a quantisation like q4_k_m, or mixed.")
		}
		// A mixed file's precision is its lowest type, then the rest
		// ("int8 + bf16"): it is found by the first.
		if lower == "mixed" {
			return "precision LIKE '% + %'", nil, nil
		}
		return "(lower(precision) = ? OR lower(precision) LIKE ? ESCAPE '\\' OR lower(precision) LIKE ? ESCAPE '\\')",
			[]any{lower, escapeLike(lower) + "\\_%", escapeLike(lower) + " + %"}, nil
	case "size":
		return c.compare(key, "size", v, sizeUnits, "a size, such as size:>4gb or size:<=500mb")
	case "dim":
		return c.compare(key, "dim", v, nil, "a number, such as dim:>=64")
	case "used":
		return c.compare(key, "used_count", v, nil, "a number, such as used:0 or used:>10")
	case "added":
		return c.since(v)
	case "unused":
		d, ok := duration(lower)
		if !ok {
			return "", nil, bad("unused: takes a time, such as unused:90d.")
		}
		// Counted from when it was added, as Space's Unused is: a use
		// before then is of a picture made before the model came.
		since := c.opts.Now.Add(-d).UnixMilli()
		return "added_ms < ? AND coalesce(last_used_ms, 0) < ?", []any{since, since}, nil
	case "collection":
		return "id IN (SELECT model_id FROM collection_models WHERE collection_id = (SELECT id FROM collections WHERE name = ?))", []any{text}, nil
	case "is":
		switch lower {
		case "favourite", "favorite":
			return "id IN (SELECT model_id FROM collection_models WHERE collection_id = (SELECT id FROM collections WHERE builtin = 'favourites'))", nil, nil
		case "adult":
			return "coalesce(adult, service_adult) = 1", nil, nil
		case "keep", "remove":
			return "mark = ?", []any{lower}, nil
		case "duplicate":
			// The fingerprints held twice, found once through their index, not
			// looked for model by model; a fingerprint hashes the size too.
			return "fingerprint IN (SELECT fingerprint FROM models WHERE fingerprint IS NOT NULL GROUP BY fingerprint HAVING count(*) > 1)", nil, nil
		case "pickle":
			return "format = 'pickle'", nil, nil
		}
		return "", nil, one("favourite", "adult", "keep", "remove", "duplicate", "pickle")
	case "has":
		switch lower {
		case "note":
			return "note != ''", nil, nil
		case "triggers":
			return "triggers != ''", nil, nil
		case "preview":
			return "(has_preview = 1 OR lead != '')", nil, nil
		case "record":
			return "has_record = 1", nil, nil
		}
		return "", nil, one("note", "triggers", "preview", "record")
	case "hash":
		if len(lower) < 4 || len(lower) > 64 || strings.Trim(lower, "0123456789abcdef") != "" {
			return "", nil, bad("hash: takes the start of a SHA256 or an AutoV2: at least 4 hex digits.")
		}
		// A range looked up first, so the hash's index finds it rather than
		// the order's index walking every model.
		return "id IN (SELECT id FROM models WHERE sha256 >= ? AND sha256 < ?)", []any{lower, lower[:len(lower)-1] + string(lower[len(lower)-1]+1)}, nil
	}
	return "", nil, c.errAt(span{keyAt.from, keyAt.to + 1}, fmt.Sprintf("“%s:” isn't a filter. The filters are %s.", c.text[keyAt.from:keyAt.to],
		strings.Join(Keys, ", ")))
}

// wordish is letters, digits and "_" only.
func wordish(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// escapeLike escapes LIKE's wildcards and its escape.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// sizeUnits are bytes per unit: 1 KB is 1024 bytes, as Windows shows them.
var sizeUnits = map[string]float64{"": 1, "b": 1, "kb": 1 << 10, "mb": 1 << 20, "gb": 1 << 30, "tb": 1 << 40}

// operators, longest first.
var operators = []string{">=", "<=", ">", "<", "="}

// compare is a comparison of a column with a number, in units.
func (c *compiler) compare(key, column string, v value, units map[string]float64, what string) (string, []any, error) {
	op, rest := splitOp(strings.ToLower(strings.TrimSpace(v.text)))
	num, unit := splitNumber(rest)
	scale := 1.0
	if units != nil {
		s, ok := units[unit]
		if !ok {
			num = ""
		}
		scale = s
	} else if unit != "" {
		num = ""
	}
	n, err := strconv.ParseFloat(num, 64)
	if num == "" || err != nil || n < 0 || math.IsInf(n, 0) || n*scale > 1<<62 {
		return "", nil, c.errAt(v.at, fmt.Sprintf("%s: takes %s.", key, what))
	}
	if op == "" {
		op = "="
	}
	return column + " " + op + " ?", []any{int64(math.Round(n * scale))}, nil
}

// since compares when a model was added with a time ago: added:<7d is within
// the last 7 days, added:>1y more than a year ago; without < or >, within.
func (c *compiler) since(v value) (string, []any, error) {
	op, rest := splitOp(strings.ToLower(strings.TrimSpace(v.text)))
	d, ok := duration(rest)
	if !ok {
		return "", nil, c.errAt(v.at, "added: takes a time, such as added:<7d or added:>1y.")
	}
	at := c.opts.Now.Add(-d).UnixMilli()
	// Less time ago is a later time.
	flip := map[string]string{"": ">=", "=": ">=", "<": ">", "<=": ">=", ">": "<", ">=": "<="}
	return "added_ms " + flip[op] + " ?", []any{at}, nil
}

func splitOp(s string) (string, string) {
	for _, op := range operators {
		if rest, ok := strings.CutPrefix(s, op); ok {
			return op, rest
		}
	}
	return "", s
}

// splitNumber splits "4.5gb" into "4.5" and "gb".
func splitNumber(s string) (string, string) {
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// timeUnits are each time unit's length: a month is 30 days, a year 365.
var timeUnits = map[string]time.Duration{"h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour,
	"mo": 30 * 24 * time.Hour, "y": 365 * 24 * time.Hour}

// duration reads "7d", "12h", "3mo", "1.5y".
func duration(s string) (time.Duration, bool) {
	num, unit := splitNumber(s)
	u, ok := timeUnits[unit]
	n, err := strconv.ParseFloat(num, 64)
	if !ok || err != nil || n < 0 || n > 1000 {
		return 0, false
	}
	return time.Duration(n * float64(u)), true
}

// anyOf joins conditions with OR: in a row up to a hundred, and in halves
// above that. SQLite refuses an expression nested more than 1,000 deep, a
// row of n is n deep, and a filter's values within the query's length can be
// 999.
func anyOf(alts []string) string {
	switch {
	case len(alts) == 1:
		return alts[0]
	case len(alts) <= 100:
		return "(" + strings.Join(alts, " OR ") + ")"
	}
	mid := len(alts) / 2
	return "(" + anyOf(alts[:mid]) + " OR " + anyOf(alts[mid:]) + ")"
}
