package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The id's SQL is the text of its index (store/migrations/0023_baseline.sql),
// so a statement built from it goes by the index.
func TestTheCivitaiModelsSQLIsItsIndexs(t *testing.T) {
	f := newFixture(t)
	var index string
	if err := f.db.Read().QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'model_details_civitai_model'`).Scan(&index); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(index, "(\n    "+CivitaiModelSQL+")") {
		t.Fatalf("the index isn't on %s:\n%s", CivitaiModelSQL, index)
	}
	rows, err := f.db.Read().Query(`EXPLAIN QUERY PLAN SELECT model_id FROM model_details WHERE `+CivitaiModelSQL+` = ?`, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		rows.Scan(&id, &parent, &notused, &detail)
		plan = append(plan, detail)
	}
	if all := strings.Join(plan, "\n"); !strings.Contains(all, "INDEX model_details_civitai_model") {
		t.Fatalf("the plan lacks the index:\n%s", all)
	}
}

func TestAHashHoldsOnlyForTheSizeAndTimeItWasMadeFor(t *testing.T) {
	m := &known{size: 10, mtime: 5, sha256: "abc", sha256MTime: 5}
	if m.hash() != "abc" || m.hashOf(10, 5) != "abc" {
		t.Fatal("a hash made for the file isn't its")
	}
	if m.hashOf(11, 5) != "" || m.hashOf(10, 6) != "" {
		t.Fatal("a hash holds for a file of another size or time")
	}
	m.mtime = 6
	if m.hash() != "" {
		t.Fatal("a hash holds for a row of another time")
	}
	if (&known{}).hash() != "" {
		t.Fatal("a model with no hash has one")
	}
	// The rule's two writings in SQL, for a row named m and one named n.
	if held := strings.ReplaceAll(nHashHeldSQL, "n.", "m."); held != hashHeldSQL || hashSQL != `CASE WHEN `+held+` THEN coalesce(m.sha256, '') ELSE '' END` {
		t.Fatalf("hashSQL isn't nHashHeldSQL's rule: %s", hashSQL)
	}
	// And as another package reads it, of the table itself.
	if got := HashSQLOf(""); got != `CASE WHEN sha256_mtime_ms = mtime_ms THEN coalesce(sha256, '') ELSE '' END` {
		t.Fatalf("HashSQLOf isn't the rule: %s", got)
	}
}

// A workflow's hash finds a model only by a hash made for its file as it is
// (#256): an old one finds none, by the whole hash or its start, and a model
// found by its name is answered without it. The hash is a match's first step
// and beats the path, so an old one would name a file that changed since.
func TestAWorkflowsHashFindsNoModelByAnOldHash(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	id, sha := f.hashed(t, "loras/moon.safetensors")
	named := func(lk Lookup) []Named {
		t.Helper()
		got, err := f.l.ModelsNamed(t.Context(), lk)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, lk := range []Lookup{{Hashes: []string{sha}}, {Shorts: []string{sha[:10]}}, {Files: []string{"moon.safetensors"}}} {
		if got := named(lk); len(got) != 1 || got[0].ID != id || got[0].SHA256 != sha {
			t.Fatalf("%+v finds %+v", lk, got)
		}
	}
	f.stale(t, id, sha)
	for _, lk := range []Lookup{{Hashes: []string{sha}}, {Shorts: []string{sha[:10]}}} {
		if got := named(lk); len(got) != 0 {
			t.Fatalf("%+v finds a model by an old hash: %+v", lk, got)
		}
	}
	if got := named(Lookup{Files: []string{"moon.safetensors"}}); len(got) != 1 || got[0].ID != id || got[0].SHA256 != "" {
		t.Fatalf("by its name, with an old hash: %+v", got)
	}
}

// stale makes a model's hash one made for another time of its file.
func (f *fixture) stale(t testing.TB, id int64, sha string) {
	t.Helper()
	f.exec(t, `UPDATE models SET sha256 = ?, sha256_mtime_ms = mtime_ms - 1 WHERE id = ?`, sha, id)
}

// A hash made for another time of a model's file names nothing: the model
// isn't linked to, isn't a missing model found by it, isn't looked up or
// checked for an update by it, and is hashed again.
func TestAHashForAnotherTimeOfTheFileIsNoProof(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	before := f.keyOnDisk(t, "models/b/m.safetensors")
	f.exec(t, `UPDATE models SET identity = '{"file":1,"service":"civitai","version":555}' WHERE id = ?`, keeperID)
	updatable := func() string {
		t.Helper()
		got, err := f.l.Updatable(t.Context(), Selection{IDs: []int64{keeperID}})
		if err != nil || len(got) != 1 {
			t.Fatalf("updatable %+v %v", got, err)
		}
		return got[0].SHA256
	}
	if got := updatable(); got != sha {
		t.Fatalf("an update is checked by %q, not its hash", got)
	}
	f.stale(t, keeperID, sha)

	if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "the copy it keeps, m.safetensors, changed or is gone" || err != nil {
		t.Fatalf("linked to a model hashed at another time: %q, %v", why, err)
	}
	if f.keyOnDisk(t, "models/b/m.safetensors") != before {
		t.Fatal("the copy was swapped")
	}
	f.noLinks(t)
	if got := updatable(); got != "" {
		t.Fatalf("an update is checked by an old hash, %q", got)
	}
	f.exec(t, `UPDATE models SET identity = NULL WHERE id = ?`, keeperID)
	unknown, err := f.l.Unknowns(t.Context(), Selection{IDs: []int64{keeperID, copyID}})
	if err != nil || len(unknown) != 2 || unknown[0].SHA256 != "" || unknown[1].SHA256 != "" {
		t.Fatalf("unknowns %+v %v", unknown, err)
	}
	if why, _ := f.l.Identify(t.Context(), keeperID, knownFile(sha), sha, false); why != "its file changed since it was hashed" {
		t.Fatalf("identified by an old hash: %q", why)
	}

	// Another hash, made for another time: the file is read again.
	f.stale(t, keeperID, strings.Repeat("0", 64))
	if got, err := f.l.HashModel(t.Context(), keeperID, nil); got != sha || err != nil {
		t.Fatalf("hashed again %q, %v", got, err)
	}
	if got, err := f.l.HashModel(t.Context(), keeperID, nil); got != sha || err != nil {
		t.Fatalf("its hash %q, %v", got, err)
	}
}

// Separate checks the copy against the model's hash only when it is for the
// file as it is; an old one is worked out again.
func TestSeparateWorksOutAnOldHashAgain(t *testing.T) {
	f := newFixture(t)
	copyID, keeperID, sha := f.twins(t, loraBytes(5, 300<<10))
	if why, err := f.l.Link(t.Context(), copyID, keeperID, sha, nil); why != "" || err != nil {
		t.Fatalf("not linked: %q, %v", why, err)
	}
	f.stale(t, copyID, strings.Repeat("0", 64))
	if why, err := f.l.Separate(t.Context(), copyID, nil); why != "" || err != nil {
		t.Fatalf("not separated: %q, %v", why, err)
	}
	if f.keyOnDisk(t, "models/b/m.safetensors") == f.keyOnDisk(t, "models/a/m.safetensors") {
		t.Fatal("still a name of the kept file")
	}
}

// A missing model isn't found by a present one's hash made for another time
// of its file.
func TestAMissingModelIsNotFoundByAnOldHash(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/moon.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	m, _ := f.hashed(t, "loras/moon.safetensors")
	f.moveAway(t, "models/loras/moon.safetensors", "models/loras/renamed.safetensors")
	f.scan(t)
	n, sha := f.hashed(t, "loras/renamed.safetensors")
	// Only the hash can find it.
	f.exec(t, `UPDATE models SET fingerprint = NULL, name = 'was.safetensors' WHERE id = ?`, m)
	if found, err := f.l.Candidates(t.Context(), []int64{m}); err != nil || found[m].ID != n || found[m].By != "hash" {
		t.Fatalf("candidates %+v %v", found, err)
	}
	f.stale(t, n, sha)
	if found, err := f.l.Candidates(t.Context(), []int64{m}); err != nil || len(found) != 0 {
		t.Fatalf("found by an old hash: %+v %v", found, err)
	}
	var may bool
	if err := f.db.Read().QueryRow(`SELECT `+MayBeFoundSQL+` FROM models m WHERE m.id = ?`, m).Scan(&may); err != nil || may {
		t.Fatalf("may be found by an old hash: %v %v", may, err)
	}
}

// A scan keeps a model's hash only while its file has the size and the time
// the hash was made for: the size is checked too, as a file written within
// its time's millisecond, or with its time set back, keeps the time.
func TestAScanKeepsAHashOnlyForTheSizeAndTime(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	p := f.file(t, "models/loras/a.safetensors", loraBytes(1, 64<<10))
	f.scan(t)
	_, sha := f.hashed(t, "loras/a.safetensors")
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64)) // a scan with something to do
	f.scan(t)
	if r := f.byRel(t, "loras/a.safetensors"); r.SHA256 != sha {
		t.Fatalf("an unchanged file's hash is %q", r.SHA256)
	}

	// Another size at the same time.
	if err := os.WriteFile(p, loraBytes(1, 32<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if r := f.byRel(t, "loras/a.safetensors"); r.SHA256 != "" || r.Size == fi.Size() {
		t.Fatalf("a file of another size keeps its hash: %+v", r)
	}

	// Another time at the same size.
	_, sha = f.hashed(t, "loras/a.safetensors")
	later := fi.ModTime().Add(time.Hour)
	if err := os.Chtimes(filepath.Clean(p), later, later); err != nil {
		t.Fatal(err)
	}
	f.scan(t)
	if r := f.byRel(t, "loras/a.safetensors"); r.SHA256 != "" {
		t.Fatalf("a file of another time keeps its hash %q (was %q)", r.SHA256, sha)
	}
}

// DeleteDuplicate reads the copy that stays once for a run: its hash is kept
// by the file it was read from, and the next duplicate of it is proven
// against that. The file that goes is read every time.
func TestTheCopyADuplicateLeavesIsReadOnceARun(t *testing.T) {
	f := newFixture(t)
	f.bin()
	data := loraBytes(5, 300<<10)
	copyID, keeperID, sha := f.twins(t, data)
	f.file(t, "models/c/m.safetensors", data)
	f.scan(t)
	third := f.byRel(t, "c/m.safetensors").ID
	for _, id := range []int64{copyID, third} {
		if got, err := f.l.HashModel(t.Context(), id, nil); got != sha || err != nil {
			t.Fatalf("hash %q, %v", got, err)
		}
	}
	confirm := func(id int64) string {
		t.Helper()
		prev, err := f.l.DeletePreview(t.Context(), ids(id))
		if err != nil {
			t.Fatal(err)
		}
		return prev.Confirm
	}
	seen := Hashed{}
	if why, err := f.l.DeleteDuplicate(t.Context(), copyID, confirm(copyID), keeperID, sha, seen); why != "" || err != nil {
		t.Fatalf("the first duplicate stayed: %q, %v", why, err)
	}
	if len(seen) != 1 {
		t.Fatalf("the run kept %d hashes, want the kept copy's", len(seen))
	}
	// What the run kept is what the next step goes by: another hash there
	// keeps the next duplicate, though the file on disk would prove it.
	var kept hashedFile
	for k := range seen {
		kept = k
	}
	seen[kept] = strings.Repeat("0", 64)
	if why, _ := f.l.DeleteDuplicate(t.Context(), third, confirm(third), keeperID, sha, seen); !strings.HasPrefix(why, "it isn't identical to the copy it keeps, m.safetensors,") {
		t.Fatalf("the kept copy was read again: %q", why)
	}
	seen[kept] = sha
	if why, err := f.l.DeleteDuplicate(t.Context(), third, confirm(third), keeperID, sha, seen); why != "" || err != nil {
		t.Fatalf("the second duplicate stayed: %q, %v", why, err)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"a/m.safetensors"}) || len(seen) != 1 {
		t.Fatalf("files %q, %d hashes kept", files, len(seen))
	}
}

// The duplicate a delete takes is the file that was read, through the hold it
// was read under: one put at its name after the read, of the same size and
// time, isn't taken for it, and a name left empty isn't taken as the delete
// done.
func TestTheDuplicateDeletedIsTheFileThatWasRead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		other bool // another file is put at the name
	}{
		{"another file of its size and time at its name", true},
		{"nothing at its name", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			data := loraBytes(5, 300<<10)
			copyID, keeperID, sha := f.twins(t, data)
			if got, err := f.l.HashModel(t.Context(), copyID, nil); got != sha || err != nil {
				t.Fatalf("hash %q, %v", got, err)
			}
			dup := filepath.Join(f.dir, "models", "b", "m.safetensors")
			fi, err := os.Stat(dup)
			if err != nil {
				t.Fatal(err)
			}
			unread := slices.Clone(data)
			unread[len(unread)-100<<10] ^= 0xff
			// Once both files are read and looked at, as the delete starts
			// on the file: the one read is moved aside.
			moved := 0
			f.l.trashLong = func(p string) bool {
				if p != dup || moved > 0 {
					return false
				}
				moved++
				if err := os.Rename(dup, dup+".aside"); err != nil {
					t.Error(err)
				}
				if tc.other {
					if err := os.WriteFile(dup, unread, 0o644); err != nil {
						t.Error(err)
					}
					if err := os.Chtimes(dup, fi.ModTime(), fi.ModTime()); err != nil {
						t.Error(err)
					}
				}
				return false
			}
			prev, err := f.l.DeletePreview(t.Context(), ids(copyID))
			if err != nil {
				t.Fatal(err)
			}
			why, err := f.l.DeleteDuplicate(t.Context(), copyID, prev.Confirm, keeperID, sha, Hashed{})
			if err != nil || why != changedWhy || moved != 1 {
				t.Fatalf("why %q, %v, moved %d", why, err, moved)
			}
			if len(bin.paths) != 0 {
				t.Fatalf("the bin took %v", bin.paths)
			}
			if b, err := os.ReadFile(dup + ".aside"); err != nil || !slices.Equal(b, data) {
				t.Fatalf("the file that was read: %v", err)
			}
			if _, err := os.Lstat(dup); (err == nil) != tc.other {
				t.Fatalf("at its name: %v", err)
			}
			if m := f.byRel(t, "b/m.safetensors"); m.ID != copyID {
				t.Fatalf("its row %+v", m)
			}
		})
	}
}

// A link is no copy: a duplicate that is a link by the time of its delete,
// or whose copy is one, stays, and is told what it is.
func TestADuplicateOrItsCopyThatIsNowALinkStays(t *testing.T) {
	for _, tc := range []struct{ name, link, why string }{
		{"the duplicate", "b", "it is now a link to another file, which holds no bytes of its own"},
		{"the copy it leaves", "a", "the copy it leaves, m.safetensors, is now a link, not a copy of its own"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			data := loraBytes(5, 300<<10)
			copyID, keeperID, sha := f.twins(t, data)
			if got, err := f.l.HashModel(t.Context(), copyID, nil); got != sha || err != nil {
				t.Fatalf("hash %q, %v", got, err)
			}
			target := f.file(t, "elsewhere/m.safetensors", data)
			name := filepath.Join(f.dir, "models", tc.link, "m.safetensors")
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, name); err != nil {
				t.Skipf("can't make a link here: %v", err)
			}
			prev, err := f.l.DeletePreview(t.Context(), ids(copyID))
			if err != nil {
				t.Fatal(err)
			}
			if why, err := f.l.DeleteDuplicate(t.Context(), copyID, prev.Confirm, keeperID, sha, Hashed{}); err != nil || why != tc.why {
				t.Fatalf("why %q, %v", why, err)
			}
			if files := f.files(t, "models"); !slices.Equal(files, []string{"a/m.safetensors", "b/m.safetensors"}) || len(bin.paths) != 0 {
				t.Fatalf("files %q, the bin took %v", files, bin.paths)
			}
		})
	}
}

// A duplicate's delete reads two files, not one twice: a name that has become
// another name of the copy it leaves, though the rows say two files, stays.
func TestADuplicateThatIsNowTheCopyItLeavesStays(t *testing.T) {
	f := newFixture(t)
	bin := f.bin()
	f.add(t, "models")
	data := loraBytes(5, 300<<10)
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	keeper, dup := f.file(t, "models/a/m.safetensors", data), f.file(t, "models/b/m.safetensors", data)
	for _, p := range []string{keeper, dup} { // one time, as two names of one file have
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	f.scan(t)
	keeperID, copyID := f.byRel(t, "a/m.safetensors").ID, f.byRel(t, "b/m.safetensors").ID
	sha, err := f.l.HashModel(t.Context(), keeperID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.l.HashModel(t.Context(), copyID, nil); got != sha || err != nil {
		t.Fatalf("hash %q, %v", got, err)
	}
	if err := os.Remove(dup); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(keeper, dup); err != nil {
		t.Skipf("can't make a hard link here: %v", err)
	}
	prev, err := f.l.DeletePreview(t.Context(), ids(copyID))
	if err != nil {
		t.Fatal(err)
	}
	why, err := f.l.DeleteDuplicate(t.Context(), copyID, prev.Confirm, keeperID, sha, Hashed{})
	if err != nil || why != "the copy it leaves, m.safetensors, is now the same file as it, not a copy" {
		t.Fatalf("why %q, %v", why, err)
	}
	if files := f.files(t, "models"); !slices.Equal(files, []string{"a/m.safetensors", "b/m.safetensors"}) || len(bin.paths) != 0 {
		t.Fatalf("files %q, the bin took %v", files, bin.paths)
	}
}

// Reading two large files takes a while. Once both are read and proven the
// same, each is looked at again before anything goes: still of the size and
// time it was read at, and still the file its name leads to.
func TestADuplicateIsLookedAtAgainOnceBothAreRead(t *testing.T) {
	data := loraBytes(5, 300<<10)
	// aside moves the file at p away and puts another of the same bytes,
	// size and time at its name.
	aside := func(t *testing.T, p string) {
		t.Helper()
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(p, p+".aside"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	touch := func(t *testing.T, p string) {
		t.Helper()
		later := time.Now().Add(time.Minute)
		if err := os.Chtimes(p, later, later); err != nil {
			t.Fatal(err)
		}
	}
	const gone, changed = "the copy it leaves, m.safetensors, changed or is gone", "it changed while it was read"
	for _, tc := range []struct {
		name  string
		since func(t *testing.T, keeper, dup string)
		why   string
	}{
		{"the copy it leaves written meanwhile", func(t *testing.T, keeper, _ string) { touch(t, keeper) }, gone},
		{"the duplicate written meanwhile", func(t *testing.T, _, dup string) { touch(t, dup) }, changed},
		{"another file at the name of the copy it leaves", func(t *testing.T, keeper, _ string) { aside(t, keeper) }, gone},
		{"another file at the duplicate's name", func(t *testing.T, _, dup string) { aside(t, dup) }, changed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			bin := f.bin()
			copyID, keeperID, sha := f.twins(t, data)
			if got, err := f.l.HashModel(t.Context(), copyID, nil); got != sha || err != nil {
				t.Fatalf("hash %q, %v", got, err)
			}
			keeper, dup := filepath.Join(f.dir, "models", "a", "m.safetensors"), filepath.Join(f.dir, "models", "b", "m.safetensors")
			read := 0
			f.l.step = func(s string) {
				if s == stepDuplicateRead {
					read++
					tc.since(t, keeper, dup)
				}
			}
			prev, err := f.l.DeletePreview(t.Context(), ids(copyID))
			if err != nil {
				t.Fatal(err)
			}
			why, err := f.l.DeleteDuplicate(t.Context(), copyID, prev.Confirm, keeperID, sha, Hashed{})
			if err != nil || why != tc.why || read != 1 {
				t.Fatalf("why %q, %v, read %d", why, err, read)
			}
			if len(bin.paths) != 0 {
				t.Fatalf("the bin took %v", bin.paths)
			}
			for _, p := range []string{keeper, dup} {
				if _, err := os.Lstat(p); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
