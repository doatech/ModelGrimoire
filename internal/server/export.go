package server

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/export"
)

// maxRestoreBody is an export file (docs/security.md, "The local server", 9).
const maxRestoreBody = export.MaxFile

// postExport asks where in the save dialog, then exports the library there:
// 202 {job}, or 204 when the person cancelled (docs/spec.md, § 10).
func (s *Server) postExport(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Dialog bool `json:"dialog"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if !body.Dialog {
		return apperr.Invalidf("dialog", "Choose where to save the export in the save dialog.")
	}
	saver, can := s.opts.Chooser.(FileSaver)
	if s.opts.Chooser == nil || !can || s.opts.Export == nil {
		return apperr.New(apperr.Conflict, "The library can only be exported from Model Grimoire's own window.")
	}
	if !s.dialog.TryLock() {
		return apperr.New(apperr.Busy, "Another dialog is already open. Close it first.")
	}
	path, err := saver.ChooseSaveFile(r.Context(), "Export the library", "", export.FileName(time.Now()))
	s.dialog.Unlock()
	if err != nil {
		if r.Context().Err() != nil {
			return apperr.Wrap(err, apperr.Conflict, "The save dialog closed before a file was chosen.")
		}
		return err
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent) // cancelled: nothing written
		return nil
	}
	j, err := s.opts.Export.Export(r.Context(), path)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}

// postRestorePreview reads an export sent as the body, as data, and answers
// what restoring it would change.
func (s *Server) postRestorePreview(w http.ResponseWriter, r *http.Request) error {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return apperr.New(apperr.NotJSON, "The request body must be JSON.")
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		if _, tooBig := errors.AsType[*http.MaxBytesError](err); tooBig {
			return apperr.New(apperr.TooLarge, "The file is larger than 32 MB, the most an export can be.")
		}
		if errors.Is(err, os.ErrDeadlineExceeded) { // guard's time for a body
			return apperr.New(apperr.BadRequest, "The file took too long to arrive. Try again.")
		}
		return apperr.Wrap(err, apperr.BadRequest, "The file couldn't be read.")
	}
	f, err := export.Read(data)
	if r, ok := errors.AsType[*export.Refused](err); ok {
		return apperr.Invalidf(r.Field, "%s", r.Why)
	}
	if err != nil {
		return err
	}
	if s.opts.Export == nil {
		return apperr.New(apperr.Conflict, "A library can't be restored here.")
	}
	p, err := s.opts.Export.Preview(r.Context(), f)
	if err != nil {
		return err
	}
	return ok(w, p)
}

// postRestoreLibrary applies the restore its preview answered confirm with, and
// queues the missing models download names: 202 {job}; 409 stale when
// anything changed since.
func (s *Server) postRestoreLibrary(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Confirm  string `json:"confirm"`
		Download []int  `json:"download"`
		Other    []int  `json:"other"` // of download, those linked by hand whose page's file is asked for
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if s.opts.Export == nil {
		return apperr.New(apperr.Conflict, "A library can't be restored here.")
	}
	j, err := s.opts.Export.Apply(r.Context(), body.Confirm, body.Download, body.Other)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"job": j.ID})
	return nil
}
