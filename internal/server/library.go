package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/library"
)

// getTree is the side pane's tree: the library folders and the folders in
// them holding models, with counts and sizes.
func (s *Server) getTree(w http.ResponseWriter, r *http.Request) error {
	tree, err := s.opts.Library.Tree(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": tree})
}

func (s *Server) getHiddenFolders(w http.ResponseWriter, r *http.Request) error {
	folders, err := s.opts.Library.HiddenFolders(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"folders": folders})
}

// putHiddenFolders replaces the folders the walk skips: each a root id and a
// path inside it, never a filesystem path.
func (s *Server) putHiddenFolders(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Folders []library.Folder `json:"folders"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	folders, err := s.opts.Library.SetHiddenFolders(r.Context(), body.Folders)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"folders": folders})
}

// postScan scans the library: the person asks ({}), or the page says the
// window got focus ({"focus": true}), which queues a background scan at most
// every 4 s and answers 204 when it queues none.
func (s *Server) postScan(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Focus bool `json:"focus"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Focus {
		j, queued, err := s.opts.Library.ScanOnFocus(r.Context())
		if err != nil {
			return err
		}
		if !queued {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
		return nil
	}
	j, err := s.opts.Library.Scan(r.Context(), true)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// getModels answers a window of the models a query matches
// (GET /api/models?q=&group=&offset=&limit=); 200 rows unless limit says,
// grouped when group names a grouping.
func (s *Server) getModels(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	offset, limit := 0, 200
	for name, at := range map[string]*int{"offset": &offset, "limit": &limit} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return apperr.Invalidf(name, "%s must be a whole number, 0 or more.", name)
			}
			*at = n
		}
	}
	page, err := s.opts.Library.GroupedModels(r.Context(), q.Get("q"), q.Get("group"), offset, limit)
	if err != nil {
		return err
	}
	return ok(w, page)
}

// getSearch answers the models, collections and folders typed text
// matches, for Search.
func (s *Server) getSearch(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	scope := q.Get("scope")
	switch scope {
	case "":
		scope = library.ScopeAll
	case library.ScopeAll, library.ScopeModels, library.ScopeCollections, library.ScopeFolders:
	default:
		return apperr.Invalidf("scope", "Search looks in all, models, collections or folders.")
	}
	res, err := s.opts.Library.Search(r.Context(), q.Get("q"), scope)
	if err != nil {
		return err
	}
	return ok(w, res)
}

// getModel answers everything about one model, for its page's Overview.
func (s *Server) getModel(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	d, err := s.opts.Library.ModelDetail(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, d)
}

// getModelHeader answers a model's header as the scan kept it, or null.
func (s *Server) getModelHeader(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	h, err := s.opts.Library.ModelHeader(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"header": h})
}

// getModelFiles lists a model's files and those beside it.
func (s *Server) getModelFiles(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	files, err := s.opts.Library.ModelFiles(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": files})
}

// getModelVersions lists the versions of a model the library holds.
func (s *Server) getModelVersions(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	v, err := s.opts.Library.ModelVersions(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, v)
}

// postReveal shows a model's file selected in Explorer, or one of the files
// its Files tab lists: the page names the model by its id and the file as the
// listing names it; the path is the library's.
func (s *Server) postReveal(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct {
		File *string `json:"file"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if s.opts.Reveal == nil {
		return apperr.New(apperr.Conflict, fileManager+" can't be opened from here.")
	}
	var p string
	if body.File != nil {
		p, err = s.opts.Library.ModelFileLocation(r.Context(), id, *body.File)
	} else {
		p, err = s.opts.Library.ModelLocation(r.Context(), id)
	}
	if err != nil {
		return err
	}
	if err := s.opts.Reveal(p); err != nil {
		return fromDesktop(err, fileManager+" couldn't show the model.")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// postRevealFolder shows a folder in Explorer, named by its library folder's
// id and a path inside it, never a path on disk.
func (s *Server) postRevealFolder(w http.ResponseWriter, r *http.Request) error {
	var f library.Folder
	if err := decode(r, &f); err != nil {
		return err
	}
	if s.opts.Reveal == nil {
		return apperr.New(apperr.Conflict, fileManager+" can't be opened from here.")
	}
	p, err := s.opts.Library.FolderLocation(r.Context(), f)
	if err != nil {
		return err
	}
	if err := s.opts.Reveal(p); err != nil {
		return fromDesktop(err, fileManager+" couldn't show the folder.")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// getPictures lists a model's pictures: its samples, the pictures beside
// it, its header's, then the person's own, the one the person chose to show
// it by first; which are ready, and which are covered.
func (s *Server) getPictures(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	list, err := s.opts.Library.Pictures(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, leadFirst(s.withOwn(r.Context(), id, list)))
}

// leadFirst puts the picture the person chose to show a model by first of
// its pictures.
func leadFirst(list library.PictureList) library.PictureList {
	list.Items, _ = library.LeadFirst(list.Items, list.Lead)
	return list
}

// keptOwn is the output whose picture a model's lead names, when it is one
// of the person's own ("output:o12"), so it stays listed; 0 for none.
func keptOwn(lead string) int64 {
	file, ok := strings.CutPrefix(lead, library.FromOutput+":o")
	if !ok {
		return 0
	}
	n, _ := strconv.ParseInt(file, 10, 64)
	return n
}

// putLead keeps the picture the person chose to show a model by: one of
// its pictures, by its id (whatever its place), among them as they are
// listed now. It answers the pictures, that one first.
func (s *Server) putLead(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct {
		ID string `json:"id"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	list, err := s.opts.Library.Pictures(r.Context(), id)
	if err != nil {
		return err
	}
	list = leadFirst(s.withOwn(r.Context(), id, list))
	if body.ID == "" || !slices.ContainsFunc(list.Items, func(p library.Picture) bool { return p.ID == body.ID }) {
		return apperr.Invalidf("id", "That picture isn't one of the model's any more. Look at its pictures again.")
	}
	if err := s.opts.Library.SetLead(r.Context(), id, body.ID); err != nil {
		return err
	}
	return s.picturesNow(w, r, id)
}

// deleteLead lets a model be shown by the first of its pictures in their
// own order again, and answers its pictures.
func (s *Server) deleteLead(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	if err := s.opts.Library.SetLead(r.Context(), id, ""); err != nil {
		return err
	}
	return s.picturesNow(w, r, id)
}

// picturesNow answers a model's pictures as getPictures does.
func (s *Server) picturesNow(w http.ResponseWriter, r *http.Request, id int64) error {
	list, err := s.opts.Library.Pictures(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, leadFirst(s.withOwn(r.Context(), id, list)))
}

// withOwn adds a model's own pictures to its list, after its samples: the
// newest of the output folders that used it (docs/spec.md, § 8).
func (s *Server) withOwn(ctx context.Context, id int64, list library.PictureList) library.PictureList {
	if s.opts.Outputs == nil {
		return list
	}
	own, err := s.opts.Outputs.Pictures(ctx, id, keptOwn(list.Lead))
	if err != nil {
		s.log.Warn("couldn't list a model's own pictures", "model", id, "err", err)
		return list
	}
	for _, p := range own {
		list.Items = append(list.Items, library.Picture{Index: len(list.Items), From: library.FromOutput, Type: "image", Ready: true, Cover: list.CoverOwn,
			Key: p.Key()})
	}
	return list
}

// postFetchPictures fetches a model's samples not in the cache yet, as the
// model's page asks, and answers its pictures.
func (s *Server) postFetchPictures(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	list, err := s.opts.Library.FetchPictures(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, leadFirst(s.withOwn(r.Context(), id, list)))
}

// getPicture serves a model's picture by its index, never by a path, with
// the type its first bytes show. The index is the place getPictures lists
// it at, the person's lead picture first.
func (s *Server) getPicture(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		return apperr.New(apperr.NotFound, "That picture wasn't found.")
	}
	lead, err := s.opts.Library.Lead(r.Context(), id)
	if err != nil {
		return err
	}
	if n, err = s.inOrder(r.Context(), id, n, lead); err != nil {
		return err
	}
	f, typ, err := s.opts.Library.OpenPicture(r.Context(), id, n)
	// The model's own pictures come after the library's.
	if past, ok := errors.AsType[*library.PastPictures](err); ok && s.opts.Outputs != nil {
		return s.ownPicture(w, r, id, n-past.N, r.URL.Query().Get("key"), keptOwn(lead))
	}
	if err != nil {
		return err
	}
	defer f.Close()
	w.Header().Set("Content-Type", typ)
	_, err = io.Copy(w, f)
	return err
}

// inOrder is where the picture listed at n is among a model's pictures in
// their own order: the same place but where the person chose one to show it
// by (lead), whose list is read to find where that one was.
func (s *Server) inOrder(ctx context.Context, id int64, n int, lead string) (int, error) {
	if lead == "" {
		return n, nil
	}
	list, err := s.opts.Library.Pictures(ctx, id)
	if err != nil {
		return n, err
	}
	_, at := library.LeadFirst(s.withOwn(ctx, id, list).Items, lead)
	return library.InOrder(n, at), nil
}

// ownPicture serves one of a model's own pictures, the n-th as they are
// listed (the newest, then keep), with the type its first bytes show: a PNG,
// WebP or JPEG, nothing else.
func (s *Server) ownPicture(w http.ResponseWriter, r *http.Request, id int64, n int, key string, keep int64) error {
	f, err := s.opts.Outputs.Open(r.Context(), id, n, key, keep)
	if err != nil {
		return apperr.New(apperr.NotFound, "That picture wasn't found.")
	}
	defer f.Close()
	head := make([]byte, 512)
	k, _ := io.ReadFull(f, head)
	typ := http.DetectContentType(head[:k])
	if typ != "image/png" && typ != "image/jpeg" && typ != "image/webp" {
		return apperr.New(apperr.NotFound, "That picture wasn't found.")
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := w.Write(head[:k]); err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}
