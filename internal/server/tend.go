package server

import (
	"math"
	"net/http"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/tend"
)

// getTend counts each of Tend's lists.
func (s *Server) getTend(w http.ResponseWriter, r *http.Request) error {
	counts, err := s.opts.Tend.Counts(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"kinds": counts})
}

// getTendWhere says where the library's bytes are.
func (s *Server) getTendWhere(w http.ResponseWriter, r *http.Request) error {
	where, err := s.opts.Tend.Where(r.Context())
	if err != nil {
		return err
	}
	return ok(w, where)
}

// getTendList answers a window of one of Tend's lists
// (GET /api/tend/{kind}?reason=&offset=&limit=); 200 items unless limit says.
func (s *Server) getTendList(w http.ResponseWriter, r *http.Request) error {
	offset, err := intParam(r, "offset", 0, 0, math.MaxInt32)
	if err != nil {
		return err
	}
	limit, err := intParam(r, "limit", 200, 0, maxList)
	if err != nil {
		return err
	}
	win, err := s.opts.Tend.List(r.Context(), r.PathValue("kind"), r.URL.Query().Get("reason"), int(offset), int(limit))
	if err != nil {
		return err
	}
	return ok(w, win)
}

// postTendPlan answers the plan the picked fixes take: every step, the files
// each touches and the checks it relies on, and the value Apply needs.
func (s *Server) postTendPlan(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Items []tend.Pick `json:"items"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	plan, err := s.opts.Tend.Plan(r.Context(), body.Items)
	if err != nil {
		return err
	}
	return ok(w, plan)
}

// postTendApply applies the plan confirm names, made again now: 409 stale
// when it changed. It answers the job that applies it.
func (s *Server) postTendApply(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Tend.Apply(r.Context(), body.Confirm)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postTendKeep takes items off a list for good ({ids}): 200 {kept}, how
// many were on it.
func (s *Server) postTendKeep(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	n, err := s.opts.Tend.Keep(r.Context(), r.PathValue("kind"), body.IDs)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]int{"kept": n})
	return nil
}

// postUpdateCheck checks the models a selection names for updates
// ({ids} or {query, except}): 202 {job}, a network job for the person.
func (s *Server) postUpdateCheck(w http.ResponseWriter, r *http.Request) error {
	var sel library.Selection
	if err := decode(r, &sel); err != nil {
		return err
	}
	j, err := s.opts.Tend.CheckUpdates(r.Context(), sel, true)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// getTendRules says when each automatic rule last ran: {rules}.
func (s *Server) getTendRules(w http.ResponseWriter, r *http.Request) error {
	rules, err := s.opts.Tend.Rules(r.Context())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"rules": rules})
}

// postIdentify looks up the models of a selection no service is known for
// ({ids} or {query, except}), or with {all: true} every one not looked up
// yet: 202 {job}, a network job for the person.
func (s *Server) postIdentify(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		library.Selection
		All bool `json:"all"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	identify := func() (jobs.Job, error) { return s.opts.Tend.Identify(r.Context(), body.Selection, true) }
	if body.All {
		identify = func() (jobs.Job, error) { return s.opts.Tend.IdentifyAll(r.Context()) }
	}
	j, err := identify()
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// getReadAgain says what reading again from the Civitai site in settings
// would read: {site, files, models, job}.
func (s *Server) getReadAgain(w http.ResponseWriter, r *http.Request) error {
	a, err := s.opts.Tend.Again(r.Context())
	if err != nil {
		return err
	}
	return ok(w, a)
}

// postReadAgain reads again from the Civitai site in settings what another
// site said ({}): 202 {job}, a network job for the person.
func (s *Server) postReadAgain(w http.ResponseWriter, r *http.Request) error {
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Tend.ReadAgain(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postIdentifyFrom looks one model no service is known for up at a link the
// person gives ({url}): 202 {job}, a network job for the person. The link is
// a service's, read as Add reads one; the model is named by its id alone.
func (s *Server) postIdentifyFrom(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Tend.IdentifyFrom(r.Context(), id, body.URL)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postLinkByHand keeps the page at a link the person gives ({url}) for one
// model no service is known for, though no file there has its bytes: 202
// {job}, a network job for the person. The link is read as postIdentifyFrom
// reads one, and a file there of the model's bytes is still a match.
func (s *Server) postLinkByHand(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	j, err := s.opts.Tend.LinkByHand(r.Context(), id, body.URL)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postModelUpdate queues the newer version of a model its last update check
// found: {queued}, how many files.
func (s *Server) postModelUpdate(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	n, err := s.opts.Tend.Update(r.Context(), id)
	if err != nil {
		return err
	}
	return ok(w, map[string]int{"queued": n})
}

// postSkipUpdate skips the newer version of a model its last update check
// found, and the older ones with it (204).
func (s *Server) postSkipUpdate(w http.ResponseWriter, r *http.Request) error {
	id, err := idOf(r, "model")
	if err != nil {
		return err
	}
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := s.opts.Tend.SkipUpdate(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
