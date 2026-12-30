package library

// The pictures a model has (docs/spec.md, § 6 "Working with models"): the
// service's samples named in its record or kept description, fetched on
// demand; a same-named picture beside it; the thumbnail in its header. Each
// is served by the model's id and an index, never by a path, and a picture
// beside a model passes the same checks as a fetched one.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Where a model's picture comes from.
const (
	FromSample    = "sample"    // the service's, fetched into the cache
	FromBeside    = "beside"    // a same-named picture beside the model
	FromThumbnail = "thumbnail" // embedded in its header, kept in the cache
	FromOutput    = "output"    // the person's own, from the output folders (the server adds them)
)

// fetchAtOnce is how many samples are fetched at once: the services'
// picture hosts aren't paced as their APIs are.
const fetchAtOnce = 3

// Picture is one of a model's pictures, as the page lists them.
type Picture struct {
	Index int    `json:"index"`
	ID    string `json:"id"`    // PictureID's name for it, the same whatever its place
	From  string `json:"from"`  // FromSample, FromBeside, FromThumbnail or FromOutput
	Type  string `json:"type"`  // "image" or "video"
	Ready bool   `json:"ready"` // it can be served now; a sample not fetched yet can't
	Cover bool   `json:"cover"` // covered until clicked: adult, while Cover adult pictures is on
	// Lead marks the picture the person chose to show the model by, first
	// of its pictures.
	Lead bool            `json:"lead,omitempty"`
	Meta json.RawMessage `json:"meta,omitempty"`
	// Key names one of the person's own pictures, whose index changes as
	// newer ones come: the page keeps what it fetched by it.
	Key string `json:"key,omitempty"`

	url    string // a sample's
	path   string // a picture beside the model, or a thumbnail
	suffix string // a picture beside the model: what follows the model's name in its own, lower case
	mime   string
}

// PictureList is a model's pictures, and whether samples are fetched.
type PictureList struct {
	Items []Picture `json:"items"`
	Fetch bool      `json:"fetch"` // Pictures › Fetch samples
	// CoverOwn says the person's own pictures of it are covered too, as the
	// model's are: adult, with Cover adult pictures on.
	CoverOwn bool `json:"-"`
	// Lead names the picture the person chose to show the model by, as
	// PictureID names it; "" for none, the first. Kept whether or not the
	// picture is still there.
	Lead string `json:"lead"`
}

// PictureID names a picture by where it comes from, whatever its place
// among the model's pictures: a sample by its link's key, a picture beside
// the model by what follows the model's name in its own (".preview.png",
// ".jpg"), so it stays named as the model is renamed or moved with it, the
// header's thumbnail, or one of the person's own by its file, whatever its
// modified time (its key's "o12" of "o12-1700000000000"). It is what a
// model's lead picture keeps.
func PictureID(p Picture) string {
	switch p.From {
	case FromSample:
		return FromSample + ":" + previews.Key(p.url)
	case FromBeside:
		return FromBeside + ":" + p.suffix
	case FromOutput:
		file, _, _ := strings.Cut(p.Key, "-")
		return FromOutput + ":" + file
	}
	return p.From
}

// LeadFirst names each of items (ID), and puts the picture lead names first,
// marked Lead, numbering them again in that order. It answers where the
// picture was in items, -1 when none is chosen or it isn't there any more
// (the order stays).
func LeadFirst(items []Picture, lead string) ([]Picture, int) {
	for i := range items {
		items[i].ID = PictureID(items[i])
	}
	at := -1
	if lead != "" {
		at = slices.IndexFunc(items, func(p Picture) bool { return p.ID == lead })
	}
	if at < 0 {
		return items, -1
	}
	out := make([]Picture, 0, len(items))
	out = append(out, items[at])
	out = append(out, items[:at]...)
	out = append(out, items[at+1:]...)
	for i := range out {
		out[i].Index = i
		out[i].Lead = i == 0
	}
	return out, at
}

// InOrder is where the picture shown at n, the lead first, is among the
// pictures in their own order, the lead having been at at (-1 for none).
func InOrder(n, at int) int {
	switch {
	case at < 0 || n > at:
		return n
	case n == 0:
		return at
	}
	return n - 1
}

// pictureState is what the library keeps between requests for pictures.
type pictureState struct {
	slots  chan struct{} // fetches at once
	mu     sync.Mutex
	failed map[string]bool // samples that failed this run: not asked for again
}

// Pictures lists a model's pictures: its samples, then pictures beside it,
// then its header's thumbnail.
func (l *Library) Pictures(ctx context.Context, id int64) (PictureList, error) {
	return l.pictures(ctx, id, -1)
}

// pictures lists a model's pictures up to index upTo, all of them for -1:
// a sample asked for is served without listing the model's folder, nor
// checking the pictures after it.
func (l *Library) pictures(ctx context.Context, id int64, upTo int) (PictureList, error) {
	var (
		root, rel, fp, lead string
		adult               sql.NullBool
		serviceAdult        bool
		meta                sql.NullString
	)
	err := l.db.Read().QueryRowContext(ctx, `SELECT m.root_id, m.rel_path, coalesce(m.fingerprint, ''), m.adult, m.service_adult, d.meta, m.lead
		FROM models m LEFT JOIN model_details d ON d.model_id = m.id WHERE m.id = ?`, id).Scan(&root, &rel, &fp, &adult, &serviceAdult, &meta, &lead)
	if errors.Is(err, sql.ErrNoRows) {
		return PictureList{}, errNoModel
	} else if err != nil {
		return PictureList{}, err
	}
	fetch, cover := true, true
	if l.opts.Pictures != nil {
		fetch, cover = l.opts.Pictures()
	}
	// The person's mark, else the service's flag: for the model, and for a
	// sample the service flags on its own.
	covered := func(sample bool) bool {
		if !cover {
			return false
		}
		if adult.Valid {
			return adult.Bool
		}
		return serviceAdult || sample
	}
	out := PictureList{Items: []Picture{}, Fetch: fetch, CoverOwn: covered(false), Lead: lead}
	if meta.Valid {
		for _, s := range metaOf(meta.String).Pictures {
			p := Picture{From: FromSample, Type: s.Type, Cover: covered(s.NSFW), Meta: s.Meta, url: s.URL}
			if l.opts.Samples != nil {
				if c, ok := l.opts.Samples.Cached(s.URL); ok {
					p.Ready, p.mime = true, c.Type
				}
			}
			out.Items = append(out.Items, p)
		}
	}
	enough := func() bool { return upTo >= 0 && len(out.Items) > upTo }
	if abs, err := l.modelPath(ctx, root, rel); err == nil && !enough() {
		for _, b := range besidePictures(abs) {
			if enough() {
				break
			}
			if mime, ok := checkPicture(b.path); ok {
				out.Items = append(out.Items, Picture{From: FromBeside, Type: kindOf(mime), Ready: true, Cover: covered(false), path: b.path, suffix: b.suffix, mime: mime})
			}
		}
	}
	if path, mime, ok := l.thumbnail(fp); ok && !enough() {
		out.Items = append(out.Items, Picture{From: FromThumbnail, Type: "image", Ready: true, Cover: covered(false), path: path, mime: mime})
	}
	for i := range out.Items {
		out.Items[i].Index = i
	}
	return out, nil
}

var errNoModel = apperr.New(apperr.NotFound, "There is no such model.")

func kindOf(mime string) string {
	if strings.HasPrefix(mime, "video/") {
		return "video"
	}
	return "image"
}

// modelPath is where a model's file is.
func (l *Library) modelPath(ctx context.Context, root, rel string) (string, error) {
	var base string
	if err := l.db.Read().QueryRowContext(ctx, `SELECT path FROM roots WHERE id = ?`, root).Scan(&base); err != nil {
		return "", err
	}
	return safepath.Join(base, rel)
}

// beside is a same-named picture beside a model: its path, and what follows
// the model's name in its own, lower case (".preview.png").
type beside struct{ path, suffix string }

// besidePictures are the same-named pictures beside a model: its
// <stem>.preview.<ext>, then <stem>.<ext>.
func besidePictures(model string) []beside {
	dir, name := filepath.Split(model)
	others := map[string]fs.DirEntry{}
	entries, _ := readDir(dir)
	for _, e := range entries {
		others[strings.ToLower(e.Name())] = e
	}
	stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
	var out []beside
	for _, form := range []string{stem + ".preview", stem} {
		for _, ext := range pictureExts {
			if e, ok := others[form+ext]; ok && fsx.Regular(e.Type()) {
				out = append(out, beside{filepath.Join(dir, e.Name()), (form + ext)[len(stem):]})
			}
		}
	}
	return out
}

// checkPicture checks a file as a fetched picture is checked: at most 24 MiB,
// and a picture or video by its first bytes, never SVG. It answers its type.
func checkPicture(path string) (string, bool) {
	f, mime, ok := openPicture(path)
	if ok {
		f.Close()
	}
	return mime, ok
}

// openPicture opens a file shared for delete and checks it as checkPicture
// does, answering the handle it checked, read from the start: what is served
// is what was checked, even if the name changes meanwhile.
func openPicture(path string) (*os.File, string, bool) {
	f, err := fsx.OpenRead(path)
	if err != nil {
		return nil, "", false
	}
	info, err := f.Stat()
	if err != nil || !fsx.Regular(info.Mode()) || info.Size() > previews.MaxSize {
		f.Close()
		return nil, "", false
	}
	head := make([]byte, 64)
	n, _ := io.ReadFull(f, head)
	mime, _, ok := previews.Sniff(head[:n])
	if _, err := f.Seek(0, io.SeekStart); err != nil || !ok {
		f.Close()
		return nil, "", false
	}
	return f, mime, true
}

// thumbnail is the header's picture kept for a fingerprint, if there is one.
func (l *Library) thumbnail(fp string) (string, string, bool) {
	if l.opts.Cache == "" || fp == "" {
		return "", "", false
	}
	for _, ext := range pictureExts {
		p := filepath.Join(l.opts.Cache, "thumbnails", fp+ext)
		if mime, ok := checkPicture(p); ok {
			return p, mime, true
		}
	}
	return "", "", false
}

// FetchPictures fetches a model's samples not in the cache yet, a few at a
// time, while Pictures › Fetch samples is on, and answers its pictures. A
// sample that fails isn't asked for again in this run.
func (l *Library) FetchPictures(ctx context.Context, id int64) (PictureList, error) {
	list, err := l.Pictures(ctx, id)
	if err != nil || !list.Fetch || l.opts.Samples == nil {
		return list, err
	}
	var wg sync.WaitGroup
	for _, p := range list.Items {
		if p.From == FromSample && !p.Ready {
			wg.Go(func() { l.fetchSample(ctx, id, p.url) })
		}
	}
	wg.Wait()
	return l.Pictures(ctx, id)
}

// fetchSample fetches a sample into the cache when one of the few places is
// free, unless it failed before in this run.
func (l *Library) fetchSample(ctx context.Context, id int64, link string) {
	l.pics.mu.Lock()
	failed := l.pics.failed[link]
	l.pics.mu.Unlock()
	if failed {
		return
	}
	select {
	case l.pics.slots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-l.pics.slots }()
	if _, err := l.opts.Samples.Fetch(ctx, link); err != nil && ctx.Err() == nil {
		l.log.Info("couldn't fetch a sample picture", "model", id, "err", err)
		l.pics.mu.Lock()
		l.pics.failed[link] = true
		l.pics.mu.Unlock()
	}
}

// FetchFirstSamples fetches the first picture of each model, where it is a
// sample not in the cache yet, a few at a time, while Pictures › Fetch
// samples is on: what a card shows (identify, for the models it filled in).
// One that can't be fetched is logged, and its card asks no more this run.
func (l *Library) FetchFirstSamples(ctx context.Context, ids []int64) {
	if l.opts.Samples == nil {
		return
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	// No more at once than there are places: a library's worth of ids
	// doesn't wait as that many goroutines.
	turn := make(chan struct{}, fetchAtOnce)
	for _, id := range ids {
		list, err := l.pictures(ctx, id, 0)
		if ctx.Err() != nil || (err == nil && !list.Fetch) {
			return
		}
		// A model that went meanwhile has none.
		if err != nil || len(list.Items) == 0 || list.Items[0].From != FromSample || list.Items[0].Ready {
			continue
		}
		select {
		case turn <- struct{}{}:
		case <-ctx.Done():
			return
		}
		wg.Go(func() {
			defer func() { <-turn }()
			l.fetchSample(ctx, id, list.Items[0].url)
		})
	}
}

// PastPictures is OpenPicture's error for an index past a model's pictures:
// N is how many it has, so the person's own pictures after them are served
// without listing its folder again.
type PastPictures struct{ N int }

func (e *PastPictures) Error() string { return fmt.Sprintf("past the model's %d pictures", e.N) }

// OpenPicture opens a model's picture by its index, with its type. A sample
// not fetched yet isn't there to open; an index past its pictures is refused
// with a *PastPictures.
func (l *Library) OpenPicture(ctx context.Context, id int64, n int) (io.ReadCloser, string, error) {
	if n < 0 {
		return nil, "", apperr.New(apperr.NotFound, "That picture wasn't found.")
	}
	list, err := l.pictures(ctx, id, n)
	if err != nil {
		return nil, "", err
	}
	if n >= len(list.Items) { // all of them listed: none at n
		return nil, "", apperr.Wrap(&PastPictures{len(list.Items)}, apperr.NotFound, "That picture wasn't found.")
	}
	i := slices.IndexFunc(list.Items, func(p Picture) bool { return p.Index == n })
	if i < 0 || !list.Items[i].Ready {
		return nil, "", apperr.New(apperr.NotFound, "That picture wasn't found.")
	}
	p := list.Items[i]
	if p.From == FromSample {
		f, mime, err := l.opts.Samples.Open(previews.Key(p.url))
		return f, mime, err
	}
	// Checked again as it is opened: the file may have changed since.
	f, mime, ok := openPicture(p.path)
	if !ok {
		return nil, "", apperr.New(apperr.NotFound, "That picture wasn't found.")
	}
	// Through its limit: the size was checked when it was opened, and
	// another app may go on writing the file while it is served.
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(f, previews.MaxSize), f}, mime, nil
}

// hasSamples says whether a model's description names samples.
func hasSamples(m *detailMeta) bool { return m != nil && len(m.Pictures) > 0 }
