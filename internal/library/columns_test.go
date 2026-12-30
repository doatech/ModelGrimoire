package library

import (
	"context"
	"database/sql"
	"reflect"
	"testing"
)

// TestModelColumnsSQL pins the text of the models columns each shape of a row
// names, and of the statements built from them: a change to how they are
// built changes no byte of what the database is asked (#245). A new column
// changes the text here with it.
func TestModelColumnsSQL(t *testing.T) {
	for _, c := range []struct{ name, got, want string }{
		{"valueColumns", valueColumns,
			"name, shards, size, mtime_ms, file_key, fingerprint, autov1, kind, kind_source, kind_disagrees,\n\tbase, format, precision, header_read, dim, sha256, sha256_mtime_ms, identity, linked, linked_file, source, site, title, version_name, version_num, triggers,\n\tnote, adult, service_adult, has_record, has_preview, besides, search"},
		{"valueSet", valueSet,
			"name = ?, shards = ?, size = ?, mtime_ms = ?, file_key = ?, fingerprint = ?, autov1 = ?, kind = ?, kind_source = ?, kind_disagrees = ?, base = ?, format = ?, precision = ?, header_read = ?, dim = ?, sha256 = ?, sha256_mtime_ms = ?, identity = ?, linked = ?, linked_file = ?, source = ?, site = ?, title = ?, version_name = ?, version_num = ?, triggers = ?, note = ?, adult = ?, service_adult = ?, has_record = ?, has_preview = ?, besides = ?, search = ?"},
		{"insertModel", insertModel,
			"INSERT INTO models (root_id, rel_path, added_ms, seen_ms, name, shards, size, mtime_ms, file_key, fingerprint, autov1, kind, kind_source, kind_disagrees,\n\tbase, format, precision, header_read, dim, sha256, sha256_mtime_ms, identity, linked, linked_file, source, site, title, version_name, version_num, triggers,\n\tnote, adult, service_adult, has_record, has_preview, besides, search)\n\t\t\tVALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id"},
		{"updateModel", updateModel,
			"UPDATE models SET state = 'present', seen_ms = ?, name = ?, shards = ?, size = ?, mtime_ms = ?, file_key = ?, fingerprint = ?, autov1 = ?, kind = ?, kind_source = ?, kind_disagrees = ?, base = ?, format = ?, precision = ?, header_read = ?, dim = ?, sha256 = ?, sha256_mtime_ms = ?, identity = ?, linked = ?, linked_file = ?, source = ?, site = ?, title = ?, version_name = ?, version_num = ?, triggers = ?, note = ?, adult = ?, service_adult = ?, has_record = ?, has_preview = ?, besides = ?, search = ? WHERE id = ?"},
		{"knownColumns", knownColumns,
			"id, root_id, rel_path, name, size, mtime_ms, shards, state, coalesce(file_key, ''),\n\tcoalesce(fingerprint, ''), besides, coalesce(identity, ''), coalesce(linked, ''), linked_file, source, site, title, version_name, triggers, note, kind,\n\tkind_source, base, adult, service_adult, coalesce(sha256, ''), coalesce(sha256_mtime_ms, 0), header_read"},
		{"knownAll", knownAll,
			"SELECT id, root_id, rel_path, name, size, mtime_ms, shards, state, coalesce(file_key, ''),\n\tcoalesce(fingerprint, ''), besides, coalesce(identity, ''), coalesce(linked, ''), linked_file, source, site, title, version_name, triggers, note, kind,\n\tkind_source, base, adult, service_adult, coalesce(sha256, ''), coalesce(sha256_mtime_ms, 0), header_read FROM models"},
		{"knownByID", knownByID,
			"SELECT id, root_id, rel_path, name, size, mtime_ms, shards, state, coalesce(file_key, ''),\n\tcoalesce(fingerprint, ''), besides, coalesce(identity, ''), coalesce(linked, ''), linked_file, source, site, title, version_name, triggers, note, kind,\n\tkind_source, base, adult, service_adult, coalesce(sha256, ''), coalesce(sha256_mtime_ms, 0), header_read FROM models WHERE id = ?"},
		{"knownAt", knownAt,
			"SELECT id, root_id, rel_path, name, size, mtime_ms, shards, state, coalesce(file_key, ''),\n\tcoalesce(fingerprint, ''), besides, coalesce(identity, ''), coalesce(linked, ''), linked_file, source, site, title, version_name, triggers, note, kind,\n\tkind_source, base, adult, service_adult, coalesce(sha256, ''), coalesce(sha256_mtime_ms, 0), header_read FROM models WHERE root_id = ? AND rel_path = ?"},
		{"knownNotMoving", knownNotMoving,
			"SELECT id, root_id, rel_path, name, size, mtime_ms, shards, state, coalesce(file_key, ''),\n\tcoalesce(fingerprint, ''), besides, coalesce(identity, ''), coalesce(linked, ''), linked_file, source, site, title, version_name, triggers, note, kind,\n\tkind_source, base, adult, service_adult, coalesce(sha256, ''), coalesce(sha256_mtime_ms, 0), header_read FROM models\n\t\t\t\tWHERE id = ? AND NOT EXISTS (SELECT 1 FROM moves WHERE model_id = ?)"},
		{"modelColumns", modelColumns,
			"id, root_id, rel_path, name, title, kind, base, version_name, precision, dim, size, shards,\n\tcoalesce(sha256, ''), source, added_ms, used_count, state, update_state, identity IS NULL AND linked IS NULL, linked IS NOT NULL,\n\tcoalesce(adult, service_adult), has_preview OR lead != '', lead,\n\tidentity IS NULL AND linked IS NULL AND shards = 1 AND NOT EXISTS (SELECT 1 FROM tend_lookups l\n\t\tWHERE l.model_id = models.id AND l.size = models.size AND l.mtime_ms = models.mtime_ms)\n\t\tAND NOT EXISTS (SELECT 1 FROM tend_kept k WHERE k.kind = 'unidentified' AND k.key = CAST(models.id AS TEXT)),\n\tEXISTS (SELECT 1 FROM collection_models WHERE model_id = models.id\n\t\tAND collection_id = (SELECT id FROM collections WHERE builtin = 'favourites')),\n\tCASE WHEN update_state = 'update' THEN coalesce(json_extract(update_to, '$.name'), '') ELSE '' END, state = 'missing' AND offloaded_ms IS NOT NULL"},
	} {
		if c.got != c.want {
			t.Errorf("%s is\n%q\nwant\n%q", c.name, c.got, c.want)
		}
	}
}

// TestModelColumnsUnique: no table names a column twice, or reads two columns
// into one field.
func TestModelColumnsUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range valueCols {
		if seen[c.sql] {
			t.Errorf("valueCols has %s twice", c.sql)
		}
		seen[c.sql] = true
	}
	seen = map[string]bool{}
	fields := map[any]string{}
	m := &known{}
	for _, c := range knownCols {
		if seen[c.sql] {
			t.Errorf("knownCols has %s twice", c.sql)
		}
		seen[c.sql] = true
		p := c.at(m)
		if other, ok := fields[p]; ok {
			t.Errorf("knownCols reads %s and %s into one field", other, c.sql)
		}
		fields[p] = c.sql
	}
}

// TestModelColumnsRoundTrip: what a write sets comes back, column by column
// and through the scan's read, with every field as written. No two fields of
// one type hold the same, so two entries of a table swapped don't pass: the
// yes-or-no columns differ over three rows.
func TestModelColumnsRoundTrip(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	root := f.add(t, "models")
	for row := range 3 {
		// The n-th yes-or-no column holds bit row of n: no two agree in all three.
		bit := func(n int) bool { return n>>row&1 == 1 }
		rel := []string{"loras/a.safetensors", "loras/b.safetensors", "loras/c.safetensors"}[row]
		v := values{name: "name", shards: 3, size: 11, mtime: 12, fileKey: "key", fp: "fingerprint", autoV1: "autov1",
			kind: "lora", kindFrom: "header", disagrees: bit(1), base: "sdxl", format: "safetensors", precision: "fp16",
			dim: int64(32), sha256: "sha256", sha256MTime: int64(13), identity: `{"model":1}`, linkedFile: "linked file", source: "civitai", site: "civitai.red", title: "title",
			version: "v2", versionNum: 2.5, triggers: "triggers", note: "note", adult: bit(2), serviceAdult: bit(3),
			hasRecord: bit(4), hasPreview: bit(5), besides: "besides", search: "search"}
		// A row holds an identity or a page linked by hand, never both (schema
		// 20's check): the last row holds the link.
		identity, linked := `{"model":1}`, ""
		var wantIdentity, wantLinked any = identity, nil
		if row == 2 {
			identity, linked = "", `{"model":2}`
			v.identity, v.linked = nil, linked
			wantIdentity, wantLinked = nil, linked
		}
		var id int64
		err := f.db.Write(ctx, func(tx *sql.Tx) (err error) {
			id, err = f.l.writeModel(ctx, tx, write{root: root, f: found{rel: rel}, values: v}, 99)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}

		// Each column by its name, against the field written by hand here.
		num := func(b bool) int64 {
			if b {
				return 1
			}
			return 0
		}
		want := map[string]any{"name": "name", "shards": int64(3), "size": int64(11), "mtime_ms": int64(12), "file_key": "key",
			"fingerprint": "fingerprint", "autov1": "autov1", "kind": "lora", "kind_source": "header",
			"kind_disagrees": num(bit(1)), "base": "sdxl", "format": "safetensors", "precision": "fp16", "header_read": int64(HeaderReading),
			"dim":    int64(32),
			"sha256": "sha256", "sha256_mtime_ms": int64(13), "identity": wantIdentity, "linked": wantLinked, "linked_file": "linked file",
			"source": "civitai", "site": "civitai.red", "title": "title",
			"version_name": "v2", "version_num": 2.5, "triggers": "triggers", "note": "note", "adult": num(bit(2)),
			"service_adult": num(bit(3)), "has_record": num(bit(4)), "has_preview": num(bit(5)), "besides": "besides",
			"search": "search"}
		if len(want) != len(valueCols) {
			t.Fatalf("the test knows %d of the %d columns a write sets", len(want), len(valueCols))
		}
		for _, c := range valueCols {
			var got any
			if err := f.db.Read().QueryRow(`SELECT `+c.sql+` FROM models WHERE id = ?`, id).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want[c.sql] {
				t.Errorf("row %d: %s is %#v, want %#v", row, c.sql, got, want[c.sql])
			}
		}

		got, err := modelAt(ctx, f.db.Read(), root.ID, rel)
		if err != nil {
			t.Fatal(err)
		}
		adult := bit(2)
		wantKnown := &known{id: id, root: root.ID, rel: rel, name: "name", size: 11, mtime: 12, shards: 3, state: "present",
			fileKey: "key", fp: "fingerprint", besides: "besides", identity: identity, linked: linked, linkedFile: "linked file",
			source: "civitai", site: "civitai.red", title: "title",
			version: "v2", triggers: "triggers", note: "note", kind: "lora", kindFrom: "header", base: "sdxl", adult: &adult,
			serviceAdult: bit(3), sha256: "sha256", sha256MTime: 13, headerRead: HeaderReading}
		if !reflect.DeepEqual(got, wantKnown) {
			t.Errorf("row %d: the scan reads\n%+v\nwant\n%+v", row, *got, *wantKnown)
		}
	}

	// A column that is NULL reads as nothing, and adult as not said.
	var id int64
	err := f.db.Write(ctx, func(tx *sql.Tx) (err error) {
		id, err = f.l.writeModel(ctx, tx, write{root: root, f: found{rel: "loras/d.safetensors"}, values: values{name: "d", shards: 1}}, 99)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := modelAt(ctx, f.db.Read(), root.ID, "loras/d.safetensors")
	if err != nil {
		t.Fatal(err)
	}
	if want := (&known{id: id, root: root.ID, rel: "loras/d.safetensors", name: "d", shards: 1, state: "present", headerRead: HeaderReading}); !reflect.DeepEqual(got, want) {
		t.Errorf("a row of NULLs reads\n%+v\nwant\n%+v", *got, *want)
	}
}
