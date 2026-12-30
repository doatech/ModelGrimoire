package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/secrets"
	"github.com/doatech/modelgrimoire/internal/settings"
)

// routes is the API: one line per route, so every route gets the same guards.
// docs/api.md, "Routes and shapes", points here rather than listing them.
func (s *Server) routes() []route {
	return []route{
		{pattern: "GET /api/app", handler: s.getApp},
		{pattern: "POST /api/app/open", handler: s.postAppOpen},
		{pattern: "POST /api/app/launch-link", handler: s.postLaunchLink},
		{pattern: "POST /api/app/open-external", handler: s.postOpenExternal},
		{pattern: "POST /api/app/keep-data-folder", handler: s.postKeepDataFolder},
		{pattern: "POST /api/app/reveal", handler: s.postAppReveal},
		{pattern: "GET /api/events", handler: s.getEvents},
		{pattern: "GET /api/log", handler: s.getLog},
		{pattern: "GET /api/settings", handler: s.getSettings},
		{pattern: "PUT /api/settings", handler: s.putSettings},
		{pattern: "POST /api/settings/folder", handler: s.postSettingsFolder},
		{pattern: "GET /api/ui-state", handler: s.getUIState},
		{pattern: "PUT /api/ui-state", handler: s.putUIState},
		{pattern: "GET /api/accounts", handler: s.getAccounts},
		{pattern: "PUT /api/accounts/{service}", handler: s.putAccount},
		{pattern: "DELETE /api/accounts/{service}", handler: s.deleteAccount},
		{pattern: "GET /api/jobs", handler: s.getJobs},
		{pattern: "POST /api/jobs/{id}/stop", handler: s.postJobStop},
		{pattern: "GET /api/activity", handler: s.getActivity},
		{pattern: "GET /api/roots", handler: s.getRoots},
		{pattern: "POST /api/roots", handler: s.postRoot},
		{pattern: "POST /api/roots/look", handler: s.postRootLook},
		{pattern: "PATCH /api/roots/{id}", handler: s.patchRoot},
		{pattern: "DELETE /api/roots/{id}", handler: s.deleteRoot},
		{pattern: "GET /api/space", handler: s.getSpace},
		{pattern: "GET /api/comfy/installs", handler: s.getInstalls},
		{pattern: "GET /api/comfy/snippets", handler: s.getSnippets},
		{pattern: "POST /api/workflows/needs", handler: s.postWorkflowNeeds, maxBody: maxWorkflowBody},
		{pattern: "POST /api/workflows/find", handler: s.postWorkflowFind, maxBody: maxWorkflowBody},
		{pattern: "POST /api/workflows/fixed-copy", handler: s.postWorkflowFixedCopy, maxBody: maxWorkflowBody},
		{pattern: "POST /api/export", handler: s.postExport},
		{pattern: "POST /api/restore/preview", handler: s.postRestorePreview, maxBody: maxRestoreBody},
		{pattern: "POST /api/restore", handler: s.postRestoreLibrary},
		{pattern: "GET /api/update", handler: s.getUpdate},
		{pattern: "POST /api/update/check", handler: s.postAppUpdateCheck},
		{pattern: "POST /api/update/install", handler: s.postUpdateInstall},
		{pattern: "GET /api/layout", handler: s.getLayout},
		{pattern: "GET /api/views", handler: s.getViews},
		{pattern: "POST /api/views", handler: s.postView},
		{pattern: "PATCH /api/views/{id}", handler: s.patchView},
		{pattern: "DELETE /api/views/{id}", handler: s.deleteView},
		{pattern: "GET /api/collections", handler: s.getCollections},
		{pattern: "POST /api/collections", handler: s.postCollection},
		{pattern: "PATCH /api/collections/{id}", handler: s.patchCollection},
		{pattern: "DELETE /api/collections/{id}", handler: s.deleteCollection},
		{pattern: "POST /api/collections/{id}/{action}", handler: s.postCollect},
		{pattern: "POST /api/links", handler: s.postLinks},
		{pattern: "POST /api/resolve", handler: s.postResolve},
		{pattern: "POST /api/search", handler: s.postSearch},
		{pattern: "GET /api/downloads", handler: s.getDownloads},
		{pattern: "POST /api/downloads", handler: s.postDownloads},
		{pattern: "GET /api/downloads/{id}", handler: s.getDownload},
		{pattern: "PATCH /api/downloads/{id}", handler: s.patchDownload},
		{pattern: "POST /api/downloads/{id}/{action}", handler: s.postDownloadAction},
		{pattern: "POST /api/downloads/{all}", handler: s.postDownloadsAll},
		{pattern: "GET /api/hosts", handler: s.getHosts},
		{pattern: "GET /api/previews/{key}", handler: s.getPreview},
		{pattern: "GET /api/models", handler: s.getModels},
		{pattern: "GET /api/search", handler: s.getSearch},
		{pattern: "GET /api/models/{id}", handler: s.getModel},
		{pattern: "GET /api/models/{id}/header", handler: s.getModelHeader},
		{pattern: "GET /api/models/{id}/files", handler: s.getModelFiles},
		{pattern: "GET /api/models/{id}/versions", handler: s.getModelVersions},
		{pattern: "POST /api/models/{id}/reveal", handler: s.postReveal},
		{pattern: "POST /api/folders/reveal", handler: s.postRevealFolder},
		{pattern: "POST /api/models/move", handler: s.postMove},
		{pattern: "GET /api/models/move/undo", handler: s.getUndoable},
		{pattern: "POST /api/models/move/undo", handler: s.postUndoMove},
		{pattern: "POST /api/models/move/preview", handler: s.postMovePreview},
		{pattern: "POST /api/models/{id}/rename", handler: s.postRename},
		{pattern: "POST /api/models/delete/preview", handler: s.postDeletePreview},
		{pattern: "POST /api/models/delete", handler: s.postDelete},
		{pattern: "POST /api/models/offload/preview", handler: s.postOffloadPreview},
		{pattern: "POST /api/models/offload", handler: s.postOffload},
		{pattern: "POST /api/models/bring-back", handler: s.postBringBack},
		{pattern: "PATCH /api/models/{id}", handler: s.patchModel},
		{pattern: "POST /api/models/mark", handler: s.postMark},
		{pattern: "POST /api/models/adult", handler: s.postAdult},
		{pattern: "POST /api/models/update-check", handler: s.postUpdateCheck},
		{pattern: "POST /api/models/identify", handler: s.postIdentify},
		{pattern: "POST /api/models/{id}/identify", handler: s.postIdentifyFrom},
		{pattern: "POST /api/models/{id}/link", handler: s.postLinkByHand},
		{pattern: "POST /api/models/{id}/restore", handler: s.postRestore},
		{pattern: "GET /api/civitai/read-again", handler: s.getReadAgain},
		{pattern: "POST /api/civitai/read-again", handler: s.postReadAgain},
		{pattern: "POST /api/models/{id}/update", handler: s.postModelUpdate},
		{pattern: "POST /api/models/{id}/skip-update", handler: s.postSkipUpdate},
		{pattern: "POST /api/models/places", handler: s.postPlaces},
		{pattern: "POST /api/models/kind-folder", handler: s.postKindFolder},
		{pattern: "GET /api/destinations", handler: s.getDestinations},
		{pattern: "PUT /api/destinations", handler: s.putDestinations},
		{pattern: "GET /api/models/{id}/pictures", handler: s.getPictures},
		{pattern: "POST /api/models/{id}/pictures/fetch", handler: s.postFetchPictures},
		{pattern: "GET /api/models/{id}/pictures/{n}", handler: s.getPicture},
		{pattern: "PUT /api/models/{id}/lead", handler: s.putLead},
		{pattern: "DELETE /api/models/{id}/lead", handler: s.deleteLead},
		{pattern: "GET /api/tree", handler: s.getTree},
		{pattern: "GET /api/hidden-folders", handler: s.getHiddenFolders},
		{pattern: "PUT /api/hidden-folders", handler: s.putHiddenFolders},
		{pattern: "POST /api/library/scan", handler: s.postScan},
		{pattern: "GET /api/tend", handler: s.getTend},
		{pattern: "GET /api/tend/space/where", handler: s.getTendWhere},
		{pattern: "GET /api/tend/rules", handler: s.getTendRules},
		{pattern: "GET /api/tend/{kind}", handler: s.getTendList},
		{pattern: "POST /api/tend/plan", handler: s.postTendPlan},
		{pattern: "POST /api/tend/apply", handler: s.postTendApply},
		{pattern: "POST /api/tend/{kind}/keep", handler: s.postTendKeep},
	}
}

func (s *Server) getApp(w http.ResponseWriter, _ *http.Request) error {
	info := s.opts.Info
	info.DataFolderShared = info.DataFolderShared && !s.kept.Load()
	return ok(w, info)
}

func (s *Server) postKeepDataFolder(w http.ResponseWriter, r *http.Request) error {
	var body struct{}
	if err := decode(r, &body); err != nil {
		return err
	}
	if s.opts.KeepDataFolder != nil {
		if err := s.opts.KeepDataFolder(); err != nil {
			return apperr.Wrap(err, apperr.Internal, "Model Grimoire couldn't save this choice, so the warning may show again next time.")
		}
	}
	s.kept.Store(true)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// postAppReveal shows the data folder, or its logs folder, in Explorer
// (Settings › Advanced). The page names one of the two, never a path.
func (s *Server) postAppReveal(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Folder string `json:"folder"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	p := s.opts.Info.DataFolder
	switch body.Folder {
	case "data":
	case "logs":
		p = filepath.Join(p, "logs")
	default:
		return apperr.Invalidf("folder", "Name the data folder or its logs.")
	}
	if s.opts.Reveal == nil || p == "" {
		return apperr.New(apperr.Conflict, fileManager+" can't be opened from here.")
	}
	if err := s.opts.Reveal(p); err != nil {
		return fromDesktop(err, fileManager+" couldn't open the folder.")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) postAppOpen(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		Link string `json:"link"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if s.opts.OnOpen != nil {
		if err := s.opts.OnOpen(body.Link); err != nil {
			return err
		}
	}
	// With no page listening, the event reaches no one: the next page to
	// open takes the links as it takes the launch link, the newest
	// maxHeldLinks of them.
	if body.Link != "" && s.pages.Load() == 0 {
		s.launchMu.Lock()
		links := append(strings.Split(s.launch, "\n"), strings.Split(body.Link, "\n")...)
		links = slices.DeleteFunc(links, func(l string) bool { return l == "" })
		s.launch = strings.Join(links[max(0, len(links)-maxHeldLinks):], "\n")
		s.launchMu.Unlock()
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// maxHeldLinks is the most links kept for a page while none is open: an
// assistant may propose again and again.
const maxHeldLinks = 100

// postLaunchLink hands the page the link the app was started with, once:
// published as an event at start, it would come before the page listens.
func (s *Server) postLaunchLink(w http.ResponseWriter, r *http.Request) error {
	if err := decode(r, &struct{}{}); err != nil {
		return err
	}
	s.launchMu.Lock()
	link := s.launch
	s.launch = ""
	s.launchMu.Unlock()
	return ok(w, map[string]string{"link": link})
}

// fileManager is what shows a folder, as its system names it.
var fileManager = map[bool]string{true: "File Explorer", false: "The file manager"}[runtime.GOOS == "windows"]

// fromDesktop keeps a refusal the desktop worded itself (no desktop to show
// on), and words any other failure as message.
func fromDesktop(err error, message string) error {
	if e, ok := errors.AsType[*apperr.Error](err); ok {
		return e
	}
	return apperr.Wrap(err, apperr.Internal, message)
}

func (s *Server) postOpenExternal(w http.ResponseWriter, r *http.Request) error {
	var body struct {
		URL string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if s.opts.OpenURL == nil {
		return apperr.New(apperr.Conflict, "Model Grimoire can't open links here.")
	}
	if !isHTTPS(body.URL) {
		return apperr.Invalidf("url", "Only https:// links can be opened in the browser.")
	}
	if err := s.opts.OpenURL(body.URL); err != nil {
		return fromDesktop(err, "The link couldn't be opened in the browser.")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) getLog(w http.ResponseWriter, r *http.Request) error {
	var after uint64
	if v := r.URL.Query().Get("after"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return apperr.Invalidf("after", "after must be a sequence number.")
		}
		after = n
	}
	lines := s.opts.LogRing.After(after)
	if lines == nil {
		lines = []logEntry{}
	}
	return ok(w, map[string]any{"lines": lines})
}

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request) error {
	return ok(w, s.opts.Settings.Snapshot())
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) error {
	var next settings.Snapshot
	if err := decode(r, &next); err != nil {
		return err
	}
	saved, err := s.opts.Settings.Replace(next.Revision, next.Settings)
	if err != nil {
		return err
	}
	return ok(w, saved)
}

// knownService is whether name is a service whose token the app keeps: the
// secrets store says which, so the list is written once, in app.
func (s *Server) knownService(name string) bool {
	return slices.Contains(s.opts.Secrets.Names(), name)
}

// credential is a service's token by the name the service gives it, for a
// sentence (docs/ui-glossary.md).
func credential(service string) string {
	switch service {
	case "civitai":
		return "Civitai API key"
	case "huggingface":
		return "Hugging Face access token"
	}
	return "token"
}

// fromEnv refuses to change a token that comes from an environment variable:
// that one wins, so a change here would do nothing the person could see.
func (s *Server) fromEnv(name string) error {
	if st := s.opts.Secrets.Status(name); st.Source == secrets.Env {
		return apperr.New(apperr.Conflict, "This "+credential(name)+" comes from the "+st.Env+" environment variable. Change or clear it there, then restart Model Grimoire.")
	}
	return nil
}

func (s *Server) getAccounts(w http.ResponseWriter, _ *http.Request) error {
	out := map[string]any{}
	for _, name := range s.opts.Secrets.Names() {
		out[name] = s.opts.Secrets.Status(name)
	}
	return ok(w, out)
}

func (s *Server) putAccount(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("service")
	if !s.knownService(name) {
		return apperr.New(apperr.NotFound, "There is no such service.")
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := decode(r, &body); err != nil {
		return err
	}
	if err := s.fromEnv(name); err != nil {
		return err
	}
	if body.Token == "" || len(body.Token) > 4096 {
		return apperr.Invalidf("token", "Paste the %s from your account settings.", credential(name))
	}
	if err := s.opts.Secrets.Set(name, body.Token); err != nil {
		return apperr.Wrap(err, apperr.Internal, "The "+credential(name)+" couldn't be saved.")
	}
	return ok(w, s.opts.Secrets.Status(name))
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) error {
	name := r.PathValue("service")
	if !s.knownService(name) {
		return apperr.New(apperr.NotFound, "There is no such service.")
	}
	if err := s.fromEnv(name); err != nil {
		return err
	}
	if err := s.opts.Secrets.Clear(name); err != nil {
		return apperr.Wrap(err, apperr.Internal, "The "+credential(name)+" couldn't be removed.")
	}
	return ok(w, s.opts.Secrets.Status(name))
}
