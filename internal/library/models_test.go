package library

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/query"
)

// fixtureModel is a model of the query fixture library, named by a letter.
type fixtureModel struct {
	letter, root, rel              string
	kind, base                     string
	size                           int64
	dim                            any
	prec, format, source           string
	identified                     bool
	state, update                  string
	used                           int64
	lastUsed                       time.Duration // ago; 0 for never
	added                          time.Duration // ago
	title, triggers, note, sha, fp string
	adult                          any
	serviceAdult                   bool
	mark                           string
	preview, record                bool
	version                        string
	versionNum                     any
	collections                    []string
}

const day = 24 * time.Hour

// queryLibrary is the fixture every query example runs against: two roots,
// "models" and "Big Drive", and seventeen models A to Q, from SD 1.5 to 2026's
// Krea 2, MOSS-Image and Qwen-Image 2.1.
func queryLibrary(t testing.TB) (*fixture, map[int64]string) {
	t.Helper()
	f := newFixture(t)
	main := f.add(t, "models")
	big := f.add(t, "Big Drive")
	roots := map[string]string{"models": main.ID, "big": big.ID}
	models := []fixtureModel{
		{letter: "A", root: "models", rel: "loras/SDXL/moonlit_lake_v3.safetensors", kind: "lora", base: "SDXL", size: 239104512, dim: 32,
			prec: "fp16", format: "safetensors", source: "civitai", identified: true, state: "present", used: 41, lastUsed: day, added: 2 * day,
			title: "Moonlit Lake", triggers: "moonlit lake, night sky", sha: "9f2c41e0b5a8f3d1c6e7a2b4d9f0e1c3a5b7d9e1f3a5c7e9b1d3f5a7c9e1b3d5",
			fp: "fpA", preview: true, record: true, version: "v3.0", versionNum: 3.0, collections: []string{"Favourites"}},
		{letter: "B", root: "models", rel: "loras/SDXL/moonlit_lake_v2.safetensors", kind: "lora", base: "SDXL", size: 239104512, dim: 32,
			prec: "fp16", format: "safetensors", source: "civitai", identified: true, state: "present", update: "update", added: 400 * day,
			title: "Moonlit Lake", triggers: "moonlit lake", sha: strings.Repeat("1", 64), fp: "fpB", preview: true, record: true,
			version: "v2.0", versionNum: 2.0},
		{letter: "C", root: "models", rel: "loras/Pony/neon_city.safetensors", kind: "lora", base: "Pony", size: 152043520, dim: 64,
			prec: "bf16", format: "safetensors", source: "civitai", identified: true, state: "present", used: 3, lastUsed: 200 * day,
			added: 300 * day, title: "Neon City", triggers: "neon city, rain", fp: "fpC", serviceAdult: true, record: true,
			version: "v1", versionNum: 1.0, collections: []string{"portrait set"}},
		{letter: "D", root: "models", rel: "loras/sd15/old_style.pt", kind: "lora", base: "SD 1.5", size: 9437184, dim: 128, prec: "fp32",
			format: "pickle", state: "present", added: 500 * day, note: "kept for the old workflow", fp: "fpD", adult: 0, mark: "remove"},
		{letter: "E", root: "models", rel: "checkpoints/SDXL/aurora_xl_base.safetensors", kind: "checkpoint", base: "SDXL", size: 6900000000,
			prec: "fp16", format: "safetensors", source: "civitai", identified: true, state: "present", update: "gone", used: 12,
			lastUsed: time.Hour, added: 3 * day, title: "Aurora XL Base", sha: "abcdef12" + strings.Repeat("0", 56), fp: "fpE", adult: 1,
			mark: "keep", preview: true, record: true, version: "v1.0", versionNum: 1.0, collections: []string{"Favourites"}},
		{letter: "F", root: "models", rel: "diffusion_models/flux1-dev-Q4_K_M.gguf", kind: "diffusion_model", base: "Flux.1 D", size: 6800000000,
			prec: "Q4_K_M", format: "gguf", source: "huggingface", identified: true, state: "present", added: 10 * day,
			sha: strings.Repeat("f1", 32), fp: "fpF", record: true},
		{letter: "G", root: "models", rel: "unet/wan2.2_t2v_fp8_e4m3fn.safetensors", kind: "diffusion_model", base: "Wan 2.2", size: 14000000000,
			prec: "fp8_e4m3fn", format: "safetensors", source: "modelscope", identified: true, state: "present", added: 20 * day, fp: "fpG", record: true},
		{letter: "H", root: "models", rel: "vae/ae.safetensors", kind: "vae", base: "Flux.1", size: 335304388, prec: "fp32", format: "safetensors",
			source: "direct", identified: true, state: "present", added: 30 * day, fp: "fpH"},
		{letter: "I", root: "big", rel: "vae/copy/ae.safetensors", kind: "vae", base: "Flux.1", size: 335304388, prec: "fp32",
			format: "safetensors", state: "present", added: 31 * day, fp: "fpH"},
		{letter: "J", root: "models", rel: "upscale_models/4x-UltraSharp.pth", kind: "upscaler", size: 67108864, format: "pickle",
			state: "missing", added: 60 * day, fp: "fpJ"},
		{letter: "K", root: "models", rel: "ultralytics/face_yolov8.onnx", kind: "detection", size: 6291456, format: "onnx", state: "present",
			added: 6 * day, fp: "fpK"},
		{letter: "L", root: "big", rel: "loras/Illustrious/cafe_portraits.safetensors", kind: "lora", base: "Illustrious", size: 314572800,
			dim: 16, prec: "fp16", format: "safetensors", source: "civitai", identified: true, state: "present", added: 5 * day,
			title: "Café Portraits", triggers: "café", fp: "fpL", record: true, collections: []string{"portrait set"}},
		{letter: "M", root: "models", rel: "checkpoints/sd15/dreamshaper_8.safetensors", kind: "checkpoint", base: "SD 1.5", size: 2132625894,
			prec: "fp16", format: "safetensors", source: "civitai", identified: true, state: "present", used: 120, lastUsed: 10 * day,
			added: 800 * day, title: "DreamShaper", fp: "fpM", record: true, version: "8", versionNum: 8.0},
		{letter: "N", root: "models", rel: "diffusion_models/Krea2/krea2_turbo_fp8_scaled.safetensors", kind: "diffusion_model",
			base: "Krea 2", size: 13141666304, prec: "fp8_e4m3fn", format: "safetensors", source: "huggingface", identified: true,
			state: "present", added: day, title: "Krea 2 Turbo", fp: "fpN", record: true},
		{letter: "O", root: "big", rel: "loras/Krea2/krea2_neondrip.safetensors", kind: "lora", base: "Krea 2", size: 306184192,
			dim: 64, prec: "bf16", format: "safetensors", source: "civitai", identified: true, state: "present", used: 2,
			lastUsed: 2 * day, added: 4 * day, title: "Neon Drip", triggers: "neon drip, wet paint", fp: "fpO", preview: true,
			record: true, version: "v1.0", versionNum: 1.0},
		{letter: "P", root: "models", rel: "diffusion_models/moss_image_sft_bf16.safetensors", kind: "diffusion_model",
			base: "MOSS-Image", size: 10737418240, prec: "bf16", format: "safetensors", source: "modelscope", identified: true,
			state: "present", added: 12 * day, title: "MOSS-Image SFT", fp: "fpP", record: true},
		{letter: "Q", root: "models", rel: "diffusion_models/qwen-image-2.1-Q4_K_M.gguf", kind: "diffusion_model", base: "Qwen-Image",
			size: 12348030976, prec: "Q4_K_M", format: "gguf", source: "huggingface", identified: true, state: "present", used: 5,
			lastUsed: 3 * day, added: 40 * day, fp: "fpQ", record: true},
	}
	now := time.Now()
	letters := map[int64]string{}
	f.exec(t, `INSERT INTO collections (name, created_ms) VALUES ('portrait set', 0)`)
	for i, m := range models {
		var identity, last, sha any
		if m.identified {
			identity = `{"url":"https://example.com/` + m.letter + `"}`
		}
		if m.lastUsed > 0 {
			last = now.Add(-m.lastUsed).UnixMilli()
		}
		if m.sha != "" {
			sha = m.sha
		}
		name := m.rel[strings.LastIndexByte(m.rel, '/')+1:]
		id := int64(i + 1)
		f.exec(t, `INSERT INTO models (id, root_id, rel_path, name, size, mtime_ms, state, kind, kind_source, base, format, precision, dim,
			fingerprint, sha256, identity, source, title, version_name, version_num, triggers, service_adult, adult, has_record, has_preview,
			update_state, note, mark, used_count, last_used_ms, added_ms, seen_ms, search)
			VALUES (?, ?, ?, ?, ?, 0, ?, ?, 'header', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?)`,
			id, roots[m.root], m.rel, name, m.size, m.state, m.kind, m.base, m.format, m.prec, m.dim, m.fp, sha, identity, m.source,
			m.title, m.version, m.versionNum, m.triggers, m.serviceAdult, m.adult, m.record, m.preview, m.update, m.note, m.mark,
			m.used, last, now.Add(-m.added).UnixMilli(), searchText(name, m.title, m.triggers, m.note))
		for _, c := range m.collections {
			f.exec(t, `INSERT INTO collection_models (collection_id, model_id, added_ms) SELECT id, ?, 0 FROM collections WHERE name = ?`, id, c)
		}
		letters[id] = m.letter
	}
	return f, letters
}

// run answers the letters of the models a query matches, in its order.
func run(t *testing.T, f *fixture, letters map[int64]string, q string) string {
	t.Helper()
	w, err := f.l.Models(t.Context(), q, 0, 100)
	if err != nil {
		t.Fatalf("%q: %v", q, err)
	}
	var out []string
	var size int64
	for _, m := range w.Items {
		out = append(out, letters[m.ID])
		size += m.Size
	}
	if w.Total != len(out) || w.Size != size {
		t.Fatalf("%q: total %d and %d B, %d items of %d B", q, w.Total, w.Size, len(out), size)
	}
	return strings.Join(out, "")
}

func sorted(s string) string {
	b := []byte(s)
	slices.Sort(b)
	return string(b)
}

// Every query example in spec.md, design.md and api.md, and every value of
// every key in the spec's table, gives the right models (the M4 milestone's
// Done when).
func TestEveryQueryExampleGivesTheRightModels(t *testing.T) {
	f, letters := queryLibrary(t)
	for _, tc := range []struct{ q, want string }{
		// spec.md § 2 and § 6, api.md, design.md
		{"kind:lora base:sdxl moon", "AB"},
		{`"moonlit lake"`, "AB"},
		{"moonlit_lake", "AB"},
		{"moon -v2", "A"},
		{`collection:"portrait set"`, "CL"},
		{"size:>4gb", "EFGNPQ"},
		{"size:<=500mb", "ABCDHIJKLO"},
		{"size:>1.5gb", "EFGMNPQ"},
		{"dim:>=64", "CDO"},
		{"used:0", "BDFGHIJKLNP"},
		{"added:<7d", "AEKLNO"},
		{"added:7d", "AEKLNO"},
		{"added:>1y", "BDM"},
		{"path:loras/SDXL", "AB"},
		{"state:update", "B"},
		{"unused:90d", "BCD"},
		{"kind:lora unused:90d", "BCD"},
		{"state:update|missing|unidentified", "BDIJK"},
		// Each key's values, as the spec's table gives them.
		{"kind:ckpt", "EM"}, {"kind:lycoris", "ABCDLO"}, {"kind:unet", "FGNPQ"}, {"kind:esrgan", "J"}, {"kind:vae", "HI"},
		{"kind:loras", "ABCDLO"}, {"kind:Lora", "ABCDLO"}, {"kind:checkpoints", "EM"}, {"kind:Stable-diffusion", "EM"},
		{"kind:DiffusionModels", "FGNPQ"},
		{"base:sdxl", "ABE"}, {"base:sd15", "DM"}, {"base:flux1", "FHI"}, {"base:pony", "C"}, {"base:illustrious", "L"},
		{"base:krea2", "NO"}, {"base:moss-image", "P"}, {"base:qwenimage", "Q"}, {"base:wan", "G"}, {"base:sd3.5", ""},
		{"path:loras", "ABCDLO"}, {"path:LORAS/sdxl", "AB"}, {"path:vae/copy", "I"}, {"path:diffusion_models/krea2", "N"},
		{"root:models", "ABCDEFGHJKMNPQ"}, {`root:"big drive"`, "ILO"},
		{"state:missing", "J"}, {"state:unidentified", "DIJK"}, {"state:gone", "E"}, {"state:present", "ABCDEFGHIKLMNOPQ"},
		{"source:civitai", "ABCELMO"}, {"source:huggingface", "FNQ"}, {"source:modelscope", "GP"}, {"source:direct", "H"}, {"source:none", "DIJK"},
		{"format:safetensors", "ABCEGHILMNOP"}, {"format:gguf", "FQ"}, {"format:pickle", "DJ"}, {"format:onnx", "K"},
		{"prec:fp32", "DHI"}, {"prec:fp16", "ABELM"}, {"prec:bf16", "COP"}, {"prec:fp8", "GN"}, {"prec:q4_k_m", "FQ"},
		{"size:>1.9gb", "EFGMNPQ"}, {"size:>2gb", "EFGNPQ"}, {"used:>10", "AEM"}, {"dim:32", "AB"},
		{"is:favourite", "AE"}, {"is:adult", "CE"}, {"is:keep", "E"}, {"is:remove", "D"}, {"is:duplicate", "HI"}, {"is:pickle", "DJ"},
		{"has:note", "D"}, {"has:triggers", "ABCLO"}, {"has:preview", "ABEO"}, {"has:record", "ABCEFGLMNOPQ"},
		{"hash:9f2c41e0", "A"}, {"hash:9F2C41E0B5", "A"}, {"hash:abcdef12", "E"}, {"hash:1111", "B"},
		// Words: names, file names, titles, trigger words and notes, without case or accents.
		{"cafe", "L"}, {"CAFÉ", "L"}, {"rain", "C"}, {"workflow", "D"}, {"ultrasharp", "J"}, {"night sky", "A"},
		{"neon", "CO"}, {`"wet paint"`, "O"}, {"moss", "P"},
		// Exclusions and alternatives.
		{"-kind:lora", "EFGHIJKMNPQ"}, {"kind:vae|upscaler", "HIJ"}, {"-has:note kind:lora", "ABCLO"}, {"-dim:32 kind:lora", "CDLO"},
		{"base:krea2|moss-image kind:diffusion_model", "NP"},
	} {
		t.Run(tc.q, func(t *testing.T) {
			if got := sorted(run(t, f, letters, tc.q)); got != tc.want {
				t.Fatalf("%q gave %s, want %s", tc.q, got, tc.want)
			}
		})
	}
}

// A model the person chose a picture to show it by has one, whatever its
// picture is (one of their own, which the scan doesn't count).
func TestAModelWithALeadPictureHasAPreview(t *testing.T) {
	f, letters := queryLibrary(t)
	for id, letter := range letters {
		if letter == "D" {
			if err := f.l.SetLead(t.Context(), id, "output:o1"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := sorted(run(t, f, letters, "has:preview")); got != "ABDEO" {
		t.Fatalf("has:preview gave %s", got)
	}
}

// A base the library doesn't know is kept as spelt, and found without case
// as a known one is.
func TestAnUnknownBaseIsFoundWithoutCase(t *testing.T) {
	f, letters := queryLibrary(t)
	f.exec(t, `UPDATE models SET base = 'Playground v2' WHERE rel_path = 'ultralytics/face_yolov8.onnx'`)
	for _, q := range []string{`base:"Playground v2"`, `base:"playground V2"`} {
		if got := run(t, f, letters, q); got != "K" {
			t.Errorf("%s gave %q", q, got)
		}
	}
}

func TestEverySortGivesItsOrder(t *testing.T) {
	f, letters := queryLibrary(t)
	for _, tc := range []struct{ q, want string }{
		{"", "NAEOLKFPGHIQJCBDM"}, // sort:-added
		{"path:loras/SDXL sort:-added moon", "AB"},
		{"sort:added", "MDBCJQIHGPFKLOEAN"},
		{"sort:name", "JHIELMKFNBAPCODQG"},
		{"sort:-size", "GNQPEFMIHLOBACJDK"},
		{"sort:-used", "MAEQCOPNLKJIHGFDB"},     // the unused by their last use, then the newest id
		{"sort:-lastused", "EAOQMCPNLKJIHGFDB"}, // the never used last, the newest id first
		{"sort:lastused", "CMQOAEBDFGHIJKLNP"},  // the never used last either way
		{"sort:version", "CEOBAMDFGHIJKLNPQ"},
		{"sort:kind", "EMKFNPQGLABCODJHI"},
		{"sort:base", "HIFLNOPCQMDEABGJK"},
	} {
		t.Run(tc.q, func(t *testing.T) {
			if got := run(t, f, letters, tc.q); got != tc.want {
				t.Fatalf("%q gave %s, want %s", tc.q, got, tc.want)
			}
		})
	}
}

// grouped reads the whole of a grouped list, in windows of 5 so the deep
// windows are read too: its rows' letters and its groups.
func grouped(t *testing.T, f *fixture, letters map[int64]string, q, group string) (string, []ModelGroup) {
	t.Helper()
	var rows strings.Builder
	var groups []ModelGroup
	for offset := 0; ; offset += 5 {
		w, err := f.l.GroupedModels(t.Context(), q, group, offset, 5)
		if err != nil {
			t.Fatalf("%q by %s: %v", q, group, err)
		}
		if offset == 0 {
			groups = w.Groups
		} else if !reflect.DeepEqual(w.Groups, groups) {
			t.Fatalf("the groups changed between windows: %+v, then %+v", groups, w.Groups)
		}
		for _, m := range w.Items {
			rows.WriteString(letters[m.ID])
		}
		if len(w.Items) < 5 {
			total := 0
			for i, g := range groups {
				if g.Offset != total {
					t.Errorf("group %d starts at %d, want %d", i, g.Offset, total)
				}
				total += g.Count
			}
			if total != w.Total || rows.Len() != total {
				t.Errorf("the groups count %d, the list %d, its rows %d", total, w.Total, rows.Len())
			}
			return rows.String(), groups
		}
	}
}

// keys are the groups' keys, a folder's as "root path".
func keys(groups []ModelGroup) []string {
	var out []string
	for _, g := range groups {
		if g.Folder != nil {
			out = append(out, g.Folder.Root+" "+g.Folder.Path)
		} else {
			out = append(out, g.Key)
		}
	}
	return out
}

func TestAListIsReadInGroups(t *testing.T) {
	f, letters := queryLibrary(t)
	var main, big string
	if err := f.db.Read().QueryRow(`SELECT (SELECT id FROM roots WHERE label = 'models'), (SELECT id FROM roots WHERE label = 'Big Drive')`).Scan(&main, &big); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q, group, want string
		keys           []string
		counts         []int
	}{
		{"", GroupKind, "EMNFPGQAOLCBDHIJK", []string{"checkpoint", "diffusion_model", "lora", "vae", "upscaler", "detection"}, []int{2, 5, 6, 2, 1, 1}},
		{"sort:name", GroupKind, "EMFNPQGLBACODHIJK",
			[]string{"checkpoint", "diffusion_model", "lora", "vae", "upscaler", "detection"}, []int{2, 5, 6, 2, 1, 1}},
		{"", GroupBase, "AEBHINODMKJFLPCQG", []string{"SDXL", "Flux.1", "Krea 2", "SD 1.5", "", "Flux.1 D", "Illustrious", "MOSS-Image",
			"Pony", "Qwen-Image", "Wan 2.2"}, []int{3, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1}},
		{"kind:lora", GroupBase, "ABLOCD", []string{"SDXL", "Illustrious", "Krea 2", "Pony", "SD 1.5"}, []int{2, 1, 1, 1, 1}},
		// The library folders in their order, then each one's folders by path.
		{"", GroupFolder, "EMFPQNCABDKGJHLOI", []string{main + " checkpoints/SDXL", main + " checkpoints/sd15", main + " diffusion_models",
			main + " diffusion_models/Krea2", main + " loras/Pony", main + " loras/SDXL", main + " loras/sd15", main + " ultralytics",
			main + " unet", main + " upscale_models", main + " vae", big + " loras/Illustrious", big + " loras/Krea2", big + " vae/copy"},
			[]int{1, 1, 3, 1, 1, 2, 1, 1, 1, 1, 1, 1, 1, 1}},
	} {
		t.Run(tc.q+" by "+tc.group, func(t *testing.T) {
			rows, groups := grouped(t, f, letters, tc.q, tc.group)
			if rows != tc.want || !slices.Equal(keys(groups), tc.keys) {
				t.Fatalf("rows %s, groups %q\nwant %s, %q", rows, keys(groups), tc.want, tc.keys)
			}
			for i, g := range groups {
				if g.Count != tc.counts[i] {
					t.Errorf("%q counts %d, want %d", keys(groups)[i], g.Count, tc.counts[i])
				}
			}
		})
	}

	// The sizes are the groups' models' bytes.
	_, groups := grouped(t, f, letters, "kind:vae", GroupKind)
	if len(groups) != 1 || groups[0].Size != 2*335304388 {
		t.Errorf("the VAEs' group: %+v", groups)
	}

	// By when they were added: this week since Monday, each month of the year
	// before, then earlier, each model in the group its time says.
	now := time.Now()
	y, m, d := now.Date()
	monday := time.Date(y, m, d-(int(now.Weekday())+6)%7, 0, 0, 0, 0, time.Local)
	yearAgo := time.Date(y, m-11, 1, 0, 0, 0, 0, time.Local)
	keyOf := func(added time.Time) string {
		switch {
		case !added.Before(monday):
			return "week"
		case !added.Before(yearAgo):
			return added.In(time.Local).Format("2006-01")
		}
		return "earlier"
	}
	for _, sort := range []string{"", "sort:added", "sort:name"} {
		w, err := f.l.GroupedModels(t.Context(), sort, GroupAdded, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		var seen []string
		for i, m := range w.Items {
			g := w.Groups[slices.IndexFunc(w.Groups, func(g ModelGroup) bool { return i >= g.Offset && i < g.Offset+g.Count })]
			if want := keyOf(m.Added); g.Key != want {
				t.Errorf("%s: %s, added %s, is in %q, want %q", sort, letters[m.ID], m.Added, g.Key, want)
			}
			if len(seen) == 0 || seen[len(seen)-1] != g.Key {
				seen = append(seen, g.Key)
			}
		}
		if !slices.Equal(seen, keys(w.Groups)) {
			t.Errorf("%s: the rows' groups %q, the groups %q", sort, seen, keys(w.Groups))
		}
		// "week" is the newest and "earlier" the oldest; months by their name.
		order := strings.NewReplacer("week", "9999", "earlier", "0000")
		newestFirst := slices.IsSortedFunc(w.Groups, func(a, b ModelGroup) int {
			return strings.Compare(order.Replace(b.Key), order.Replace(a.Key))
		})
		if newestFirst == (sort == "sort:added") {
			t.Errorf("%s: groups %q", sort, keys(w.Groups))
		}
	}

	// limit=0 reads only the counts.
	w, err := f.l.GroupedModels(t.Context(), "", GroupKind, 0, 0)
	if err != nil || len(w.Items) != 0 || len(w.Groups) != 6 || w.Total != 17 {
		t.Errorf("limit 0: %d rows, %d groups, %d models, %v", len(w.Items), len(w.Groups), w.Total, err)
	}
	if w, err := f.l.Models(t.Context(), "", 0, 1); err != nil || w.Groups != nil {
		t.Errorf("no grouping: %+v, %v", w.Groups, err)
	}
	if _, err := f.l.GroupedModels(t.Context(), "", "colour", 0, 10); apperr.From(err).Field != "group" {
		t.Errorf("a grouping there isn't: %v", err)
	}
}

func TestAQueryThatCantBeReadAnswersNothing(t *testing.T) {
	f, _ := queryLibrary(t)
	_, err := f.l.Models(t.Context(), "kind:lora colour:red", 0, 100)
	var e *query.Error
	if !errors.As(err, &e) || e.Start != 10 || e.Length != 7 {
		t.Fatalf("err = %#v", err)
	}
	if err := CheckQuery("kind:lora sort:-name"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.l.Models(t.Context(), "", 0, MaxWindow+1); err == nil {
		t.Fatal("a window over the limit")
	}
	// Too many words for SQLite to AND together is a query that can't be
	// read, not a failure.
	if _, err := f.l.Models(t.Context(), strings.Repeat("a ", 999), 0, 10); !errors.As(err, &e) {
		t.Fatalf("999 words: %v", err)
	}
}

func TestTheListShape(t *testing.T) {
	f, _ := queryLibrary(t)
	w, err := f.l.Models(t.Context(), "hash:9f2c41e0", 0, 10)
	if err != nil || len(w.Items) != 1 {
		t.Fatalf("%+v %v", w, err)
	}
	m := w.Items[0]
	if m.Name != "Moonlit Lake" || m.File != "moonlit_lake_v3.safetensors" || m.Folder.Path != "loras/SDXL" || m.Kind != "lora" ||
		m.Base != "SDXL" || m.Version != "v3.0" || m.Precision != "fp16" || m.Dim == nil || *m.Dim != 32 || m.Size != 239104512 ||
		m.Source != "civitai" || m.Used != 41 || !m.Favourite || m.Status != "" || m.State != "present" || m.Adult || !m.Preview ||
		time.Since(m.Added) < day || w.Sort != "-added" {
		t.Fatalf("%+v", m)
	}
	statuses := map[string]string{}
	all, _ := f.l.Models(t.Context(), "", 0, 100)
	for _, m := range all.Items {
		statuses[m.File] = m.Status
	}
	if statuses["moonlit_lake_v2.safetensors"] != "update" || statuses["4x-UltraSharp.pth"] != "missing" || statuses["old_style.pt"] != "unidentified" ||
		statuses["aurora_xl_base.safetensors"] != "" {
		t.Fatalf("statuses %v", statuses)
	}
	// An unidentified model is unchecked until a look-up for its file as it
	// is now: one for an older size doesn't count.
	unchecked := func() bool {
		w, _ := f.l.Models(t.Context(), "old_style", 0, 1)
		return len(w.Items) == 1 && w.Items[0].Unchecked
	}
	if !unchecked() {
		t.Fatal("not looked up: unchecked")
	}
	look := func(size string) {
		if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT OR REPLACE INTO tend_lookups (model_id, size, mtime_ms, looked_ms, pages)
				SELECT id, ` + size + `, mtime_ms, 1, '[]' FROM models WHERE rel_path LIKE '%old_style.pt'`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	look("size + 1")
	if !unchecked() {
		t.Fatal("looked up as another file: still unchecked")
	}
	look("size")
	if unchecked() {
		t.Fatal("looked up, nothing found: checked")
	}
	for _, m := range all.Items {
		if m.Unchecked && m.Status != "unidentified" {
			t.Fatalf("%s unchecked with status %q", m.File, m.Status)
		}
	}
	// A window: the total is the query's, the items its part.
	w, _ = f.l.Models(t.Context(), "", 10, 5)
	if w.Total != 17 || w.Offset != 10 || len(w.Items) != 5 {
		t.Fatalf("window %d %d %d", w.Total, w.Offset, len(w.Items))
	}
	if w, _ := f.l.Models(t.Context(), "", 20, 5); w.Total != 17 || len(w.Items) != 0 {
		t.Fatalf("past the end %+v", w)
	}
}

// A filter of as many values as the query's length allows runs: joined in a
// row, 997 values were an expression SQLite refuses as nested too deep, so
// the list answered an internal error, and a view saved with the query made
// every read of the views fail from then on.
func TestAFilterOfManyValuesRuns(t *testing.T) {
	fx, _ := queryLibrary(t)
	for _, q := range []string{
		"kind:" + strings.TrimSuffix(strings.Repeat("lora|", 399), "|"),
		"-root:" + strings.TrimSuffix(strings.Repeat("a|", 996), "|"),
	} {
		if n := len(q); n > query.MaxLength {
			t.Fatalf("the query is %d characters", n)
		}
		w, err := fx.l.Models(t.Context(), q, 0, 5)
		if err != nil {
			t.Fatalf("%.20s… of %d characters: %v", q, len(q), err)
		}
		if strings.HasPrefix(q, "kind:") && w.Total == 0 {
			t.Errorf("%.20s… found nothing: %+v", q, w)
		}
	}
}

// FuzzQueryRuns runs whatever compiles against the fixture library: every
// statement the compiler makes is one SQLite takes.
func FuzzQueryRuns(f *testing.F) {
	for _, s := range []string{"kind:lora base:sdxl moon", `collection:"portrait set" -"night sky"`, "size:>4gb|<=500mb sort:-size",
		"added:<7d unused:90d used:0 dim:>=64", "path:loras/SDXL hash:9f2c41e0 is:favourite has:note -state:missing",
		"is:duplicate sort:version", "prec:fp8 -prec:q4_k_m sort:base", `root:"Big Drive" path:"100%_done"`, "-is:favourite|adult"} {
		f.Add(s)
	}
	fx, _ := queryLibrary(f)
	f.Fuzz(func(t *testing.T, s string) {
		if _, err := fx.l.Models(context.Background(), s, 0, 5); err != nil {
			if _, ok := errors.AsType[*query.Error](err); !ok {
				t.Fatalf("%q: %v", s, err)
			}
		}
	})
}

// unused: counts from when a model was added (spec § 6, "Searching"), as
// Space's Unused does: one added this week, used by a picture made a year
// before it came, hasn't gone unused for 90 days.
func TestUnusedCountsFromWhenAModelWasAdded(t *testing.T) {
	f := newFixture(t)
	f.add(t, "models")
	f.file(t, "models/loras/a.safetensors", loraBytes(1, 64))
	f.scan(t)
	a := f.byRel(t, "loras/a.safetensors").ID
	now, day := time.Now(), 24*time.Hour
	f.exec(t, `UPDATE models SET added_ms = ?, last_used_ms = ?, used_count = 1 WHERE id = ?`,
		now.Add(-3*day).UnixMilli(), now.Add(-365*day).UnixMilli(), a)
	if n := f.count(t, "unused:90d"); n != 0 {
		t.Errorf("added 3 days ago: %d unused", n)
	}
	f.exec(t, `UPDATE models SET added_ms = ? WHERE id = ?`, now.Add(-100*day).UnixMilli(), a)
	if n := f.count(t, "unused:90d"); n != 1 {
		t.Errorf("added 100 days ago, used a year ago: %d unused", n)
	}
}

func TestAModelsNameHasNoExtensionOrShardNumber(t *testing.T) {
	for _, c := range []struct{ title, file, want string }{
		{"", "moonlit_lake_v3.safetensors", "moonlit_lake_v3"},
		{"Moonlit Lake", "moonlit_lake_v3.safetensors", "Moonlit Lake"},
		{"flux1-dev-fp8.safetensors", "flux1-dev-fp8.safetensors", "flux1-dev-fp8"},
		{"Version 1.5", "v15.safetensors", "Version 1.5"},
		{"", "solar_harbor-00001-of-00003.safetensors", "solar_harbor"},
		{"", "model.gguf", "model"},
	} {
		if got := modelName(c.title, c.file); got != c.want {
			t.Errorf("modelName(%q, %q) = %q, want %q", c.title, c.file, got, c.want)
		}
	}
}

// TestARangeOfAGroupedListIsItsRows: a range taken from a grouped list
// (Selection's Group) names the models the grouped read showed at those rows,
// for every grouping and order, and a group without a range is refused.
func TestARangeOfAGroupedListIsItsRows(t *testing.T) {
	f, _ := queryLibrary(t)
	// Some models used and added on other days, so the orders differ.
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.ExecContext(t.Context(), `UPDATE models SET last_used_ms = id * 1000 WHERE id % 3 = 0`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	selected := func(sel Selection) []int64 {
		t.Helper()
		where, args, err := sel.where()
		if err != nil {
			t.Fatal(err)
		}
		rows, err := f.db.Read().QueryContext(t.Context(), `SELECT id FROM models WHERE `+where+` ORDER BY id`, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		return ids
	}
	for _, group := range []string{GroupAdded, GroupKind, GroupBase, GroupFolder} {
		for _, q := range []string{"", "sort:added", "sort:name", "sort:-size", "sort:lastused", "kind:lora sort:name"} {
			w, err := f.l.GroupedModels(t.Context(), q, group, 0, 100)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range [][2]int{{0, 0}, {1, 4}, {3, w.Total - 2}, {0, w.Total - 1}, {w.Total - 1, w.Total + 5}} {
				if r[0] < 0 || r[1] < r[0] || r[0] >= w.Total {
					continue
				}
				var want []int64
				for _, m := range w.Items[r[0]:min(r[1]+1, len(w.Items))] {
					want = append(want, m.ID)
				}
				slices.Sort(want)
				got := selected(Selection{Query: &q, Range: r[:], Group: group})
				if !slices.Equal(got, want) {
					t.Errorf("%q by %s, rows %v: %v, want %v", q, group, r, got, want)
				}
			}
		}
	}
	q := ""
	for _, sel := range []Selection{{Query: &q, Group: GroupKind}, {Query: &q, Range: []int{0, 1}, Group: "colour"}} {
		if _, _, err := sel.where(); !apperr.Is(err, apperr.Invalid) {
			t.Errorf("%+v: %v, want invalid", sel, err)
		}
	}
}

// TestAWeekThatBeganLastMonthIsOneGroup reads a list grouped by when its
// models were added on a Thursday whose Monday was in the month before: the
// week holds the days of this month too, and each group's rows, the list's
// window and a range over it agree on that.
func TestAWeekThatBeganLastMonthIsOneGroup(t *testing.T) {
	f, letters := queryLibrary(t)
	// Years ago, so by the server's own clock every model is "earlier".
	now := time.Date(2020, 10, 1, 12, 0, 0, 0, time.Local) // a Thursday; Monday was 28 September
	at := map[string]time.Time{
		"A": time.Date(2020, 9, 28, 9, 0, 0, 0, time.Local),
		"B": time.Date(2020, 10, 1, 9, 0, 0, 0, time.Local),
		"C": time.Date(2020, 10, 1, 10, 0, 0, 0, time.Local),
		"D": time.Date(2020, 9, 15, 9, 0, 0, 0, time.Local),
	}
	if err := f.db.Write(t.Context(), func(tx *sql.Tx) error {
		for id, letter := range letters {
			added := time.Date(2010, 1, 1, 0, 0, 0, 0, time.Local)
			if a, ok := at[letter]; ok {
				added = a
			}
			if _, err := tx.ExecContext(t.Context(), `UPDATE models SET added_ms = ? WHERE id = ?`, added.UnixMilli(), id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c, err := compile("sort:-added", now)
	if err != nil {
		t.Fatal(err)
	}
	g := addedGrouping(c.Sort, now)
	db := f.db.Read()
	groups, err := g.read(t.Context(), db, c)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(q string, args ...any) string {
		t.Helper()
		rows, err := db.QueryContext(t.Context(), q, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out strings.Builder
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out.WriteString(letters[id])
		}
		return out.String()
	}
	if len(groups) == 0 || groups[0].Key != "week" || groups[0].Count != 3 {
		t.Fatalf("groups %+v, want the week first with 3", groups)
	}
	var shown string
	for _, gr := range groups {
		cond, args := g.cond(gr)
		got := ids(`SELECT id FROM models WHERE (`+c.Where+`) AND `+cond+` ORDER BY `+c.Order, slices.Concat(c.Args, args)...)
		if len(got) != gr.Count {
			t.Errorf("group %q counts %d, its condition finds %q", gr.Key, gr.Count, got)
		}
		shown += got
	}
	if !strings.HasPrefix(shown, "CBAD") {
		t.Errorf("shown %q, want the week's C, B and A, then D", shown)
	}
	q, args := g.rowsSQL(c)
	if ranged := ids(q, append(args, 1000, 0)...); ranged != shown {
		t.Errorf("a range names %q, the list shows %q", ranged, shown)
	}
	// A range sent back with the read's clock names the rows it showed,
	// whatever the server's clock says now.
	// By name, so the rows a range names hang on the groups, not the times.
	query := "sort:name"
	where, wargs, err := Selection{Query: &query, Range: []int{0, 2}, Group: GroupAdded, At: now.UnixMilli()}.where()
	if err != nil {
		t.Fatal(err)
	}
	got := []byte(ids(`SELECT id FROM models WHERE `+where, wargs...))
	slices.Sort(got)
	if string(got) != "ABC" {
		t.Errorf("the week's three rows sent with the read's clock name %q, want A, B and C", got)
	}
	if _, _, err := (Selection{Query: &query, At: now.UnixMilli()}).where(); err == nil {
		t.Error("a time without a range was taken")
	}
}
