package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// Named is a model a workflow may name (docs/spec.md, § 8 "Matching to the
// library"): where it is, or a path it had.
type Named struct {
	ID     int64
	Root   string      // its library folder's id
	Rel    string      // where it is inside it, with forward slashes
	Kind   layout.Kind // what the model is
	SHA256 string      // "" when not hashed, or not since its file changed
	// A path it had before a move, rename or relink here, when it was
	// found by that: WasRoot is "" otherwise.
	WasRoot, WasRel string
}

// Lookup is what a workflow's names are looked up by.
type Lookup struct {
	Files  []string // file names: juggernaut_v9.safetensors
	Stems  []string // names without their extension, as A1111 gives them: juggernaut_v9
	Hashes []string // SHA256s, 64 hex
	Shorts []string // the start of a SHA256: A1111's 10 hex
}

// The lookups ModelsNamed makes, each by an index. state is tested with +,
// which kept the planner off models_state_kind_base until schema 15 dropped
// it (performance.md, "Check the plan"); it does no harm. A lookup of every
// name at once finds at most the library; a stem's, one name's, is capped.
//
// A hash is the library's (hashSQL): one made for another time of the file
// finds no model and is answered for none, though nothing is written over
// here. A hash is the first step of a match and beats the path, so an old
// one would answer a file that changed since for the model a workflow names,
// ahead of the file at the path it names (#256).
const (
	namedNow = `SELECT m.id, m.root_id, m.rel_path, m.kind, ` + hashSQL + `, '', '' FROM models m WHERE +m.state = 'present' AND `
	namedWas = `SELECT m.id, m.root_id, m.rel_path, m.kind, ` + hashSQL + `, f.root_id, f.rel_path FROM former_names f
		JOIN models m ON m.id = f.model_id WHERE +m.state = 'present' AND `
	namedCap = ` LIMIT 5000`

	namedFiles     = namedNow + `m.name COLLATE NOCASE IN (SELECT value FROM json_each(?))` // every name at once: no cap shared by them
	namedFilesWas  = namedWas + `f.name IN (SELECT value FROM json_each(?))`
	namedStem      = namedNow + `m.name >= ? COLLATE NOCASE AND m.name < ? COLLATE NOCASE` + namedCap
	namedStemWas   = namedWas + `f.name >= ? AND f.name < ?` + namedCap
	namedHashes    = namedNow + `m.sha256 IN (SELECT value FROM json_each(?)) AND ` + hashHeldSQL
	namedShortHash = namedNow + `m.sha256 >= ? AND m.sha256 < ? AND ` + hashHeldSQL + namedCap
)

// ModelsNamed answers the present models whose file, or a file they had, is
// named as one of lk's files or stems, and those whose SHA256, made for their file as it
// is, is one of its hashes or starts with one of its shorts. Each is looked up by an index, the
// files and hashes in one query each; the library is never read whole.
func (l *Library) ModelsNamed(ctx context.Context, lk Lookup) ([]Named, error) {
	var out []Named
	seen := map[[2]any]bool{}
	query := func(q string, args ...any) error {
		rows, err := l.db.Read().QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n Named
			if err := rows.Scan(&n.ID, &n.Root, &n.Rel, &n.Kind, &n.SHA256, &n.WasRoot, &n.WasRel); err != nil {
				return err
			}
			key := [2]any{n.ID, strings.ToLower(n.WasRoot + "/" + n.WasRel)}
			if !seen[key] {
				seen[key] = true
				out = append(out, n)
			}
		}
		return rows.Err()
	}
	distinct := func(xs []string, lower bool) []string {
		var out []string
		have := map[string]bool{}
		for _, x := range xs {
			k := strings.ToLower(x)
			if x == "" || have[k] {
				continue
			}
			have[k] = true
			if lower {
				x = k
			}
			out = append(out, x)
		}
		return out
	}
	list := func(xs []string) string {
		b, _ := json.Marshal(xs)
		return string(b)
	}
	if files := distinct(lk.Files, false); len(files) > 0 {
		if err := query(namedFiles, list(files)); err != nil {
			return nil, err
		}
		if err := query(namedFilesWas, list(files)); err != nil {
			return nil, err
		}
	}
	// A stem is the start of a name up to its extension's dot: the names from
	// stem. up to stem/ (the character after the dot).
	for _, stem := range distinct(lk.Stems, false) {
		if err := query(namedStem, stem+".", stem+"/"); err != nil {
			return nil, err
		}
		if err := query(namedStemWas, stem+".", stem+"/"); err != nil {
			return nil, err
		}
	}
	if hashes := distinct(lk.Hashes, true); len(hashes) > 0 {
		if err := query(namedHashes, list(hashes)); err != nil {
			return nil, err
		}
	}
	for _, s := range distinct(lk.Shorts, true) {
		if err := query(namedShortHash, s, s+"g"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Use is how the person's own pictures used a model (docs/spec.md, § 8
// "Output folders"): how many, and the newest one's modified time.
type Use struct {
	Count int64
	Last  int64 // Unix milliseconds
}

// SetUses sets each model's use count and last use to uses, and every other
// model's to none; the models whose use changed are announced.
//
// It runs after every read of the output folders, and seldom changes much:
// the uses are compared with the rows read from the read pool, and only the
// rows that differ are written, a batch at a time, each against the row as
// it is: a row changed since it was read, as relinking a missing model
// does, and a model added since, are left for the next read, which a scan
// that adds or relinks one queues. The writer is never held for the whole
// library.
func (l *Library) SetUses(ctx context.Context, uses map[int64]Use) error {
	type set struct {
		id        int64
		was, want Use
	}
	var todo []set
	rows, err := l.db.Read().QueryContext(ctx, `SELECT id, used_count, coalesce(last_used_ms, -1) FROM models`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var was Use
		if err := rows.Scan(&id, &was.Count, &was.Last); err != nil {
			rows.Close()
			return err
		}
		want, ok := uses[id]
		if !ok {
			want = Use{Last: -1}
		}
		if want != was {
			todo = append(todo, set{id, was, want})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if l.usesRead != nil {
		l.usesRead()
	}
	last := func(u Use) any {
		if u.Last < 0 {
			return nil
		}
		return u.Last
	}
	for len(todo) > 0 {
		part := todo[:min(len(todo), batchRows)]
		todo = todo[len(part):]
		var changed []int64
		err := l.db.Write(ctx, func(tx *sql.Tx) error {
			changed = changed[:0]
			st, err := tx.PrepareContext(ctx, `UPDATE models SET used_count = ?, last_used_ms = ?
				WHERE id = ? AND used_count = ? AND last_used_ms IS ?`)
			if err != nil {
				return err
			}
			defer st.Close()
			for _, r := range part {
				res, err := st.ExecContext(ctx, r.want.Count, last(r.want), r.id, r.was.Count, last(r.was))
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					changed = append(changed, r.id)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			l.modelsWritten(changed, nil)
		}
	}
	return nil
}
