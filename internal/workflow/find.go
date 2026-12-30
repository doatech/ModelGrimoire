package workflow

import (
	"context"
	"path"
	"strings"
	"sync"
	"unicode"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Spec § 8, "Finding what is missing".

// MaxFind is how many missing models one Find online looks up.
const MaxFind = 20

// findAtOnce is how many it looks up at once, as links resolve.
const findAtOnce = 3

// maxFoundPages is how many pages one missing model offers: what Civitai's
// Search answers.
const maxFoundPages = 3

// Found is what looking a missing model up on the services found.
type Found struct {
	// State is found (a file to download), pages (pages with a model of
	// its name, to look at), none, or failed (a service didn't answer).
	State string `json:"state"`
	URL   string `json:"url,omitempty"`   // the file's own link, as the add box takes one
	Title string `json:"title,omitempty"` // the model and version it is of
	// Source is the service that has it: civitai or huggingface.
	Source string `json:"source,omitempty"`
	// By says how it was found: hash, the service has a file of its hash
	// (its bytes); name, a file of its name, which may be another.
	By      string        `json:"by,omitempty"`
	Pages   []source.Page `json:"pages,omitempty"`
	Message string        `json:"message,omitempty"` // why it couldn't be looked up
}

// What finding asks of Civitai, and of Hugging Face.
type (
	hashFinder interface {
		ByHash(ctx context.Context, hash string) (source.Known, error)
		Search(ctx context.Context, name string) ([]source.Page, error)
	}
	nameFinder interface {
		Find(ctx context.Context, name string) ([]source.Named, error)
	}
)

// Find reads what t needs, as Needs does, and looks each missing model of a
// node that is on (the first MaxFind) up on the services: by its hash on
// Civitai, else a file of its name on Hugging Face, else pages with a model
// of its name. Nothing found is queued: a file found becomes a link the
// person looks up in the add box.
func (s *Service) Find(ctx context.Context, t Texts) (Needed, error) {
	needed, err := s.Needs(ctx, t)
	if err != nil {
		return Needed{}, err
	}
	var civitai hashFinder
	var hf nameFinder
	if s.sources != nil {
		if c, err := s.sources.Named(source.Civitai); err == nil {
			civitai, _ = c.(hashFinder)
		}
		if h, err := s.sources.Named(source.HuggingFace); err == nil {
			hf, _ = h.(nameFinder)
		}
	}
	if civitai == nil && hf == nil {
		return Needed{}, apperr.New(apperr.Conflict, "Models can't be looked up here.")
	}
	var todo []int
	for i, n := range needed.Items {
		if n.State == "missing" && !n.Off && len(todo) < MaxFind {
			todo = append(todo, i)
		}
	}
	sem := make(chan struct{}, findAtOnce)
	var wg sync.WaitGroup
	for _, i := range todo {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			f := find(ctx, needed.Items[i].Entry, civitai, hf)
			needed.Items[i].Found = &f
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Needed{}, context.Cause(ctx)
	}
	return needed, nil
}

// find looks one missing model up. A service that doesn't answer fails it,
// with the service's sentence; the others are still looked up.
func find(ctx context.Context, e Entry, civitai hashFinder, hf nameFinder) Found {
	failed := func(err error) Found {
		return Found{State: "failed", Message: apperr.Said(apperr.From(err).Message)}
	}
	if civitai != nil {
		// A declared SHA256, A1111's start of a checkpoint's SHA256 (Civitai's
		// AutoV2), or its hash of a LoRA's tensors (AutoV3): Civitai keeps
		// each for the files it has.
		for _, h := range []string{e.Hash, e.ShortHash, e.Tensors} {
			if h == "" {
				continue
			}
			k, err := civitai.ByHash(ctx, h)
			switch {
			case err == nil:
				if link := source.IdentityLink(k.File.Identity); link != "" {
					return Found{State: "found", URL: link, Title: source.Label(k.Resolved.Title), Source: source.Civitai, By: "hash"}
				}
			case !apperr.Is(err, source.CodeGone):
				return failed(err)
			}
		}
	}
	name := Base(e.Name)
	file := name
	if !IsModelName(file) {
		// A1111 names a checkpoint without its extension.
		file += ".safetensors"
	}
	stem := strings.TrimSuffix(file, path.Ext(file))
	if hf != nil {
		named, err := hf.Find(ctx, file)
		if err != nil {
			return failed(err)
		}
		for _, n := range named {
			if link := source.IdentityLink(n.File.Identity); link != "" {
				return Found{State: "found", URL: link, Title: n.Page.Title, Source: source.HuggingFace, By: "name"}
			}
		}
	}
	if civitai != nil {
		pages, err := civitai.Search(ctx, stem)
		if err != nil {
			return failed(err)
		}
		if pages = ofName(pages, stem); len(pages) > 0 {
			return Found{State: "pages", Pages: pages[:min(maxFoundPages, len(pages))]}
		}
	}
	return Found{State: "none"}
}

// ofName keeps the pages whose model's name shares a word with the file's
// stem: Civitai's search matches loosely (a Gundam ZZ LoRA for
// zz_unknown_name), and a page of another model is no lead. A stem with no
// word of its own (sdxl_vae) is matched by its common and short words.
func ofName(pages []source.Page, stem string) []source.Page {
	all := false
	want := nameWords(stem, false)
	if len(want) == 0 {
		all = true
		want = nameWords(stem, true)
	}
	out := []source.Page{}
	for _, p := range pages {
		for w := range nameWords(strings.TrimSuffix(p.Title, " on Civitai"), all) {
			if want[w] {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// commonWords are in many models' names, so they tell none apart.
var commonWords = map[string]bool{"lora": true, "lycoris": true, "locon": true, "model": true, "style": true,
	"safetensors": true, "ckpt": true, "checkpoint": true, "embedding": true, "sdxl": true, "pony": true,
	"flux": true, "illustrious": true, "the": true, "and": true, "for": true, "version": true, "civitai": true,
	"fp16": true, "fp32": true, "bf16": true, "fp8": true, "pruned": true, "ema": true, "vae": true}

// nameWords are a name's words of three characters or more, lower case, cut
// where neither a letter nor a digit is and where a small letter meets a
// capital (realisticVision), less the common ones and bare numbers; with all,
// the common and short ones too.
func nameWords(s string, all bool) map[string]bool {
	out := map[string]bool{}
	var w []rune
	end := func() {
		word := strings.ToLower(string(w))
		w = w[:0]
		if word == "" || !all && (len([]rune(word)) < 3 || commonWords[word]) || strings.Trim(word, "0123456789") == "" {
			return
		}
		out[word] = true
	}
	prev := rune(0)
	for _, r := range s {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			end()
		case unicode.IsUpper(r) && unicode.IsLower(prev):
			end()
			w = append(w, r)
		default:
			w = append(w, r)
		}
		prev = r
	}
	end()
	return out
}
