package queue

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/classify"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/transfer"
)

// Placement: what each file of a resolved link is, and where it goes
// (docs/spec.md, § 3 "Placement"; § 6 "Classification", "Layouts").

// Resolution is a link resolved and placed: its files, each with its kind,
// base and the folders it may go to, best first.
type Resolution struct {
	ID      string       `json:"id"`
	Source  string       `json:"source"`
	Title   string       `json:"title"`
	About   source.About `json:"about"`
	Files   []Placed     `json:"files"`
	Variant string       `json:"variant"` // the variant picked last time for this base model, "" for none
	Headers bool         `json:"headers"` // the files' headers were read

	link string // as the person gave it
}

// Placed is one file of a resolved link, placed.
type Placed struct {
	source.File
	Key       string      `json:"key"` // the same for the same file, whatever link named it
	Kind      layout.Kind `json:"kind"`
	Base      string      `json:"base"`      // folded (classify.FoldBase)
	Confident bool        `json:"confident"` // it can go without asking: else it needs you
	Reading   Reading     `json:"reading"`
	Precision string      `json:"precision"`       // one type: a mixed file's lowest
	Mixed     []string    `json:"mixed,omitempty"` // the other types it is mixed with (classify.Summary)
	Folders   []Place     `json:"folders"`         // ranked; the first is where it goes
	Here      *Here       `json:"here"`            // the same file finished downloading before
	Queued    *InQueue    `json:"queued"`          // the same file is in the queue, unfinished
	Refused   *Refusal    `json:"refused"`         // the service refused its header: it won't download
}

// Refusal is why a service won't give a file, as reading its header found:
// early access, a purchase, a token it needs or won't take, terms to accept.
type Refusal struct {
	Code    apperr.Code `json:"code"`
	Message string      `json:"message"`
	Link    string      `json:"link,omitempty"` // the service's page that helps
}

// Reading is how the file's header and its service read it.
type Reading struct {
	Header    layout.Kind `json:"header"`
	Service   layout.Kind `json:"service"`
	Disagrees bool        `json:"disagrees"`
	From      string      `json:"from"`   // what the kind came from: header, service, folder, name or ""
	Reason    string      `json:"reason"` // a sentence for people
}

// Place is a folder offered for a file, and its top two reasons as words.
type Place struct {
	Folder  Folder   `json:"folder"`
	Reasons []string `json:"reasons"`
}

// Here is where the same file went when it downloaded before.
type Here struct {
	Download int64   `json:"download"`
	Folder   *Folder `json:"folder"`
	File     string  `json:"file"`
}

// InQueue is the unfinished download the same file is in the queue as:
// queueing it again would be refused, so Add can say so at the look-up.
type InQueue struct {
	Download int64  `json:"download"`
	State    string `json:"state"`
}

// Headers are read from the first MiB of a file, and further when they need
// to be, up to 16 MiB (docs/spec.md, § 3 "Placement").
const (
	headFirst = 1 << 20
	headMost  = 16 << 20
	// headFiles is how many files' headers a link reads, ticked ones first:
	// a repo of fifty quantisations needs the one it starts with.
	headFiles = 8
	// headsAtOnce is how many are read at once.
	headsAtOnce = 4
)

// Resolve looks a link up, reads its files' headers (when readHeaders),
// classifies and places each, and keeps the answer for 30 minutes. It is a
// link the person typed only when ctx is marked so (source.Typed).
func (q *Queue) Resolve(ctx context.Context, link string, readHeaders bool) (Resolution, error) {
	r, err := q.opts.Resolver.Resolve(ctx, link)
	if err != nil {
		return Resolution{}, err
	}
	res := Resolution{Source: r.Source, Title: r.Title, About: r.About, Headers: readHeaders, link: r.Link}
	base := classify.FoldBase(r.About.Base)
	// A Civitai version's variants (precision, pruned or full, format) are
	// remembered per base model; a repo's quantisation follows its own rule
	// (docs/spec.md, § 3 "Resolving").
	if r.Source == source.Civitai && !r.Chosen && base != "" {
		res.Variant = q.variantFor(ctx, base, r.Files)
	}
	res.Files = make([]Placed, len(r.Files))
	for i, f := range r.Files {
		res.Files[i].File = f
	}
	q.classifyAll(ctx, &res, readHeaders)
	if err := q.placeAll(ctx, &res); err != nil {
		return Resolution{}, err
	}
	res.ID = q.keep(res)
	return res, nil
}

// classifyAll reads up to headFiles weights' headers, a few at once, and
// classifies every weight; other files (configs, readmes) follow the model
// they come with.
func (q *Queue) classifyAll(ctx context.Context, res *Resolution, readHeaders bool) {
	var weights []int
	for i, f := range res.Files {
		if source.IsWeights(f.Name, f.Size) {
			weights = append(weights, i)
		}
	}
	// Ticked ones first, keeping their order otherwise.
	slices.SortStableFunc(weights, func(a, b int) int {
		switch pa, pb := res.Files[a].Picked, res.Files[b].Picked; {
		case pa && !pb:
			return -1
		case pb && !pa:
			return 1
		}
		return 0
	})
	results := make([]classify.Result, len(res.Files))
	refused := make([]*Refusal, len(res.Files))
	slots := make(chan struct{}, headsAtOnce) // capacity: headers read at once
	var wg sync.WaitGroup
	for n, i := range weights {
		read := readHeaders && n < headFiles
		classifyOne := func(h *classify.Header) {
			f := res.Files[i]
			results[i] = classify.Classify(classify.Input{Header: h, Name: f.Name, Folder: f.Dir,
				ServiceKind: layout.Kind(f.ServiceKind), ServiceBase: res.About.Base})
		}
		if !read { // a repository may hold thousands: no goroutine each
			classifyOne(nil)
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			h, err := q.header(ctx, res.Source, res.Files[i].File)
			<-slots
			if source.Final(err) || transfer.Final(err) {
				e := apperr.From(err)
				refused[i] = &Refusal{Code: e.Code, Message: e.Message, Link: e.Link}
			}
			classifyOne(h)
		})
	}
	wg.Wait()
	lead := -1 // the model the other files come with
	if len(weights) > 0 {
		lead = weights[0]
	}
	for i := range res.Files {
		c := results[i]
		if !source.IsWeights(res.Files[i].Name, res.Files[i].Size) && lead >= 0 {
			c = results[lead]
			refused[i] = refused[lead] // what keeps the model out keeps its files out
		}
		if c.Kind == "" {
			c.Kind = layout.Other
		}
		p := &res.Files[i]
		p.Kind, p.Base, p.Precision, p.Mixed = c.Kind, c.Base, c.Summary.Precision, c.Summary.Mixed
		p.Refused = refused[i]
		p.Reading = Reading{Header: c.HeaderKind, Service: c.ServiceKind, Disagrees: c.Disagrees, From: c.From, Reason: c.Reason}
		// The header, or the service's label where the header says nothing
		// against it, is enough; a folder or a name alone is a guess
		// (docs/spec.md, § 3 "Placement": "needs you").
		p.Confident = (c.From == classify.FromHeader || c.From == classify.FromService) && !c.Disagrees
	}
}

// header reads a file's header: its first MiB, more when the header needs it,
// at most 16 MiB. nil when it can't be read: the file is classified without,
// and the error says whether the service refused it.
func (q *Queue) header(ctx context.Context, src string, f source.File) (*classify.Header, error) {
	n := int64(headFirst)
	if f.Size >= 0 {
		n = min(n, f.Size)
	}
	for n > 0 {
		head, err := q.opts.Resolver.Head(ctx, src, f, n)
		if err != nil {
			q.log.Info("couldn't read a header", "file", f.Name, "err", err)
			return nil, err
		}
		size := f.Size
		if int64(len(head)) < n {
			size = int64(len(head)) // the file ended: this is all of it
		}
		h, err := classify.Parse(head, size, f.Name)
		var short *classify.ShortError
		if errors.As(err, &short) && short.Need > n && short.Need <= headMost {
			n = short.Need
			continue
		}
		if err != nil {
			return nil, nil // not a header we read: no refusal
		}
		return &h, nil
	}
	return nil, nil
}

// Ranker ranks folders as placing a download does, with the settings as
// they are now and where the last downloads went: for a link's files, or for
// a move's folder list.
func (q *Queue) Ranker(ctx context.Context) (*library.Ranker, error) {
	s := q.opts.Settings()
	last := func(k layout.Kind, base string) *library.Folder {
		if f, ok := q.lastFolder(ctx, k, base); ok {
			return &library.Folder{Root: f.Root, Path: f.Path}
		}
		return nil
	}
	return q.opts.Library.Ranker(ctx, layout.Profile(s.Library.Layout), s.Library.BaseSubfolders, last)
}

// placeAll ranks each file's folders and finds those already here.
func (q *Queue) placeAll(ctx context.Context, res *Resolution) error {
	r, err := q.Ranker(ctx)
	if err != nil {
		return err
	}
	var civitaiModel int64
	if res.Source == source.Civitai {
		civitaiModel = res.About.ModelID
	}
	for i := range res.Files {
		p := &res.Files[i]
		p.Folders = rank(ctx, r, p, p.Kind, civitaiModel)
		// When header and service disagree, the person picks one: the other
		// reading's folders follow, so either has its own.
		if rd := p.Reading; rd.Disagrees {
			for _, k := range []layout.Kind{rd.Header, rd.Service} {
				if k == "" || k == p.Kind {
					continue
				}
				for _, f := range rank(ctx, r, p, k, civitaiModel) {
					if !slices.ContainsFunc(p.Folders, func(g Place) bool { return g.Folder == f.Folder }) {
						p.Folders = append(p.Folders, f)
					}
				}
			}
		}
		// A repository's config files and readmes come with its model:
		// whether they were downloaded before says nothing. Whether one is
		// queued does, as the queue refuses it a second time.
		if source.IsWeights(p.Name, p.Size) {
			p.Here = q.here(ctx, p.File)
		}
		p.Queued = q.queued(ctx, p.File)
		sum := sha256.Sum256([]byte(p.Identity))
		p.Key = hex.EncodeToString(sum[:12])
	}
	return nil
}

// ranker ranks folders for a file: library.Ranker.
type ranker interface {
	Rank(context.Context, library.Placing) []library.Place
}

// rank offers the folders a file may go to as kind k, best first
// (library.Ranker). A file from a repository keeps the repository's folders
// below the one chosen, unless it ends with them already: where its model or
// another version of it is, where the last download went.
func rank(ctx context.Context, r ranker, p *Placed, k layout.Kind, civitaiModel int64) []Place {
	var out []Place
	for _, c := range r.Rank(ctx, library.Placing{Kind: k, Base: p.Base, Name: p.Name, Identity: p.Identity, Civitai: civitaiModel}) {
		rel := c.Folder.Path
		if p.Dir != "" && !strings.HasSuffix(strings.ToLower("/"+rel), strings.ToLower("/"+p.Dir)) {
			rel = path.Join(rel, p.Dir)
		}
		if _, err := safepath.Rel(rel); err != nil {
			continue
		}
		out = append(out, Place{Folder: Folder{Root: c.Folder.Root, Path: rel}, Reasons: c.Reasons})
	}
	return out
}

// lastFolder is where the last finished download of this kind and base went.
func (q *Queue) lastFolder(ctx context.Context, k layout.Kind, base string) (Folder, bool) {
	var f Folder
	err := q.db.Read().QueryRowContext(ctx, `SELECT dest_root, dest_path FROM downloads
		WHERE state = 'done' AND kind = ? AND base = ? AND dest_root IS NOT NULL ORDER BY finished_ms DESC LIMIT 1`,
		string(k), base).Scan(&f.Root, &f.Path)
	return f, err == nil
}

// here finds the same file among finished downloads: by its identity (its
// link without the query, as a finished download keeps it) or its SHA256.
func (q *Queue) here(ctx context.Context, f source.File) *Here {
	var h Here
	var root, dir sql.NullString
	err := q.db.Read().QueryRowContext(ctx, `SELECT id, dest_root, dest_path, file_name FROM downloads
		WHERE state = 'done' AND (identity = ? OR identity = ? OR (? != '' AND sha256 = ?)) ORDER BY finished_ms DESC LIMIT 1`,
		f.Identity, withoutQuery(f.Identity), f.SHA256, f.SHA256).Scan(&h.Download, &root, &dir, &h.File)
	if err != nil {
		return nil
	}
	if root.Valid {
		h.Folder = &Folder{Root: root.String, Path: dir.String}
	}
	return &h
}

// queued is the unfinished download of the same file, if the queue holds
// one: AddResolved refuses a second (CodeAlreadyQueued), by the identity
// whole, as an unfinished download keeps it (a link's query is dropped
// once it is done).
func (q *Queue) queued(ctx context.Context, f source.File) *InQueue {
	var x InQueue
	err := q.db.Read().QueryRowContext(ctx, `SELECT id, state FROM downloads
		WHERE state NOT IN ('done', 'cancelled') AND identity = ? ORDER BY id LIMIT 1`,
		f.Identity).Scan(&x.Download, &x.State)
	if err != nil {
		return nil
	}
	return &x
}

// variantFor is the variant picked last time for a base model, ticked in
// place of the version's own when the link names no file.
func (q *Queue) variantFor(ctx context.Context, base string, files []source.File) string {
	var raw string
	if q.db.Read().QueryRowContext(ctx, "SELECT choice FROM variant_choices WHERE base = ?", base).Scan(&raw) != nil {
		return ""
	}
	var c struct {
		Variant string `json:"variant"`
	}
	if json.Unmarshal([]byte(raw), &c) != nil || c.Variant == "" {
		return ""
	}
	if !slices.ContainsFunc(files, func(f source.File) bool { return f.Variant == c.Variant }) {
		return c.Variant
	}
	// Every file of that variant, as one may come in parts; files that
	// aren't weights stay as they were.
	for j := range files {
		if source.IsWeights(files[j].Name, files[j].Size) {
			files[j].Picked = files[j].Variant == c.Variant
		}
	}
	return c.Variant
}

// rememberVariant keeps the variant picked for a base model.
func (q *Queue) rememberVariant(ctx context.Context, tx *sql.Tx, base, variant string) error {
	if base == "" || variant == "" {
		return nil
	}
	choice, _ := json.Marshal(map[string]string{"variant": variant})
	_, err := tx.ExecContext(ctx, `INSERT INTO variant_choices (base, choice) VALUES (?, ?)
		ON CONFLICT (base) DO UPDATE SET choice = excluded.choice`, base, string(choice))
	return err
}
