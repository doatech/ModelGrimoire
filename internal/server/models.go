package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
)

// postMove moves models (by ids, or a query except some) to a folder in a
// library folder, {root, path}, or to the folder the person picks in the
// folder dialog, {dialog: true}, which may be outside the library. The API
// never takes a path. It answers the move's job.
func (s *Server) postMove(w http.ResponseWriter, r *http.Request) error {
	var body moveBody
	if err := decode(r, &body); err != nil {
		return err
	}
	dest, ok, err := s.moveDest(w, r, body)
	if err != nil || !ok {
		return err
	}
	j, err := s.opts.Library.Move(r.Context(), body.Selection, dest)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// moveBody is a move's or its preview's body: a selection and where they
// go, a folder in a library folder, the folder dialog, or a folder picked in
// the dialog for a preview.
type moveBody struct {
	library.Selection
	Dest struct {
		Root   string `json:"root"`
		Path   string `json:"path"`
		Dialog bool   `json:"dialog"`
		Pick   string `json:"pick"`
	} `json:"dest"`
}

// picked is a folder chosen in the dialog for a preview, and when.
type picked struct {
	path string
	at   time.Time
}

const pickKept = 30 * time.Minute

// moveDest reads a move's dest; ok is false when the answer is written (the
// dialog cancelled).
func (s *Server) moveDest(w http.ResponseWriter, r *http.Request, body moveBody) (library.Dest, bool, error) {
	if err := body.Selection.Check(); err != nil {
		return library.Dest{}, false, err
	}
	var dest library.Dest
	switch d := body.Dest; {
	case btoi(d.Dialog)+btoi(d.Root != "")+btoi(d.Pick != "") != 1:
		return dest, false, apperr.Invalidf("dest", "Move models to a folder in a library folder, or to one chosen in the folder dialog.")
	case d.Dialog:
		path, err := s.chooseFolder(r.Context(), "Move to this folder")
		if err != nil {
			return dest, false, err
		}
		if path == "" {
			w.WriteHeader(http.StatusNoContent) // cancelled: nothing moves
			return dest, false, nil
		}
		dest.Path = path
	case d.Pick != "":
		path, err := s.takePick(d.Pick, "dest")
		if err != nil {
			return dest, false, err
		}
		dest.Path = path
	default:
		dest.Folder = &library.Folder{Root: d.Root, Path: d.Path}
	}
	return dest, true, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// postMovePreview answers what a move would do, changing nothing. A
// folder chosen in the dialog is answered as dest, {root, path} when it is in
// a library folder, else {pick}, which names it to the move that follows.
func (s *Server) postMovePreview(w http.ResponseWriter, r *http.Request) error {
	var body moveBody
	if err := decode(r, &body); err != nil {
		return err
	}
	dest, read, err := s.moveDest(w, r, body)
	if err != nil || !read {
		return err
	}
	pv, err := s.opts.Library.MovePreview(r.Context(), body.Selection, dest)
	if err != nil {
		return err
	}
	out := struct {
		library.MovePreview
		Dest map[string]string `json:"dest"`
	}{MovePreview: pv}
	switch {
	case dest.Folder != nil:
		out.Dest = map[string]string{"root": dest.Folder.Root, "path": dest.Folder.Path}
	case body.Dest.Pick != "":
		out.Dest = map[string]string{"pick": body.Dest.Pick}
	default:
		if f, in := s.opts.Library.FolderOf(r.Context(), dest.Path); in {
			out.Dest = map[string]string{"root": f.Root, "path": f.Path}
		} else {
			out.Dest = map[string]string{"pick": s.keepPick(dest.Path)}
		}
	}
	return ok(w, out)
}

// keepPick keeps a folder chosen in the dialog under a token.
func (s *Server) keepPick(path string) string {
	b := make([]byte, 12)
	rand.Read(b)
	token := hex.EncodeToString(b)
	s.picksMu.Lock()
	defer s.picksMu.Unlock()
	if s.picks == nil {
		s.picks = map[string]picked{}
	}
	for k, p := range s.picks {
		if time.Since(p.at) > pickKept {
			delete(s.picks, k)
		}
	}
	s.picks[token] = picked{path, time.Now()}
	return token
}

// getUndoable answers the move jobs that can still be undone, so a page
// read after a restart, or after the move left the last kept, offers Undo
// only where it works.
func (s *Server) getUndoable(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string][]int64{"jobs": s.opts.Library.Undoable()})
}

// postUndoMove moves back what a move job moved, each model to the folder it
// was in, and answers that move's job.
func (s *Server) postUndoMove(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Job int64 `json:"job"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Library.UndoMove(r.Context(), body.Job)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postRename renames a model and the files beside it, keeping its
// extension, and answers the job that does it.
func (s *Server) postRename(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Library.Rename(r.Context(), id, body.Name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postDeletePreview answers every file deleting the models a selection
// names removes, their total, and the confirm value the delete needs.
func (s *Server) postDeletePreview(w http.ResponseWriter, r *http.Request) error {
	var sel library.Selection
	if err := decode(r, &sel); err != nil {
		return err
	}
	plan, err := s.opts.Library.DeletePreview(r.Context(), sel)
	if err != nil {
		return err
	}
	return ok(w, plan)
}

// postDelete deletes the models a selection names as its preview showed
// them (confirm), to the Recycle Bin; files on a drive without one only with
// forGood. A preview gone stale is 409.
func (s *Server) postDelete(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		library.Selection
		Confirm string `json:"confirm"`
		ForGood bool   `json:"forGood"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Library.Delete(r.Context(), body.Selection, body.Confirm, body.ForGood)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postOffloadPreview says what offloading the models a selection names
// frees, and which of them stay and why.
func (s *Server) postOffloadPreview(w http.ResponseWriter, r *http.Request) error {
	var sel library.Selection
	if err := decode(r, &sel); err != nil {
		return err
	}
	plan, err := s.opts.Library.OffloadPreview(r.Context(), sel)
	if err != nil {
		return err
	}
	return ok(w, plan)
}

// postOffload offloads the models a selection names as its preview showed
// them (confirm). A preview gone stale is 409.
func (s *Server) postOffload(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		library.Selection
		Confirm string `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Library.Offload(r.Context(), body.Selection, body.Confirm)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postBringBack queues a network job that queues the files of the
// offloaded models a selection names from their sources: 202 {job}.
func (s *Server) postBringBack(w http.ResponseWriter, r *http.Request) error {
	var sel library.Selection
	if err := decode(r, &sel); err != nil {
		return err
	}
	if s.opts.Tend == nil {
		return apperr.New(apperr.Conflict, "Models can't be brought back here.")
	}
	ids, err := s.opts.Library.Offloaded(r.Context(), sel)
	if err != nil {
		return err
	}
	j, err := s.opts.Tend.BringBack(r.Context(), ids)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// patchModel changes what the person says of a model: {note, adult, mark},
// each optional; adult null is as the service says. It answers the model as
// its page reads it.
func (s *Server) patchModel(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var c library.ModelChange
	if err := decode(r, &c); err != nil {
		return err
	}
	d, err := s.opts.Library.ChangeModel(r.Context(), id, c)
	if err != nil {
		return err
	}
	return ok(w, d)
}

// postRestore puts back what a model was before it was identified here, and
// answers it as its page reads it; 409 conflict says why it couldn't,
// in Unlink's words for a model linked by hand.
func (s *Server) postRestore(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	why, unlink, err := s.opts.Library.Restore(r.Context(), id)
	switch {
	case err != nil:
		return err
	case why != "" && unlink:
		return apperr.New(apperr.Conflict, "The model can't be unlinked from its page: "+why+".")
	case why != "":
		return apperr.New(apperr.Conflict, "The model's previous details can't be restored: "+why+".")
	}
	d, err := s.opts.Library.ModelDetail(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, d)
}

// postMark marks the models a selection names to keep or to remove, or
// clears their mark (""), and answers how many changed.
func (s *Server) postMark(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		library.Selection
		Mark *string `json:"mark"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Mark == nil {
		return apperr.Invalidf("mark", "Say which mark: keep, remove, or \"\" for none.")
	}
	n, err := s.opts.Library.Mark(r.Context(), body.Selection, *body.Mark)
	if err != nil {
		return err
	}
	return ok(w, map[string]int{"changed": n})
}

// postAdult marks the models a selection names adult, or not, and answers
// how many changed.
func (s *Server) postAdult(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		library.Selection
		Adult *bool `json:"adult"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if body.Adult == nil {
		return apperr.Invalidf("adult", "Say whether they are adult: true or false.")
	}
	n, err := s.opts.Library.MarkAdult(r.Context(), body.Selection, *body.Adult)
	if err != nil {
		return err
	}
	return ok(w, map[string]int{"changed": n})
}

// postPlaces ranks the folders to move the models a selection names to, as
// placing a download does: for the kind and base most of them share; for one
// model, near its other versions, never its own folder.
func (s *Server) postPlaces(w http.ResponseWriter, r *http.Request) error {
	var sel library.Selection
	if err := decode(r, &sel); err != nil {
		return err
	}
	p, err := s.opts.Library.PlacingFor(r.Context(), sel)
	if err != nil {
		return err
	}
	ranker, err := s.opts.Queue.Ranker(r.Context())
	if err != nil {
		return err
	}
	places := ranker.Rank(r.Context(), p)
	if places == nil {
		places = []library.Place{}
	}
	return ok(w, map[string]any{"folders": places, "kind": p.Kind, "base": p.Base})
}

// postKindFolder says where the models a selection names go when they are
// dropped onto a library folder: its folder for their kind, as the layout in
// settings names it, or the library folder itself for a mixed set.
func (s *Server) postKindFolder(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		library.Selection
		Root string `json:"root"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	f, err := s.opts.Library.KindFolder(r.Context(), body.Selection, body.Root, layout.Profile(s.opts.Settings.Get().Library.Layout))
	if err != nil {
		return err
	}
	return ok(w, map[string]library.Folder{"folder": f})
}

func (s *Server) getDestinations(w http.ResponseWriter, r *http.Request) error {
	list, err := s.opts.Library.Destinations(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list})
}

// putDestinations replaces the folders remembered per kind and base: "send
// this kind here from now on", and Settings › Library's Forget.
func (s *Server) putDestinations(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Items []library.Destination `json:"items"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	list, err := s.opts.Library.SetDestinations(r.Context(), body.Items)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list})
}
