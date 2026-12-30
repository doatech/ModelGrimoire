package library

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Folder is a folder in the library: a root's id and a path inside it with
// forward slashes, "" for the root itself (docs/api.md, "Conventions").
type Folder struct {
	Root string `json:"root"`
	Path string `json:"path"`
}

// maxHidden caps the folders hidden at once.
const maxHidden = 1000

// HiddenFolders lists the folders the walk skips, in the roots' order, then
// by path.
func (l *Library) HiddenFolders(ctx context.Context) ([]Folder, error) {
	return hiddenFolders(ctx, l.db.Read())
}

func hiddenFolders(ctx context.Context, q querier) ([]Folder, error) {
	rows, err := q.QueryContext(ctx, `SELECT h.root_id, h.rel_path FROM hidden_folders h JOIN roots r ON r.id = h.root_id
		ORDER BY r.position, h.rel_path COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Folder{}
	for rows.Next() {
		var f Folder
		if err := rows.Scan(&f.Root, &f.Path); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SetHiddenFolders replaces the folders the walk skips, and answers them as
// kept. Each is a folder inside a library folder, never the folder itself
// (removing it from the library is how that goes); the same folder named
// twice, whatever its case, is kept once. Their models leave the list
// on the next scan, which is queued for the person.
func (l *Library) SetHiddenFolders(ctx context.Context, folders []Folder) ([]Folder, error) {
	if len(folders) > maxHidden {
		return nil, apperr.Invalidf("folders", "At most %d folders can be hidden.", maxHidden)
	}
	var kept []Folder
	err := l.db.Write(ctx, func(tx *sql.Tx) error {
		roots, err := listRoots(ctx, tx)
		if err != nil {
			return err
		}
		var want []Folder
		for _, f := range folders {
			if !slices.ContainsFunc(roots, func(r Root) bool { return r.ID == f.Root }) {
				return apperr.Invalidf("folders", "There is no such library folder.")
			}
			p, err := safepath.Rel(f.Path)
			if err != nil || p == "" {
				return apperr.Invalidf("folders", "Only a folder inside a library folder can be hidden.")
			}
			if !slices.ContainsFunc(want, func(w Folder) bool { return w.Root == f.Root && strings.EqualFold(w.Path, p) }) {
				want = append(want, Folder{f.Root, p})
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM hidden_folders`); err != nil {
			return err
		}
		for _, f := range want {
			if _, err := tx.ExecContext(ctx, `INSERT INTO hidden_folders (root_id, rel_path) VALUES (?, ?)`, f.Root, f.Path); err != nil {
				return err
			}
		}
		kept, err = hiddenFolders(ctx, tx)
		return err
	})
	if err != nil {
		return nil, err
	}
	if l.opts.Jobs != nil {
		if _, err := l.Scan(ctx, true); err != nil {
			l.log.Warn("couldn't queue a scan after hiding folders", "err", err)
		}
	}
	return kept, nil
}

// hiddenSets is the hidden folders by root, lower-cased, as the walk and a
// scan compare them.
func (l *Library) hiddenSets(ctx context.Context) (map[string]map[string]bool, error) {
	folders, err := l.HiddenFolders(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]bool{}
	for _, f := range folders {
		if out[f.Root] == nil {
			out[f.Root] = map[string]bool{}
		}
		out[f.Root][strings.ToLower(f.Path)] = true
	}
	return out, nil
}
