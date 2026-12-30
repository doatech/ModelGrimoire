package server

import (
	"errors"
	"net/http"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
)

func (s *Server) getRoots(w http.ResponseWriter, r *http.Request) error {
	roots, err := s.opts.Library.Roots(r.Context())
	if err != nil {
		return err
	}
	return ok(w, library.RootList{Items: roots})
}

// getSpace answers each library folder's drive and the bytes free on it,
// for the sidebar's drive and the dialogs that place files: a system call each,
// read when asked.
func (s *Server) getSpace(w http.ResponseWriter, r *http.Request) error {
	roots, err := s.opts.Library.Roots(r.Context())
	if err != nil {
		return err
	}
	type space struct {
		Root  string `json:"root"`
		Drive string `json:"drive"` // "D:", or "" where drives have no letter
		Free  *int64 `json:"free"`  // null when it can't be read (a drive unplugged)
		Total *int64 `json:"total"` // the drive's size, null with free
	}
	items := []space{}
	for _, rt := range roots {
		it := space{Root: rt.ID, Drive: fsx.Drive(rt.Path)}
		if free, total, err := fsx.Space(rt.Path); err == nil {
			it.Free, it.Total = &free, &total
		}
		items = append(items, it)
	}
	return ok(w, map[string]any{"items": items})
}

// postRoot adds a library folder: the one the person picks in the folder
// dialog ({"dialog": true}), one a first look picked ({"pick": "…"}), or an
// install the app found on this PC, by its id ({"install": "i…"}). The API
// never takes a path.
func (s *Server) postRoot(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Dialog  bool   `json:"dialog"`
		Install string `json:"install"`
		Pick    string `json:"pick"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	var path, label string
	switch {
	case btoi(body.Dialog)+btoi(body.Install != "")+btoi(body.Pick != "") != 1:
		return apperr.Invalidf("dialog", "A library folder is added by choosing it in a folder dialog, as an install found on this PC, or by a first look at it.")
	case body.Pick != "":
		var err error
		if path, err = s.takePick(body.Pick, "pick"); err != nil {
			return err
		}
	case body.Install != "":
		in, found := s.opts.Comfy.Install(r.Context(), body.Install)
		if !found {
			return apperr.New(apperr.NotFound, "That install is no longer on this PC. Search again, or add its folder with the folder dialog.")
		}
		path = in.Path
		// An install is labelled by its name, "ComfyUI", "Forge" or "Forge
		// (Stability Matrix)", not by its models folder. A folder an extra
		// paths file names is listed by the file's section ("a111"), which
		// says nothing of the folder: that one takes its own name.
		if in.File == "" {
			label = in.Name
		}
	default:
		var err error
		if path, err = s.chooseFolder(r.Context(), "Add a library folder"); err != nil {
			return err
		}
		if path == "" {
			w.WriteHeader(http.StatusNoContent) // cancelled: nothing changes
			return nil
		}
	}
	root, err := s.opts.Library.AddRootNamed(r.Context(), path, label)
	if err != nil {
		return err
	}
	// Its models are found now, not at the next start or focus.
	if _, err := s.opts.Library.Scan(r.Context(), true); err != nil {
		s.log.Warn("couldn't queue a scan after adding a library folder", "err", err)
	}
	writeJSON(w, http.StatusCreated, root)
	return nil
}

// postRootLook is a first look at a folder the person picks in the folder
// dialog, before it is added (the add box's Folder on this PC): its path for
// showing, the layout its folders follow, the model files in it counted
// shallowly, and why it can't be added, if it can't. The folder is kept under
// a pick that POST /api/roots takes; nothing changes here.
func (s *Server) postRootLook(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Dialog bool `json:"dialog"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Dialog {
		return apperr.Invalidf("dialog", "A folder is looked at by choosing it in a folder dialog.")
	}
	path, err := s.chooseFolder(r.Context(), "Add a library folder")
	if err != nil {
		return err
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent) // cancelled
		return nil
	}
	type refusal struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	out := struct {
		Pick string `json:"pick"`
		Path string `json:"path"`
		comfy.Peek
		Refused *refusal `json:"refused"`
	}{Path: path}
	if err := s.opts.Library.CheckRoot(r.Context(), path); err != nil {
		var ae *apperr.Error
		if !errors.As(err, &ae) {
			return err
		}
		out.Refused = &refusal{Code: string(ae.Code), Message: ae.Message}
	} else {
		out.Peek = comfy.PeekAt(path)
		out.Pick = s.keepPick(path)
	}
	return ok(w, out)
}

// takePick is the folder a dialog picked earlier, kept under its pick.
func (s *Server) takePick(pick, field string) (string, error) {
	s.picksMu.Lock()
	p, found := s.picks[pick]
	s.picksMu.Unlock()
	if !found || time.Since(p.at) > pickKept {
		return "", apperr.Invalidf(field, "That folder was chosen too long ago. Choose it again.")
	}
	return p.path, nil
}

func (s *Server) patchRoot(w http.ResponseWriter, r *http.Request) error {
	var c library.RootChange
	if err := decode(r, &c); err != nil {
		return err
	}
	root, err := s.opts.Library.ChangeRoot(r.Context(), r.PathValue("id"), c)
	if err != nil {
		return err
	}
	return ok(w, root)
}

func (s *Server) deleteRoot(w http.ResponseWriter, r *http.Request) error {
	if err := s.opts.Library.RemoveRoot(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// getInstalls lists the ComfyUI, Forge and Stability Matrix installs on this
// PC, offered as library folders on first run and in Settings.
func (s *Server) getInstalls(w http.ResponseWriter, r *http.Request) error {
	return ok(w, map[string]any{"items": s.opts.Comfy.Installs(r.Context())})
}

// getSnippets says, for each library folder, whether ComfyUI reads its models,
// and for one it doesn't, the section to paste into extra_model_paths.yaml
// (docs/spec.md, § 9 "The snippet"), with the files to paste it into.
func (s *Server) getSnippets(w http.ResponseWriter, r *http.Request) error {
	roots, err := s.opts.Library.Roots(r.Context())
	if err != nil {
		return err
	}
	rd := s.opts.Comfy.Reading(r.Context())
	profile := layout.Profile(s.opts.Settings.Get().Library.Layout)
	type snippet struct {
		Root    string `json:"root"`
		Reads   bool   `json:"reads"`
		Snippet string `json:"snippet,omitempty"`
	}
	items := []snippet{}
	for _, rt := range roots {
		it := snippet{Root: rt.ID, Reads: rd.Reads(rt.Path)}
		if !it.Reads {
			it.Snippet = comfy.Snippet(rt.Label, rt.Path, profile)
		}
		items = append(items, it)
	}
	files := rd.Files
	if files == nil {
		files = []string{}
	}
	return ok(w, map[string]any{"items": items, "files": files})
}
