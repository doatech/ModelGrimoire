package server

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/workflow"
)

// maxWorkflowBody takes a file of 8 MiB in base64, with room for its name.
const maxWorkflowBody = 12 << 20

// workflowFile is what a request names: a workflow's or prompt's JSON text,
// or a dropped file's name and bytes in base64. The page sends a file's
// bytes, never its path.
type workflowFile struct {
	Workflow string `json:"workflow"`
	Name     string `json:"name"`
	Data     string `json:"data"`
}

// texts reads what f holds.
func (f workflowFile) texts() (workflow.Texts, error) {
	var data []byte
	switch {
	case (f.Workflow == "") == (f.Data == ""):
		return workflow.Texts{}, apperr.Invalidf("workflow", "Send a workflow, or a file's data.")
	case f.Workflow != "":
		data = []byte(f.Workflow)
	default:
		var err error
		if data, err = base64.StdEncoding.DecodeString(f.Data); err != nil {
			return workflow.Texts{}, apperr.Invalidf("data", "The file's data isn't base64.")
		}
	}
	if len(data) > workflow.MaxText {
		return workflow.Texts{}, apperr.New(apperr.TooLarge, "The file is larger than 8 MiB.")
	}
	t, err := workflow.ReadData(data)
	return t, refused(err)
}

// refused turns the reader's refusal into an answer for people.
func refused(err error) error {
	if r, ok := errors.AsType[*workflow.Refused](err); ok {
		return apperr.Invalidf("data", "%s", r.Why)
	}
	return err
}

// postWorkflowFind answers what a workflow or picture needs, as needs does,
// with what the services have for each missing model (docs/spec.md, § 8
// "Finding what is missing"). It sends them only names and hashes the file
// holds, and only when the person asks.
func (s *Server) postWorkflowFind(w http.ResponseWriter, r *http.Request) error {
	var body workflowFile
	if err := decode(r, &body); err != nil {
		return err
	}
	t, err := body.texts()
	if err != nil {
		return err
	}
	needed, err := s.opts.Workflows.Find(r.Context(), t)
	if err != nil {
		return refused(err)
	}
	return ok(w, needed)
}

// postWorkflowNeeds answers what a workflow or picture needs, each model here
// (where) or missing, with its link when the workflow gives one (docs/spec.md,
// § 8 "What this needs").
func (s *Server) postWorkflowNeeds(w http.ResponseWriter, r *http.Request) error {
	var body workflowFile
	if err := decode(r, &body); err != nil {
		return err
	}
	t, err := body.texts()
	if err != nil {
		return err
	}
	needed, err := s.opts.Workflows.Needs(r.Context(), t)
	if err != nil {
		return refused(err)
	}
	return ok(w, needed)
}

// FileSaver shows the native save dialog: a fixed copy is written only where
// the person chose (docs/security.md). It answers "" when they cancel.
type FileSaver interface {
	ChooseSaveFile(ctx context.Context, title, folder, name string) (string, error)
}

// postWorkflowFixedCopy answers a fixed copy of a workflow (or of a prompt
// read alone), each name here written as ComfyUI lists it (docs/spec.md, § 8
// "Fixed copies"). With save, it is written where the person chooses in the
// save dialog, never over a file; 204 when they cancel.
func (s *Server) postWorkflowFixedCopy(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		workflowFile
		Save bool `json:"save"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	t, err := body.texts()
	if err != nil {
		return err
	}
	fixed, err := s.opts.Workflows.Fixed(r.Context(), t)
	if err != nil {
		return refused(err)
	}
	if !body.Save {
		return ok(w, fixed)
	}
	saver, can := s.opts.Chooser.(FileSaver)
	if s.opts.Chooser == nil || !can {
		return apperr.New(apperr.Conflict, "A file can only be saved from Model Grimoire's own window.")
	}
	if !s.dialog.TryLock() {
		return apperr.New(apperr.Busy, "Another dialog is already open. Close it first.")
	}
	defer s.dialog.Unlock()
	path, err := saver.ChooseSaveFile(r.Context(), "Save the fixed workflow", s.workflowsFolder(r.Context()), fixedName(body.Name))
	if err != nil {
		if r.Context().Err() != nil {
			return apperr.Wrap(err, apperr.Conflict, "The save dialog closed before a location was chosen.")
		}
		return err
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent) // cancelled: nothing written
		return nil
	}
	// Made again now: a move that ended while the dialog was open is named
	// as it is.
	if fixed, err = s.opts.Workflows.Fixed(r.Context(), t); err != nil {
		return refused(err)
	}
	saved, err := workflow.SaveNew(path, []byte(fixed.JSON))
	if err != nil {
		return refused(err)
	}
	s.log.Info("fixed workflow saved", "file", saved)
	return ok(w, map[string]any{"from": fixed.From, "json": fixed.JSON, "saved": saved})
}

// workflowsFolder is where the save dialog starts: ComfyUI's
// user/default/workflows when the main library folder is an install's models
// and that folder is there, else the workflows folder setting.
func (s *Server) workflowsFolder(ctx context.Context) string {
	if s.opts.Comfy != nil && s.opts.Library != nil {
		if roots, err := s.opts.Library.Roots(ctx); err == nil {
			for _, rt := range roots {
				if !rt.Main {
					continue
				}
				if dir, ok := s.opts.Comfy.Reading(ctx).Workflows(rt.Path); ok {
					if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
						return dir
					}
				}
			}
		}
	}
	return s.opts.Settings.Get().Pictures.WorkflowsFolder
}

// fixedName is the name offered for a fixed copy of the file name: its stem
// and .json.
func fixedName(name string) string {
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	if stem = safepath.CleanName(stem); stem == "" {
		stem = "workflow"
	}
	return stem + ".json"
}
