package library

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/query"
)

// Model is a model as a list shows it (docs/api.md, "Routes and shapes").
type Model struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"` // its title, else its file's name without the extension
	File      string    `json:"file"`
	Folder    Folder    `json:"folder"`
	Kind      string    `json:"kind"`
	Base      string    `json:"base"`
	Version   string    `json:"version"`
	Precision string    `json:"precision"`
	Dim       *int64    `json:"dim"`
	Size      int64     `json:"size"`
	Shards    int       `json:"shards"`
	SHA256    string    `json:"sha256"`
	Source    string    `json:"source"`
	Linked    bool      `json:"linked"` // its source is a page the person linked it to by hand: not what its bytes are
	Added     time.Time `json:"added"`
	Used      int64     `json:"used"`
	Favourite bool      `json:"favourite"`
	Status    string    `json:"status"`    // update, missing (and not offloaded), unidentified, or "" when nothing needs a look
	Unchecked bool      `json:"unchecked"` // unidentified and not looked up since its file last changed
	State     string    `json:"state"`     // present or missing
	Offloaded bool      `json:"offloaded"` // missing as the person offloaded it: its source has its file
	Adult     bool      `json:"adult"`     // the person's mark, else the service's flag
	Preview   bool      `json:"preview"`
	// Lead names the picture the person chose to show it by (PictureID),
	// "" for none: a page that keeps its first picture knows by it when to
	// fetch it again.
	Lead string `json:"lead"`
	// Newer is the name of the newer version its last update check found,
	// while its update is there to take; "" otherwise, and for a newer file
	// of the same name.
	Newer string `json:"newer"`
}

// ModelWindow is a page of a query's models (docs/api.md, "Conventions").
type ModelWindow struct {
	Total  int     `json:"total"`
	Size   int64   `json:"size"` // the bytes of all the models the query matches
	Offset int     `json:"offset"`
	Items  []Model `json:"items"`
	Took   float64 `json:"took"` // how long the query took, in milliseconds
	Sort   string  `json:"sort"` // the sort it used: the query's, or "-added"
	// Groups are the groups the matched models fall in, in the rows' order,
	// when the read asked for a grouping; nil when it didn't.
	Groups []ModelGroup `json:"groups"`
	// At is the clock the read used, in ms: a range taken from it is sent
	// back with it, so "this week" and a query's days name the same rows.
	At int64 `json:"at"`
}

// The groupings a list can be read in (Display options' Group by).
const (
	GroupAdded  = "added"
	GroupKind   = "kind"
	GroupBase   = "base"
	GroupFolder = "folder"
)

// ModelGroup is one group of a grouped list: its key (a folder's is the
// folder, in place of a key), how many models it holds and their bytes, and
// the place of its first row in the list.
type ModelGroup struct {
	Key    string
	Folder *Folder
	Count  int
	Size   int64
	Offset int
}

// MarshalJSON writes a group as the API sends it: {key, count, size, offset},
// or {root, path, count, size, offset} for a folder.
func (g ModelGroup) MarshalJSON() ([]byte, error) {
	if g.Folder != nil {
		return json.Marshal(struct {
			Root   string `json:"root"`
			Path   string `json:"path"`
			Count  int    `json:"count"`
			Size   int64  `json:"size"`
			Offset int    `json:"offset"`
		}{g.Folder.Root, g.Folder.Path, g.Count, g.Size, g.Offset})
	}
	return json.Marshal(struct {
		Key    string `json:"key"`
		Count  int    `json:"count"`
		Size   int64  `json:"size"`
		Offset int    `json:"offset"`
	}{g.Key, g.Count, g.Size, g.Offset})
}

// MaxWindow is the most models one read answers.
const MaxWindow = 1000

// modelColumns are what a list row reads; scanModel reads them.
const modelColumns = `id, root_id, rel_path, name, title, kind, base, version_name, precision, dim, size, shards,
	coalesce(sha256, ''), source, added_ms, used_count, state, update_state, identity IS NULL AND linked IS NULL, linked IS NOT NULL,
	coalesce(adult, service_adult), has_preview OR lead != '', lead,
	identity IS NULL AND linked IS NULL AND shards = 1 AND NOT EXISTS (SELECT 1 FROM tend_lookups l
		WHERE l.model_id = models.id AND l.size = models.size AND l.mtime_ms = models.mtime_ms)
		AND NOT EXISTS (SELECT 1 FROM tend_kept k WHERE k.kind = 'unidentified' AND k.key = CAST(models.id AS TEXT)),
	EXISTS (SELECT 1 FROM collection_models WHERE model_id = models.id
		AND collection_id = (SELECT id FROM collections WHERE builtin = 'favourites')),
	CASE WHEN update_state = 'update' THEN coalesce(json_extract(update_to, '$.name'), '') ELSE '' END, state = 'missing' AND offloaded_ms IS NOT NULL`

// modelRow is a list row as read, before the fields made from its columns.
type modelRow struct {
	m                  Model
	rel, title, update string
	added              int64
	dim                sql.NullInt64
	unidentified       bool
	unchecked          bool
}

// targets are where Scan puts modelColumns.
func (r *modelRow) targets() []any {
	m := &r.m
	return []any{&m.ID, &m.Folder.Root, &r.rel, &m.File, &r.title, &m.Kind, &m.Base, &m.Version, &m.Precision, &r.dim, &m.Size,
		&m.Shards, &m.SHA256, &m.Source, &r.added, &m.Used, &m.State, &r.update, &r.unidentified, &m.Linked, &m.Adult, &m.Preview, &m.Lead, &r.unchecked, &m.Favourite, &m.Newer, &m.Offloaded}
}

// model makes the fields the columns say.
func (r *modelRow) model() Model {
	m := r.m
	m.Folder.Path = strings.TrimSuffix(path.Dir("/" + r.rel)[1:], "/")
	m.Name = modelName(r.title, m.File)
	if r.dim.Valid {
		m.Dim = &r.dim.Int64
	}
	m.Added = time.UnixMilli(r.added).UTC()
	switch {
	case m.Offloaded:
		// Nothing needs a look: Bring back is the person's to ask for.
	case m.State == "missing":
		m.Status = "missing"
	case r.update == "update":
		m.Status = "update"
	case r.unidentified:
		m.Status = "unidentified"
		m.Unchecked = r.unchecked
	}
	return m
}

// modelName is what a model is called: its title, else its file's name
// without the extension, as a sharded set's is without the shard's number
// ("solar-00001-of-00003.safetensors" is "solar"). A title that is a file's
// name, as a download from a direct link has, loses the extension too.
func modelName(title, file string) string {
	if title != "" {
		if ext := path.Ext(title); ext != "" && strings.EqualFold(ext, path.Ext(file)) {
			return strings.TrimSuffix(title, ext)
		}
		return title
	}
	if s := shardName.FindStringSubmatch(file); s != nil {
		return s[1]
	}
	return strings.TrimSuffix(file, path.Ext(file))
}

func scanModel(row interface{ Scan(...any) error }) (Model, error) {
	var r modelRow
	err := row.Scan(r.targets()...)
	return r.model(), err
}

// compile reads a query against the library's vocabulary: its kinds and
// base models. A query that can't be read is a *query.Error.
func compile(q string, now time.Time) (query.Compiled, error) {
	return query.Compile(q, query.Options{
		Now: now,
		Kind: func(s string) (string, bool) {
			k, ok := layout.KindNamed(s)
			return string(k), ok
		},
		Base: classify.BaseLabels,
	})
}

// Models answers a window of the models a query matches, in its order
// (docs/spec.md, § 6 "Searching"). A query that can't be read is a
// *query.Error and answers nothing.
func (l *Library) Models(ctx context.Context, q string, offset, limit int) (ModelWindow, error) {
	return l.GroupedModels(ctx, q, "", offset, limit)
}

// GroupedModels answers a window as Models does, its rows ordered by their
// group first when group names one (GroupAdded, GroupKind, GroupBase,
// GroupFolder), then by the query's sort, with every group the matched models
// fall in. The groups are counted by the database in one grouped query, never
// by reading the rows; the window is then read group by group, each through
// the index its group's condition has, so no row's group is worked out to
// sort by it.
func (l *Library) GroupedModels(ctx context.Context, q, group string, offset, limit int) (ModelWindow, error) {
	if offset < 0 || limit < 0 || limit > MaxWindow {
		return ModelWindow{}, apperr.Invalidf("limit", "A window is up to %d models from an offset of 0 or more.", MaxWindow)
	}
	start := time.Now()
	c, err := compile(q, start)
	if err != nil {
		return ModelWindow{}, err
	}
	out := ModelWindow{Offset: offset, Items: []Model{}, Sort: c.Sort, At: start.UnixMilli()}
	db := l.db.Read()
	if group == "" {
		if err := db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(size), 0) FROM models WHERE `+c.Where, c.Args...).Scan(&out.Total, &out.Size); err != nil {
			return ModelWindow{}, err
		}
		if limit > 0 && offset < out.Total {
			if out.Items, err = readWindow(ctx, db, c.Where, c.Order, c.Args, offset, limit, out.Items); err != nil {
				return ModelWindow{}, err
			}
		}
	} else {
		g, err := groupingBy(group, c.Sort, start)
		if err != nil {
			return ModelWindow{}, err
		}
		if out.Groups, err = g.read(ctx, db, c); err != nil {
			return ModelWindow{}, err
		}
		for _, gr := range out.Groups {
			out.Total += gr.Count
			out.Size += gr.Size
		}
		for _, gr := range out.Groups {
			from, to := max(offset, gr.Offset), min(offset+limit, gr.Offset+gr.Count)
			if from >= to {
				continue
			}
			cond, args := g.cond(gr)
			where := "(" + c.Where + ") AND " + cond
			if out.Items, err = readWindow(ctx, db, where, c.Order, slices.Concat(c.Args, args), from-gr.Offset, to-from, out.Items); err != nil {
				return ModelWindow{}, err
			}
		}
	}
	out.Took = float64(time.Since(start).Microseconds()) / 1000
	return out, nil
}

// ModelsByID reads the models of ids in the list shape, by id, in one read:
// a list that names models (Tidy up's) shows each as the Library's rows do.
// An id no model has is left out.
func (l *Library) ModelsByID(ctx context.Context, ids []int64) (map[int64]Model, error) {
	out := make(map[int64]Model, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	list, _ := json.Marshal(ids)
	rows, err := l.db.Read().QueryContext(ctx, `SELECT `+modelColumns+` FROM models WHERE id IN (SELECT value FROM json_each(?))`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return nil, err
		}
		out[m.ID] = m
	}
	return out, rows.Err()
}

// readWindow reads limit models from offset of those where matches, in
// order, onto items.
func readWindow(ctx context.Context, db *sql.DB, where, order string, args []any, offset, limit int, items []Model) ([]Model, error) {
	rows, err := db.QueryContext(ctx, windowSQL(where, order), append(args, limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, err := scanModel(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return items, rows.Err()
}

// A grouping is how a grouped read counts its groups, orders them and finds
// each one's models.
type grouping struct {
	by    string
	key   string // the group's key as SQL
	args  []any  // the key's arguments
	order func(groups []ModelGroup)
	// For GroupAdded: when each group starts, by key; "earlier" has none.
	since map[string]int64
	// For GroupFolder: the library folders' ids in their order.
	roots []string
}

// groupingBy is the grouping group names, read at now with the query's sort.
func groupingBy(group, sort string, now time.Time) (*grouping, error) {
	switch group {
	case GroupAdded:
		return addedGrouping(sort, now), nil
	case GroupKind:
		rank := map[string]int{}
		for i, k := range layout.Folders(layout.ComfyUI) {
			rank[string(k.Kind)] = i
		}
		place := func(k string) int {
			if r, ok := rank[k]; ok {
				return r
			}
			return len(rank)
		}
		return &grouping{by: group, key: "kind", order: func(gs []ModelGroup) {
			slices.SortFunc(gs, func(a, b ModelGroup) int {
				return cmp.Or(cmp.Compare(place(a.Key), place(b.Key)), strings.Compare(a.Key, b.Key))
			})
		}}, nil
	case GroupBase:
		// The most models first; a base model's label breaks a tie, none last.
		none := func(g ModelGroup) int {
			if g.Key == "" {
				return 1
			}
			return 0
		}
		return &grouping{by: group, key: "base", order: func(gs []ModelGroup) {
			slices.SortFunc(gs, func(a, b ModelGroup) int {
				return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(none(a), none(b)), strings.Compare(a.Key, b.Key))
			})
		}}, nil
	case GroupFolder:
		// By library folder in their order, then by path; the roots are read
		// with the groups.
		g := &grouping{by: group}
		g.order = func(gs []ModelGroup) {
			slices.SortFunc(gs, func(a, b ModelGroup) int {
				ra, rb := slices.Index(g.roots, a.Folder.Root), slices.Index(g.roots, b.Folder.Root)
				return cmp.Or(cmp.Compare(uint(ra), uint(rb)), strings.Compare(a.Folder.Path, b.Folder.Path))
			})
		}
		return g, nil
	}
	return nil, apperr.Invalidf("group", "A list is grouped by added, kind, base or folder.")
}

// addedGrouping groups by when a model was added: this week (since Monday,
// by the PC's clock), each month of the year before it (this month and the
// eleven before, as "YYYY-MM"), then earlier. Newest first, unless the sort
// is the oldest first.
func addedGrouping(sort string, now time.Time) *grouping {
	now = now.In(time.Local)
	y, m, d := now.Date()
	week := time.Date(y, m, d-(int(now.Weekday())+6)%7, 0, 0, 0, 0, time.Local)
	g := &grouping{by: GroupAdded, key: "CASE WHEN added_ms >= ? THEN 'week'", args: []any{week.UnixMilli()},
		since: map[string]int64{"week": week.UnixMilli()}}
	for i := range 12 {
		month := time.Date(y, m-time.Month(i), 1, 0, 0, 0, 0, time.Local)
		if !month.Before(week) {
			// This month began on or after Monday (days 1 to 7): the week
			// holds all of it, so it is no group. Kept, its start would cut
			// the week short in cond and rowsSQL, which the CASE never does.
			continue
		}
		g.key += " WHEN added_ms >= ? THEN ?"
		g.args = append(g.args, month.UnixMilli(), month.Format("2006-01"))
		g.since[month.Format("2006-01")] = month.UnixMilli()
	}
	g.key += " ELSE 'earlier' END"
	oldest := sort == "added"
	// "week" sorts after every month and "earlier" before; newest first.
	place := func(k string) string {
		switch k {
		case "week":
			return "9999"
		case "earlier":
			return "0000"
		}
		return k
	}
	g.order = func(gs []ModelGroup) {
		slices.SortFunc(gs, func(a, b ModelGroup) int {
			if oldest {
				return strings.Compare(place(a.Key), place(b.Key))
			}
			return strings.Compare(place(b.Key), place(a.Key))
		})
	}
	return g
}

// read counts the groups the query's models fall in, in one grouped query,
// and puts them in order with each one's first row.
func (g *grouping) read(ctx context.Context, db *sql.DB, c query.Compiled) ([]ModelGroup, error) {
	sel, by := g.key, "1"
	if g.by == GroupFolder {
		// The folder up to its last slash: the dir column, grouped through its
		// index (store/migrations/0023_baseline.sql).
		sel, by = "root_id, dir", "1, 2"
		ids, err := db.QueryContext(ctx, `SELECT id FROM roots ORDER BY position, id`)
		if err != nil {
			return nil, err
		}
		for ids.Next() {
			var id string
			if err := ids.Scan(&id); err != nil {
				ids.Close()
				return nil, err
			}
			g.roots = append(g.roots, id)
		}
		if err := cmp.Or(ids.Err(), ids.Close()); err != nil {
			return nil, err
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT `+sel+`, count(*), coalesce(sum(size), 0) FROM models WHERE `+c.Where+` GROUP BY `+by,
		slices.Concat(g.args, c.Args)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []ModelGroup{}
	for rows.Next() {
		var gr ModelGroup
		if g.by == GroupFolder {
			gr.Folder = &Folder{}
			err = rows.Scan(&gr.Folder.Root, &gr.Folder.Path, &gr.Count, &gr.Size)
		} else {
			err = rows.Scan(&gr.Key, &gr.Count, &gr.Size)
		}
		if err != nil {
			return nil, err
		}
		groups = append(groups, gr)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, gr := range groups {
		if gr.Folder != nil {
			gr.Folder.Path = strings.TrimSuffix(gr.Folder.Path, "/")
		}
	}
	g.order(groups)
	at := 0
	for i := range groups {
		groups[i].Offset = at
		at += groups[i].Count
	}
	return groups, nil
}

// rowsSQL reads the ids of the rows from offset to offset+limit-1 of a
// query's models as a grouped read gives them, its groups in their order and
// each group's rows in the query's: what a range over a grouped list names
// (Selection's Group). It is one statement, the groups' order written as an
// ORDER BY, so a selection stays a condition. It takes its arguments, then
// the limit and the offset.
func (g *grouping) rowsSQL(c query.Compiled) (string, []any) {
	var with, by string
	var withArgs, byArgs []any
	switch g.by {
	case GroupAdded:
		// The newest group a model's time falls in, ranked as the read
		// orders the groups.
		gs := []ModelGroup{{Key: "earlier"}}
		for k := range g.since {
			gs = append(gs, ModelGroup{Key: k})
		}
		g.order(gs)
		rank := func(k string) int { return slices.IndexFunc(gs, func(x ModelGroup) bool { return x.Key == k }) }
		starts := slices.SortedFunc(maps.Keys(g.since), func(a, b string) int { return cmp.Compare(g.since[b], g.since[a]) })
		by = "CASE"
		for _, k := range starts {
			by += " WHEN added_ms >= ? THEN ?"
			byArgs = append(byArgs, g.since[k], rank(k))
		}
		by += " ELSE ? END"
		byArgs = append(byArgs, rank("earlier"))
	case GroupKind:
		// The kinds' order, as the read's: a kind the layout doesn't name
		// after them, by its id.
		rank := map[string]int{}
		for i, k := range layout.Folders(layout.ComfyUI) {
			rank[string(k.Kind)] = i
		}
		by = "CASE kind"
		for _, k := range slices.Sorted(maps.Keys(rank)) {
			by += " WHEN ? THEN ?"
			byArgs = append(byArgs, k, rank[k])
		}
		by += " ELSE ? END, kind"
		byArgs = append(byArgs, len(rank))
	case GroupBase:
		// The most models first, a tie by label, none last: counted first.
		with = "WITH base_counts (b, n) AS (SELECT base, count(*) FROM models WHERE " + c.Where + " GROUP BY base) "
		withArgs = c.Args
		by = "(SELECT n FROM base_counts WHERE b = models.base) DESC, models.base = '', models.base"
	case GroupFolder:
		// By library folder in their order, then by path (dir less its slash).
		by = "(SELECT position FROM roots WHERE roots.id = models.root_id), models.root_id, rtrim(dir, '/')"
	}
	return with + "SELECT id FROM models WHERE " + c.Where + " ORDER BY " + by + ", " + c.Order + " LIMIT ? OFFSET ?",
		slices.Concat(withArgs, c.Args, byArgs)
}

// cond is the condition, with its arguments, that finds a group's models,
// one an index answers.
func (g *grouping) cond(gr ModelGroup) (string, []any) {
	switch g.by {
	case GroupFolder:
		dir := gr.Folder.Path
		if dir != "" {
			dir += "/" // the dir column keeps the folder up to its last slash
		}
		return "root_id = ? AND dir = ?", []any{gr.Folder.Root, dir}
	case GroupAdded:
		// From its start up to the next newer group's; earlier, before the
		// oldest month.
		since, ok := g.since[gr.Key]
		var newer int64 = math.MaxInt64
		for _, s := range g.since {
			if (!ok || s > since) && s < newer {
				newer = s
			}
		}
		if !ok {
			return "added_ms < ?", []any{newer}
		}
		return "added_ms >= ? AND added_ms < ?", []any{since, newer}
	}
	return g.key + " = ?", []any{gr.Key}
}

// windowSQL reads a window of the models where matches in order; it takes
// where's arguments, then the limit and the offset (order takes none). The
// window's ids are sorted out first and only its rows read: a sort no index
// gives would otherwise work out every row's columns, a deep window's
// skipped ones too.
func windowSQL(where, order string) string {
	return `SELECT ` + modelColumns + ` FROM models WHERE id IN (SELECT id FROM models WHERE ` + where +
		` ORDER BY ` + order + ` LIMIT ? OFFSET ?) ORDER BY ` + order
}

// CheckQuery reads a query without running it: nil, or the *query.Error
// that says what's wrong with it.
func CheckQuery(q string) error {
	_, err := compile(q, time.Now())
	return err
}
