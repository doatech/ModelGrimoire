package query

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)

// opts names a few kinds and bases, as the library does with layout and
// classify.
var opts = Options{
	Now: now,
	Kind: func(s string) (string, bool) {
		switch strings.ToLower(s) {
		case "lora", "lycoris", "loras":
			return "lora", true
		case "checkpoint", "ckpt":
			return "checkpoint", true
		case "diffusion_model", "unet":
			return "diffusion_model", true
		}
		return "", false
	},
	Base: func(s string) []string {
		switch strings.ToLower(s) {
		case "sdxl":
			return []string{"SDXL"}
		case "flux1":
			return []string{"Flux.1", "Flux.1 D"}
		}
		return nil
	},
}

func TestQueriesCompile(t *testing.T) {
	day := int64(24 * time.Hour / time.Millisecond)
	for _, tc := range []struct {
		q, where, sort string
		args           []any
	}{
		{"", "1", "-added", nil},
		{"  moon  ", "search LIKE ? ESCAPE '\\'", "-added", []any{"%moon%"}},
		{"Moon LAKE", "search LIKE ? ESCAPE '\\' AND search LIKE ? ESCAPE '\\'", "-added", []any{"%moon%", "%lake%"}},
		{`"moonlit lake" -night`, "search LIKE ? ESCAPE '\\' AND search NOT LIKE ? ESCAPE '\\'", "-added", []any{"%moonlit lake%", "%night%"}},
		{"Ünïcödé_100%", "search LIKE ? ESCAPE '\\'", "-added", []any{"%unicode 100%"}},
		{"kind:lora base:sdxl", "kind = ? AND base COLLATE NOCASE IN (?)", "-added", []any{"lora", "SDXL"}},
		{"kind:LyCORIS|ckpt", "(kind = ? OR kind = ?)", "-added", []any{"lora", "checkpoint"}},
		{"base:flux1", "base COLLATE NOCASE IN (?, ?)", "-added", []any{"Flux.1", "Flux.1 D"}},
		{"-kind:lora", "NOT coalesce(kind = ?, 0)", "-added", []any{"lora"}},
		{"path:loras/SDXL", "rel_path LIKE ? ESCAPE '\\'", "-added", []any{`loras/SDXL/%`}},
		{`path:"my_loras\100%/"`, "rel_path LIKE ? ESCAPE '\\'", "-added", []any{`my\_loras/100\%/%`}},
		{`root:"Big Drive"`, "root_id IN (SELECT id FROM roots WHERE label = ?)", "-added", []any{"Big Drive"}},
		{"state:update|missing|unidentified", "(update_state = 'update' OR (state = 'missing' AND offloaded_ms IS NULL) OR (identity IS NULL AND linked IS NULL))", "-added", nil},
		{"state:linked", "linked IS NOT NULL", "-added", nil},
		{"size:>4gb", "size > ?", "-added", []any{int64(4 << 30)}},
		{"size:<=500mb", "size <= ?", "-added", []any{int64(500 << 20)}},
		{"size:>1.5GB", "size > ?", "-added", []any{int64(3 << 29)}},
		{"dim:>=64", "dim >= ?", "-added", []any{int64(64)}},
		{"used:0", "used_count = ?", "-added", []any{int64(0)}},
		{"added:<7d", "added_ms > ?", "-added", []any{now.UnixMilli() - 7*day}},
		{"added:>1y", "added_ms < ?", "-added", []any{now.UnixMilli() - 365*day}},
		{"unused:90d", "added_ms < ? AND coalesce(last_used_ms, 0) < ?", "-added", []any{now.UnixMilli() - 90*day, now.UnixMilli() - 90*day}},
		{`collection:"portrait set"`, "id IN (SELECT model_id FROM collection_models WHERE collection_id = (SELECT id FROM collections WHERE name = ?))", "-added", []any{"portrait set"}},
		{"prec:fp8", "(lower(precision) = ? OR lower(precision) LIKE ? ESCAPE '\\' OR lower(precision) LIKE ? ESCAPE '\\')", "-added", []any{"fp8", `fp8\_%`, "fp8 + %"}},
		{"prec:mixed", "precision LIKE '% + %'", "-added", nil},
		{"hash:9F2C41E0", "id IN (SELECT id FROM models WHERE sha256 >= ? AND sha256 < ?)", "-added", []any{"9f2c41e0", "9f2c41e1"}},
		{"hash:abcf", "id IN (SELECT id FROM models WHERE sha256 >= ? AND sha256 < ?)", "-added", []any{"abcf", "abcg"}},
		{"sort:name", "1", "name", nil},
		{"sort:-lastused", "1", "-lastused", nil},
		{"moon sort:-size", "search LIKE ? ESCAPE '\\'", "-size", []any{"%moon%"}},
		{"12:30 C:", "search LIKE ? ESCAPE '\\' AND search LIKE ? ESCAPE '\\'", "-added", []any{"%12 30%", "%c%"}},
		{"!!! moon", "search LIKE ? ESCAPE '\\'", "-added", []any{"%moon%"}}, // punctuation alone says nothing
	} {
		t.Run(tc.q, func(t *testing.T) {
			c, err := Compile(tc.q, opts)
			if err != nil {
				t.Fatal(err)
			}
			if c.Where != tc.where || c.Sort != tc.sort || !slices.Equal(c.Args, tc.args) {
				t.Fatalf("Compile = %q %v sort %q\nwant      %q %v sort %q", c.Where, c.Args, c.Sort, tc.where, tc.args, tc.sort)
			}
		})
	}
}

func TestEverySortHasAnOrder(t *testing.T) {
	for _, s := range Sorts {
		for _, dir := range []string{"", "-"} {
			c, err := Compile("sort:"+dir+s, opts)
			if err != nil || c.Order == "" || !strings.HasSuffix(c.Order, "id ASC") && !strings.HasSuffix(c.Order, "id DESC") {
				t.Errorf("sort:%s%s: %q %v", dir, s, c.Order, err)
			}
		}
	}
	if c, _ := Compile("", opts); c.Order != "added_ms DESC, id DESC" {
		t.Errorf("default order %q", c.Order)
	}
}

func TestAQueryThatCantBeReadSaysWhereAndWhy(t *testing.T) {
	for _, tc := range []struct {
		q, at, msg string
	}{
		{"moon colour:red", "colour:", "isn't a filter"},
		{"kind:spaceship", "spaceship", "isn't a kind"},
		{"kind:", "kind:", "needs a value, such as kind:lora"},
		{"kind: lora", "kind:", "needs a value"},
		{"kind:lora|", "kind:lora|", "needs a value"},
		{"base:nothing", "nothing", "isn't a base model"},
		{`moon "lake`, `"lake`, "isn't closed"},
		{`kind:"lora`, `"lora`, "isn't closed"},
		{`moon"lake`, `"`, "Put a space before the quote"},
		{`"moon"lake`, `l`, "Leave a space"},
		{"size:big", "big", "size: takes a size"},
		{"size:>4pb", ">4pb", "size: takes a size"},
		{"size:-4gb", "-4gb", "size: takes a size"},
		{"dim:>64kb", ">64kb", "dim: takes a number"},
		{"added:yesterday", "yesterday", "added: takes a time"},
		{"unused:90", "90", "unused: takes a time"},
		{"state:lost", "lost", "state: takes update, missing"},
		{"is:nice", "nice", "is: takes favourite"},
		{"has:everything", "everything", "has: takes note"},
		{"hash:xyz123", "xyz123", "at least 4 hex digits"},
		{"hash:abc", "abc", "at least 4 hex digits"},
		{"sort:colour", "colour", "sort: takes name"},
		{"sort:name sort:size", "sort:size", "one field at a time"},
		{"-sort:name", "-sort:name", "can't be excluded"},
		{"path:/", "/", "a folder inside"},
		{"prec:fp%16", "fp%16", "prec: takes a precision"},
		{"ünï kind:x", "x", "isn't a kind"}, // places count UTF-16 units
	} {
		t.Run(tc.q, func(t *testing.T) {
			_, err := Compile(tc.q, opts)
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("err = %v", err)
			}
			want := units(tc.q[:strings.LastIndex(tc.q, tc.at)])
			if e.Start != want || e.Length != units(tc.at) || !strings.Contains(e.Message, tc.msg) {
				t.Fatalf("error %q at %d+%d; want %q at %d+%d", e.Message, e.Start, e.Length, tc.msg, want, units(tc.at))
			}
		})
	}
	if _, err := Compile(strings.Repeat("a", MaxLength+1), opts); err == nil {
		t.Fatal("a query over the limit")
	}
	if _, err := Compile("moon \xff", opts); err == nil {
		t.Fatal("a query that isn't text")
	}
	words := strings.Repeat("a ", MaxTerms)
	if _, err := Compile(words, opts); err != nil {
		t.Fatalf("%d words: %v", MaxTerms, err)
	}
	var e *Error
	if _, err := Compile(words+"b c", opts); !errors.As(err, &e) || e.Start != 2*MaxTerms || e.Length != 3 {
		t.Fatalf("over the most words: %v", err)
	}
}

// FuzzQuery reads any text: it never panics, and a query it compiles has a
// parameter for every placeholder and nothing from the text in its SQL.
func FuzzQuery(f *testing.F) {
	for _, s := range []string{"kind:lora base:sdxl moon", `collection:"portrait set" -"night sky"`, "size:>4gb|<=500mb sort:-size",
		"added:<7d unused:90d used:0 dim:>=64", "path:loras/SDXL hash:9f2c41e0 is:favourite has:note -state:missing",
		`"unclosed`, "kind:", "a|b:c\"d", "-", "sort:-name"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := Compile(s, opts)
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Start < 0 || e.Length < 0 || e.Start+e.Length > units(s) {
				t.Fatalf("error %#v for %q", err, s)
			}
			return
		}
		sql := c.Where + " " + c.Order
		if n := strings.Count(sql, "?"); n != len(c.Args) {
			t.Fatalf("%d placeholders, %d args, for %q: %s", n, len(c.Args), s, sql)
		}
		for _, bad := range []string{";", "--", "/*"} {
			if strings.Contains(sql, bad) {
				t.Fatalf("%q in the SQL for %q: %s", bad, s, sql)
			}
		}
	})
}
