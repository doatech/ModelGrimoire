package library

import (
	"context"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// names lists the views' names, as Views lists them.
func (f *fixture) names(t *testing.T) string {
	t.Helper()
	views, err := f.l.Views(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, v := range views {
		out = append(out, v.Name)
	}
	return strings.Join(out, ", ")
}

func (f *fixture) view(t *testing.T, v NewView) View {
	t.Helper()
	added, err := f.l.AddView(context.Background(), v)
	if err != nil {
		t.Fatalf("adding view %q: %v", v.Name, err)
	}
	return added
}

func TestViewsAreListedByName(t *testing.T) {
	f := newFixture(t)
	f.view(t, NewView{Name: "Updates", Query: "state:update"})
	c := f.view(t, NewView{Name: "  checkpoints "})
	f.view(t, NewView{Name: "SDXL LoRAs", Query: "kind:lora base:sdxl"})
	if c.Name != "checkpoints" {
		t.Fatalf("the name isn't tidied: %+v", c)
	}
	if got := f.names(t); got != "checkpoints, SDXL LoRAs, Updates" {
		t.Fatalf("views: %s", got)
	}
}

// The old UI's tabs: an unsaved view an older build kept as a tab isn't
// listed, counted, changed or removed, and goes when the library is
// recovered at start; a saved one stays, out of its tab.
func TestAnOlderBuildsTabsGo(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.exec(t, `INSERT INTO views (id, name, query, saved, tab_position, created_ms) VALUES
		(1, 'All models', '', 0, 0, 0), (2, 'LoRAs', 'kind:lora', 1, 1, 0), (3, 'Updates', 'state:update', 1, NULL, 0)`)
	if got := f.names(t); got != "LoRAs, Updates" {
		t.Fatalf("before: %s", got)
	}
	if _, err := f.l.ChangeView(ctx, 1, ViewChange{Name: ptrTo("x")}); !apperr.Is(err, apperr.NotFound) {
		t.Errorf("an unsaved view was changed: %v", err)
	}
	if err := f.l.RemoveView(ctx, 1); !apperr.Is(err, apperr.NotFound) {
		t.Errorf("an unsaved view was removed: %v", err)
	}
	if err := f.l.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	var unsaved, tabs int
	if err := f.db.Read().QueryRow(`SELECT count(*) FILTER (WHERE saved = 0), count(tab_position) FROM views`).Scan(&unsaved, &tabs); err != nil {
		t.Fatal(err)
	}
	if unsaved != 0 || tabs != 0 || f.names(t) != "LoRAs, Updates" {
		t.Fatalf("after: %d unsaved, %d tabs, %s", unsaved, tabs, f.names(t))
	}
}

func TestViewsAreChecked(t *testing.T) {
	f := newFixture(t)
	for name, v := range map[string]NewView{
		"no name":      {Name: " "},
		"a long name":  {Name: strings.Repeat("x", 61)},
		"a long query": {Name: "Q", Query: strings.Repeat("q", 2001)},
		"too long ":    {Name: strings.Repeat("é", 61)},
		// The database measures a name up to its first NUL.
		"a NUL":               {Name: "\x00"},
		"a NUL inside":        {Name: "a\x00b"},
		"a control character": {Name: "one\ttwo"},
	} {
		_, err := f.l.AddView(context.Background(), v)
		if e := apperr.From(err); e == nil || e.Code != apperr.Invalid || (v.Query == "" && e.Field != "name") {
			t.Errorf("%s: %v, want invalid", name, err)
		}
	}
	if got := f.names(t); got != "" {
		t.Errorf("views were added: %s", got)
	}
}
