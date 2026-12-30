package library

import (
	"database/sql"
	"testing"
)

// What an update check found is written against each model's row as it is:
// one identified anew since the check read it is left as it is; a skip
// needs the update the library holds, and leaves the model current.
func TestAnUpdateCheckWritesAgainstTheRowAsItIs(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/b.safetensors", loraBytes(2, 64))
	f.scan(t)
	a, b := f.byRel(t, "loras/a.safetensors").ID, f.byRel(t, "loras/b.safetensors").ID
	for _, id := range []int64{a, b} {
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE models SET identity = ? WHERE id = ?`, `{"file":1,"service":"civitai","version":555}`, id)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.l.Updatable(t.Context(), Selection{Query: ptr("")})
	if err != nil || len(got) != 2 || got[0].Version != 555 || got[0].Service != "civitai" {
		t.Fatalf("updatable %+v %v", got, err)
	}
	// b is identified anew after the check read it.
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE models SET identity = ? WHERE id = ?`, `{"file":2,"service":"civitai","version":556}`, b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	four := 4.0
	to := &UpdateTo{Link: "https://civitai.com/models/5000?modelVersionId=559", Name: "v4.0", Number: &four}
	if err := f.l.SetChecked(t.Context(), []Checked{{ID: a, Identity: got[0].Identity, State: "update", To: to},
		{ID: b, Identity: got[1].Identity, State: "update", To: to}}); err != nil {
		t.Fatal(err)
	}
	if u, _ := f.l.UpdateOf(t.Context(), a); u == nil || u.Name != "v4.0" {
		t.Fatalf("a's update %+v", u)
	}
	if u, _ := f.l.UpdateOf(t.Context(), b); u != nil {
		t.Fatalf("b, identified anew, has an update: %+v", u)
	}
	// The same found again changes nothing anyone sees: no model event, so
	// an inspector showing a isn't drawn again for it (#297).
	f.events()
	if err := f.l.SetChecked(t.Context(), []Checked{{ID: a, Identity: got[0].Identity, State: "update", To: to}}); err != nil {
		t.Fatal(err)
	}
	for _, e := range f.events() {
		if e.Type == "models.changed" {
			t.Fatalf("the same check found again announced %s", e.Data)
		}
	}
	if err := f.l.SkipUpdate(t.Context(), a, UpdateTo{Link: "another"}); err == nil {
		t.Fatal("skipped an update the library doesn't hold")
	}
	if err := f.l.SkipUpdate(t.Context(), a, *to); err != nil {
		t.Fatal(err)
	}
	if u, _ := f.l.UpdateOf(t.Context(), a); u != nil {
		t.Fatalf("skipped, a still has an update: %+v", u)
	}
	if got, _ := f.l.Updatable(t.Context(), Selection{IDs: []int64{a}}); len(got) != 1 || got[0].Skip == nil || *got[0].Skip.Number != 4 {
		t.Fatalf("the skip kept %+v", got)
	}
}

// Version numbers are read as people number versions: v1.10 is after v1.9.
func TestVersionNumbersCompareByTheirParts(t *testing.T) {
	order := []string{"v0.9", "v1", "Version 1.2", "v1.9", "v1.10", "ver 2", "2.1", "v10"}
	var last float64 = -1
	for _, name := range order {
		n, ok := VersionNumber(name)
		if !ok || n <= last {
			t.Fatalf("%q is %v, %v: not after the one before (%v)", name, n, ok, last)
		}
		last = n
	}
	for _, name := range []string{"final", "SDXL", "v99999999999999999999"} {
		if n, ok := VersionNumber(name); ok {
			t.Errorf("%q has the number %v", name, n)
		}
	}
}
