package workflow

import (
	"cmp"
	"context"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/comfy"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/source"
)

// Spec § 8, "Matching to the library" and "What this needs".

// Library is what matching asks of the library.
type Library interface {
	Roots(ctx context.Context) ([]library.Root, error)
	ModelsNamed(ctx context.Context, lk library.Lookup) ([]library.Named, error)
}

// Comfy says what ComfyUI reads on this PC.
type Comfy interface {
	Reading(ctx context.Context) comfy.Reading
}

// Service matches what workflows name to the library.
type Service struct {
	lib     Library
	comfy   Comfy
	sources *source.Registry
}

// New returns a service matching through lib, asking c which library folders
// ComfyUI reads (nil: none), and looking missing models up through sources
// (nil: none).
func New(lib Library, c Comfy, sources *source.Registry) *Service {
	return &Service{lib: lib, comfy: c, sources: sources}
}

// Place is a model here that a workflow names.
type Place struct {
	ID    int64  `json:"id"`
	Root  string `json:"root"`  // its library folder's id
	Path  string `json:"path"`  // where it is inside it, with forward slashes
	Reads bool   `json:"reads"` // ComfyUI reads its library folder
	// Was is the path it had that the workflow names, when it was found by
	// a name it had before a move, rename or relink here.
	Was string `json:"was,omitempty"`
}

// Need is a model a workflow names, and whether it is here.
type Need struct {
	Entry
	State string  `json:"state"` // here, link (missing, with a link) or missing
	Here  []Place `json:"here"`  // the main library folder's first
	Host  string  `json:"host,omitempty"`
	Found *Found  `json:"found,omitempty"` // what Find found for one missing
	step  int     // the matching step that found it, 1 to 5; 0 for none
}

// Needed is what a workflow needs: its models, those of nodes that are off
// last.
type Needed struct {
	From  string `json:"from"`  // workflow, prompt or parameters
	Fixed bool   `json:"fixed"` // a fixed copy can be made of it (not of parameters)
	Items []Need `json:"items"`
}

// Needs reads what t needs and finds each model in the library.
func (s *Service) Needs(ctx context.Context, t Texts) (Needed, error) {
	r, err := Needs(t)
	if err != nil {
		return Needed{}, err
	}
	items, err := s.Match(ctx, r.Entries)
	if err != nil {
		return Needed{}, err
	}
	slices.SortStableFunc(items, func(a, b Need) int {
		switch {
		case a.Off == b.Off:
			return 0
		case a.Off:
			return 1
		}
		return -1
	})
	return Needed{From: r.From, Fixed: r.From != "parameters", Items: items}, nil
}

// Match finds each entry in the library by the spec's steps, the first that
// finds a model winning: a hash; the path inside its kind folder; a name a
// model had; the file's name in its kind's folders; the file's name anywhere
// when its kind is unknown.
func (s *Service) Match(ctx context.Context, entries []Entry) ([]Need, error) {
	roots, err := s.lib.Roots(ctx)
	if err != nil {
		return nil, err
	}
	var lk library.Lookup
	for _, e := range entries {
		base := Base(e.Name)
		if IsModelName(base) {
			lk.Files = append(lk.Files, base)
		} else {
			lk.Stems = append(lk.Stems, base)
		}
		if e.Hash != "" {
			lk.Hashes = append(lk.Hashes, e.Hash)
		}
		if e.ShortHash != "" {
			lk.Shorts = append(lk.Shorts, e.ShortHash)
		}
	}
	found, err := s.lib.ModelsNamed(ctx, lk)
	if err != nil {
		return nil, err
	}
	var rd comfy.Reading
	if s.comfy != nil {
		rd = s.comfy.Reading(ctx)
	}
	order := map[string]int{}
	reads := map[string]bool{}
	for i, r := range roots {
		order[r.ID] = i
		if r.Main {
			order[r.ID] = -1
		}
		reads[r.ID] = rd.Reads(r.Path)
	}

	ix := newIndex(found)
	out := make([]Need, len(entries))
	for i, e := range entries {
		// Every name in the output folders is matched at once, in the disk
		// lane: a stop doesn't wait for them all.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := Need{Entry: e, Here: []Place{}}
		hits, step := match(e, ix)
		n.step = step
		for _, h := range hits {
			p := Place{ID: h.ID, Root: h.Root, Path: h.Rel, Reads: reads[h.Root]}
			if step == 3 {
				p.Was = h.WasRel
			}
			n.Here = append(n.Here, p)
		}
		slices.SortStableFunc(n.Here, func(a, b Place) int {
			return cmp.Or(cmp.Compare(order[a.Root], order[b.Root]), strings.Compare(a.Path, b.Path))
		})
		switch {
		case len(n.Here) > 0:
			n.State = "here"
		case e.URL != "":
			n.State = "link"
			if u, err := url.Parse(e.URL); err == nil {
				n.Host = u.Hostname()
			}
		default:
			n.State = "missing"
		}
		out[i] = n
	}
	return out, nil
}

// index is the models found, by what each step compares them by, so an
// entry tests only the models it may match, not all of them (review finding
// 2: every name the output folders hold is matched at once). Each list is in
// the order the models were found.
type index struct {
	found []library.Named
	// files and stems are the models by their file's name, and that without
	// its extension, as Key folds them; wasFiles and wasStems by a name they
	// had.
	files, stems, wasFiles, wasStems map[string][]int
	hashes, shorts                   map[string][]int // by SHA256, and its first 10 hex
}

// shortHash is how long A1111's short hash is: the start of a SHA256.
const shortHash = 10

func newIndex(found []library.Named) *index {
	ix := &index{found: found, files: map[string][]int{}, stems: map[string][]int{}, wasFiles: map[string][]int{},
		wasStems: map[string][]int{}, hashes: map[string][]int{}, shorts: map[string][]int{}}
	for i, n := range found {
		if n.WasRoot != "" {
			ix.wasFiles[fileKey(n.WasRel)] = append(ix.wasFiles[fileKey(n.WasRel)], i)
			ix.wasStems[stemKey(n.WasRel)] = append(ix.wasStems[stemKey(n.WasRel)], i)
			continue
		}
		ix.files[fileKey(n.Rel)] = append(ix.files[fileKey(n.Rel)], i)
		ix.stems[stemKey(n.Rel)] = append(ix.stems[stemKey(n.Rel)], i)
		if n.SHA256 != "" {
			ix.hashes[n.SHA256] = append(ix.hashes[n.SHA256], i)
			if len(n.SHA256) >= shortHash {
				ix.shorts[n.SHA256[:shortHash]] = append(ix.shorts[n.SHA256[:shortHash]], i)
			}
		}
	}
	return ix
}

// fileKey is a path's file name as Key folds it; stemKey is that without its
// extension, as a step compares it with a name A1111 gives by its stem.
func fileKey(rel string) string { return Key(Base(path.Base(rel))) }

func stemKey(rel string) string {
	b := path.Base(rel)
	return Key(Base(strings.TrimSuffix(b, path.Ext(b))))
}

// match runs the steps for e over the models found, and answers what the
// first step that finds any found, and which step. Two names are the same
// only when their file names are, so each step looks only at the models of
// e's file name, or of its hash.
func match(e Entry, ix *index) ([]library.Named, int) {
	stem := !IsModelName(Base(e.Name))
	same := func(a, b string) bool {
		if stem {
			a = strings.TrimSuffix(a, path.Ext(a))
		}
		return Key(a) == Key(b)
	}
	inKind := func(rel string) bool {
		k, ok := folderKind(rel)
		if e.Kind == "" {
			return ok
		}
		return ok && fits(e.Kind, k)
	}
	name := Key(Base(e.Name))
	now, was := ix.files[name], ix.wasFiles[name]
	if stem {
		now, was = ix.stems[name], ix.wasStems[name]
	}
	var hashed []int
	if e.Hash != "" {
		hashed = append(hashed, ix.hashes[e.Hash]...)
	}
	if e.ShortHash != "" {
		if len(e.ShortHash) == shortHash {
			hashed = append(hashed, ix.shorts[e.ShortHash]...)
		} else {
			for i := range ix.found { // never from the readers, which take 10 hex only
				hashed = append(hashed, i)
			}
		}
	}
	slices.Sort(hashed)
	hashed = slices.Compact(hashed)
	steps := []struct {
		of []int
		ok func(n library.Named) bool
	}{
		// 1. A hash: a declared SHA256, or A1111's short one as its start.
		{hashed, func(n library.Named) bool {
			return n.WasRoot == "" && n.SHA256 != "" &&
				((e.Hash != "" && n.SHA256 == e.Hash) || (e.ShortHash != "" && strings.HasPrefix(n.SHA256, e.ShortHash)))
		}},
		// 2. The path inside its kind's folder.
		{now, func(n library.Named) bool { return n.WasRoot == "" && inKind(n.Rel) && same(inner(n.Rel), e.Name) }},
		// 3. A path it had. A name with no folder (A1111's) is a file
		// name, as it is at step 4.
		{was, func(n library.Named) bool {
			if n.WasRoot == "" || !inKind(n.WasRel) {
				return false
			}
			if !strings.ContainsAny(e.Name, `/\`) {
				return same(path.Base(n.WasRel), e.Name)
			}
			return same(inner(n.WasRel), e.Name)
		}},
		// 4. The file's name in its kind's folders.
		{now, func(n library.Named) bool {
			return n.WasRoot == "" && e.Kind != "" && inKind(n.Rel) && same(path.Base(n.Rel), Base(e.Name))
		}},
		// 5. The file's name anywhere, its kind unknown.
		{now, func(n library.Named) bool {
			return n.WasRoot == "" && e.Kind == "" && same(path.Base(n.Rel), Base(e.Name))
		}},
	}
	for i, st := range steps {
		var hits []library.Named
		seen := map[int64]bool{}
		for _, j := range st.of {
			if n := ix.found[j]; !seen[n.ID] && st.ok(n) {
				seen[n.ID] = true
				hits = append(hits, n)
			}
		}
		if len(hits) > 0 {
			return hits, i + 1
		}
	}
	return nil, 0
}

// folderKind is the kind of the folder a path inside a library folder starts
// with, when it is a kind folder of either layout or an alias.
func folderKind(rel string) (layout.Kind, bool) {
	first, _, ok := strings.Cut(rel, "/")
	if !ok {
		return "", false
	}
	return layout.KindOfFolder(first)
}

// inner is a path inside its kind folder, as ComfyUI lists it.
func inner(rel string) string {
	if _, ok := folderKind(rel); ok {
		_, rest, _ := strings.Cut(rel, "/")
		return rest
	}
	return rel
}

// fits reports whether a model of kind k may be in a folder of kind folder:
// Forge's Stable-diffusion, a checkpoint folder, holds diffusion models too.
func fits(k, folder layout.Kind) bool {
	return k == folder || (k == layout.DiffusionModel && folder == layout.Checkpoint)
}
