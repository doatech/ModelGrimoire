package store

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"maps"
	"slices"
	"testing"
)

// released is every migration a release holds, by its SHA256. Migrations
// only move forward (docs/architecture.md, "Migrations"): a released one is
// never changed, renamed or removed, as every database a release made must
// open in every later build. The baseline is pinned from the start; a new
// migration is added here once a release holds it.
var released = map[string]string{
	"0023_baseline.sql":     "ffc0ba59bd18c195b27dd144ba86307fd41e6f1cfe9add1b02a624ff0cce7bc3", // v0.13.0
	"0024_lead_picture.sql": "a974b74f59b9174944cc4746a881ede071ef5c7eceba5cca6b7f7b90a0b3ccd0", // v0.13.0
	"0025_offloaded.sql":    "8fb31dca260448392f51a429868d960fbf08b89c32bf9330877ba06eaf91b75d", // v0.13.0
}

func TestReleasedMigrationsNeverChange(t *testing.T) {
	for name, want := range released {
		b, err := fs.ReadFile(migrationFiles, "migrations/"+name)
		if err != nil {
			t.Errorf("%s, released, is gone: %v", name, err)
			continue
		}
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want {
			t.Errorf("%s changed after it was released: add a new migration instead", name)
		}
	}
	// A migration a release holds runs before every later one, so one that
	// sorts at or before the last pinned is released too, or was put among
	// the released: either way it belongs in the list.
	last := slices.Max(slices.Collect(maps.Keys(released)))
	files, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if _, ok := released[f.Name()]; !ok && f.Name() <= last {
			t.Errorf("%s comes before %s, released, and isn't in the list: pin it if a release holds it, else number it after", f.Name(), last)
		}
	}
}
