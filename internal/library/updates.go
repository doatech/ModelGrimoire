package library

// Updates (docs/spec.md, § 7 "Updates"): what Tend's update check asks of the
// library, the models a service knows, and where it keeps what it found: a
// model's update columns, behind (update), gone, or current, the newer
// version, and the one the person skipped.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// Updatable is a model an update check asks a service about.
type Updatable struct {
	ID       int64
	Name     string
	Identity string // canonical JSON, as the check found it: what it writes against
	// Linked says Identity is the file of a page the person linked the model
	// to by hand, not the model's own.
	Linked  bool
	Service string // civitai or huggingface
	// Civitai: the version and, when a description names it, its model.
	Version, Model int64
	// A repository's file: on a revision, at a path.
	RepoType, Repo, Revision, Path string
	VersionName                    string
	VersionNum                     *float64
	SHA256                         string // "" when not worked out for the file as it is
	Skip                           *UpdateTo
}

// UpdateTo is a newer version of a model, as an update check found it, or
// the one the person skipped.
type UpdateTo struct {
	Link   string   `json:"link"`             // what resolves to its files, for Update
	Name   string   `json:"name"`             // its version's name; "" for a newer file of the same name
	Number *float64 `json:"number,omitempty"` // its version's number
	SHA256 string   `json:"sha256,omitempty"` // a repository file's
}

// Checked is what an update check found of a model: State is "" (current),
// "update" (To is newer) or "gone" (its service no longer lists it).
type Checked struct {
	ID       int64
	Identity string // as the check read it: a model since identified anew isn't written
	State    string
	To       *UpdateTo
}

// VersionNumber is a version name's number ("v1.2", "ver 2", "version 2.1",
// or a name that is only a number), as the library reads it.
func VersionNumber(name string) (float64, bool) {
	n, ok := versionNumber(name).(float64)
	return n, ok
}

// Updatable reads the models of a selection that a service knows: Civitai's
// versions and Hugging Face's files, present ones; and those linked by hand
// to a Civitai version, whose page may have a newer one. A repository's file
// linked by hand isn't one: a newer file there is told by its bytes, which
// were never the model's.
func (l *Library) Updatable(ctx context.Context, sel Selection) ([]Updatable, error) {
	where, args, err := sel.where()
	if err != nil {
		return nil, err
	}
	rows, err := l.db.Read().QueryContext(ctx, `SELECT m.id, m.name, coalesce(m.identity, m.linked), m.identity IS NULL,
		json_extract(coalesce(m.identity, m.linked), '$.service'),
		coalesce(json_extract(coalesce(m.identity, m.linked), '$.version'), 0),
		coalesce(`+CivitaiModelSQL+`, 0),
		coalesce(json_extract(m.identity, '$.type'), ''), coalesce(json_extract(m.identity, '$.repo'), ''),
		coalesce(json_extract(m.identity, '$.revision'), ''), coalesce(json_extract(m.identity, '$.path'), ''),
		m.version_name, m.version_num, `+hashSQL+`,
		coalesce(m.update_skip, '')
		FROM models m LEFT JOIN model_details d ON d.model_id = m.id
		WHERE m.state = 'present' AND (json_extract(m.identity, '$.service') IN ('civitai', 'huggingface')
			OR json_extract(m.linked, '$.service') = 'civitai') AND (`+where+`)
		ORDER BY m.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Updatable
	for rows.Next() {
		var u Updatable
		var num sql.NullFloat64
		var model any
		var skip string
		if err := rows.Scan(&u.ID, &u.Name, &u.Identity, &u.Linked, &u.Service, &u.Version, &model, &u.RepoType, &u.Repo, &u.Revision,
			&u.Path, &u.VersionName, &num, &u.SHA256, &skip); err != nil {
			return nil, err
		}
		switch m := model.(type) { // a description's id may be a number or text
		case int64:
			u.Model = m
		case float64:
			u.Model = int64(m)
		case string:
			u.Model, _ = strconv.ParseInt(m, 10, 64)
		}
		if num.Valid {
			u.VersionNum = &num.Float64
		}
		if skip != "" {
			var s UpdateTo
			if json.Unmarshal([]byte(skip), &s) == nil {
				u.Skip = &s
			}
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetChecked writes what an update check found, each model against its row
// as it is: one identified anew since it was read, or linked or unlinked by
// hand, is left for the next check.
func (l *Library) SetChecked(ctx context.Context, found []Checked) error {
	now := time.Now().UnixMilli()
	var changed []int64
	for i := 0; i < len(found); i += batchRows {
		err := l.db.Write(ctx, func(tx *sql.Tx) error {
			for _, c := range found[i:min(i+batchRows, len(found))] {
				var to any
				if c.To != nil {
					b, _ := json.Marshal(c.To)
					to = string(b)
				}
				// Only a model whose update changed is announced: a check that
				// found the same again changes nothing anyone sees (#297).
				res, err := tx.ExecContext(ctx, `UPDATE models SET update_state = ?1, update_to = ?2
					WHERE id = ?3 AND coalesce(identity, linked) = ?4 AND (update_state IS NOT ?1 OR update_to IS NOT ?2)`, c.State, to, c.ID, c.Identity)
				if err != nil {
					return err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					changed = append(changed, c.ID)
				}
				if _, err := tx.ExecContext(ctx, `UPDATE models SET checked_ms = ? WHERE id = ? AND coalesce(identity, linked) = ?`, now, c.ID, c.Identity); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if len(changed) > 0 {
		l.modelsWritten(changed, nil)
	}
	return nil
}

var errNoUpdate = apperr.New(apperr.Conflict, "That model has no update to skip.")

// SkipUpdate skips a model's newer version, as it is now (to, which must be
// the one the library holds): the model is current until a check finds one
// newer still, the older ones skipped too.
func (l *Library) SkipUpdate(ctx context.Context, id int64, to UpdateTo) error {
	b, _ := json.Marshal(to)
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		var now string
		err := tx.QueryRowContext(ctx, `SELECT coalesce(update_to, '') FROM models WHERE id = ? AND update_state = 'update'`, id).Scan(&now)
		if errors.Is(err, sql.ErrNoRows) {
			return errNoUpdate
		}
		if err != nil {
			return err
		}
		var held UpdateTo
		if json.Unmarshal([]byte(now), &held) != nil || held.Link != to.Link || held.SHA256 != to.SHA256 {
			return errNoUpdate
		}
		_, err = tx.ExecContext(ctx, `UPDATE models SET update_state = '', update_skip = ? WHERE id = ?`, string(b), id)
		return err
	})
	if err != nil {
		return err
	}
	l.modelsWritten([]int64{id}, nil)
	return nil
}

// UpdateOf answers a model's newer version, nil when it has none now.
func (l *Library) UpdateOf(ctx context.Context, id int64) (*UpdateTo, error) {
	var raw string
	err := l.db.Read().QueryRowContext(ctx, `SELECT coalesce(update_to, '') FROM models WHERE id = ? AND update_state = 'update'`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var to UpdateTo
	if err := json.Unmarshal([]byte(raw), &to); err != nil || to.Link == "" {
		return nil, nil
	}
	return &to, nil
}
