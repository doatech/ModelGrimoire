package library

// Placement (docs/spec.md, § 3 "Placement"): the folders a file may go to,
// ranked by their reasons, best first. One ranking serves a download (the Add
// dialog's folder menu) and a move (its folder list). The library's reasons
// rank above the layout's: the folder remembered for the kind and base,
// where the model was before, where another version of it lives, and folders
// holding the same kind and base, more first; other folders holding the kind
// come last. Each costs one query per placement, never one per folder.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Placing is a file to place: what it is, and what it is a version of.
type Placing struct {
	Kind     layout.Kind
	Base     string // folded (classify.FoldBase)
	Name     string // its file name
	Identity string // canonical JSON (source); "" when it isn't known
	Civitai  int64  // the Civitai model it is a version of, 0 for none
	// Except is a folder not to offer: where a model being moved is.
	Except *Folder
}

// Place is a folder offered for a file, and its top two reasons as words.
type Place struct {
	Folder  Folder   `json:"folder"`
	Reasons []string `json:"reasons"`
}

// held is a folder and how many models of a kind (and base) it holds.
type held struct {
	Folder
	count int
}

// heldShown is how many folders holding a kind are offered.
const heldShown = 8

// Ranker ranks folders for the files placed together (a link's files, a
// move's models), reading what they share once: a repository may hold
// thousands of files, mostly of a few kinds in a few folders.
type Ranker struct {
	l              *Library
	main           *Root
	profile        layout.Profile
	baseSubfolders bool
	last           func(layout.Kind, string) *Folder

	subs       map[string][]string // a folder's subfolders, by its path
	holding    map[string][]held   // by kind and base; kind and "\x00" for the kind alone
	remembered map[string]*Folder  // by kind and base
	lasts      map[string]*Folder  // by kind and base
}

// Ranker starts a ranking with the layout's settings and, from the queue,
// where the last download of a kind and base went (nil for nothing).
func (l *Library) Ranker(ctx context.Context, profile layout.Profile, baseSubfolders bool, last func(layout.Kind, string) *Folder) (*Ranker, error) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return nil, err
	}
	r := &Ranker{l: l, profile: profile, baseSubfolders: baseSubfolders, last: last, subs: map[string][]string{},
		holding: map[string][]held{}, remembered: map[string]*Folder{}, lasts: map[string]*Folder{}}
	for i := range roots {
		if roots[i].Main {
			r.main = &roots[i]
		}
	}
	return r, nil
}

// baseKinds get a base-model subfolder (docs/spec.md, § 3 "Placement").
var baseKinds = []layout.Kind{layout.LoRA, layout.Embedding, layout.Checkpoint, layout.DiffusionModel, layout.ControlNet}

// Rank offers the folders a file may go to, best first, each with its top two
// reasons in words.
func (r *Ranker) Rank(ctx context.Context, p Placing) []Place {
	var cands []layout.Candidate
	add := func(f Folder, bonus int, why ...layout.Reason) {
		cands = append(cands, layout.Candidate{Root: f.Root, Path: f.Path, Reasons: why, Bonus: bonus})
	}
	counts := map[string]int{}
	versions := map[string]string{} // by folder: the newest version of the model there
	if f := r.rememberedFor(ctx, p.Kind, p.Base); f != nil {
		add(*f, 0, layout.ReasonRemembered)
	}
	for _, f := range r.l.whereIs(ctx, p) {
		add(f, 0, layout.ReasonBefore)
	}
	for _, v := range r.l.versionsIn(ctx, p) {
		add(v.Folder, 0, layout.ReasonVersion)
		versions[v.Root+"\x00"+strings.ToLower(v.Path)] = v.version
	}
	for _, h := range r.holds(ctx, p.Kind, p.Base) {
		add(h.Folder, min(h.count, 9), layout.ReasonHolds) // more is better, never past the next reason up
		counts[h.Root+"\x00"+strings.ToLower(h.Path)] = h.count
	}
	if r.main != nil {
		r.layoutReasons(p, add)
	}
	if f := r.lastFor(p.Kind, p.Base); f != nil {
		add(*f, 0, layout.ReasonLast)
	}
	for _, h := range r.holds(ctx, p.Kind, "\x00") {
		add(h.Folder, 0, layout.ReasonHoldsKind)
	}
	var out []Place
	for _, c := range layout.Rank(cands) {
		if p.Except != nil && c.Root == p.Except.Root && strings.EqualFold(c.Path, p.Except.Path) {
			continue
		}
		words := make([]string, len(c.Reasons))
		key := c.Root + "\x00" + strings.ToLower(c.Path)
		for i, why := range c.Reasons {
			if why == layout.ReasonVersion && versions[key] != "" {
				words[i] = versions[key] + " is in this folder" // the one it updates, named
				continue
			}
			words[i] = ReasonWords(why, p.Kind, p.Base, c.Path, counts[key])
		}
		out = append(out, Place{Folder: Folder{Root: c.Root, Path: c.Path}, Reasons: words})
	}
	return out
}

// layoutReasons are the main folder's folders for a file, as the layout says:
// the layout's folder for its kind (with its base subfolder), a folder whose
// name is a word of the file's name, an existing base subfolder, and the
// kind folder itself.
func (r *Ranker) layoutReasons(p Placing, add func(Folder, int, ...layout.Reason)) {
	main := r.main
	at := func(rel string) Folder { return Folder{Root: main.ID, Path: rel} }
	kindDir := layout.FolderFor(r.profile, p.Kind, r.dirNames(main.Path))
	dest := kindDir
	if bf := classify.BaseFolder(p.Base); r.baseSubfolders && bf != "" && slices.Contains(baseKinds, p.Kind) {
		dest = path.Join(kindDir, safepath.CleanName(bf))
		if slices.ContainsFunc(r.dirNames(filepath.Join(main.Path, filepath.FromSlash(kindDir))), func(d string) bool { return strings.EqualFold(d, path.Base(dest)) }) {
			add(at(dest), 0, layout.ReasonLayout, layout.ReasonBase)
		} else {
			add(at(dest), 0, layout.ReasonLayout)
		}
	} else {
		add(at(dest), 0, layout.ReasonLayout)
	}
	if dest != kindDir {
		add(at(kindDir), 0, layout.ReasonKind)
	}
	words := layout.Words(p.Name)
	for _, dir := range []string{kindDir, dest} {
		for _, sub := range r.dirNames(filepath.Join(main.Path, filepath.FromSlash(dir))) {
			if len(sub) >= 3 && slices.Contains(words, strings.ToLower(sub)) {
				add(at(path.Join(dir, sub)), 0, layout.ReasonNameWord)
			}
		}
	}
}

// dirNames lists the folders in dir; each folder once per ranking.
func (r *Ranker) dirNames(dir string) []string {
	if names, ok := r.subs[dir]; ok {
		return names
	}
	names := subfolders(dir)
	r.subs[dir] = names
	return names
}

// subfolders lists the folders in dir but hidden ones, nothing when it can't
// be read.
func subfolders(dir string) []string {
	var names []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names
}

func (r *Ranker) lastFor(k layout.Kind, base string) *Folder {
	if r.last == nil {
		return nil
	}
	key := string(k) + "\x00" + base
	f, ok := r.lasts[key]
	if !ok {
		f = r.last(k, base)
		r.lasts[key] = f
	}
	return f
}

// rememberedFor is the folder the person sends this kind and base to from now
// on: the one for its base, else the one for every base.
func (r *Ranker) rememberedFor(ctx context.Context, k layout.Kind, base string) *Folder {
	key := string(k) + "\x00" + base
	if f, ok := r.remembered[key]; ok {
		return f
	}
	var f Folder
	err := r.l.db.Read().QueryRowContext(ctx, `SELECT root_id, rel_path FROM destinations WHERE kind = ? AND base IN (?, '')
		ORDER BY base = '' LIMIT 1`, string(k), base).Scan(&f.Root, &f.Path)
	var out *Folder
	if err == nil {
		out = &f
	}
	r.remembered[key] = out
	return out
}

// holds are the folders holding models of a kind and base (base "\x00": of
// the kind, whatever their base), most first: one grouped query, as the tree
// is.
func (r *Ranker) holds(ctx context.Context, k layout.Kind, base string) []held {
	key := string(k) + "\x00" + base
	if h, ok := r.holding[key]; ok {
		return h
	}
	where, args := `kind = ? AND base = ?`, []any{string(k), base}
	if base == "\x00" {
		where, args = `kind = ?`, []any{string(k)}
	}
	var out []held
	rows, err := r.l.db.Read().QueryContext(ctx, `SELECT root_id, dir, count(*) AS n FROM models WHERE state = 'present' AND `+where+`
		GROUP BY root_id, dir ORDER BY n DESC, root_id, dir LIMIT ?`, append(args, heldShown)...)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var h held
			if rows.Scan(&h.Root, &h.Path, &h.count) == nil {
				h.Path = strings.TrimSuffix(h.Path, "/")
				out = append(out, h)
			}
		}
	}
	r.holding[key] = out
	return out
}

// whereIs is where the model a file is lives, or lived before (it is missing
// now): by its identity, else by its file name.
func (l *Library) whereIs(ctx context.Context, p Placing) []Folder {
	if p.Identity != "" {
		if out := l.folders(ctx, `identity = ?`, p.Identity); len(out) > 0 {
			return out
		}
	}
	if p.Name == "" {
		return nil
	}
	return l.folders(ctx, `name = ? COLLATE NOCASE`, p.Name)
}

// versioned is a folder another version of a model is in, and the newest
// version there, by its number ("" when none is numbered).
type versioned struct {
	Folder
	version string
}

// versionsIn are the folders other versions of the file's model are in: the
// same Civitai model, or the same repository.
func (l *Library) versionsIn(ctx context.Context, p Placing) []versioned {
	var where string
	var args []any
	var id struct{ Service, Repo string }
	switch {
	case p.Civitai > 0:
		where, args = byCivitaiModel, []any{p.Civitai}
	case json.Unmarshal([]byte(p.Identity), &id) == nil && id.Repo != "":
		where, args = byRepo, []any{id.Service, id.Repo}
	default:
		return nil
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT root_id, dir, coalesce((SELECT version_name FROM models v
		WHERE v.root_id = m.root_id AND v.dir = m.dir AND `+strings.ReplaceAll(where, "id IN", "v.id IN")+`
		ORDER BY v.version_num DESC LIMIT 1), '') FROM models m WHERE `+where+` GROUP BY root_id, dir LIMIT ?`,
		append(append(append([]any{}, args...), args...), heldShown)...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []versioned
	for rows.Next() {
		var v versioned
		if rows.Scan(&v.Root, &v.Path, &v.version) == nil {
			v.Path = strings.TrimSuffix(v.Path, "/")
			out = append(out, v)
		}
	}
	return out
}

// folders are the folders of the models a condition names, at most a few.
func (l *Library) folders(ctx context.Context, where string, args ...any) []Folder {
	rows, err := l.db.Read().QueryContext(ctx, `SELECT DISTINCT root_id, dir FROM models WHERE `+where+` LIMIT ?`, append(args, heldShown)...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Folder
	for rows.Next() {
		var f Folder
		if rows.Scan(&f.Root, &f.Path) == nil {
			f.Path = strings.TrimSuffix(f.Path, "/")
			out = append(out, f)
		}
	}
	return out
}

// ReasonWords says a reason for people: count is how many models of the kind
// and base the folder holds, for that reason.
func ReasonWords(r layout.Reason, k layout.Kind, base, dir string, count int) string {
	what := layout.InWords(k)
	if b := classify.FoldBase(base); b != "" {
		what = b + " " + what
	}
	switch r {
	case layout.ReasonRemembered:
		return "You chose this folder for " + plural(what)
	case layout.ReasonBefore:
		return "Where this model was before"
	case layout.ReasonVersion:
		return "Another version of this model is here"
	case layout.ReasonHolds:
		if count == 1 {
			return "Contains 1 " + what
		}
		return fmt.Sprintf("Contains %d %s", count, plural(what))
	case layout.ReasonHoldsKind:
		return "Contains " + plural(layout.InWords(k))
	case layout.ReasonLayout:
		return "The layout puts " + plural(what) + " here"
	case layout.ReasonNameWord:
		return "“" + path.Base(dir) + "” is in the file name"
	case layout.ReasonBase:
		return "Already has a folder for " + classify.FoldBase(base)
	case layout.ReasonLast:
		return "The last " + what + " went here"
	case layout.ReasonKind:
		return "The " + layout.InWords(k) + " folder"
	}
	return string(r)
}

func plural(s string) string {
	if strings.HasSuffix(s, "s") {
		return s
	}
	return s + "s"
}

// Destination is a folder remembered for a kind and base ("" for every base):
// "send this kind here from now on" (docs/spec.md, § 3 "Placement").
type Destination struct {
	Kind   string `json:"kind"`
	Base   string `json:"base"`
	Folder Folder `json:"folder"`
}

// maxDestinations caps the folders remembered.
const maxDestinations = 200

// Destinations lists the folders remembered, by kind and base.
func (l *Library) Destinations(ctx context.Context) ([]Destination, error) {
	return destinations(ctx, l.db.Read())
}

func destinations(ctx context.Context, q querier) ([]Destination, error) {
	rows, err := q.QueryContext(ctx, `SELECT d.kind, d.base, d.root_id, d.rel_path FROM destinations d JOIN roots r ON r.id = d.root_id
		ORDER BY d.kind, d.base`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Destination{}
	for rows.Next() {
		var d Destination
		if err := rows.Scan(&d.Kind, &d.Base, &d.Folder.Root, &d.Folder.Path); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SetDestinations replaces the folders remembered, and answers them as kept:
// each a kind, a base ("" for every base) and a folder in a library folder;
// one per kind and base, the last named kept.
func (l *Library) SetDestinations(ctx context.Context, list []Destination) ([]Destination, error) {
	if len(list) > maxDestinations {
		return nil, apperr.Invalidf("items", "At most %d folders are remembered.", maxDestinations)
	}
	var kept []Destination
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		roots, err := listRoots(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM destinations`); err != nil {
			return err
		}
		for _, d := range list {
			if !layout.Known(layout.Kind(d.Kind)) {
				return apperr.Invalidf("items", "There is no kind called “%s”.", d.Kind)
			}
			if !slices.ContainsFunc(roots, func(r Root) bool { return r.ID == d.Folder.Root }) {
				return apperr.Invalidf("items", "There is no such library folder.")
			}
			rel, err := safepath.Rel(d.Folder.Path)
			if err != nil {
				return apperr.Invalidf("items", "%s", safepath.Say(err))
			}
			base := classify.FoldBase(d.Base)
			if _, err := tx.ExecContext(ctx, `INSERT INTO destinations (kind, base, root_id, rel_path) VALUES (?, ?, ?, ?)
				ON CONFLICT (kind, base) DO UPDATE SET root_id = excluded.root_id, rel_path = excluded.rel_path`,
				d.Kind, base, d.Folder.Root, rel); err != nil {
				return err
			}
		}
		kept, err = destinations(ctx, tx)
		return err
	})
	return kept, err
}

// KindFolder is where the models a selection names go when they are dropped
// onto a library folder: the layout's folder for their kind in it when they
// share one, else the library folder itself.
func (l *Library) KindFolder(ctx context.Context, sel Selection, root string, profile layout.Profile) (Folder, error) {
	where, args, err := sel.where()
	if err != nil {
		return Folder{}, err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return Folder{}, err
	}
	i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == root })
	if i < 0 {
		return Folder{}, apperr.Invalidf("root", "There is no such library folder.")
	}
	var (
		kinds int
		kind  sql.NullString
	)
	if err := l.db.Read().QueryRowContext(ctx, `SELECT count(DISTINCT kind), min(kind) FROM models WHERE `+where, args...).Scan(&kinds, &kind); err != nil {
		return Folder{}, err
	}
	switch kinds {
	case 0:
		return Folder{}, apperr.Invalidf("ids", "No model is selected.")
	case 1:
		return Folder{Root: root, Path: layout.FolderFor(profile, layout.Kind(kind.String), subfolders(roots[i].Path))}, nil
	}
	return Folder{Root: root}, nil
}

// PlacingFor is what ranking folders for moving a selection goes by: the
// kind and base most of its models share; for one model, its name and what
// it is a version of too, and its own folder, which isn't offered.
func (l *Library) PlacingFor(ctx context.Context, sel Selection) (Placing, error) {
	where, args, err := sel.where()
	if err != nil {
		return Placing{}, err
	}
	var (
		p     Placing
		kind  string
		count int
	)
	db := l.db.Read()
	err = db.QueryRowContext(ctx, `SELECT kind, base, (SELECT count(*) FROM models WHERE `+where+`) FROM models WHERE `+where+`
		GROUP BY kind, base ORDER BY count(*) DESC, kind, base LIMIT 1`, append(slices.Clone(args), args...)...).Scan(&kind, &p.Base, &count)
	if errors.Is(err, sql.ErrNoRows) {
		return Placing{}, apperr.Invalidf("ids", "No model is selected.")
	} else if err != nil {
		return Placing{}, err
	}
	p.Kind = layout.Kind(kind)
	if count == 1 {
		var (
			id       int64
			identity sql.NullString
			civitai  sql.NullInt64
			f        Folder
		)
		if err := db.QueryRowContext(ctx, `SELECT id FROM models WHERE `+where, args...).Scan(&id); err != nil {
			return Placing{}, err
		}
		err := db.QueryRowContext(ctx, `SELECT m.name, m.identity, `+CivitaiModelSQL+`,
			m.root_id, m.dir FROM models m LEFT JOIN model_details d ON d.model_id = m.id WHERE m.id = ?`, id).
			Scan(&p.Name, &identity, &civitai, &f.Root, &f.Path)
		if err != nil {
			return Placing{}, err
		}
		p.Identity, p.Civitai = identity.String, civitai.Int64
		f.Path = strings.TrimSuffix(f.Path, "/")
		p.Except = &f
	}
	return p, nil
}
