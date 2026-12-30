package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/version"
)

// ErrTooNew is returned when settings.json was written by a newer build.
var ErrTooNew = errors.New("settings are newer than this build")

// Service owns settings.json.
//
// Two locks, so a slow disk holds up only the next change: saving takes
// writing for the whole read, check, save and swap, one change at a time, and
// mu only to read or swap what is in memory, never across the write.
type Service struct {
	writing  sync.Mutex
	mu       sync.RWMutex
	path     string
	cur      Settings
	rev      uint64
	log      *slog.Logger
	onChange func(Snapshot)
	write    func(name string, data []byte, perm fs.FileMode) error // fsx.WriteFileAtomic; a test's hook
}

// Snapshot is the settings with their revision, which rises with every saved
// change. A page saves against the revision it read, so it can't undo a change
// it hasn't seen, and it can ignore an announcement older than what it holds.
type Snapshot struct {
	Revision uint64   `json:"revision"`
	Settings Settings `json:"settings"`
}

// LoadResult says how loading went, for the UI.
type LoadResult struct {
	Created bool // there was no file; defaults are in use and were saved
	Broken  bool // the file couldn't be read; it was kept as settings.json.broken
}

// Load reads the settings file at path. A missing file gives the defaults; an
// unreadable one, or one that repair can't bring into shape, is kept aside as
// .broken and the defaults are used. Settings that are readable but out of
// shape are repaired and saved, not refused.
func Load(path string, log *slog.Logger) (*Service, LoadResult, error) {
	log = log.With("component", "settings")
	s := &Service{path: path, rev: 1, log: log, write: fsx.WriteFileAtomic}
	var res LoadResult
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.cur = Defaults()
		res.Created = true
		return s, res, s.save(s.cur)
	case err != nil:
		return nil, res, err
	}
	cur, fixed, changed, err := decode(b)
	if errors.Is(err, ErrTooNew) {
		return nil, res, fmt.Errorf("%w; use a newer Model Grimoire", err)
	}
	if err == nil {
		if len(fixed) > 0 {
			log.Warn("settings repaired", "changes", fixed)
		}
		s.cur = cur
		if changed {
			err = s.save(cur)
		}
		return s, res, err
	}
	broken := path + ".broken"
	if rerr := fsx.SetAside(path); rerr != nil {
		return nil, res, fmt.Errorf("keeping unreadable settings aside: %w", rerr)
	}
	log.Warn("settings unreadable; using defaults", "kept", broken, "err", err)
	s.cur = Defaults()
	res.Broken = true
	return s, res, s.save(s.cur)
}

// Read returns the settings kept in path without changing the file, for the
// command line: the defaults when there is none, a repaired copy of one that
// needs it, and the defaults with an error saying why when it can't be read.
func Read(path string) (Settings, error) {
	// Through fsx, which shares delete, as Newer reads it: the app running
	// beside the command replaces the file when a setting is saved, and on
	// Windows can't while a handle that doesn't share delete is open on it.
	f, err := fsx.OpenRead(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Defaults(), nil
	}
	if err != nil {
		return Defaults(), err
	}
	b, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		return Defaults(), err
	}
	cur, _, _, err := decode(b)
	if err != nil {
		return Defaults(), err
	}
	return cur, nil
}

// decode reads a settings file's bytes for Load and Read: decoded over the
// defaults, repaired and checked. fixed names what the repair mended, and
// changed says the result is no longer what the file holds. A file from a
// newer build is ErrTooNew and is not repaired: like the database, settings
// are never downgraded, since an older build would drop what it doesn't know.
func decode(b []byte) (cur Settings, fixed []string, changed bool, err error) {
	cur = Defaults()
	if err := json.Unmarshal(b, &cur); err != nil {
		return Settings{}, nil, false, err
	}
	if cur.Version > Version {
		return Settings{}, nil, false, fmt.Errorf("%w: settings.json is version %d and this build knows up to %d",
			ErrTooNew, cur.Version, Version)
	}
	before, _ := json.Marshal(cur)
	fixed = repair(&cur)
	if err := Check(cur); err != nil {
		return Settings{}, nil, false, err
	}
	after, _ := json.Marshal(cur)
	return cur, fixed, !bytes.Equal(before, after), nil
}

// Newer says, writing nothing, whether settings.json at path was written by a
// newer build than this one, and by which version of the app when it says
// (by is "" when it doesn't). A missing file, or one that isn't JSON, isn't
// newer: Load deals with it. One that can't be read is an error, which stops
// the start as a newer one does (spec.md § 11).
func Newer(path string) (newer bool, by string, err error) {
	// Through fsx, which shares delete: the running instance may replace
	// the file meanwhile.
	f, err := fsx.OpenRead(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	b, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		return false, "", err
	}
	var head struct {
		Version int    `json:"version"`
		App     string `json:"app"`
	}
	if json.Unmarshal(b, &head) != nil || head.Version <= Version {
		return false, "", nil
	}
	return true, head.App, nil
}

// OnChange sets the function told about every saved change. It runs with none
// of the service's locks held, so it may save a setting itself, and is given
// the settings as they are just before it runs, not as its change left them.
// Two quick changes may be told in either order, or both with the later, so
// one may be told an older revision after a newer one: the revision puts the
// order right, as the app and the page read it.
func (s *Service) OnChange(fn func(Snapshot)) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// Get returns a copy of the current settings.
func (s *Service) Get() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur.Clone()
}

// Snapshot returns a copy of the current settings with their revision.
func (s *Service) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Snapshot{s.rev, s.cur.Clone()}
}

// Update changes the settings through fn, which edits a copy. The change is
// checked, saved and announced, or refused whole. This is the app's own way in,
// folder paths from a dialog included.
func (s *Service) Update(fn func(*Settings) error) (Snapshot, error) {
	return s.change(func() (Snapshot, error) {
		// Only a writer changes cur, and writing is held, so it is read
		// here without mu.
		next := s.cur.Clone()
		if err := fn(&next); err != nil {
			return Snapshot{}, err
		}
		return s.commit(next)
	})
}

// Replace sets all settings at once (the API's PUT), checked like Update. rev
// must be the current revision. Folder paths may be cleared or removed but not
// added or changed: a path enters only through a dialog the person answers
// (docs/security.md, "The local server", 8).
func (s *Service) Replace(rev uint64, next Settings) (Snapshot, error) {
	return s.change(func() (Snapshot, error) {
		if rev != s.rev {
			return Snapshot{}, apperr.New(apperr.Stale, "The settings were changed elsewhere. Check them and try again.")
		}
		if field := addedPath(s.cur, next); field != "" {
			return Snapshot{}, apperr.Invalidf(field, "Choose this folder in the folder dialog.")
		}
		return s.commit(next.Clone())
	})
}

// change runs save, a change of the settings, with s.writing held, then
// tells OnChange's function of it once it is saved, with no lock held. The
// lock is let go however save ends: a panic in it, recovered by the server,
// leaves the next save free.
func (s *Service) change(save func() (Snapshot, error)) (Snapshot, error) {
	out, err := func() (Snapshot, error) {
		s.writing.Lock()
		defer s.writing.Unlock()
		return save()
	}()
	if err != nil {
		return Snapshot{}, err
	}
	s.mu.RLock()
	fn := s.onChange
	s.mu.RUnlock()
	if fn != nil {
		fn(s.Snapshot())
	}
	return out, nil
}

// SetFolder puts a folder the person chose in a folder dialog into field: the
// records or workflows folder is replaced, and an output folder is added to
// the list unless it is there already (in any case).
func (s *Service) SetFolder(field, path string) (Snapshot, error) {
	return s.Update(func(st *Settings) error {
		switch field {
		case "sidecars.recordsFolder":
			st.Sidecars.RecordsFolder = path
		case "pictures.workflowsFolder":
			st.Pictures.WorkflowsFolder = path
		case "pictures.outputFolders":
			if !slices.ContainsFunc(st.Pictures.OutputFolders, func(p string) bool { return strings.EqualFold(p, path) }) {
				st.Pictures.OutputFolders = append(st.Pictures.OutputFolders, path)
			}
		default:
			return apperr.Invalidf("field", "%q isn't a folder setting.", field)
		}
		return nil
	})
}

// addedPath names the first folder path in next that cur doesn't have.
func addedPath(cur, next Settings) string {
	switch {
	case next.Sidecars.RecordsFolder != "" && next.Sidecars.RecordsFolder != cur.Sidecars.RecordsFolder:
		return "sidecars.recordsFolder"
	case next.Pictures.WorkflowsFolder != "" && next.Pictures.WorkflowsFolder != cur.Pictures.WorkflowsFolder:
		return "pictures.workflowsFolder"
	}
	for _, p := range next.Pictures.OutputFolders {
		if !slices.Contains(cur.Pictures.OutputFolders, p) {
			return "pictures.outputFolders"
		}
	}
	return ""
}

// commit checks, saves and swaps in next, with s.writing held. The swap
// comes after the save, so the file is never older than what readers see.
func (s *Service) commit(next Settings) (Snapshot, error) {
	if err := Check(next); err != nil {
		return Snapshot{}, err
	}
	if err := s.save(next); err != nil {
		return Snapshot{}, err
	}
	s.mu.Lock()
	s.cur = next
	s.rev++
	out := Snapshot{s.rev, next.Clone()}
	s.mu.Unlock()
	return out, nil
}

func (s *Service) save(v Settings) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	// The version that wrote it goes beside the settings, for an older build
	// refusing it to name; the settings themselves don't carry it.
	if err := enc.Encode(struct {
		Settings
		App string `json:"app"`
	}{v, version.Version}); err != nil {
		return err
	}
	// The person's alone: it names their folders.
	return s.write(s.path, buf.Bytes(), 0o600)
}
