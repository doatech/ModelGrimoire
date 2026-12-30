package layout

import (
	"cmp"
	"slices"
	"strings"
)

// FolderFor is the main folder's folder for a kind: an immediate subfolder
// that holds it (subfolders lists them, as they are on disk), the profile's
// own name first, then either profile's however it is spelled, then an
// alias, then Forge's checkpoint folder for a diffusion model; else the
// profile's name, made when a file lands (docs/spec.md, § 6 "Layouts").
func FolderFor(p Profile, k Kind, subfolders []string) string {
	want := folders[p][k]
	// Forge's own folder for a diffusion model is the one it shares with
	// checkpoints, taken only when none of the kind's own is there.
	sharesWant := k == DiffusionModel && squash(want) == squash(folders[Forge][Checkpoint])
	var named, alias, shared string
	for _, s := range subfolders {
		got, byName := kindByName(s)
		switch {
		case !sharesWant && strings.EqualFold(s, want):
			return s
		case byName && got == k && named == "":
			named = s
		case !byName && aliases[squash(s)] == k && alias == "":
			alias = s
		case k == DiffusionModel && squash(s) == squash(folders[Forge][Checkpoint]) && shared == "":
			shared = s
		}
	}
	return cmp.Or(named, alias, shared, want)
}

// Reason is why a folder is offered for a file (docs/spec.md, § 3
// "Placement"), in the spec's order.
type Reason string

const (
	ReasonRemembered Reason = "remembered" // the folder the person sends this kind and base to from now on
	ReasonBefore     Reason = "before"     // where this model was before
	ReasonVersion    Reason = "version"    // where another version of it lives
	ReasonHolds      Reason = "holds"      // a folder holding the same kind and base
	ReasonLayout     Reason = "layout"     // the layout's folder for the kind, with its base subfolder
	ReasonNameWord   Reason = "name_word"  // a folder whose name is a word of the file name
	ReasonBase       Reason = "base"       // an existing base subfolder
	ReasonLast       Reason = "last"       // where the last download of this kind and base went
	ReasonKind       Reason = "kind"       // the kind folder itself
	ReasonHoldsKind  Reason = "holds_kind" // another folder holding this kind
)

// weights rank the reasons in the spec's order; a folder's score is the sum
// of its reasons', so one offered for several reasons rises. A
// remembered folder is offered first, whatever else is.
var weights = map[Reason]int{ReasonRemembered: 1000, ReasonBefore: 90, ReasonVersion: 80, ReasonHolds: 60, ReasonLayout: 50,
	ReasonNameWord: 40, ReasonBase: 30, ReasonLast: 20, ReasonKind: 10, ReasonHoldsKind: 5}

// Candidate is a folder offered for a file, by its library folder's id and
// its path there, why, and a bonus within its reasons' place: a folder
// holding more of the same kind and base ranks above one holding fewer.
type Candidate struct {
	Root, Path string
	Reasons    []Reason
	Bonus      int
}

// Choice is a ranked folder: where it is, its score and its top two reasons.
type Choice struct {
	Root    string   `json:"root"`
	Path    string   `json:"path"`
	Score   int      `json:"score"`
	Reasons []Reason `json:"reasons"`
}

// Rank merges candidates naming one folder (ignoring case, as Windows does),
// scores each by its reasons and sorts them, best first; a tie keeps the
// order they came in.
func Rank(cands []Candidate) []Choice {
	var out []Choice
	at := map[string]int{}
	for _, c := range cands {
		key := c.Root + "\x00" + strings.ToLower(c.Path)
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, Choice{Root: c.Root, Path: c.Path})
		}
		out[i].Score += c.Bonus
		for _, r := range c.Reasons {
			if !slices.Contains(out[i].Reasons, r) {
				out[i].Reasons = append(out[i].Reasons, r)
				out[i].Score += weights[r]
			}
		}
	}
	for i := range out {
		slices.SortStableFunc(out[i].Reasons, func(a, b Reason) int { return cmp.Compare(weights[b], weights[a]) })
		out[i].Reasons = out[i].Reasons[:min(2, len(out[i].Reasons))]
	}
	slices.SortStableFunc(out, func(a, b Choice) int { return cmp.Compare(b.Score, a.Score) })
	return out
}

// Words splits a file name's stem into its words, lower-cased: the words a
// folder's name may match ("moonlit_lake-v3.safetensors": moonlit, lake, v3).
func Words(name string) []string {
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		name = name[:i]
	}
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 0x7f)
	})
}
