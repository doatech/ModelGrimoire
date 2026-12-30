package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// Collection is a named set of models (docs/spec.md, § 2). Favourites always
// exists; it can't be renamed or removed.
type Collection struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Favourites bool   `json:"favourites"`
	Count      int    `json:"count"`
}

// Selection names models for a batch action (docs/api.md, "Conventions"):
// their ids, or everything a query matches now except some, or the rows
// from Range[0] to Range[1] of it in its order, read by the page or not.
type Selection struct {
	IDs    []int64 `json:"ids"`
	Query  *string `json:"query"`
	Range  []int   `json:"range"`
	Except []int64 `json:"except"`
	// Group is the Group by of the list a range was taken from: its rows
	// are counted in that list's order, group by group (GroupedModels).
	Group string `json:"group"`
	// At is the clock of the read a range was taken from (ModelWindow's
	// At), in ms; the server's own clock when it is left out.
	At int64 `json:"at"`
}

const (
	// MaxCollectionName is the most characters a collection's name has.
	MaxCollectionName = 60
	maxSelected       = 100000 // ids in one selection, and exceptions; a range takes any number of rows
)

var (
	errNoCollection = apperr.New(apperr.NotFound, "There is no such collection.")
	errFavourites   = apperr.New(apperr.Conflict, "Favourites can't be renamed or removed.")
)

// Collections lists the collections, Favourites first, then by name, each
// with how many models it holds.
func (l *Library) Collections(ctx context.Context) ([]Collection, error) {
	return listCollections(ctx, l.db.Read())
}

func listCollections(ctx context.Context, q querier) ([]Collection, error) {
	rows, err := q.QueryContext(ctx, `SELECT c.id, c.name, c.builtin = 'favourites',
		(SELECT count(*) FROM collection_models WHERE collection_id = c.id)
		FROM collections c ORDER BY c.builtin = 'favourites' DESC, c.name COLLATE NOCASE, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Collection{}
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.Name, &c.Favourites, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CheckCollectionName tidies a name and checks it: 1 to 60 characters, none
// of them control characters.
func CheckCollectionName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if n := utf8.RuneCountInString(name); n < 1 || n > MaxCollectionName || strings.ContainsFunc(name, unicode.IsControl) {
		return "", apperr.Invalidf("name", "A collection name must be 1 to %d characters long.", MaxCollectionName)
	}
	return name, nil
}

// errTaken marks a name another collection has.
var errTaken = errors.New("taken")

// taken is the refusal for a name another collection has, ignoring case.
func taken(err error, name string) error {
	if err != nil && (errors.Is(err, errTaken) || strings.Contains(err.Error(), "UNIQUE")) {
		return apperr.Invalidf("name", "A collection called “%s” already exists.", name)
	}
	return err
}

// nameFree fails with errTaken when a collection but id has name, ignoring
// case as people write it: the table's own rule (NOCASE) folds only A to Z,
// so "Émigré" and "émigré" were two collections.
func nameFree(ctx context.Context, tx *sql.Tx, name string, id int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM collections WHERE id != ?`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var other string
		if err := rows.Scan(&other); err != nil {
			return err
		}
		if strings.EqualFold(other, name) {
			return errTaken
		}
	}
	return rows.Err()
}

// AddCollection makes an empty collection.
func (l *Library) AddCollection(ctx context.Context, name string) (Collection, error) {
	name, err := CheckCollectionName(name)
	if err != nil {
		return Collection{}, err
	}
	c := Collection{Name: name}
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		if err := nameFree(ctx, tx, name, 0); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `INSERT INTO collections (name, created_ms) VALUES (?, ?) RETURNING id`, name, time.Now().UnixMilli()).Scan(&c.ID)
	})
	if err != nil {
		return Collection{}, taken(err, name)
	}
	l.collectionsChanged(ctx)
	return c, nil
}

// RenameCollection renames a collection; Favourites keeps its name.
func (l *Library) RenameCollection(ctx context.Context, id int64, name string) (Collection, error) {
	name, err := CheckCollectionName(name)
	if err != nil {
		return Collection{}, err
	}
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		if err := mayChange(ctx, tx, id); err != nil {
			return err
		}
		if err := nameFree(ctx, tx, name, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE collections SET name = ? WHERE id = ?`, name, id)
		return err
	})
	if err != nil {
		return Collection{}, taken(err, name)
	}
	return l.collectionsChanged(ctx).byID(id)
}

// RemoveCollection removes a collection; its models stay. Favourites stays
// too.
func (l *Library) RemoveCollection(ctx context.Context, id int64) error {
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		if err := mayChange(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM collections WHERE id = ?`, id)
		return err
	})
	if err == nil {
		l.collectionsChanged(ctx)
	}
	return err
}

// mayChange checks a collection is there and isn't Favourites.
func mayChange(ctx context.Context, tx *sql.Tx, id int64) error {
	var builtin string
	err := tx.QueryRowContext(ctx, `SELECT builtin FROM collections WHERE id = ?`, id).Scan(&builtin)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return errNoCollection
	case err != nil:
		return err
	case builtin == "favourites":
		return errFavourites
	}
	return nil
}

// Collect adds the models a selection names to a collection, or with add
// false takes them out, in one statement, and answers how many changed. A
// query is "everything it matches now": one that can't be read is refused
// with its *query.Error and changes nothing.
func (l *Library) Collect(ctx context.Context, id int64, sel Selection, add bool) (int, error) {
	where, args, err := sel.where()
	if err != nil {
		return 0, err
	}
	var changed []int64
	err = l.db.Write(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM collections WHERE id = ?`, id).Scan(&one); errors.Is(err, sql.ErrNoRows) {
			return errNoCollection
		} else if err != nil {
			return err
		}
		var rows *sql.Rows
		if add {
			rows, err = tx.QueryContext(ctx, `INSERT OR IGNORE INTO collection_models (collection_id, model_id, added_ms)
				SELECT ?, id, ? FROM models WHERE `+where+` RETURNING model_id`, append([]any{id, time.Now().UnixMilli()}, args...)...)
		} else {
			rows, err = tx.QueryContext(ctx, `DELETE FROM collection_models WHERE collection_id = ? AND model_id IN
				(SELECT id FROM models WHERE `+where+`) RETURNING model_id`, append([]any{id}, args...)...)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m int64
			if err := rows.Scan(&m); err != nil {
				return err
			}
			changed = append(changed, m)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	if len(changed) > 0 {
		// Their favourite stars, and collection: queries, change with them.
		for i := 0; i < len(changed); i += batchRows {
			l.modelsWritten(changed[i:min(i+batchRows, len(changed))], nil)
		}
		l.collectionsChanged(ctx)
	}
	return len(changed), nil
}

// Check reads a selection without acting on it: nil, or why it names no
// models (a query that can't be read is a *query.Error).
func (s Selection) Check() error {
	_, _, err := s.where()
	return err
}

// where is a selection as a condition over models.
func (s Selection) where() (string, []any, error) {
	switch {
	case (s.Query == nil) == (s.IDs == nil):
		return "", nil, apperr.Invalidf("ids", "Name the models by their ids, or by a query.")
	case len(s.IDs) > maxSelected || len(s.Except) > maxSelected:
		return "", nil, apperr.Invalidf("ids", "At most %d models at once.", maxSelected)
	case s.Query == nil && s.Except != nil:
		return "", nil, apperr.Invalidf("except", "Only a query takes exceptions.")
	case s.Query == nil && s.Range != nil:
		return "", nil, apperr.Invalidf("range", "Only a query takes a range.")
	case s.At != 0 && s.Range == nil:
		return "", nil, apperr.Invalidf("at", "Only a range takes the time its list was read.")
	case s.At < 0:
		return "", nil, apperr.Invalidf("at", "A list's time is in ms since 1970.")
	case s.Group != "" && s.Range == nil:
		return "", nil, apperr.Invalidf("group", "Only a range takes a group.")
	case s.Range != nil && (len(s.Range) != 2 || s.Range[0] < 0 || s.Range[1] < s.Range[0]):
		return "", nil, apperr.Invalidf("range", "A range is the first row and the last, from 0.")
	case s.Query == nil:
		ids, _ := json.Marshal(s.IDs)
		return "id IN (SELECT value FROM json_each(?))", []any{string(ids)}, nil
	}
	now := time.Now()
	if s.At != 0 {
		// The rows the page counted are the read's, by its clock: a range
		// read past midnight on a Monday would otherwise name other rows.
		now = time.UnixMilli(s.At)
	}
	c, err := compile(*s.Query, now)
	if err != nil {
		return "", nil, err
	}
	except, _ := json.Marshal(append([]int64{}, s.Except...))
	if s.Range != nil {
		// The rows as a window reads them (windowSQL), or a grouped read
		// (GroupedModels), so the models are those the page showed there.
		rows, args := "SELECT id FROM models WHERE "+c.Where+" ORDER BY "+c.Order+" LIMIT ? OFFSET ?", c.Args
		if s.Group != "" {
			g, err := groupingBy(s.Group, c.Sort, now)
			if err != nil {
				return "", nil, err
			}
			rows, args = g.rowsSQL(c)
		}
		args = append(slices.Clone(args), min(s.Range[1]-s.Range[0], math.MaxInt-1)+1, s.Range[0])
		return "id IN (" + rows + ") AND id NOT IN (SELECT value FROM json_each(?))", append(args, string(except)), nil
	}
	return "(" + c.Where + ") AND id NOT IN (SELECT value FROM json_each(?))", append(c.Args, string(except)), nil
}

// collections are the collections as collections.changed carries them.
type collections []Collection

func (cs collections) byID(id int64) (Collection, error) {
	for _, c := range cs {
		if c.ID == id {
			return c, nil
		}
	}
	return Collection{}, errNoCollection
}

// collectionsChanged announces the collections as they are now, and answers
// them.
func (l *Library) collectionsChanged(ctx context.Context) collections {
	list, err := l.Collections(ctx)
	if err != nil {
		l.log.Warn("couldn't read the collections", "err", err)
		return nil
	}
	l.countsChanged() // collection: names it
	l.hub.Publish("collections.changed", map[string]any{"items": list})
	return list
}
