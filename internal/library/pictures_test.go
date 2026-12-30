package library

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/sidecar"
)

const (
	pngBytes  = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	webpBytes = "RIFF\x00\x00\x00\x00WEBPVP8 "
	jpegBytes = "\xff\xd8\xff\xe0\x00\x10JFIF\x00"
)

// pictureRig is a library whose samples come from a local picture host.
type pictureRig struct {
	*fixture
	host          *httptest.Server
	asked         atomic.Int32
	mu            sync.Mutex
	fetch, covers bool
}

func newPictureRig(t *testing.T) *pictureRig {
	t.Helper()
	r := &pictureRig{fixture: newFixture(t), fetch: true, covers: true}
	r.host = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.asked.Add(1)
		switch req.URL.Path {
		case "/lake.webp":
			io.WriteString(w, webpBytes+"lake")
		case "/night.jpeg":
			io.WriteString(w, jpegBytes+"night")
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.host.Close)
	pool := x509.NewCertPool()
	pool.AddCert(r.host.Certificate())
	local := func(h string) bool { return h == "127.0.0.1" }
	r.l.opts.Samples = previews.New(t.TempDir(), httpx.NewMedia(httpx.Options{RootCAs: pool}, local), previews.Options{Allowed: local})
	r.l.opts.Pictures = func() (bool, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.fetch, r.covers
	}
	return r
}

// model writes a LoRA with a record naming samples, a picture beside it and
// a thumbnail in its header, scans, and answers its id.
func (r *pictureRig) model(t *testing.T) int64 {
	t.Helper()
	r.add(t, "models")
	png := base64.StdEncoding.EncodeToString([]byte(pngBytes + "thumb"))
	j := `{"__metadata__":{"modelspec.thumbnail":"data:image/png;base64,` + png + `"},"lora_unet_a.lora_down.weight":{"dtype":"F16","shape":[2],"data_offsets":[0,4]}}`
	p := r.file(t, "models/loras/lake.safetensors", append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(j))), j...), 1, 2, 3, 4))
	rec := sidecar.Record{Filename: "lake.safetensors", Source: sidecar.Source{Provider: "direct", URL: "https://example.com/lake.safetensors"},
		Previews: []sidecar.Preview{
			{URL: r.host.URL + "/lake.webp", Type: "image", Meta: []byte(`{"prompt":"a lake"}`)},
			{URL: r.host.URL + "/night.jpeg", Type: "image", NSFW: true},
			{URL: r.host.URL + "/gone.png", Type: "image"},
		}}
	if _, err := sidecar.WriteRecord(p+".json", rec); err != nil {
		t.Fatal(err)
	}
	r.file(t, "models/loras/lake.preview.png", []byte(pngBytes+"beside"))
	r.file(t, "models/loras/lake.webp", []byte(webpBytes+"beside too"))
	r.scan(t)
	return r.byRel(t, "loras/lake.safetensors").ID
}

func summary(list PictureList) string {
	var out []string
	for _, p := range list.Items {
		s := p.From
		if p.Ready {
			s += "+"
		}
		if p.Cover {
			s += "#"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (r *pictureRig) read(t *testing.T, id int64, n int) string {
	t.Helper()
	f, mime, err := r.l.OpenPicture(t.Context(), id, n)
	if err != nil {
		t.Fatalf("picture %d: %v", n, err)
	}
	defer f.Close()
	b, _ := io.ReadAll(f)
	return mime + " " + string(b)
}

func TestAModelsPicturesInTheirOrder(t *testing.T) {
	r := newPictureRig(t)
	id := r.model(t)
	if m := r.described(t, "loras/lake.safetensors"); !m.HasPreview {
		t.Fatalf("has:preview %+v", m)
	}
	list, err := r.l.Pictures(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	// Samples first (not fetched yet; the service flags the second adult),
	// then the pictures beside it, then its header's.
	if got := summary(list); got != "sample sample# sample beside+ beside+ thumbnail+" || !list.Fetch || string(list.Items[0].Meta) != `{"prompt":"a lake"}` {
		t.Fatalf("pictures %s", got)
	}
	if got := r.read(t, id, 3); got != "image/png "+pngBytes+"beside" {
		t.Fatalf("beside: %q", got)
	}
	if got := r.read(t, id, 5); !strings.HasPrefix(got, "image/png") || !strings.HasSuffix(got, "thumb") {
		t.Fatalf("thumbnail: %q", got)
	}
	if _, _, err := r.l.OpenPicture(t.Context(), id, 0); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("a sample not fetched: %v", err)
	}
	for _, bad := range []int{-1, 6, 100} {
		if _, _, err := r.l.OpenPicture(t.Context(), id, bad); !apperr.Is(err, apperr.NotFound) {
			t.Errorf("picture %d: %v", bad, err)
		}
	}
	if _, err := r.l.Pictures(t.Context(), 999); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("no such model: %v", err)
	}
}

func TestSamplesAreFetchedOnceAndOnlyWhenTheSettingSays(t *testing.T) {
	r := newPictureRig(t)
	id := r.model(t)
	ctx := httpx.AllowLocal(t.Context())
	r.mu.Lock()
	r.fetch = false
	r.mu.Unlock()
	if list, _ := r.l.FetchPictures(ctx, id); list.Fetch || r.asked.Load() != 0 || summary(list) != "sample sample# sample beside+ beside+ thumbnail+" {
		t.Fatalf("with Fetch samples off: %s, %d asked", summary(list), r.asked.Load())
	}
	r.mu.Lock()
	r.fetch = true
	r.mu.Unlock()
	list, err := r.l.FetchPictures(ctx, id)
	if err != nil || summary(list) != "sample+ sample+# sample beside+ beside+ thumbnail+" || r.asked.Load() != 3 {
		t.Fatalf("fetched: %s, %v, %d asked", summary(list), err, r.asked.Load())
	}
	if got := r.read(t, id, 0); got != "image/webp "+webpBytes+"lake" {
		t.Fatalf("a fetched sample: %q", got)
	}
	// Again: from the cache; the one that failed isn't asked for again.
	if _, err := r.l.FetchPictures(ctx, id); err != nil || r.asked.Load() != 3 {
		t.Fatalf("again: %v, %d asked", err, r.asked.Load())
	}
}

// What a row keeps of a page and of pictures is held to what a file beside a
// model may say (docs/security.md, "Outside content"), whichever build wrote
// the row: a scan reads a model's files again only when they change.
func TestARowIsHeldToWhatAFileBesideAModelMaySay(t *testing.T) {
	r := newPictureRig(t)
	id := r.model(t)
	var previews []sidecar.Preview
	for i := range 250 {
		previews = append(previews, sidecar.Preview{URL: fmt.Sprintf("%s/x/%d.jpeg", r.host.URL, i), Type: "image"})
	}
	// The row as a build before the two rules wrote it.
	b, _ := json.Marshal(detailMeta{Page: "javascript:alert(1)", About: "A lake.", Pictures: previews})
	r.exec(t, `UPDATE model_details SET meta = ? WHERE model_id = ?`, string(b), id)
	r.scan(t)

	list, err := r.l.FetchPictures(httpx.AllowLocal(t.Context()), id)
	if err != nil {
		t.Fatal(err)
	}
	samples := 0
	for _, p := range list.Items {
		if p.From == FromSample {
			samples++
		}
	}
	if samples != 100 || r.asked.Load() != 100 {
		t.Errorf("%d samples listed and %d asked for, want the first 100", samples, r.asked.Load())
	}
	d, err := r.l.ModelDetail(t.Context(), id)
	if err != nil || d.Service == nil || d.Service.Page != "" || d.Service.About != "A lake." {
		t.Errorf("its service's details are %+v, %v; want them without the page", d.Service, err)
	}

	// And a service's word goes into a row held the same way.
	var beside besideFacts
	beside.over(sidecar.Record{Source: sidecar.Source{Provider: "civitai", Page: "http://civitai.com/models/1"}, Previews: previews}, "")
	var kept detailMeta
	if json.Unmarshal([]byte(beside.meta.json().(string)), &kept) != nil || kept.Page != "" || len(kept.Pictures) != 100 {
		t.Errorf("a row is written with the page %q and %d pictures", kept.Page, len(kept.Pictures))
	}
}

func TestTheAdultCoverFollowsThePersonsMark(t *testing.T) {
	r := newPictureRig(t)
	id := r.model(t)
	for _, tc := range []struct {
		set, want string
	}{
		{`adult = NULL, service_adult = 0`, "sample sample# sample beside+ beside+ thumbnail+"},      // the service flags one sample
		{`adult = NULL, service_adult = 1`, "sample# sample# sample# beside+# beside+# thumbnail+#"}, // the service flags the model
		{`adult = 0, service_adult = 1`, "sample sample sample beside+ beside+ thumbnail+"},          // the person's mark wins
		{`adult = 1, service_adult = 0`, "sample# sample# sample# beside+# beside+# thumbnail+#"},
	} {
		r.exec(t, `UPDATE models SET `+tc.set+` WHERE id = ?`, id)
		if list, _ := r.l.Pictures(t.Context(), id); summary(list) != tc.want {
			t.Errorf("%s: %s, want %s", tc.set, summary(list), tc.want)
		}
	}
	r.mu.Lock()
	r.covers = false
	r.mu.Unlock()
	if list, _ := r.l.Pictures(t.Context(), id); strings.Contains(summary(list), "#") {
		t.Fatalf("with Cover adult pictures off: %s", summary(list))
	}
}

// A picture beside a model passes the checks a fetched one does: an SVG or a
// file over 24 MiB under a picture's name isn't one.
func TestAPictureBesideAModelIsCheckedAsAFetchedOne(t *testing.T) {
	r := newPictureRig(t)
	r.add(t, "models")
	r.file(t, "models/a.safetensors", loraBytes(1, 64))
	r.file(t, "models/a.png", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	r.file(t, "models/a.preview.webp", []byte("not a picture at all"))
	big := r.file(t, "models/a.jpg", []byte(jpegBytes))
	f, _ := os.OpenFile(big, os.O_RDWR, 0)
	f.Truncate(previews.MaxSize + 1)
	f.Close()
	r.file(t, "models/a.gif", []byte("GIF89a"+"ok"))
	r.scan(t)
	id := r.byRel(t, "a.safetensors").ID
	list, _ := r.l.Pictures(t.Context(), id)
	if got := summary(list); got != "beside+" {
		t.Fatalf("pictures %s", got)
	}
	if got := r.read(t, id, 0); got != "image/gif GIF89aok" {
		t.Fatalf("%q", got)
	}
	// Changed into something else after it was listed: refused as it opens.
	os.WriteFile(filepath.Join(r.dir, "models", "a.gif"), []byte("<svg/>"), 0o644)
	if _, _, err := r.l.OpenPicture(t.Context(), id, 0); !apperr.Is(err, apperr.NotFound) {
		t.Fatalf("an SVG now: %v", err)
	}
}

// Each of the inspector's reads lists the model's folder at most once, and
// a sample is served without listing it (review finding 19): a flat loras/
// folder may hold 10,000 files. The server serves a picture through
// OpenPicture alone, the person's own too.
func TestTheInspectorListsTheFolderOnceARead(t *testing.T) {
	r := newPictureRig(t)
	id := r.model(t)
	ctx := httpx.AllowLocal(t.Context())
	if _, err := r.l.FetchPictures(ctx, id); err != nil {
		t.Fatal(err)
	}
	listed := 0
	readDir = func(dir string) ([]os.DirEntry, error) {
		listed++
		return os.ReadDir(dir)
	}
	t.Cleanup(func() { readDir = os.ReadDir })
	for _, c := range []struct {
		what string
		want int
		read func() error
	}{
		{"the model", 1, func() error { _, err := r.l.ModelDetail(ctx, id); return err }},
		{"its files", 1, func() error { _, err := r.l.ModelFiles(ctx, id); return err }},
		{"its pictures", 1, func() error { _, err := r.l.Pictures(ctx, id); return err }},
		{"a sample", 0, func() error { r.read(t, id, 0); return nil }},
		{"a picture beside it", 1, func() error { r.read(t, id, 3); return nil }},
		// One of the person's own, after them: the server serves it by
		// how many the model has, not by listing them again.
		{"past them", 1, func() error {
			_, _, err := r.l.OpenPicture(ctx, id, 8)
			if past, ok := errors.AsType[*PastPictures](err); !ok || past.N != 6 || !apperr.Is(err, apperr.NotFound) {
				return fmt.Errorf("not 6 pictures past: %v", err)
			}
			return nil
		}},
	} {
		listed = 0
		if err := c.read(); err != nil {
			t.Fatalf("%s: %v", c.what, err)
		}
		if listed != c.want {
			t.Errorf("%s: listed the folder %d times, want %d", c.what, listed, c.want)
		}
	}
}

// A picture beside a model is served through its limit, not only checked
// against it when it is opened: one another app went on writing was served
// whole, however large it grew.
func TestAPictureBesideAModelIsServedThroughItsLimit(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/m.safetensors", loraBytes(1, 64<<10))
	png := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), make([]byte, 1024)...)
	pic := f.file(t, "models/m.preview.png", png)
	f.scan(t)
	id := f.byRel(t, "m.safetensors").ID
	r, _, err := f.l.OpenPicture(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// Another app goes on writing it.
	w, err := os.OpenFile(pic, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(make([]byte, previews.MaxSize+1<<20))
	w.Close()
	n, _ := io.Copy(io.Discard, r) // as getPicture serves it
	if n > previews.MaxSize {
		t.Fatalf("served %d bytes of a picture, past the %d its check allows", n, previews.MaxSize)
	}
}

// A lead picture is named by where it comes from, not by its place: it
// goes first, the others after it in their own order, and a place in that
// order leads back to the picture's own place. One no longer there leaves
// the order as it is.
func TestALeadPictureComesFirstAndIsServedFromItsOwnPlace(t *testing.T) {
	pics := []Picture{
		{From: FromSample, url: "https://image.civitai.com/a.png"},
		{From: FromSample, url: "https://image.civitai.com/b.png"},
		{From: FromBeside, path: filepath.Join("loras", "Neon.Preview.PNG"), suffix: ".preview.png"},
		{From: FromBeside, path: filepath.Join("loras", "neon.jpg"), suffix: ".jpg"},
		{From: FromThumbnail, path: "thumb.png"},
		{From: FromOutput, Key: "o12-3"},
	}
	for i := range pics {
		pics[i].Index = i
	}
	ids := make([]string, len(pics))
	for i, p := range pics {
		ids[i] = PictureID(p)
	}
	want := []string{"sample:" + previews.Key("https://image.civitai.com/a.png"), "sample:" + previews.Key("https://image.civitai.com/b.png"),
		"beside:.preview.png", "beside:.jpg", "thumbnail", "output:o12"}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	// One of the person's own saved again keeps its name.
	if got := PictureID(Picture{From: FromOutput, Key: "o12-9"}); got != "output:o12" {
		t.Errorf("one of the person's own saved again: %q", got)
	}
	for i, lead := range want {
		got, was := LeadFirst(pics, lead)
		if was != i || PictureID(got[0]) != lead || !got[0].Lead {
			t.Fatalf("%s: first %+v, was at %d", lead, got[0], was)
		}
		for n, p := range got {
			if p.Index != n || (n > 0 && p.Lead) {
				t.Errorf("%s: %d is %+v", lead, n, p)
			}
			if own := InOrder(n, was); PictureID(pics[own]) != PictureID(p) {
				t.Errorf("%s: %d leads to %d, %s", lead, n, own, PictureID(pics[own]))
			}
		}
	}
	for _, lead := range []string{"", "beside:.webp", "output:o99"} {
		got, was := LeadFirst(pics, lead)
		if was != -1 || PictureID(got[0]) != want[0] || got[0].Lead || InOrder(3, was) != 3 {
			t.Errorf("%q: was %d, first %+v", lead, was, got[0])
		}
	}
	if got, _ := LeadFirst(pics, ""); got[2].ID != "beside:.preview.png" {
		t.Errorf("each named: %+v", got[2])
	}
	if pics[0].Lead || pics[0].Index != 0 {
		t.Error("the list it was given changed")
	}
}

// A picture beside a model is named by what follows the model's name, as
// the files are named whatever the model is called: two never share one,
// even for a model whose name ends in ".preview".
func TestPicturesBesideAModelAreNamedByWhatFollowsItsName(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"x.preview.safetensors", "x.preview.preview.png", "X.Preview.JPG", "other.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := besidePictures(filepath.Join(dir, "x.preview.safetensors"))
	var suffixes []string
	for _, b := range got {
		suffixes = append(suffixes, b.suffix)
	}
	if fmt.Sprint(suffixes) != "[.preview.png .jpg]" {
		t.Fatalf("suffixes %v", suffixes)
	}
}
