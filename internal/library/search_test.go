package library

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func searchNames(t *testing.T, f *fixture, typed, scope string) string {
	t.Helper()
	res, err := f.l.Search(t.Context(), typed, scope)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range res.Models {
		out = append(out, m.Name)
	}
	for _, c := range res.Collections {
		out = append(out, "#"+c.Name)
	}
	for _, x := range res.Folders {
		out = append(out, "/"+x.Path)
	}
	return strings.Join(out, ", ")
}

func TestSearchRanksAsThePageDoes(t *testing.T) {
	f, _ := queryLibrary(t)
	for _, c := range []struct{ typed, scope, want string }{
		// The start of a word first, newest first among equals by place; then
		// initials; then anywhere.
		{"lake", "models", "Moonlit Lake, Moonlit Lake"},
		{"ml", "models", "Moonlit Lake, Moonlit Lake"},
		{"ae", "models", "ae, ae"},
		{"krea", "models", "Krea 2 Turbo"},
		{"moss", "models", "MOSS-Image SFT"},
		{"port", "all", "Café Portraits, #portrait set"},
		{"sd", "folders", "/loras/sd15, /loras/SDXL, /checkpoints/sd15, /checkpoints/SDXL"}, // the earlier the match, the better
		{"fav", "collections", "#Favourites"},
		{"xyz", "all", ""},
		// Nothing typed: the newest models, the collections in their order.
		{"", "collections", "#Favourites, #portrait set"},
	} {
		if got := searchNames(t, f, c.typed, c.scope); got != c.want {
			t.Errorf("%q in %s: %s, want %s", c.typed, c.scope, got, c.want)
		}
	}
	res, _ := f.l.Search(t.Context(), "", ScopeModels)
	if len(res.Models) != 17 || res.Models[0].Name != "Krea 2 Turbo" || res.Models[0].Kind != "diffusion_model" || res.Models[0].Folder.Path != "diffusion_models/Krea2" {
		t.Fatalf("newest first: %+v", res.Models[:2])
	}
	// A model's line names its base; a folder's its size, as the tree has it.
	if res.Models[0].Base == "" {
		t.Fatalf("no base: %+v", res.Models[0])
	}
	tree, err := f.l.Tree(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	res, _ = f.l.Search(t.Context(), "loras", ScopeFolders)
	if len(res.Folders) == 0 || res.Folders[0].Size <= 0 || res.Folders[0].Size != treeSize(tree, res.Folders[0].Root, res.Folders[0].Path) {
		t.Fatalf("folders %+v", res.Folders)
	}
}

// treeSize is a folder's size as the tree says it.
func treeSize(tree []TreeRoot, root, p string) int64 {
	var find func([]TreeFolder) int64
	find = func(fs []TreeFolder) int64 {
		for _, f := range fs {
			if f.Path == p {
				return f.Size
			}
			if n := find(f.Folders); n != 0 {
				return n
			}
		}
		return 0
	}
	for _, r := range tree {
		if r.ID == root {
			return find(r.Folders)
		}
	}
	return 0
}

func TestSearchGivesAtMost50OfEach(t *testing.T) {
	f := newFixture(t)
	manyModels(t, f, 300)
	res, err := f.l.Search(t.Context(), "model", ScopeAll)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Models) != SearchLimit || len(res.Folders) > SearchLimit {
		t.Fatalf("%d models, %d folders", len(res.Models), len(res.Folders))
	}
	// Equal matches go by name.
	if res.Models[0].Name > res.Models[1].Name {
		t.Fatalf("not by name: %q, %q", res.Models[0].Name, res.Models[1].Name)
	}
}

// Search's names follow the library: a model added, retitled, gone.
func TestSearchFollowsTheLibrary(t *testing.T) {
	f := newFixture(t)
	r := f.add(t, "models")
	f.file(t, "models/loras/alpha.safetensors", loraBytes(1, 64))
	f.file(t, "models/loras/beta.safetensors", loraBytes(2, 64))
	f.scan(t)
	if got := searchNames(t, f, "", "models"); got != "beta, alpha" && got != "alpha, beta" {
		t.Fatalf("first: %s", got)
	}
	f.file(t, "models/loras/gamma.safetensors", loraBytes(3, 64))
	os.WriteFile(filepath.Join(f.dir, "models", "loras", "alpha.safetensors.json"),
		[]byte(`{"schema":1,"filename":"alpha.safetensors","source":{"provider":"direct","model_name":"Aurora"}}`), 0o644)
	f.scan(t)
	if got := searchNames(t, f, "a", "models"); got != "Aurora, gamma, beta" {
		t.Fatalf("after a scan: %s", got)
	}
	if err := f.l.RemoveRoot(t.Context(), r.ID); err != nil {
		t.Fatal(err)
	}
	if got := searchNames(t, f, "", "models"); got != "" {
		t.Fatalf("after the folder went: %s", got)
	}
}

// TestSearchModelsSayWhatTheirRowsShow: a model Search finds says, as its
// list row does, whether it has a picture and is adult (so its picture is
// covered), its status and the newer version's name.
func TestSearchModelsSayWhatTheirRowsShow(t *testing.T) {
	f, _ := queryLibrary(t)
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE models SET update_state = 'update', update_to = '{"name":"v1.3"}', has_preview = 1, adult = 1
			WHERE id = (SELECT id FROM models WHERE title = 'Krea 2 Turbo')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := f.l.Search(t.Context(), "krea", ScopeModels)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Models) != 1 {
		t.Fatalf("found %+v", res.Models)
	}
	m := res.Models[0]
	if !m.Preview || !m.Adult || m.Status != "update" || m.Newer != "v1.3" {
		t.Errorf("Krea 2 Turbo in Search: %+v", m)
	}
	w, err := f.l.Models(t.Context(), "turbo", 0, 10)
	if err != nil || len(w.Items) != 1 || w.Items[0].Newer != "v1.3" || w.Items[0].Status != "update" {
		t.Fatalf("its row: %+v, %v", w.Items, err)
	}
	// Another model has no update, so no newer version.
	if w, _ := f.l.Models(t.Context(), "lake", 0, 10); len(w.Items) == 0 || w.Items[0].Newer != "" {
		t.Errorf("Moonlit Lake: %+v", w.Items)
	}
}
