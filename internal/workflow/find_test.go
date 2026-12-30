package workflow

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/source"
)

// fakeCivitai knows files by hash and pages by name; asked records what it
// was asked.
type fakeCivitai struct {
	files map[string]source.Known
	pages map[string][]source.Page
	err   error
	asked []string
}

func (f *fakeCivitai) ByHash(_ context.Context, hash string) (source.Known, error) {
	f.asked = append(f.asked, "hash "+hash)
	if f.err != nil {
		return source.Known{}, f.err
	}
	if k, ok := f.files[hash]; ok {
		return k, nil
	}
	return source.Known{}, apperr.New(source.CodeGone, "Civitai has no file with that hash.")
}

func (f *fakeCivitai) Search(_ context.Context, name string) ([]source.Page, error) {
	f.asked = append(f.asked, "search "+name)
	return f.pages[name], nil
}

type fakeHF struct {
	files map[string][]source.Named
	asked []string
}

func (f *fakeHF) Find(_ context.Context, name string) ([]source.Named, error) {
	f.asked = append(f.asked, name)
	return f.files[name], nil
}

func civitaiKnown(title string, version, file int64) source.Known {
	return source.Known{Resolved: source.Resolved{Title: title}, File: source.File{Identity: source.CivitaiIdentity(version, file)}}
}

func TestFindLooksAMissingModelUpByItsHashThenItsName(t *testing.T) {
	civ := &fakeCivitai{
		files: map[string]source.Known{
			"6ce0161689":   civitaiKnown("Juggernaut XL v9", 9, 90),
			"7c6bad76eb54": civitaiKnown("Neon Glow v1", 7, 70),
		},
		pages: map[string][]source.Page{
			"style": {{Title: "Style on Civitai", URL: "https://civitai.com/models/1"}},
			"neonCity_v2": {{Title: "Neon City (夜の街) on Civitai", URL: "https://civitai.com/models/2"},
				{Title: "Mobile Suit Gundam ZZ SDXL LoRA on Civitai", URL: "https://civitai.com/models/3"},
				{Title: "City Style LoRA on Civitai", URL: "https://civitai.com/models/4"}},
			"zz_unknown_name": {{Title: "Mobile Suit Gundam ZZ SDXL LoRA on Civitai", URL: "https://civitai.com/models/3"}},
			"sdxl_vae": {{Title: "SDXL VAE on Civitai", URL: "https://civitai.com/models/5"},
				{Title: "Neon City on Civitai", URL: "https://civitai.com/models/2"}},
		},
	}
	hf := &fakeHF{files: map[string][]source.Named{"flux1-dev.safetensors": {{
		File: source.File{Identity: source.RepoIdentity(source.HuggingFace, "model", "black-forest-labs/FLUX.1-dev", "main", "flux1-dev.safetensors")},
		Page: source.Page{Title: "black-forest-labs/FLUX.1-dev on Hugging Face"},
	}}}}
	for _, c := range []struct {
		name  string
		e     Entry
		want  Found
		asked []string
	}{
		{"A1111's short hash of a checkpoint", Entry{Name: "juggernautXL_v9", ShortHash: "6ce0161689"},
			Found{State: "found", URL: "https://civitai.com/api/download/models/9?fileId=90", Title: "Juggernaut XL v9", Source: source.Civitai, By: "hash"},
			[]string{"hash 6ce0161689"}},
		{"A1111's hash of a LoRA's tensors", Entry{Name: "SDXL/neon_glow", Tensors: "7c6bad76eb54"},
			Found{State: "found", URL: "https://civitai.com/api/download/models/7?fileId=70", Title: "Neon Glow v1", Source: source.Civitai, By: "hash"},
			[]string{"hash 7c6bad76eb54"}},
		{"a file of its name, unknown to Civitai by its hash", Entry{Name: `FLUX\flux1-dev.safetensors`, Hash: "aa"},
			Found{State: "found", URL: "https://huggingface.co/black-forest-labs/FLUX.1-dev/resolve/main/flux1-dev.safetensors", Title: "black-forest-labs/FLUX.1-dev on Hugging Face", Source: source.HuggingFace, By: "name"},
			[]string{"hash aa", "flux1-dev.safetensors"}},
		{"only pages, searched by its name without an extension", Entry{Name: "SD15/style.safetensors"},
			Found{State: "pages", Pages: []source.Page{{Title: "Style on Civitai", URL: "https://civitai.com/models/1"}}},
			[]string{"style.safetensors", "search style"}},
		{"only the pages of a model that shares a word of its name", Entry{Name: "neonCity_v2.safetensors"},
			Found{State: "pages", Pages: []source.Page{{Title: "Neon City (夜の街) on Civitai", URL: "https://civitai.com/models/2"},
				{Title: "City Style LoRA on Civitai", URL: "https://civitai.com/models/4"}}},
			[]string{"neonCity_v2.safetensors", "search neonCity_v2"}},
		{"none when no page shares a word of its name", Entry{Name: "zz_unknown_name.safetensors"},
			Found{State: "none"}, []string{"zz_unknown_name.safetensors", "search zz_unknown_name"}},
		{"a name of common words only, by those", Entry{Name: "vae/sdxl_vae.safetensors"},
			Found{State: "pages", Pages: []source.Page{{Title: "SDXL VAE on Civitai", URL: "https://civitai.com/models/5"}}},
			[]string{"sdxl_vae.safetensors", "search sdxl_vae"}},
		{"nothing, A1111's name given its extension", Entry{Name: "nothing_here"},
			Found{State: "none"}, []string{"nothing_here.safetensors", "search nothing_here"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			civ.asked, hf.asked = nil, nil
			got := find(t.Context(), c.e, civ, hf)
			if got.State != c.want.State || got.URL != c.want.URL || got.Title != c.want.Title || got.Source != c.want.Source || got.By != c.want.By || !slices.Equal(got.Pages, c.want.Pages) {
				t.Errorf("found %+v\nwant  %+v", got, c.want)
			}
			if asked := append(civ.asked, hf.asked...); !slices.Equal(sortedAsked(asked), sortedAsked(c.asked)) {
				t.Errorf("asked %q, want %q", asked, c.asked)
			}
		})
	}
}

func sortedAsked(a []string) []string { a = slices.Clone(a); slices.Sort(a); return a }

// A service that doesn't answer fails the model with its sentence, rather
// than say nothing has it.
func TestFindSaysWhenAServiceDidntAnswer(t *testing.T) {
	civ := &fakeCivitai{err: apperr.New(apperr.Unreachable, "Civitai can't be reached. Check your connection.")}
	got := find(t.Context(), Entry{Name: "a.safetensors", Hash: "aa"}, civ, &fakeHF{})
	if got.State != "failed" || got.Message != "Civitai can't be reached. Check your connection." {
		t.Errorf("found %+v", got)
	}
}

// Find looks up only the models missing from nodes that are on, and says
// there is nothing to ask without the services.
func TestFindLooksUpOnlyWhatIsMissing(t *testing.T) {
	l := newLib(t)
	dir := filepath.Join(l.dir, "models")
	model(t, dir, "loras/here.safetensors", 1)
	if _, err := l.AddRoot(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	l.scan(t)
	wf := `{"nodes":[
		{"id":1,"type":"LoraLoader","mode":0,"widgets_values":["here.safetensors",1,1]},
		{"id":2,"type":"LoraLoader","mode":0,"widgets_values":["gone.safetensors",1,1]},
		{"id":3,"type":"LoraLoader","mode":4,"widgets_values":["muted.safetensors",1,1]}]}`
	if _, err := New(l, nil, nil).Find(t.Context(), Texts{Workflow: wf}); !apperr.Is(err, apperr.Conflict) {
		t.Errorf("without services: %v", err)
	}
	civ := &fakeCivitai{}
	hf := &fakeHF{}
	got, err := New(l, nil, source.New(civService{fakeCivitai: civ}, hfService{fakeHF: hf})).Find(t.Context(), Texts{Workflow: wf})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range got.Items {
		if (n.Found != nil) != (Base(n.Name) == "gone.safetensors") {
			t.Errorf("%s (%s, off %v) found %+v", n.Name, n.State, n.Off, n.Found)
		}
	}
	if !slices.Equal(hf.asked, []string{"gone.safetensors"}) {
		t.Errorf("Hugging Face asked for %q", hf.asked)
	}
}

// civService and hfService are the fakes as the registry holds services:
// asked only to find.
type (
	civService struct {
		noService
		*fakeCivitai
	}
	hfService struct {
		noService
		*fakeHF
	}
	noService struct{}
)

func (civService) Name() string { return source.Civitai }
func (hfService) Name() string  { return source.HuggingFace }

var errNotAsked = errors.New("not asked")

func (noService) Resolve(context.Context, string) (source.Resolved, error) {
	return source.Resolved{}, errNotAsked
}
func (noService) Probe(context.Context, string) (source.File, error) {
	return source.File{}, errNotAsked
}
func (noService) Link(context.Context, string) (source.Link, error) {
	return source.Link{}, errNotAsked
}
