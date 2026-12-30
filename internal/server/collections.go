package server

import (
	"net/http"
	"strconv"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/library"
)

// idOf reads a route's {id}; what isn't a number names nothing.
func idOf(r *http.Request, what string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, apperr.New(apperr.NotFound, "There is no such "+what+".")
	}
	return id, nil
}

func (s *Server) patchView(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "view")
	if err != nil {
		return err
	}
	var c library.ViewChange
	if err := decode(r, &c); err != nil {
		return err
	}
	v, err := s.opts.Library.ChangeView(r.Context(), id, c)
	if err != nil {
		return err
	}
	return ok(w, v)
}

func (s *Server) deleteView(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "view")
	if err != nil {
		return err
	}
	if err := s.opts.Library.RemoveView(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) getCollections(w http.ResponseWriter, r *http.Request) error {
	list, err := s.opts.Library.Collections(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list})
}

func (s *Server) postCollection(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	c, err := s.opts.Library.AddCollection(r.Context(), body.Name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, c)
	return nil
}

func (s *Server) patchCollection(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "collection")
	if err != nil {
		return err
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	c, err := s.opts.Library.RenameCollection(r.Context(), id, body.Name)
	if err != nil {
		return err
	}
	return ok(w, c)
}

func (s *Server) deleteCollection(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "collection")
	if err != nil {
		return err
	}
	if err := s.opts.Library.RemoveCollection(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// postCollect adds models to a collection, or takes them out: by ids, or
// everything a query matches now except some ({query, except}).
func (s *Server) postCollect(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "collection")
	if err != nil {
		return err
	}
	var add bool
	switch r.PathValue("action") {
	case "add":
		add = true
	case "remove":
	default:
		return apperr.New(apperr.NotFound, "There is no such API route.")
	}
	var sel library.Selection
	if err := decode(r, &sel); err != nil {
		return err
	}
	n, err := s.opts.Library.Collect(r.Context(), id, sel, add)
	if err != nil {
		return err
	}
	return ok(w, map[string]int{"changed": n})
}
