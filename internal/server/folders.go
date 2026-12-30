package server

import (
	"context"
	"net/http"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// FolderChooser shows the native folder dialog, the only way a folder path
// enters the app (docs/security.md, "The local server", 8). It answers "" when
// the person cancels.
type FolderChooser interface {
	ChooseFolder(ctx context.Context, title string) (string, error)
}

// chooseFolder asks the person for a folder through the window's dialog, one
// dialog at a time. "" means they cancelled.
func (s *Server) chooseFolder(ctx context.Context, title string) (string, error) {
	if s.opts.Chooser == nil {
		return "", apperr.New(apperr.Conflict, "A folder can only be chosen in Model Grimoire's own window.")
	}
	if !s.dialog.TryLock() {
		return "", apperr.New(apperr.Busy, "Another dialog is already open. Close it first.")
	}
	defer s.dialog.Unlock()
	path, err := s.opts.Chooser.ChooseFolder(ctx, title)
	if err != nil && ctx.Err() != nil {
		// The page went away, or the app is stopping, before the person answered.
		return "", apperr.Wrap(err, apperr.Conflict, "The folder dialog closed before a folder was chosen.")
	}
	return path, err
}

// folderTitles are the settings that hold folders, with the dialog's title
// for each.
var folderTitles = map[string]string{
	"sidecars.recordsFolder":   "Choose the folder for records",
	"pictures.workflowsFolder": "Choose the workflows folder",
	"pictures.outputFolders":   "Add an output folder",
}

// postSettingsFolder sets a folder setting to the folder the person picks:
// the records and workflows folders are set, an output folder is added. The
// body names the field and says {"dialog": true}; it never holds a path.
func (s *Server) postSettingsFolder(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Field  string `json:"field"`
		Dialog bool   `json:"dialog"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	title, known := folderTitles[body.Field]
	if !known {
		return apperr.Invalidf("field", "Folders are chosen for sidecars.recordsFolder, pictures.workflowsFolder and pictures.outputFolders.")
	}
	if !body.Dialog {
		return apperr.Invalidf("dialog", "A folder is set by choosing it in a folder dialog.")
	}
	path, err := s.chooseFolder(r.Context(), title)
	if err != nil {
		return err
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent) // cancelled: nothing changes
		return nil
	}
	saved, err := s.opts.Settings.SetFolder(body.Field, path)
	if err != nil {
		return err
	}
	return ok(w, saved)
}
