package library

import (
	"cmp"
	"context"
	"slices"
	"strings"
)

// TreeRoot is a library folder in the side pane's tree, with the models in
// it and below.
type TreeRoot struct {
	ID      string       `json:"id"`
	Label   string       `json:"label"`
	Main    bool         `json:"main"`
	Count   int64        `json:"count"`
	Size    int64        `json:"size"`
	Folders []TreeFolder `json:"folders"`
}

// TreeFolder is a folder holding models, itself or below.
type TreeFolder struct {
	Name    string       `json:"name"`
	Path    string       `json:"path"` // inside its root, with forward slashes
	Count   int64        `json:"count"`
	Size    int64        `json:"size"`
	Folders []TreeFolder `json:"folders"`
}

// treeQuery counts the models in each folder: dir is each path up to its last
// slash, grouped through its index (store/migrations/0023_baseline.sql).
const treeQuery = `SELECT root_id, dir, count(*), sum(size) FROM models GROUP BY root_id, dir`

// Tree is the library folders and the folders in them that hold models, each
// with the count and size of what is in it and below: from one query over
// the models, never a walk. Missing models count, as they are listed.
// Folders whose names differ only in case are one.
func (l *Library) Tree(ctx context.Context) ([]TreeRoot, error) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := l.db.Read().QueryContext(ctx, treeQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type node struct {
		f    TreeFolder
		kids map[string]*node
	}
	tops := map[string]*node{}
	totals := map[string][2]int64{}
	for rows.Next() {
		var root, dir string
		var count, size int64
		if err := rows.Scan(&root, &dir, &count, &size); err != nil {
			return nil, err
		}
		t := totals[root]
		totals[root] = [2]int64{t[0] + count, t[1] + size}
		if tops[root] == nil {
			tops[root] = &node{kids: map[string]*node{}}
		}
		at, p := tops[root], ""
		for name := range strings.SplitSeq(strings.TrimSuffix(dir, "/"), "/") {
			if name == "" {
				continue
			}
			if p != "" {
				p += "/"
			}
			p += name
			k := strings.ToLower(name)
			next := at.kids[k]
			if next == nil {
				next = &node{f: TreeFolder{Name: name, Path: p}, kids: map[string]*node{}}
				at.kids[k] = next
			}
			next.f.Count += count
			next.f.Size += size
			at = next
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var build func(n *node) []TreeFolder
	build = func(n *node) []TreeFolder {
		out := []TreeFolder{}
		for _, k := range n.kids {
			f := k.f
			f.Folders = build(k)
			out = append(out, f)
		}
		slices.SortFunc(out, func(a, b TreeFolder) int {
			return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
		})
		return out
	}
	out := []TreeRoot{}
	for _, r := range roots {
		t := TreeRoot{ID: r.ID, Label: r.Label, Main: r.Main, Count: totals[r.ID][0], Size: totals[r.ID][1], Folders: []TreeFolder{}}
		if n := tops[r.ID]; n != nil {
			t.Folders = build(n)
		}
		out = append(out, t)
	}
	return out, nil
}
