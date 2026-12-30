package export

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/source"
)

const (
	previewsKept = 5                // previews Apply can take, the newest
	previewLife  = 30 * time.Minute // and for how long
)

var errStale = apperr.New(apperr.Stale, "The library has changed since this restore was shown. Check it again.")

// Preview is what restoring a file would do (`POST /api/restore/preview`): the models here it changes, the collections it makes, the models
// not here, and the value Apply needs.
type Preview struct {
	Exported    time.Time `json:"exported"`
	App         string    `json:"app"`
	Models      int       `json:"models"`      // in the file
	Here        int       `json:"here"`        // of them found here
	Unchanged   int       `json:"unchanged"`   // models here it changes nothing of
	Changes     []Change  `json:"changes"`     // by place
	Collections []string  `json:"collections"` // made, as no collection here has the name
	Missing     []Missing `json:"missing"`     // in the file's order
	Overwrites  int       `json:"overwrites"`  // changes that replace what the person set here
	Confirm     string    `json:"confirm"`
}

// Change is what a restore does to a model here.
type Change struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`  // its file's
	Place string `json:"place"` // its folder, as Tend names places
	// Note, Mark and Adult are set when they change: what they are and what
	// they become.
	Note        *Edit[string] `json:"note,omitempty"`
	Mark        *Edit[string] `json:"mark,omitempty"`
	Adult       *Edit[*bool]  `json:"adult,omitempty"`
	Collections []string      `json:"collections"` // it joins
	// Overwrites says a note or mark the person set here is replaced.
	Overwrites bool `json:"overwrites"`
	was, to    library.Personal
}

// Edit is a value and what a restore makes it.
type Edit[T any] struct {
	From T `json:"from"`
	To   T `json:"to"`
}

// Missing is a model of the file that isn't here, and where it can be
// downloaded to.
type Missing struct {
	N     int             `json:"n"` // its place in the file's models, from 0
	File  string          `json:"file"`
	Title string          `json:"title"`
	Size  int64           `json:"size"`
	Kind  string          `json:"kind"`
	Base  string          `json:"base"`
	To    *library.Folder `json:"to"`    // where it goes; null when it can't be downloaded
	Place string          `json:"place"` // that folder, for showing
	Why   string          `json:"why"`   // why it can't be downloaded; "" when it can
	// Linked says the model was linked by hand to a page: what can be
	// downloaded is that page's file, PageFile ("" when its name wasn't
	// kept), a different file from File. Apply queues it only when the
	// person names it again, in other.
	Linked   bool   `json:"linked"`
	PageFile string `json:"pageFile"`
	link     string
	ident    string
}

// here is a present model as a restore matches it.
type here struct {
	id                   int64
	name, root, dir, sha string
	label                string // its library folder's
	size                 int64
	personal             library.Personal
	collections          map[string]bool // folded names
	claimed              bool
}

// Preview reads what restoring f would change, and keeps f for Apply.
func (s *Service) Preview(ctx context.Context, f *File) (Preview, error) {
	p, err := s.preview(ctx, f)
	if err != nil {
		return Preview{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for c, k := range s.previews {
		if now.Sub(k.made) > previewLife {
			delete(s.previews, c)
		}
	}
	for len(s.previews) >= previewsKept {
		oldest := ""
		for c, k := range s.previews {
			if oldest == "" || k.made.Before(s.previews[oldest].made) {
				oldest = c
			}
		}
		delete(s.previews, oldest)
	}
	s.previews[p.Confirm] = kept{f: f, made: now}
	return p, nil
}

func (s *Service) preview(ctx context.Context, f *File) (Preview, error) {
	roots, err := s.opts.Library.Roots(ctx)
	if err != nil {
		return Preview{}, err
	}
	label := map[string]library.Root{}
	for _, r := range roots {
		label[strings.ToLower(r.Label)] = r
	}
	place := func(root, dir string) string {
		for _, r := range roots {
			if r.ID == root {
				return strings.TrimSuffix(r.Label+"/"+dir, "/")
			}
		}
		return dir
	}
	models, names, err := s.present(ctx)
	if err != nil {
		return Preview{}, err
	}
	for _, m := range models {
		for _, r := range roots {
			if r.ID == m.root {
				m.label = r.Label
			}
		}
	}
	p := Preview{Exported: f.Exported, App: f.App, Models: len(f.Models), Changes: []Change{}, Collections: []string{}, Missing: []Missing{}}
	made := map[string]bool{}
	for _, c := range f.Collections {
		if k := strings.ToLower(c); !names[k] && !made[k] {
			made[k] = true
			p.Collections = append(p.Collections, c)
		}
	}
	bySHA, byName := map[string][]*here{}, map[string][]*here{}
	for _, m := range models {
		if m.sha != "" {
			bySHA[m.sha] = append(bySHA[m.sha], m)
		}
		byName[nameKey(m.name, m.size)] = append(byName[nameKey(m.name, m.size)], m)
	}
	// Entries that share a hash share the models of it here: each model takes
	// the entry of its own name and folder, else of its name, else the first.
	// Entries of a name and size that no hash here answers go one to a model
	// (pair), after the hashes have said which models are theirs; one that
	// no model takes is missing, as one of no model's name and size is.
	type group struct {
		entries []int
		models  []*here
		named   bool // by name and size
	}
	groups := map[string]*group{}
	var order []string
	var ranker *library.Ranker
	missing := func(i int) {
		e := f.Models[i]
		m := Missing{N: i, File: e.File, Title: e.Title, Size: e.Size, Kind: e.Kind, Base: e.Base}
		s.whereTo(ctx, &m, e, label, &ranker)
		if m.To != nil {
			m.Place = place(m.To.Root, m.To.Path)
		}
		p.Missing = append(p.Missing, m)
	}
	for i, e := range f.Models {
		key, found, named := "", []*here(nil), false
		if e.SHA256 != "" && len(bySHA[e.SHA256]) > 0 {
			key, found = "h"+e.SHA256, bySHA[e.SHA256]
		} else if ms := byName[nameKey(e.File, e.Size)]; slices.ContainsFunc(ms, func(m *here) bool { return fits(e, m) }) {
			key, found, named = "n"+nameKey(e.File, e.Size), ms, true
		}
		if key == "" {
			missing(i)
			continue
		}
		g := groups[key]
		if g == nil {
			g = &group{models: found, named: named}
			groups[key] = g
			order = append(order, key)
		}
		g.entries = append(g.entries, i)
	}
	take := func(m *here, entry int) {
		m.claimed = true
		p.Here++
		c := change(m, f.Models[entry])
		if c == nil {
			p.Unchanged++
			return
		}
		c.Place = place(m.root, strings.TrimSuffix(m.dir, "/"))
		if c.Overwrites {
			p.Overwrites++
		}
		p.Changes = append(p.Changes, *c)
	}
	for _, key := range order {
		if g := groups[key]; !g.named {
			for _, m := range g.models {
				if !m.claimed {
					take(m, bestEntry(f.Models, g.entries, m))
				}
			}
		}
	}
	for _, key := range order {
		g := groups[key]
		if !g.named {
			continue
		}
		free := slices.DeleteFunc(slices.Clone(g.models), func(m *here) bool { return m.claimed })
		taken, left := pair(f.Models, g.entries, free)
		for i, entry := range taken {
			if entry >= 0 {
				take(free[i], entry)
			}
		}
		for _, i := range left {
			missing(i)
		}
	}
	// In the file's order, as Apply and the page name them.
	slices.SortFunc(p.Missing, func(a, b Missing) int { return cmp.Compare(a.N, b.N) })
	// A collection a model joins is made too, though the file's list may not
	// name it.
	for _, c := range p.Changes {
		for _, n := range c.Collections {
			if k := strings.ToLower(n); !names[k] && !made[k] {
				made[k] = true
				p.Collections = append(p.Collections, n)
			}
		}
	}
	slices.SortFunc(p.Changes, func(a, b Change) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Place), strings.ToLower(b.Place)), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	p.Confirm = confirmOf(p)
	return p, nil
}

// bestEntry is the entry of the same name, library folder and folder as m,
// else of its name and folder, else of its name, else the first.
func bestEntry(models []Model, entries []int, m *here) int {
	best, score := entries[0], 0
	for _, i := range entries {
		e := models[i]
		if !strings.EqualFold(e.File, m.name) {
			continue
		}
		if n := 1 + near(e, m); n > score {
			best, score = i, n
		}
	}
	return best
}

// near is how nearly e names where m is: 2 for its folder in the library
// folder of its label, 1 for its folder, 0 for neither.
func near(e Model, m *here) int {
	switch {
	case !strings.EqualFold(e.Folder, strings.TrimSuffix(m.dir, "/")):
		return 0
	case !strings.EqualFold(e.Library, m.label):
		return 1
	}
	return 2
}

// pair gives each of ms, the models here of one name and size, its entry of
// entries, the file's of that name and size, where no hash says which is
// whose; -1 for none. An entry goes to one model. First the folders say
// which: the model in its folder of its library folder, then one in its
// folder, and those pairs stand. The rest go in the file's order to the
// first model left, but that an entry with a hash can only be a model not
// hashed here (fits): an entry any model fits leaves it one, taking a hashed
// model instead, so as many of them are paired as can be and no entry is
// written on several models while another that could be one of them goes
// unused. A model left when every entry has gone takes as bestEntry says: it
// is a model of that name and size too. It answers also the entries no
// model took, which aren't here. The work is a few passes of the entries
// over the models, with no search.
func pair(models []Model, entries []int, ms []*here) (taken, unpaired []int) {
	out := make([]int, len(ms))
	for j := range out {
		out[j] = -1
	}
	gone := make([]bool, len(entries))
	left := len(ms)
	for want := 2; want >= 1 && left > 0; want-- {
		for k, i := range entries {
			if gone[k] {
				continue
			}
			for j, m := range ms {
				if out[j] < 0 && fits(models[i], m) && near(models[i], m) >= want {
					out[j], gone[k] = i, true
					left--
					break
				}
			}
			if left == 0 {
				break
			}
		}
	}
	// need is the entries with a hash still to come, plain and hashed the
	// models left of each kind.
	need, plain, hashed := 0, 0, 0
	for k, i := range entries {
		if !gone[k] && models[i].SHA256 != "" {
			need++
		}
	}
	for j, m := range ms {
		switch {
		case out[j] >= 0:
		case m.sha == "":
			plain++
		default:
			hashed++
		}
	}
	// first is the first model left: any, or of one kind.
	first := func(any, withHash bool) int {
		for j, m := range ms {
			if out[j] < 0 && (any || (m.sha != "") == withHash) {
				return j
			}
		}
		return -1
	}
	for k, i := range entries {
		if gone[k] {
			continue
		}
		if plain+hashed == 0 {
			break
		}
		j := -1
		if models[i].SHA256 != "" {
			need--
			j = first(false, false)
		} else if j = first(true, false); ms[j].sha == "" && hashed > 0 && plain <= need {
			j = first(false, true)
		}
		if j < 0 {
			continue
		}
		out[j], gone[k] = i, true
		if ms[j].sha == "" {
			plain--
		} else {
			hashed--
		}
	}
	for j, m := range ms {
		if out[j] >= 0 {
			continue
		}
		var can []int
		for _, i := range entries {
			if fits(models[i], m) {
				can = append(can, i)
			}
		}
		if len(can) > 0 {
			out[j] = bestEntry(models, can, m)
		}
	}
	// A model left takes an entry that has gone to another, never one of
	// these: it would have been paired with it.
	for k, i := range entries {
		if !gone[k] {
			unpaired = append(unpaired, i)
		}
	}
	return out, unpaired
}

// fits reports whether m, of e's name and size, may be the file e lists: a
// model hashed otherwise is another file, whatever its name (an entry
// without a hash knows none).
func fits(e Model, m *here) bool {
	return e.SHA256 == "" || m.sha == ""
}

func nameKey(name string, size int64) string {
	return strings.ToLower(name) + "\x00" + fmt.Sprint(size)
}

// change is what entry e changes of model m; nil for nothing. An empty note
// or mark in a file never clears one here: a restore only adds.
func change(m *here, e Model) *Change {
	c := Change{ID: m.id, Name: m.name, Collections: []string{}, was: m.personal, to: m.personal}
	if e.Note != "" && e.Note != m.personal.Note {
		c.Note = &Edit[string]{From: m.personal.Note, To: e.Note}
		c.to.Note = e.Note
		c.Overwrites = c.Overwrites || m.personal.Note != ""
	}
	if e.Mark != "" && e.Mark != m.personal.Mark {
		c.Mark = &Edit[string]{From: m.personal.Mark, To: e.Mark}
		c.to.Mark = e.Mark
		c.Overwrites = c.Overwrites || m.personal.Mark != ""
	}
	if e.Adult != nil && (m.personal.Adult == nil || *m.personal.Adult != *e.Adult) {
		c.Adult = &Edit[*bool]{From: m.personal.Adult, To: e.Adult}
		c.to.Adult = e.Adult
		c.Overwrites = c.Overwrites || m.personal.Adult != nil
	}
	seen := map[string]bool{}
	for _, n := range e.Collections {
		k := strings.ToLower(n)
		if !m.collections[k] && !seen[k] {
			seen[k] = true
			c.Collections = append(c.Collections, n)
		}
	}
	if c.Note == nil && c.Mark == nil && c.Adult == nil && len(c.Collections) == 0 {
		return nil
	}
	return &c
}

// whereTo works out where a missing model can be downloaded to: the folder
// of the same name in the library folder of the same label, else the folder
// its kind and base go to, as a download's first place.
func (s *Service) whereTo(ctx context.Context, m *Missing, e Model, label map[string]library.Root, ranker **library.Ranker) {
	switch {
	case string(e.Identity) != "null":
		m.ident = string(e.Identity)
		m.link = source.IdentityLink(m.ident)
	case e.Linked != nil:
		m.ident = string(e.Linked)
		m.link = source.IdentityLink(m.ident)
		m.Linked, m.PageFile = m.link != "", e.LinkedFile
	}
	switch {
	case m.link == "":
		m.Why = "No service is known for this model."
		return
	case ownOnly(m.link):
		// A link in a file isn't one the person typed (docs/security.md,
		// "The network"): it is theirs to add, and to see first.
		m.link, m.Linked = "", false
		m.Why = source.NotTyped
		return
	case s.opts.Queue == nil:
		m.Why = "Downloads can't be added here."
		return
	case len(label) == 0:
		m.Why = "There is no library folder to download it to."
		return
	}
	// A folder a file names is a download's only as a path the app itself
	// writes to (safepath): a library may hold a folder of another name
	// (held), which the reader takes for matching alone.
	if r, ok := label[strings.ToLower(e.Library)]; ok && writable(e.Folder) {
		m.To = &library.Folder{Root: r.ID, Path: e.Folder}
		return
	}
	if *ranker == nil {
		r, err := s.opts.Queue.Ranker(ctx)
		if err != nil {
			m.Why = "Model Grimoire couldn't work out which folder to download it to."
			return
		}
		*ranker = r
	}
	places := (*ranker).Rank(ctx, library.Placing{Kind: layout.Kind(e.Kind), Base: classify.FoldBase(e.Base), Name: e.File, Identity: m.ident})
	if len(places) == 0 {
		m.Why = "Model Grimoire couldn't work out which folder to download it to."
		return
	}
	f := places[0].Folder
	m.To = &f
}

// writable reports whether folder, from a file, is a relative path the app
// writes a download to.
func writable(folder string) bool {
	_, err := safepath.Rel(folder)
	return err == nil
}

// ownOnly reports whether a link is one only the person may aim the app at:
// plain HTTP, or an address public services never have (loopback, the local
// network), which a direct link reaches only when the person typed it. By
// the link's text, for the preview, which asks no network: a name that
// resolves to such an address is refused when the download is looked up,
// as any link the person didn't type in Add is (source.Typed).
func ownOnly(link string) bool {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" {
		return true
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		return httpx.Blocked(ip)
	}
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// present reads the present models, with their notes, marks and
// collections, and the collections' names here (folded).
func (s *Service) present(ctx context.Context) ([]*here, map[string]bool, error) {
	db := s.db.Read()
	names := map[string]bool{}
	byID := map[int64]string{}
	rows, err := db.QueryContext(ctx, `SELECT id, name FROM collections`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return nil, nil, err
		}
		names[strings.ToLower(n)] = true
		byID[id] = strings.ToLower(n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	in := map[int64]map[string]bool{}
	rows, err = db.QueryContext(ctx, `SELECT model_id, collection_id FROM collection_models`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var m, c int64
		if err := rows.Scan(&m, &c); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if in[m] == nil {
			in[m] = map[string]bool{}
		}
		in[m][byID[c]] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = db.QueryContext(ctx, `SELECT id, name, root_id, dir, size, coalesce(sha256, ''), note, mark, adult
		FROM models WHERE state = 'present' ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var out []*here
	for rows.Next() {
		m := &here{}
		var adult sql.NullBool
		if err := rows.Scan(&m.id, &m.name, &m.root, &m.dir, &m.size, &m.sha, &m.personal.Note, &m.personal.Mark, &adult); err != nil {
			return nil, nil, err
		}
		if adult.Valid {
			m.personal.Adult = &adult.Bool
		}
		m.collections = in[m.id]
		out = append(out, m)
	}
	return out, names, rows.Err()
}

// confirmOf sums everything a preview says, and what it relies on.
func confirmOf(p Preview) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d\x00%d\x00%d\x00%q\x00", p.Models, p.Here, p.Unchanged, p.Collections)
	for _, c := range p.Changes {
		fmt.Fprintf(h, "c%d\x00%q\x00%q\x00%v\x00%q\x00%q\x00%v\x00%q\x00", c.ID, c.was.Note, c.was.Mark, boolText(c.was.Adult),
			c.to.Note, c.to.Mark, boolText(c.to.Adult), c.Collections)
	}
	for _, m := range p.Missing {
		var to library.Folder
		if m.To != nil {
			to = *m.To
		}
		fmt.Fprintf(h, "m%d\x00%q\x00%q\x00%q\x00%q\x00%v\x00%q\x00", m.N, m.link, to.Root, to.Path, m.Why, m.Linked, m.PageFile)
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func boolText(b *bool) string {
	if b == nil {
		return "null"
	}
	return fmt.Sprint(*b)
}

// Apply restores the file the preview that answered confirm read, made again
// now: 409 stale when anything changed. download names the missing models to
// download, by their n. One linked by hand is downloaded only when other
// names it too: what is fetched is its page's file, a different file from
// the one the export lists, and the person says yes to that by itself. It
// answers the job.
func (s *Service) Apply(ctx context.Context, confirm string, download, other []int) (_ jobs.Job, err error) {
	if s.opts.Jobs == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "A library can't be restored here.")
	}
	// Taken out at once: a second Apply (a double press) is stale.
	s.mu.Lock()
	k, ok := s.previews[confirm]
	delete(s.previews, confirm)
	s.mu.Unlock()
	if !ok || confirm == "" || time.Since(k.made) > previewLife {
		return jobs.Job{}, errStale
	}
	// Put back when the restore is refused for what it asks (a download that
	// can't be one) or fails before its job: nothing was applied, and the
	// same preview, asked right, still is one.
	defer func() {
		if err != nil && !errors.Is(err, errStale) {
			s.mu.Lock()
			s.previews[confirm] = k
			s.mu.Unlock()
		}
	}()
	p, err := s.preview(ctx, k.f)
	if err != nil {
		return jobs.Job{}, err
	}
	if p.Confirm != confirm {
		return jobs.Job{}, errStale
	}
	// By a map: on a new PC every model is missing and every one ticked.
	missing := make(map[int]int, len(p.Missing))
	for i, m := range p.Missing {
		missing[m.N] = i
	}
	var fetch []Missing
	ticked := map[int]bool{}
	for _, n := range download {
		i, ok := missing[n]
		if !ok || p.Missing[i].To == nil {
			return jobs.Job{}, apperr.Invalidf("download", "Model %d of the file can't be downloaded.", n+1)
		}
		if m := p.Missing[i]; m.Linked && !slices.Contains(other, n) {
			return jobs.Job{}, apperr.Invalidf("other", "Model %d in the file, %s, was linked manually to a page whose file, %s, is different. "+
				"That file is downloaded only when you ask for it.", n+1, shortName(m.File), shortName(cmp.Or(m.PageFile, "the file on its page")))
		}
		if !ticked[n] {
			ticked[n] = true
			fetch = append(fetch, p.Missing[i])
		}
	}
	lane := jobs.Light
	if len(fetch) > 0 {
		lane = jobs.Network // each download's link is looked up
	}
	return s.opts.Jobs.Add(ctx, jobs.Spec{Kind: "restore", Lane: lane, Title: "Restoring notes, marks and collections", ByPerson: true},
		func(ctx context.Context, t *jobs.Task) error { return s.apply(ctx, t, p, fetch) })
}

// apply makes the collections, writes the notes and marks against the rows
// as they are, adds the models to their collections, then queues the
// downloads; its Activity entry says what it did, even nothing.
func (s *Service) apply(ctx context.Context, t *jobs.Task, p Preview, fetch []Missing) error {
	total := int64(len(p.Changes) + len(fetch))
	t.Progress(jobs.Progress{Total: total, Note: "notes and marks"})
	var changes []library.PersonalChange
	for _, c := range p.Changes {
		if c.was != c.to {
			changes = append(changes, library.PersonalChange{ID: c.ID, Was: c.was, To: c.to})
		}
	}
	// Its Activity entry is written whatever happens, even when it fails.
	say := func(text string) {
		if _, err := s.opts.Jobs.AddActivity(context.WithoutCancel(ctx), "library.restored", text, jobs.Ref{"job": t.ID()}); err != nil {
			s.log.Warn("couldn't add the restore to Activity", "err", err)
		}
	}
	skipped, err := s.opts.Library.SetPersonal(ctx, changes)
	if err != nil {
		say("The restore stopped before it changed anything: " + apperr.Part(apperr.From(err).Message) + ".")
		return err
	}
	made, err := s.collect(ctx, p, skipped)
	if err != nil {
		say(fmt.Sprintf("The restore saved the notes and marks of %s, then stopped before the collections: %s.",
			plural(len(changes)-len(skipped), "model"), apperr.Part(apperr.From(err).Message)))
		return err
	}
	t.Progress(jobs.Progress{Done: int64(len(p.Changes)), Total: total})
	var queued int
	var fails []string
	var stopped error
	for i, m := range fetch {
		if err := t.GiveWay(ctx); err != nil {
			stopped = err
			break
		}
		t.Progress(jobs.Progress{Done: int64(len(p.Changes) + i), Total: total, Note: apperr.Said(m.File)})
		why, err := s.download(ctx, m)
		if err != nil {
			stopped = err
			break
		}
		if why != "" {
			// A name from the file, on one line as an entry is.
			fails = append(fails, apperr.Said(m.File)+": "+why)
			continue
		}
		queued++
	}
	parts := []string{fmt.Sprintf("Restored the notes, marks and collections of %s", plural(len(p.Changes)-len(skipped), "model"))}
	if made > 0 {
		parts = append(parts, "created "+plural(made, "collection"))
	}
	if len(skipped) > 0 {
		left := "were left as they are"
		if len(skipped) == 1 {
			left = "was left as it is"
		}
		parts = append(parts, fmt.Sprintf("%s changed since the preview and %s", plural(len(skipped), "model"), left))
	}
	if len(fetch) > 0 {
		parts = append(parts, fmt.Sprintf("queued %s of %d", plural(queued, "download"), len(fetch)))
	}
	text := strings.Join(parts, "; ") + "."
	if len(fails) > 0 {
		text += " Not queued: " + strings.Join(fails[:min(len(fails), 5)], "; ")
		if len(fails) > 5 {
			text += fmt.Sprintf("; and %d more", len(fails)-5)
		}
		text += "."
	}
	if stopped != nil {
		text += " Stopped before the rest was done."
	}
	say(text)
	return stopped
}

// collect makes the collections the preview names that aren't here (one made
// meanwhile is used as it is) and adds each changed model to those it joins,
// but for those skipped as changed since, which are left as they are. It
// answers how many collections it made.
func (s *Service) collect(ctx context.Context, p Preview, skipped []int64) (int, error) {
	lib := s.opts.Library
	ids := map[string][]int64{} // by folded name
	names := map[string]string{}
	for _, c := range p.Changes {
		if slices.Contains(skipped, c.ID) {
			continue
		}
		for _, n := range c.Collections {
			k := strings.ToLower(n)
			ids[k] = append(ids[k], c.ID)
			names[k] = n
		}
	}
	have, err := lib.Collections(ctx)
	if err != nil {
		return 0, err
	}
	made := 0
	for _, n := range p.Collections {
		if slices.ContainsFunc(have, func(c library.Collection) bool { return strings.EqualFold(c.Name, n) }) {
			continue // made meanwhile: used as it is
		}
		if _, err := lib.AddCollection(ctx, n); err != nil && apperr.From(err).Field != "name" {
			return 0, err
		}
		made++
	}
	if len(ids) == 0 {
		return made, nil
	}
	if made > 0 {
		if have, err = lib.Collections(ctx); err != nil {
			return 0, err
		}
	}
	for _, c := range have {
		k := strings.ToLower(c.Name)
		if len(ids[k]) == 0 {
			continue
		}
		if _, err := lib.Collect(ctx, c.ID, library.Selection{IDs: ids[k]}, true); err != nil {
			return made, err
		}
		delete(ids, k)
	}
	for k := range ids {
		s.log.Info("a restore's collection wasn't there", "collection", names[k])
	}
	return made, nil
}

// download queues a missing model's file from its source, to its folder
// under its own name; for one linked by hand, its page's file under that
// file's name, never the model's, though they be the same. It answers why it
// wasn't queued, "" when it was.
func (s *Service) download(ctx context.Context, m Missing) (string, error) {
	to := queue.Folder{Root: m.To.Root, Path: m.To.Path}
	if m.Linked {
		// Nor under the listed file's name: a missing model of it here
		// isn't this file.
		return s.opts.Queue.AddBeside(ctx, m.link, m.ident, to, m.File)
	}
	return s.opts.Queue.AddAgain(ctx, m.link, m.ident, to, m.File)
}
