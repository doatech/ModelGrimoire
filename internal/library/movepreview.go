package library

// Move's preview (docs/spec.md, § 6 "Working with models"): each model a
// move would take, where it goes, the files that go with it and its size, and
// those that would stay and why, worked out as the move works them out, with
// nothing made or moved.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// previewModels is how many models a preview lists; the rest are counted.
const previewModels = 500

// MovePreview is what a move would do.
type MovePreview struct {
	Place  string             `json:"place"`  // where they go, for people
	Drives string             `json:"drives"` // "one" (each file renamed), "two" (copied then removed) or "both"
	Models []MovePreviewModel `json:"models"` // the first 500
	More   int                `json:"more"`   // models past those listed
	Moves  int                `json:"moves"`  // how many would go
	Stays  int                `json:"stays"`  // how many would stay
	Beside int                `json:"beside"` // the files beside them that go too
	Size   int64              `json:"size"`   // the bytes of those that go
}

// MovePreviewModel is one model of a preview: its name as the list shows it,
// its folder and where it goes (each with its library folder's label when
// there are several), the names of the files beside it that go with it, its
// size, why it would stay ("" when it goes), and what it leaves behind.
type MovePreviewModel struct {
	ID     int64    `json:"id"`
	Name   string   `json:"name"`
	File   string   `json:"file"`
	From   string   `json:"from"`
	To     string   `json:"to"`
	Beside []string `json:"beside"`
	Size   int64    `json:"size"`
	Stays  string   `json:"stays"`
	Left   string   `json:"left"` // what it leaves behind, for people; "" for nothing
}

// MovePreview works out what Move would do with the same selection and dest,
// changing nothing. A query that can't be read is refused with its
// *query.Error, and a folder that can't be one, as Move refuses them.
func (l *Library) MovePreview(ctx context.Context, sel Selection, dest Dest) (MovePreview, error) {
	where, args, err := sel.where()
	if err != nil {
		return MovePreview{}, err
	}
	roots, err := l.Roots(ctx)
	if err != nil {
		return MovePreview{}, err
	}
	tg, err := targetOf(roots, dest)
	if err != nil {
		return MovePreview{}, err
	}
	if err := checkFolder(tg); err != nil {
		return MovePreview{}, err
	}
	if why, err := l.unwalked(ctx, tg); err != nil {
		return MovePreview{}, err
	} else if why != "" {
		return MovePreview{}, apperr.Invalidf("dest", "%s", why)
	}
	models, err := l.selected(ctx, where, args)
	if err != nil {
		return MovePreview{}, err
	}
	out := MovePreview{Place: placeName(roots, tg), Models: []MovePreviewModel{}}
	st := &moveState{roots: roots, listings: map[string]map[string]int{}, sources: map[string]*dirIndex{}}
	copies, renames := false, false
	// Copies across drives need room there, as each move checks: the preview
	// counts them one after another against the free space it reads once.
	free, freeRead := int64(-1), false
	var needed int64
	room := func(p plan) bool {
		if !slices.ContainsFunc(p.Files, func(f pair) bool { return f.Copy }) {
			return true
		}
		if !freeRead {
			freeRead = true
			if n, err := l.freeSpace(nearestFolder(tg.dir)); err == nil {
				free = n
			}
		}
		if free < 0 {
			return true // unknown: the move itself checks
		}
		if free < needed+copyBytes(p)+spareRoom {
			return false
		}
		needed += copyBytes(p)
		return true
	}
	for _, m := range models {
		i := slices.IndexFunc(roots, func(r Root) bool { return r.ID == m.root })
		pm := MovePreviewModel{ID: m.id, Name: displayName(m), File: m.name, Size: m.size, Beside: []string{}}
		if i < 0 {
			pm.Stays = "its library folder was removed"
		} else {
			pm.From = placeName(roots, target{root: roots[i], rel: folderOf(m.rel)})
			pm.To = out.Place
			p, why := l.planMove(ctx, st, roots[i], m, tg, true)
			if why == "" && !room(p) {
				why = "there isn't room for it on that drive"
			}
			pm.Stays = why
			if why == "" {
				st.placed(p) // a later model meets the names this one takes
				out.Moves++
				out.Size += m.size
				out.Beside += len(p.Files) - p.Own
				for _, f := range p.Files[p.Own:] {
					pm.Beside = append(pm.Beside, besideName(filepath.Base(f.To), filepath.Base(p.Rel)))
				}
				if p.oldRecord {
					pm.Left = "Its old record beside it stays in the library."
				}
				for _, f := range p.Files {
					copies = copies || f.Copy
					renames = renames || !f.Copy
				}
			}
		}
		if pm.Stays != "" {
			out.Stays++
		}
		if len(out.Models) < previewModels {
			out.Models = append(out.Models, pm)
		} else {
			out.More++
		}
	}
	switch {
	case copies && renames:
		out.Drives = "both"
	case copies:
		out.Drives = "two"
	default:
		out.Drives = "one"
	}
	return out, nil
}

// displayName is a model's name as the list shows it: its title, else its
// file's name without the extension.
func displayName(m *known) string {
	if m.title != "" {
		return m.title
	}
	return strings.TrimSuffix(m.name, filepath.Ext(m.name))
}

// besideName writes a file beside a model by what follows the model's stem
// (".json", ".preview.png"), or whole when it doesn't start with it.
func besideName(file, model string) string {
	stem := strings.TrimSuffix(model, filepath.Ext(model))
	if len(file) > len(stem) && strings.EqualFold(file[:len(stem)], stem) {
		return file[len(stem):]
	}
	return file
}

// folderOf is a model's folder inside its library folder.
func folderOf(rel string) string {
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return ""
}

// FolderOf names an absolute folder by its library folder and the path in
// it, when it is in one: a folder chosen in the dialog for Move's preview.
func (l *Library) FolderOf(ctx context.Context, abs string) (Folder, bool) {
	roots, err := l.Roots(ctx)
	if err != nil {
		return Folder{}, false
	}
	tg, err := targetOf(roots, Dest{Path: abs})
	if err != nil || tg.root.ID == "" {
		return Folder{}, false
	}
	return Folder{Root: tg.root.ID, Path: tg.rel}, true
}

// nearestFolder is dir, or the nearest folder above it that exists: a
// preview makes no folder, and the free space is the same volume's.
func nearestFolder(dir string) string {
	for {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return dir
		}
		dir = up
	}
}
