package library

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/sidecar"
)

// scanned keeps what the last scans handed on as leftovers.
type scanned struct {
	mu   sync.Mutex
	list []Scanned
}

func (f *fixture) leftovers() *scanned {
	s := &scanned{}
	f.l.opts.Scanned = func(_ context.Context, sc Scanned) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.list = append(s.list, sc)
	}
	return s
}

// last is the last scan's leftovers, each "reason rel".
func (s *scanned) last(t testing.TB) (Scanned, []string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.list) == 0 {
		t.Fatal("no scan handed on its leftovers")
	}
	sc := s.list[len(s.list)-1]
	var out []string
	for _, lf := range sc.Leftovers {
		out = append(out, lf.Reason+" "+lf.Rel)
	}
	slices.Sort(out)
	return sc, out
}

// A scan finds the files no model is: partial files, a move's copies, files
// named after a model that isn't in their folder, and records whose model
// isn't in the library. A file a model listed there is named after, missing
// or not, or a name that may be anything (a folder's config.json), isn't one.
func TestAScanFindsLeftovers(t *testing.T) {
	f := newFixture(t)
	got := f.leftovers()
	mirror := t.TempDir()
	f.l.opts.Records = func() string { return mirror }
	main := f.add(t, "models")
	f.add(t, "other")
	for _, rel := range []string{"a.safetensors", "lost.safetensors", "kept.safetensors"} {
		f.file(t, "models/loras/"+rel, loraBytes(byte(len(rel)), 64))
	}
	f.file(t, "models/te/tok.bin", []byte("a tokenizer, not a model"))
	for _, rel := range []string{
		"loras/a.civitai.info", "loras/a.metadata.json", "loras/a.preview.png", // a's
		"loras/missing.civitai.info", // a missing model's
		"loras/b.safetensors.part", "loras/b.safetensors.part.json", "loras/c.part.stale-2", "loras/d.safetensors.part.corrupt",
		"loras/.e.safetensors.part.json.tmp-123",
		"loras/gone.safetensors.json", "loras/gone.civitai.info", "loras/Gone.Metadata.json", "loras/gone.cm-info.json",
		"loras/gone.preview.webp",
		"loras/config.json", "loras/gone.json", "loras/gone.png", "loras/gone.txt", "loras/model.safetensors.index.json",
		"loras/x.safetensors.moving", "loras/y.safetensors.moving",
		"te/tok.civitai.info", // beside a .bin too small to be a model
	} {
		f.file(t, "models/"+rel, []byte("{}"))
	}
	f.file(t, "models/loras/missing.safetensors", loraBytes(9, 64))
	f.scan(t)
	os.Remove(filepath.Join(f.dir, "models/loras/missing.safetensors"))
	os.Remove(filepath.Join(f.dir, "models/loras/lost.safetensors"))

	// A move under way names y's copy.
	b, _ := json.Marshal(plan{Files: []pair{{From: "elsewhere", To: filepath.Join(f.dir, "models/loras/y.safetensors"), Copy: true}}})
	f.exec(t, `INSERT INTO moves (model_id, plan, phase) VALUES (999, ?, 'copying')`, string(b))

	// Records in the records folder: one whose model is there, one whose
	// model is in another library folder than its place says, one whose
	// model isn't anywhere, one that isn't ours, and one of a file outside
	// the library.
	record := func(rel string, ours bool) {
		p := filepath.Join(mirror, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if ours {
			sidecar.WriteRecord(p, sidecar.Record{Filename: filepath.Base(strings.TrimSuffix(p, ".json"))})
		} else {
			os.WriteFile(p, []byte(`{"name": "theirs"}`), 0o644)
		}
	}
	record("loras/kept.safetensors.json", true)
	record("@roots/Old label/loras/a.safetensors.json", true)
	record("loras/lost.safetensors.json", true)
	record("loras/never.safetensors.json", true)
	record("loras/theirs.safetensors.json", false)
	record("@outside/Downloads/z.safetensors.json", true)
	f.scan(t)

	sc, list := got.last(t)
	want := []string{
		"beside loras/Gone.Metadata.json", "beside loras/gone.civitai.info", "beside loras/gone.cm-info.json",
		"beside loras/gone.preview.webp", "beside loras/gone.safetensors.json",
		"moving loras/x.safetensors.moving",
		"partial loras/.e.safetensors.part.json.tmp-123", "partial loras/b.safetensors.part", "partial loras/b.safetensors.part.json",
		"partial loras/c.part.stale-2", "partial loras/d.safetensors.part.corrupt",
		"record loras/never.safetensors.json",
	}
	if !slices.Equal(list, want) {
		t.Fatalf("leftovers\n%q\nwant\n%q", list, want)
	}
	if !sc.RecordsRead || sc.Records != mirror || len(sc.Roots) != 2 || !slices.Contains(sc.Roots, main.ID) {
		t.Fatalf("scanned %+v", sc)
	}
	for _, lf := range sc.Leftovers {
		if lf.Reason == LeftRecord && (lf.Root != "" || lf.Path != filepath.Join(mirror, "loras", "never.safetensors.json")) {
			t.Fatalf("a record's leftover %+v", lf)
		}
		if lf.Reason != LeftRecord && (lf.Root != main.ID || lf.Path != filepath.Join(f.dir, "models", filepath.FromSlash(lf.Rel)) || lf.MTime == 0) {
			t.Fatalf("a leftover %+v", lf)
		}
	}
	// lost.safetensors is a missing model now: its record isn't left over.

	// What made each one a leftover is asked again before it goes.
	for _, lf := range sc.Leftovers {
		if why, err := f.l.StillLeftover(t.Context(), lf, nil); err != nil || why != "" {
			t.Fatalf("%s: %q %v", lf.Rel, why, err)
		}
	}
	f.file(t, "models/loras/gone.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/never.safetensors", loraBytes(2, 64))
	f.exec(t, `UPDATE moves SET plan = ? WHERE model_id = 999`,
		strings.Replace(string(b), "y.safetensors", "x.safetensors", 1))
	for _, lf := range sc.Leftovers {
		why, err := f.l.StillLeftover(t.Context(), lf, nil)
		if err != nil {
			t.Fatal(err)
		}
		if (lf.Reason == LeftPartial) != (why == "") {
			t.Fatalf("%s: %q", lf.Rel, why)
		}
	}
}

// Leftovers behind a folder the scan couldn't read (a link to a drive that
// isn't plugged in) are said to be unread, not gone.
func TestAnUnreadFolderKeepsItsLeftovers(t *testing.T) {
	f := newFixture(t)
	got := f.leftovers()
	f.add(t, "models")
	f.file(t, "models/open/b.safetensors.part", []byte("x"))
	if err := os.Symlink(filepath.Join(f.dir, "unplugged"), filepath.Join(f.dir, "models", "away")); err != nil {
		t.Skipf("can't make a link here: %v", err)
	}
	f.scan(t)
	sc, list := got.last(t)
	if !slices.Equal(list, []string{"partial open/b.safetensors.part"}) {
		t.Fatalf("leftovers %q", list)
	}
	for _, unread := range sc.Unread {
		if slices.Equal(unread, []string{"away"}) {
			return
		}
	}
	t.Fatalf("unread %v", sc.Unread)
}

// A leftover goes to the Recycle Bin only as it was given, by size and time:
// one written since stays, and so does one given with it; one gone already is
// passed over.
func TestALeftoverGoesOnlyAsItWasGiven(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	given := func(t *testing.T, rel, data string) Leftover {
		t.Helper()
		p := f.file(t, rel, []byte(data))
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		return Leftover{Path: p, Reason: LeftPartial, Size: fi.Size(), MTime: fi.ModTime().UnixMilli()}
	}
	for _, tc := range []struct {
		name  string
		since func(t *testing.T, lf Leftover)
		why   string
	}{
		{"as it was given", func(*testing.T, Leftover) {}, ""},
		{"gone already", func(t *testing.T, lf Leftover) {
			if err := os.Remove(lf.Path); err != nil {
				t.Fatal(err)
			}
		}, ""},
		{"written since, of another size", func(t *testing.T, lf Leftover) {
			if err := os.WriteFile(lf.Path, []byte("another app's download"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, "it changed since the plan was made"},
		{"written since, of the same size", func(t *testing.T, lf Leftover) {
			at := time.UnixMilli(lf.MTime).Add(time.Hour)
			if err := os.Chtimes(lf.Path, at, at); err != nil {
				t.Fatal(err)
			}
		}, "it changed since the plan was made"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := "left/" + strings.ReplaceAll(tc.name, " ", "-")
			one, other := given(t, dir+"/a.safetensors.part", "partial"), given(t, dir+"/b.safetensors.part", "partial too")
			tc.since(t, one)
			before := len(bin.paths)
			if why := f.l.TrashFiles([]Leftover{one, other}); why != tc.why {
				t.Fatalf("why %q, want %q", why, tc.why)
			}
			_, errOne := os.Lstat(one.Path)
			_, errOther := os.Lstat(other.Path)
			if tc.why != "" {
				if errOne != nil || errOther != nil || len(bin.paths) != before {
					t.Fatalf("a file went: %v, %v, the bin took %v", errOne, errOther, bin.paths[before:])
				}
				return
			}
			if errOne == nil || errOther == nil {
				t.Fatalf("files stayed: %v, %v", errOne, errOther)
			}
		})
	}
}

// A plan of the files beside models gone from one folder reads that folder
// once (seen keeps it), for as long as the folder looks as it did then: one
// whose time moved, as it does when a model comes, is read again, and the
// reading holds through a file the caller took out itself. Where a file
// system keeps a folder's time too coarsely to move it, a model that came
// since is still found by its usual names, looked for each time.
func TestAFolderIsListedOnceForItsLeftovers(t *testing.T) {
	f := newFixture(t)
	main := f.add(t, "models")
	f.file(t, "models/loras/here.safetensors", loraBytes(1, 64))
	beside := func(rel string) Leftover {
		p := f.file(t, "models/"+rel, []byte("{}"))
		return Leftover{Root: main.ID, Rel: rel, Path: p, Reason: LeftBeside, Size: 2}
	}
	still := func(t *testing.T, lf Leftover, seen Listed, want string) {
		t.Helper()
		if why, err := f.l.StillLeftover(t.Context(), lf, seen); err != nil || why != want {
			t.Fatalf("%s: why %q %v, want %q", lf.Rel, why, err, want)
		}
	}
	loras := filepath.Join(f.dir, "models", "loras")
	// filler is a file, no model, with a name as long as the one that is to
	// come: it goes as the other comes, so the folder's size holds on a file
	// system that counts a folder's names, or their lengths, as its size.
	filler := func(comes string) string {
		return filepath.Join(f.dir, "models", filepath.Dir(filepath.FromSlash(comes)), strings.Repeat("x", len(filepath.Base(comes))))
	}
	// unmoved puts a model in the folder and leaves the folder's time and
	// size where they were, as a file system that keeps time coarsely would.
	unmoved := func(t *testing.T, comes string) {
		t.Helper()
		fi, err := os.Stat(loras)
		if err != nil {
			t.Fatal(err)
		}
		f.file(t, "models/"+comes, loraBytes(2, 64))
		if err := os.Remove(filler(comes)); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(loras, fi.ModTime(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
		if now, err := os.Stat(loras); err != nil || now.Size() != fi.Size() {
			t.Skipf("this file system moved the folder's size from %d: %v, %v", fi.Size(), now, err)
		}
	}
	// moved does the same and moves the folder's time on, as every file
	// system does sooner or later.
	moved := func(t *testing.T, change func()) {
		t.Helper()
		change()
		later := time.Now().Add(time.Minute)
		if err := os.Chtimes(loras, later, later); err != nil {
			t.Fatal(err)
		}
	}
	const there = "a model it is named after is in its folder"
	seen := Listed{}
	for _, tc := range []struct {
		name  string
		lf    Leftover
		comes string // a model put in the folder after it was read
		why   string
	}{
		{"no model of its name", beside("loras/gone.civitai.info"), "", ""},
		{"a model of its stem in the folder as read", beside("loras/here.preview.png"), "", there},
		{"a model of its stem since", beside("loras/back.civitai.info"), "loras/back.safetensors", there},
		{"of another extension", beside("loras/pt.cm-info.json"), "loras/pt.ckpt", there},
		{"spelled as the file is", beside("loras/Mixed Case.preview.png"), "loras/Mixed Case.safetensors", there},
		{"a record's model since", beside("loras/rec.safetensors.json"), "loras/rec.safetensors", there},
		{"a model of another name since", beside("loras/other.civitai.info"), "loras/another.safetensors", ""},
		{"in another folder", beside("vae/gone.civitai.info"), "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.comes != "" {
				if err := os.WriteFile(filler(tc.comes), nil, 0o644); err != nil {
					t.Fatal(err)
				}
				still(t, tc.lf, seen, "") // read, or as it was read
				read := seen[loras]
				unmoved(t, tc.comes)
				defer func() {
					if seen[loras] != read {
						t.Fatal("the folder was read again, though it looked as it did")
					}
				}()
			}
			still(t, tc.lf, seen, tc.why)
		})
	}
	if len(seen) != 2 {
		t.Fatalf("%d folders kept as read, want the two asked about", len(seen))
	}

	// A model spelled no usual way: unseen while the folder looks as it did
	// when read, seen once its time has moved.
	odd := beside("loras/odd.civitai.info")
	still(t, odd, seen, "")
	read := seen[loras]
	moved(t, func() { f.file(t, "models/loras/ODD.SafeTensors", loraBytes(3, 64)) })
	still(t, odd, seen, there)
	if seen[loras] == read {
		t.Fatal("the folder wasn't read again, though its time moved")
	}
	for _, again := range []Listed{{}, nil} {
		still(t, odd, again, there)
	}

	// A file the caller took out itself moves the folder's time too: asked
	// before and told after, the reading holds.
	gone := beside("loras/taken.civitai.info")
	still(t, gone, seen, "")
	read = seen[loras]
	took := seen.Taking(gone.Path)
	moved(t, func() {
		if err := os.Remove(gone.Path); err != nil {
			t.Fatal(err)
		}
	})
	took()
	still(t, Leftover{Root: main.ID, Rel: "loras/gone.civitai.info", Path: filepath.Join(loras, "gone.civitai.info"), Reason: LeftBeside, Size: 2}, seen, "")
	if seen[loras] != read {
		t.Fatal("the folder was read again after a file the caller took out itself")
	}

	// A model that came before the caller takes a file out isn't hidden by
	// that: the reading no longer held, so it is dropped, not kept through
	// the caller's own change, and the next to ask reads the folder.
	late := beside("loras/late.civitai.info")
	other := beside("loras/other2.civitai.info")
	still(t, late, seen, "")
	moved(t, func() { f.file(t, "models/loras/LATE.SafeTensors", loraBytes(4, 64)) })
	took = seen.Taking(other.Path)
	moved(t, func() {
		if err := os.Remove(other.Path); err != nil {
			t.Fatal(err)
		}
	})
	took()
	still(t, late, seen, there)
}

// A folder reached through a link is looked at as the link leads to it: the
// link's own time never moves, and a model that came into the folder must
// still have it read again.
func TestAFolderBehindALinkIsReadAgainWhenItMoves(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("no links here: %v", err)
	}
	seen := Listed{}
	if in, fresh := seen.models(link); !fresh || len(in.names) != 0 {
		t.Fatalf("first read: fresh %t, %v", fresh, in.names)
	}
	if _, fresh := seen.models(link); fresh {
		t.Fatal("read again, though the folder looked as it did")
	}
	if err := os.WriteFile(filepath.Join(real, "Came.SafeTensors"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(real, later, later); err != nil {
		t.Fatal(err)
	}
	in, fresh := seen.models(link)
	if !fresh || !in.names["came.safetensors"] {
		t.Fatalf("after a model came: fresh %t, %v", fresh, in.names)
	}
	// The same through a taking: the reading it would keep is dropped.
	if err := os.WriteFile(filepath.Join(real, "next.safetensors"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	later = later.Add(time.Minute)
	if err := os.Chtimes(real, later, later); err != nil {
		t.Fatal(err)
	}
	seen.Taking(filepath.Join(link, "x.part"))()
	if _, kept := seen[link]; kept {
		t.Fatal("a reading the folder had moved past was kept through a taking")
	}
}
