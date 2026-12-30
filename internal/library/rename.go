package library

// Renaming a model (docs/spec.md, § 6 "Working with models"): a move to its
// own folder under another name, with the files beside it renamed to match
// and its record naming the new file, never over a file.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Rename queues a disk job for the person that renames a model and the files
// beside it, keeping its extension, and answers it. A name that can't be one,
// or a model that can't be renamed (a sharded set, or one whose file is
// gone), is refused at once; a name taken in its folder, in any case, when the
// job runs.
func (l *Library) Rename(ctx context.Context, id int64, name string) (jobs.Job, error) {
	m, err := l.knownModel(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	switch {
	case m.shards > 1:
		return jobs.Job{}, apperr.New(apperr.Conflict, "A sharded set can't be renamed: the names of its files say which part each file is.")
	case m.state != "present":
		return jobs.Job{}, apperr.New(apperr.Conflict, "The model's file is missing, so it can't be renamed.")
	}
	to, err := newName(m.name, name)
	if err != nil {
		return jobs.Job{}, err
	}
	if to == m.name {
		return jobs.Job{}, apperr.Invalidf("name", "The model already has that name.")
	}
	say := func(st *moveState, _ int) string {
		if st.moved == 1 {
			return fmt.Sprintf("Renamed %s to %s.", m.name, to)
		}
		if len(st.skipped) == 0 {
			return m.name + " wasn't renamed." // stopped before it
		}
		return fmt.Sprintf("%s wasn't renamed: %s.", m.name, strings.TrimPrefix(skipText(st.skipped), m.name+", as "))
	}
	return l.moveJob(ctx, "Renaming "+m.name, true, say, func(ctx context.Context) ([]moveItem, error) {
		// As it is when the job runs: it may have moved meanwhile.
		m, err := l.knownModel(ctx, id)
		if err != nil {
			return nil, err
		}
		roots, err := l.Roots(ctx)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
		if i < 0 {
			return nil, errNoRoot
		}
		rel := path.Dir("/" + m.rel)[1:]
		dir, err := safepath.Join(roots[i].Path, rel)
		if err != nil {
			return nil, err
		}
		return []moveItem{{m, target{root: roots[i], dir: dir, rel: rel, name: to}}}, nil
	})
}

// knownModel reads a model as a scan compares it.
func (l *Library) knownModel(ctx context.Context, id int64) (*known, error) {
	edits := l.personal.editsOf(id) // counted before the read: a change between is one since
	m, err := scanKnown(l.db.Read().QueryRowContext(ctx, knownByID, id))
	if m != nil {
		m.edits = edits
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoModel
	}
	return m, err
}

// newName is the file name a model called old takes when renamed name: it
// keeps its extension, typed or not, and is one Windows takes, with room for
// the files the app writes beside it.
func newName(old, name string) (string, error) {
	ext := filepath.Ext(old)
	name = strings.TrimSpace(name)
	if strings.EqualFold(filepath.Ext(name), ext) {
		name = strings.TrimSpace(name[:len(name)-len(ext)])
	}
	if name == "" {
		return "", apperr.Invalidf("name", "Type the model's new name.")
	}
	name += ext
	if safepath.Len(name) > safepath.MaxModel {
		return "", apperr.Invalidf("name", "A name can be at most %d characters long, so the names of the files beside the model fit.", safepath.MaxModel)
	}
	if safepath.Name(name) != nil {
		return "", apperr.Invalidf("name", `A name can't contain \ / : * ? " < > | or a control character, end with a dot or a space, or be a name Windows reserves, such as CON.`)
	}
	return name, nil
}
