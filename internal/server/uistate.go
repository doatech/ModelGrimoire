package server

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"unicode/utf8"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/library"
)

// StateStore keeps small pieces of app state by key, in app_state, which app
// owns.
type StateStore interface {
	// Load reads the value under key into v and says whether there was one.
	Load(ctx context.Context, key string, v any) bool
	Save(ctx context.Context, key string, v any) error
}

// UIState is what the page keeps across restarts (docs/api.md, "Routes and shapes").
// The server keeps the page's names for routes, groups and parts without
// knowing them; it only holds each to its limits. The window keeps its own
// place.
type UIState struct {
	Route   string             `json:"route"`   // the address after # shown last; "" is the Library's All models
	Recent  []string           `json:"recent"`  // Search's last things opened, most recent first
	Pinned  []string           `json:"pinned"`  // the sidebar items added to the Library's first group, in order
	Folded  []string           `json:"folded"`  // the sidebar groups folded
	Display map[string]Display `json:"display"` // each view's Display options, by the page's name for the view
	Used    map[string]int     `json:"used"`    // how often Search ran each action, by the page's id for it
}

// Display is one view's Display options (docs/design.md, "Library").
type Display struct {
	Layout string   `json:"layout"` // list or pictures
	Group  string   `json:"group"`  // added, kind, base, folder or none
	Order  string   `json:"order"`  // newest, oldest, name, size or used
	Height string   `json:"height"` // comfortable or compact
	Show   []string `json:"show"`   // the parts each row shows
	// Version is the version of the page's defaults the choices were kept
	// against (0 before it was kept), so the page can turn on, once, a part
	// that is on at first since.
	Version int `json:"version"`
}

// The limits on what the page keeps.
const (
	maxName                = 1024 // a route, a recent or pinned thing, a view's name: characters
	maxRecent, maxPinned   = 5, 50
	maxFolded, maxDisplays = 32, 200
	maxShow                = 32
	maxDisplayVersion      = 1000
	maxUsed, maxUses       = 100, 1_000_000
)

// uiStateKey is app_state's key for the state. Quiet dark's shape is kept
// under a key of its own, so a state an older UI saved is never read as one.
const uiStateKey = "page"

var (
	groupID = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,63}$`)
	partID  = regexp.MustCompile(`^[a-z][a-z0-9]{0,31}$`)
)

var displayChoices = map[string][]string{
	"layout": {"list", "pictures"},
	"group":  {"added", "kind", "base", "folder", "none"},
	"order":  {"newest", "oldest", "name", "size", "used"},
	"height": {"comfortable", "compact"},
}

func defaultUIState() UIState {
	return UIState{Recent: []string{}, Pinned: []string{}, Folded: []string{}, Display: map[string]Display{}, Used: map[string]int{}}
}

// named says whether s can name a route or a thing the page keeps: 1 to
// 1,024 characters.
func named(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= maxName
}

func (u UIState) check() error {
	if utf8.RuneCountInString(u.Route) > maxName {
		return apperr.Invalidf("route", "A route is at most %d characters.", maxName)
	}
	if len(u.Recent) > maxRecent {
		return apperr.Invalidf("recent", "Search keeps at most %d things opened.", maxRecent)
	}
	for _, s := range u.Recent {
		if !named(s) {
			return apperr.Invalidf("recent", "Each thing Search keeps must be named in 1 to %d characters.", maxName)
		}
	}
	if len(u.Pinned) > maxPinned {
		return apperr.Invalidf("pinned", "The sidebar keeps at most %d items in its first group.", maxPinned)
	}
	for _, s := range u.Pinned {
		if !named(s) {
			return apperr.Invalidf("pinned", "Each sidebar item must be named in 1 to %d characters.", maxName)
		}
	}
	if len(u.Folded) > maxFolded {
		return apperr.Invalidf("folded", "At most %d sidebar groups can be folded.", maxFolded)
	}
	for _, s := range u.Folded {
		if !groupID.MatchString(s) {
			return apperr.Invalidf("folded", "A folded group must be named by its id.")
		}
	}
	if len(u.Display) > maxDisplays {
		return apperr.Invalidf("display", "Display options are kept for at most %d views.", maxDisplays)
	}
	for name, d := range u.Display {
		if !named(name) {
			return apperr.Invalidf("display", "Display options must be kept by a view's name of 1 to %d characters.", maxName)
		}
		if err := d.check(); err != nil {
			return err
		}
	}
	if len(u.Used) > maxUsed {
		return apperr.Invalidf("used", "Search counts at most %d actions.", maxUsed)
	}
	for id, n := range u.Used {
		if !groupID.MatchString(id) || n < 1 || n > maxUses {
			return apperr.Invalidf("used", "Each action Search counts must be named by its id, and counted 1 to %d times.", maxUses)
		}
	}
	return nil
}

func (d Display) check() error {
	for field, value := range map[string]string{"layout": d.Layout, "group": d.Group, "order": d.Order, "height": d.Height} {
		if !slices.Contains(displayChoices[field], value) {
			return apperr.Invalidf("display", "Display options' %s must be one of its choices.", field)
		}
	}
	if d.Version < 0 || d.Version > maxDisplayVersion {
		return apperr.Invalidf("display", "Display options' version must be 0 to %d.", maxDisplayVersion)
	}
	if len(d.Show) > maxShow {
		return apperr.Invalidf("display", "A row shows at most %d parts.", maxShow)
	}
	seen := map[string]bool{}
	for _, id := range d.Show {
		if !partID.MatchString(id) || seen[id] {
			return apperr.Invalidf("display", "Each part a row shows must be named once, by its id.")
		}
		seen[id] = true
	}
	return nil
}

func (s *Server) getUIState(w http.ResponseWriter, r *http.Request) error {
	u := defaultUIState()
	if s.opts.State != nil {
		// Into a copy: a value changed by hand may be read half way before it
		// fails, or read whole and be out of range.
		var saved UIState
		if s.opts.State.Load(r.Context(), uiStateKey, &saved) && saved.check() == nil {
			u = saved
		}
	}
	return ok(w, u.filled())
}

// filled gives lists and maps left out as empty ones, so the page reads [] and
// {} and never null.
func (u UIState) filled() UIState {
	if u.Recent == nil {
		u.Recent = []string{}
	}
	if u.Pinned == nil {
		u.Pinned = []string{}
	}
	if u.Folded == nil {
		u.Folded = []string{}
	}
	if u.Display == nil {
		u.Display = map[string]Display{}
	}
	if u.Used == nil {
		u.Used = map[string]int{}
	}
	for name, d := range u.Display {
		if d.Show == nil {
			d.Show = []string{}
			u.Display[name] = d
		}
	}
	return u
}

func (s *Server) putUIState(w http.ResponseWriter, r *http.Request) error {
	u := defaultUIState() // what a body leaves out stays as it is by default
	if err := decode(r, &u); err != nil {
		return err
	}
	if err := u.check(); err != nil {
		return err
	}
	if s.opts.State == nil {
		return apperr.New(apperr.Conflict, "This layout can't be saved.")
	}
	u = u.filled()
	if err := s.opts.State.Save(r.Context(), uiStateKey, u); err != nil {
		return apperr.Wrap(err, apperr.Internal, "The layout couldn't be saved.")
	}
	return ok(w, u)
}

func (s *Server) getViews(w http.ResponseWriter, r *http.Request) error {
	views, err := s.opts.Library.Views(r.Context())
	if err != nil {
		return err
	}
	return ok(w, library.ViewList{Items: views})
}

func (s *Server) postView(w http.ResponseWriter, r *http.Request) error {
	var v library.NewView
	if err := decode(r, &v); err != nil {
		return err
	}
	added, err := s.opts.Library.AddView(r.Context(), v)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, added)
	return nil
}
