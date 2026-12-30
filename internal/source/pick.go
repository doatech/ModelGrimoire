package source

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/layout"
)

// IsWeights says whether a file is a model's weights rather than its config:
// what a scan lists (docs/spec.md, § 6 "Folders and scanning").
func IsWeights(name string, size int64) bool { return layout.ModelFile(name, size) }

// shard is the part of a sharded set's name after its stem:
// model-00001-of-00004.safetensors.
var shard = regexp.MustCompile(`(?i)-\d{3,5}-of-\d{3,5}(\.[a-z0-9]+)$`)

// quantOf reads the GGUF quantisation a file's path names (Q4_K_M, IQ3_XS,
// Q8_0, BF16, …), or "".
var quantOf = regexp.MustCompile(`(?i)(?:^|[-_./])((?:I?Q[1-8](?:_[A-Z0-9]{1,2}){0,3})|BF16|F16|F32|FP16|FP32)(?:[-_./]|$)`)

// Quant is the quantisation a GGUF file's path names, upper-case, or "".
func Quant(p string) string {
	if !strings.EqualFold(path.Ext(p), ".gguf") {
		return ""
	}
	ms := quantOf.FindAllStringSubmatch(strings.TrimSuffix(p, path.Ext(p)), -1)
	if len(ms) == 0 {
		return ""
	}
	return strings.ToUpper(ms[len(ms)-1][1])
}

// quantOrder is what a GGUF repo starts with (docs/spec.md, § 3 "Resolving").
var quantOrder = []string{"Q4_K_M", "Q4_K_S", "Q5_K_M", "Q4_0"}

// Pick ticks what a repository's files start with: one quantisation of a
// GGUF repo (quant, when the link names one), everything in a repo that holds
// one model with its config files, nothing in a repo of several models. A
// file's path is its Dir and Name.
func Pick(files []File, quant string) error {
	for i := range files {
		files[i].Picked = false
	}
	var gguf []int
	for i, f := range files {
		if q := Quant(path.Join(f.Dir, f.Name)); q != "" && !strings.Contains(strings.ToLower(f.Name), "mmproj") {
			files[i].Variant = q
			gguf = append(gguf, i)
		}
	}
	if quant != "" || len(gguf) > 0 {
		return pickQuant(files, gguf, strings.ToUpper(quant))
	}
	models := map[string]bool{}
	for _, f := range files {
		if IsWeights(f.Name, f.Size) {
			models[path.Join(f.Dir, shard.ReplaceAllString(f.Name, "$1"))] = true
		}
	}
	if len(models) > 1 {
		return nil
	}
	for i, f := range files {
		files[i].Picked = !hidden(path.Join(f.Dir, f.Name))
	}
	return nil
}

// hidden is a path with a part that starts with a dot: git's own files.
func hidden(p string) bool {
	for s := range strings.SplitSeq(p, "/") {
		if strings.HasPrefix(s, ".") {
			return true
		}
	}
	return false
}

// pickQuant ticks the files of one quantisation: quant when given, else the
// first of quantOrder there is, else the middle size.
func pickQuant(files []File, gguf []int, quant string) error {
	sizes := map[string]int64{}
	for _, i := range gguf {
		sizes[files[i].Variant] += max(files[i].Size, 0)
	}
	have := slices.Collect(maps.Keys(sizes))
	slices.SortFunc(have, func(a, b string) int { return cmp.Or(cmp.Compare(sizes[a], sizes[b]), cmp.Compare(a, b)) })
	choice := ""
	switch {
	case quant != "" && slices.Contains(have, quant):
		choice = quant
	case quant != "" && len(have) == 0:
		return apperr.New(CodeNoQuant, "This repo has no GGUF files, so there's no "+quant+" to pick.")
	case quant != "":
		return apperr.New(CodeNoQuant, fmt.Sprintf("This repo has no %s. It has %s.", quant, strings.Join(have, ", ")))
	default:
		for _, q := range quantOrder {
			if slices.Contains(have, q) {
				choice = q
				break
			}
		}
		if choice == "" {
			choice = have[(len(have)-1)/2]
		}
	}
	for _, i := range gguf {
		files[i].Picked = files[i].Variant == choice
	}
	return nil
}
