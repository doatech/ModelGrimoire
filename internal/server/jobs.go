package server

import (
	"math"
	"net/http"
	"strconv"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// maxList is the most items a list answers with (docs/api.md, "Conventions").
const maxList = 1000

func (s *Server) getJobs(w http.ResponseWriter, r *http.Request) error {
	offset, err := intParam(r, "offset", 0, 0, math.MaxInt32)
	if err != nil {
		return err
	}
	limit, err := intParam(r, "limit", 100, 1, maxList)
	if err != nil {
		return err
	}
	win, err := s.opts.Jobs.List(r.Context(), int(offset), int(limit))
	if err != nil {
		return err
	}
	return ok(w, win)
}

func (s *Server) postJobStop(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return apperr.New(apperr.NotFound, "There is no such job.")
	}
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Jobs.Stop(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, j)
}

func (s *Server) getActivity(w http.ResponseWriter, r *http.Request) error {
	before, err := intParam(r, "before", 0, 0, math.MaxInt64)
	if err != nil {
		return err
	}
	limit, err := intParam(r, "limit", 100, 1, maxList)
	if err != nil {
		return err
	}
	items, err := s.opts.Jobs.Activity(r.Context(), before, int(limit))
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": items})
}

// intParam reads a whole number from the query string, or def when it's absent.
func intParam(r *http.Request, name string, def, lo, hi int64) (int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < lo || n > hi {
		return 0, apperr.Invalidf(name, "%s must be a whole number from %d to %d.", name, lo, hi)
	}
	return n, nil
}
