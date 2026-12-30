package tend

// Where the space goes (docs/spec.md, § 7): the bytes the library's present
// models hold, by library folder, kind, base model and folder, then the
// largest files. Each is summed by the database through an index, never a
// walk; a hard link's bytes count once, with the first of its names.

import (
	"cmp"
	"context"
	"database/sql"
	"path"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/library"
)

// foldersShown and largestShown are how many of the largest folders and files
// Where answers; the folders' rest is summed.
const (
	foldersShown = 50
	largestShown = 20
)

// Use is how many models and how many bytes.
type Use struct {
	Count int   `json:"count"`
	Size  int64 `json:"size"`
}

// Share is a part of the library and what it holds: a library folder (Root,
// with its Label), a kind, a base model ("" for none) or a folder.
type Share struct {
	Use
	Root   string          `json:"root,omitempty"`
	Label  string          `json:"label,omitempty"`
	Kind   string          `json:"kind,omitempty"`
	Base   *string         `json:"base,omitempty"`
	Folder *library.Folder `json:"folder,omitempty"`
	Place  string          `json:"place,omitempty"` // a folder's, for showing only
}

// Largest is one of the largest files.
type Largest struct {
	ID     int64          `json:"id"`
	Name   string         `json:"name"`
	Folder library.Folder `json:"folder"`
	Place  string         `json:"place"`
	Kind   string         `json:"kind"`
	Size   int64          `json:"size"`
	// Title, Preview and Used are the model's, as the Library's rows show
	// it: its title ("" for none), whether it has a picture, how many of the
	// person's pictures used it.
	Title   string `json:"title"`
	Preview bool   `json:"preview"`
	Used    int64  `json:"used"`
}

// Where is where the library's bytes are.
type Where struct {
	Total   Use       `json:"total"`
	Roots   []Share   `json:"roots"`
	Kinds   []Share   `json:"kinds"`
	Bases   []Share   `json:"bases"`
	Folders []Share   `json:"folders"` // the largest, most first
	Rest    Use       `json:"rest"`    // the other folders, together
	Largest []Largest `json:"largest"`
}

// byKindBase sums the present models by kind and base from one covering
// index (models_present_kind_base): no row is read. byFolder sums them by
// folder through models_present_dir, which holds only the present models;
// dir is virtual, so each of their rows is read to work it out.
const (
	byKindBase = `SELECT kind, base, count(*), sum(size) FROM models WHERE state = 'present' GROUP BY kind, base`
	byFolder   = `SELECT root_id, dir, count(*), sum(size) FROM models WHERE state = 'present' GROUP BY root_id, dir`
	// +state walks models_size, the largest first, and stops at the limit;
	// without it the planner reads every present model (through
	// models_present_dir, or the table once ANALYZE has run) and sorts them.
	largest = `SELECT id, name, root_id, rel_path, kind, size, title, has_preview OR lead != '', used_count FROM models WHERE +state = 'present' ORDER BY size DESC, id LIMIT ?`
)

// Where says where the library's bytes are: the present models summed
// through the indexes, less the few that hold none of their own (a hard
// link's names but its first), read one by one.
func (t *Tend) Where(ctx context.Context) (Where, error) {
	p, err := t.places(ctx)
	if err != nil {
		return Where{}, err
	}
	// One read transaction: the sums are of the models at one moment.
	tx, err := t.db.Read().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Where{}, err
	}
	defer tx.Rollback()

	type folder struct{ root, dir string }
	folders := map[folder]Use{}
	kinds, bases := map[string]Use{}, map[string]Use{}
	err = each(ctx, tx, byFolder, func(rows *sql.Rows) error {
		var f folder
		var u Use
		err := rows.Scan(&f.root, &f.dir, &u.Count, &u.Size)
		folders[f] = u
		return err
	})
	if err != nil {
		return Where{}, err
	}
	err = each(ctx, tx, byKindBase, func(rows *sql.Rows) error {
		var kind, base string
		var u Use
		err := rows.Scan(&kind, &base, &u.Count, &u.Size)
		kinds[kind] = kinds[kind].add(u)
		bases[base] = bases[base].add(u)
		return err
	})
	if err != nil {
		return Where{}, err
	}
	extra := map[int64]bool{} // a hard link's names but its first
	last := ""
	err = each(ctx, tx, `SELECT id, file_key, root_id, dir, kind, base, size FROM models WHERE state = 'present' AND file_key IN (
			SELECT file_key FROM models WHERE file_key IS NOT NULL GROUP BY file_key HAVING count(*) > 1)
		ORDER BY file_key, id`, func(rows *sql.Rows) error {
		var id, size int64
		var key, kind, base string
		var f folder
		if err := rows.Scan(&id, &key, &f.root, &f.dir, &kind, &base, &size); err != nil {
			return err
		}
		if key != last {
			last = key // its first name: the bytes count there
			return nil
		}
		less := Use{Count: -1, Size: -size}
		extra[id] = true
		kinds[kind] = kinds[kind].add(less)
		bases[base] = bases[base].add(less)
		folders[f] = folders[f].add(less)
		return nil
	})
	if err != nil {
		return Where{}, err
	}

	w := Where{Roots: []Share{}, Kinds: []Share{}, Bases: []Share{}, Folders: []Share{}, Largest: []Largest{}}
	roots := map[string]Use{}
	for f, u := range folders {
		if u.Count <= 0 {
			continue
		}
		roots[f.root] = roots[f.root].add(u)
		w.Total = w.Total.add(u)
		dir := strings.TrimSuffix(f.dir, "/")
		w.Folders = append(w.Folders, Share{Use: u, Folder: &library.Folder{Root: f.root, Path: dir}, Place: p.in(f.root, dir)})
	}
	slices.SortFunc(w.Folders, func(a, b Share) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Folder.Root, b.Folder.Root), strings.Compare(a.Folder.Path, b.Folder.Path))
	})
	if len(w.Folders) > foldersShown {
		for _, f := range w.Folders[foldersShown:] {
			w.Rest = w.Rest.add(f.Use)
		}
		w.Folders = w.Folders[:foldersShown]
	}
	for root, u := range roots {
		label := ""
		for _, r := range p.roots {
			if r.ID == root {
				label = r.Label
			}
		}
		w.Roots = append(w.Roots, Share{Use: u, Root: root, Label: label})
	}
	slices.SortFunc(w.Roots, func(a, b Share) int { return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Root, b.Root)) })
	for kind, u := range kinds {
		if u.Count > 0 {
			w.Kinds = append(w.Kinds, Share{Use: u, Kind: kind})
		}
	}
	slices.SortFunc(w.Kinds, func(a, b Share) int { return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Kind, b.Kind)) })
	for base, u := range bases {
		if u.Count > 0 {
			w.Bases = append(w.Bases, Share{Use: u, Base: &base})
		}
	}
	slices.SortFunc(w.Bases, func(a, b Share) int { return cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(*a.Base, *b.Base)) })

	err = each(ctx, tx, largest,
		func(rows *sql.Rows) error {
			var l Largest
			var rel string
			if err := rows.Scan(&l.ID, &l.Name, &l.Folder.Root, &rel, &l.Kind, &l.Size, &l.Title, &l.Preview, &l.Used); err != nil {
				return err
			}
			if !extra[l.ID] && len(w.Largest) < largestShown {
				l.Folder.Path = path.Dir("/" + rel)[1:]
				l.Place = p.in(l.Folder.Root, l.Folder.Path)
				w.Largest = append(w.Largest, l)
			}
			return nil
		}, largestShown+len(extra))
	return w, err
}

func (u Use) add(v Use) Use { return Use{u.Count + v.Count, u.Size + v.Size} }

// each runs fn on each row of a query.
func each(ctx context.Context, q queryer, query string, fn func(*sql.Rows) error, args ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
