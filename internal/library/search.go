package library

// Search's models, collections and folders (docs/spec.md § 12, "Search"),
// ranked as the page ranks actions (query.Text.Match).

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/query"
)

// SearchLimit is the most of each Search is given.
const SearchLimit = 50

// SearchModel is a model as Search offers it.
type SearchModel struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"` // what is matched: its title, else its file's name without the extension
	Version string `json:"version"`
	Kind    string `json:"kind"`
	Base    string `json:"base"`
	Folder  Folder `json:"folder"`
	// What its row shows beside its name, as the Library's does: whether it
	// has a picture, and is adult (covered), its status and the newer
	// version's name (Model's fields).
	Preview bool   `json:"preview"`
	Adult   bool   `json:"adult"`
	Status  string `json:"status"`
	Newer   string `json:"newer"`
}

// SearchFolder is a folder holding models, as Search offers it.
type SearchFolder struct {
	Folder
	Count int64 `json:"count"`
	Size  int64 `json:"size"` // its models' bytes, its subfolders' too
}

// SearchResult is what Search is given, each list best first.
type SearchResult struct {
	Models      []SearchModel  `json:"models"`
	Collections []Collection   `json:"collections"`
	Folders     []SearchFolder `json:"folders"`
}

// Search's scopes: what is looked for.
const (
	ScopeAll         = "all"
	ScopeModels      = "models"
	ScopeCollections = "collections"
	ScopeFolders     = "folders"
)

// ranked keeps the items whose text matches typed, best first: by how they
// match, then where, then by text; at most SearchLimit. Nothing typed keeps
// their order.
func ranked[T any](items []T, typed string, text func(T) string) []T {
	return rankedReady(items, query.NewTyped(typed), func(it T) query.Text { return query.NewText(text(it)) })
}

// rankedReady is ranked over texts made ready to match. It keeps the best
// SearchLimit as it goes, so a letter matching 20,000 names sorts none of
// them: most are no better than the last kept, which one comparison tells.
func rankedReady[T any](items []T, typed query.Typed, text func(T) query.Text) []T {
	if typed.Empty() {
		return slices.Clone(items[:min(len(items), SearchLimit)])
	}
	type hit struct {
		i     int
		m     query.Match
		lower string
	}
	// Earlier items win ties: they come in their own order (newest first).
	worse := func(a, b hit) bool {
		return cmp.Or(cmp.Compare(a.m.Rank, b.m.Rank), cmp.Compare(a.m.At, b.m.At), strings.Compare(a.lower, b.lower), cmp.Compare(a.i, b.i)) > 0
	}
	best := make([]hit, 0, SearchLimit)
	for i, it := range items {
		t := text(it)
		m, ok := t.Match(typed)
		if !ok {
			continue
		}
		h := hit{i, m, t.Lower()}
		if len(best) == SearchLimit {
			if !worse(best[len(best)-1], h) {
				continue
			}
			best = best[:len(best)-1]
		}
		at, _ := slices.BinarySearchFunc(best, h, func(a, b hit) int {
			if worse(a, b) {
				return 1
			}
			return -1
		})
		best = slices.Insert(best, at, h)
	}
	out := make([]T, len(best))
	for k, h := range best {
		out[k] = items[h.i]
	}
	return out
}

// Search finds the models, collections and folders typed text matches, in
// scope ("all" for each). Nothing typed gives the newest models.
func (l *Library) Search(ctx context.Context, typed, scope string) (SearchResult, error) {
	out := SearchResult{Models: []SearchModel{}, Collections: []Collection{}, Folders: []SearchFolder{}}
	if scope == ScopeAll || scope == ScopeModels {
		names, err := l.searchNames(ctx)
		if err != nil {
			return out, err
		}
		best := rankedReady(names, query.NewTyped(typed), func(n searchName) query.Text { return n.text })
		if out.Models, err = l.searchModels(ctx, best); err != nil {
			return out, err
		}
	}
	if scope == ScopeAll || scope == ScopeCollections {
		list, err := l.Collections(ctx)
		if err != nil {
			return out, err
		}
		out.Collections = ranked(list, typed, func(c Collection) string { return c.Name })
	}
	if scope == ScopeAll || scope == ScopeFolders {
		tree, err := l.Tree(ctx)
		if err != nil {
			return out, err
		}
		var folders []SearchFolder
		var walk func(root string, fs []TreeFolder)
		walk = func(root string, fs []TreeFolder) {
			for _, f := range fs {
				folders = append(folders, SearchFolder{Folder{Root: root, Path: f.Path}, f.Count, f.Size})
				walk(root, f.Folders)
			}
		}
		for _, r := range tree {
			walk(r.ID, r.Folders)
		}
		out.Folders = ranked(folders, typed, func(f SearchFolder) string { return f.Path })
	}
	return out, nil
}

// searchName is a model's name made ready to match: about 100 bytes, kept
// for every model.
type searchName struct {
	id, added int64
	text      query.Text
}

// namesCache keeps every model's name made ready to match, newest first:
// matching 20,000 names takes milliseconds, reading them tens. It is read
// whole once; after that, the models changed since are read again, one batch
// at a time, as Search next looks.
type namesCache struct {
	mu      sync.Mutex
	ready   bool
	names   []searchName
	changed map[int64]bool // read again before the next look
	removed map[int64]bool
}

// rereadAll is how many changed models make reading every name cheaper than
// reading those.
const rereadAll = 5000

// modelsWritten announces the models a committed write changed or removed:
// every model event goes out here, after Search's names hear of it, so
// a look after the event sees the change.
func (l *Library) modelsWritten(changed, removed []int64) {
	l.modelsChanged(changed, removed)
	l.countsChanged()
	l.forgetUndo(removed)
	if len(removed) > 0 {
		l.hub.Publish("models.removed", map[string][]int64{"ids": removed})
	}
	if len(changed) > 0 {
		l.hub.Publish("models.changed", map[string][]int64{"ids": changed})
	}
}

// modelsChanged marks the names of models changed or removed to be read again.
func (l *Library) modelsChanged(changed, removed []int64) {
	c := &l.names
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ready {
		return
	}
	for _, id := range changed {
		c.changed[id] = true
	}
	for _, id := range removed {
		c.removed[id] = true
	}
	if len(c.changed)+len(c.removed) > rereadAll {
		c.ready = false // read whole next time
	}
}

// searchNames are every model's name, newest first, ready to match.
func (l *Library) searchNames(ctx context.Context) ([]searchName, error) {
	c := &l.names
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ready {
		names, err := l.readNames(ctx, `1`)
		if err != nil {
			return nil, err
		}
		c.names, c.ready, c.changed, c.removed = names, true, map[int64]bool{}, map[int64]bool{}
		return c.names, nil
	}
	if len(c.changed)+len(c.removed) == 0 {
		return c.names, nil
	}
	ids := make([]int64, 0, len(c.changed))
	for id := range c.changed {
		ids = append(ids, id)
	}
	list, _ := json.Marshal(ids)
	fresh, err := l.readNames(ctx, `id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, err
	}
	byID := map[int64]searchName{}
	for _, n := range fresh {
		byID[n.id] = n
	}
	// Rows changed are replaced, rows gone (or changed and gone since) left
	// out, new rows added; then newest first again.
	kept := c.names[:0:0]
	for _, n := range c.names {
		switch {
		case c.removed[n.id]:
		case c.changed[n.id]:
			if f, ok := byID[n.id]; ok {
				kept = append(kept, f)
				delete(byID, n.id)
			}
		default:
			kept = append(kept, n)
		}
	}
	for _, n := range byID {
		kept = append(kept, n)
	}
	slices.SortFunc(kept, func(a, b searchName) int { return cmp.Or(cmp.Compare(b.added, a.added), cmp.Compare(b.id, a.id)) })
	c.names, c.changed, c.removed = kept, map[int64]bool{}, map[int64]bool{}
	return c.names, nil
}

// readNames reads the names of the models where says, newest first.
func (l *Library) readNames(ctx context.Context, where string, args ...any) ([]searchName, error) {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id, added_ms, title, name FROM models WHERE `+where+`
		ORDER BY added_ms DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := []searchName{}
	for rows.Next() {
		var n searchName
		var title, file string
		if err := rows.Scan(&n.id, &n.added, &title, &file); err != nil {
			return nil, err
		}
		name := modelName(title, file)
		n.text = query.NewText(name)
		names = append(names, n)
	}
	return names, rows.Err()
}

// searchModels reads what Search shows of the models named, in their
// order.
func (l *Library) searchModels(ctx context.Context, names []searchName) ([]SearchModel, error) {
	out := make([]SearchModel, 0, len(names))
	if len(names) == 0 {
		return out, nil
	}
	ids := make([]int64, len(names))
	for i, n := range names {
		ids[i] = n.id
	}
	list, _ := json.Marshal(ids)
	rows, err := l.db.Read().QueryContext(ctx, `SELECT `+modelColumns+` FROM models WHERE id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := map[int64]SearchModel{}
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return nil, err
		}
		byID[m.ID] = SearchModel{ID: m.ID, Name: m.Name, Version: m.Version, Kind: m.Kind, Base: m.Base, Folder: m.Folder,
			Preview: m.Preview, Adult: m.Adult, Status: m.Status, Newer: m.Newer}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if m, ok := byID[id]; ok { // gone since the names were read: left out
			out = append(out, m)
		}
	}
	return out, nil
}
