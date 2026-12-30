package server

import (
	"net/http"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
)

// getUpdate answers what Settings › About shows of app updates
// (docs/spec.md, § 12 "Self-update").
func (s *Server) getUpdate(w http.ResponseWriter, _ *http.Request) error {
	if s.opts.Update == nil {
		return ok(w, selfupdate.Status{Why: "This build can’t update itself."})
	}
	return ok(w, s.opts.Update.Status())
}

// postAppUpdateCheck asks for the latest release now: 202 {job}.
func (s *Server) postAppUpdateCheck(w http.ResponseWriter, r *http.Request) error {
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	if s.opts.Update == nil {
		return apperr.New(apperr.Conflict, "This build can’t update itself.")
	}
	j, err := s.opts.Update.CheckNow(r.Context(), true)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postUpdateInstall downloads, checks and stages the release found, to be
// installed when the app next starts; with restart, the app restarts once it
// is staged: 202 {job}.
func (s *Server) postUpdateInstall(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Restart bool `json:"restart"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if s.opts.Update == nil {
		return apperr.New(apperr.Conflict, "This build can’t update itself.")
	}
	var done func()
	if body.Restart && s.opts.Restart != nil {
		done = s.opts.Restart
	}
	j, err := s.opts.Update.Install(r.Context(), done)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}
