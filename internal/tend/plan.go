package tend

// Plans and applying them (docs/spec.md, § 7 "Plans"). A plan is the steps
// the picked fixes take, in order, each with every file it touches and the
// checks it relies on, the space it frees, and a confirm value summing all
// of it. Apply makes the plan again from the same picks and refuses one that
// changed; its job then checks each step again just before it runs, skips a
// step whose checks no longer hold, and carries on with the rest.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/queue"
)

const (
	maxPicks  = 10000            // items in one plan
	plansKept = 20               // plans Apply can take, the newest
	planLife  = 30 * time.Minute // and for how long
)

// Pick is an item and the fix chosen for it.
type Pick struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	Fix  string `json:"fix"`
	// Reason is the reason of the row the pick was made on, which the page
	// sends with every pick. Free up space, which can list a model under
	// several, plans the pick under that reason alone, and refuses it when
	// the model isn't listed under it now; "" stands for the reason the
	// list shows the model under (spec § 7, "Plans"). The other lists, whose
	// items have one reason each, don't read it.
	Reason string `json:"reason,omitempty"`
}

// Plan is what applying the picked fixes does (docs/api.md, "Routes and shapes").
type Plan struct {
	Steps   []Step    `json:"steps"`
	Refused []Refusal `json:"refused"` // picks that can't be a step now, and why
	Files   int       `json:"files"`   // files the steps touch
	Frees   int64     `json:"frees"`   // bytes; less than 0 takes them
	Text    string    `json:"text"`    // the plan as Copy as text gives it
	// Before is what every step that changes a file checks just before it
	// runs, said once rather than under each step; "" when none does.
	Before string `json:"before"`
	// Confirm is what Apply needs: the plan as it is now. One with another
	// is refused as stale.
	Confirm string `json:"confirm"`

	// waited drops what the plan's run has read of the disk for its steps
	// to share (a folder's names, a kept copy's hash): its run calls it
	// when it waited between two steps, so the next reads for itself.
	waited func()
}

// Step is one thing a plan does.
type Step struct {
	Op     string  `json:"op"` // delete, keep
	Kind   string  `json:"kind"`
	ID     int64   `json:"id"`
	Name   string  `json:"name"` // the item's
	Title  string  `json:"title"`
	Files  []File  `json:"files"`  // every file it touches
	Checks []Check `json:"checks"` // what it relies on, checked again just before it runs
	Frees  int64   `json:"frees"`
	// To is the copy a link step makes its file another name of: its folder
	// and name, as places name them.
	To string `json:"to,omitempty"`

	// sum is what the confirm value holds of the step beyond what is shown:
	// paths, times, hashes.
	sum string
	// removes is the model the step deletes, 0 for none; keeps are the
	// models it relies on staying (the copy a duplicate leaves, an fp32's
	// fp16 copy, the newer version), named by id.
	removes int64
	keeps   map[int64]string
	// run checks the step again and does it. It answers why it was skipped,
	// "" when it was done; an error stops the job.
	run func(ctx context.Context, t *jobs.Task) (string, error)
}

// File is a file a step touches, for showing only.
type File struct {
	Name  string `json:"name"`
	Place string `json:"place"` // its folder, as items name theirs
	Role  string `json:"role"`  // partial, record, model, …
	Size  int64  `json:"size"`
	Does  string `json:"does"` // what the step does to it: trash, link, separate, relink
}

// Check is one thing a step relies on.
type Check struct {
	Check string `json:"check"` // unchanged, unused, unowned, not-open, …
	Text  string `json:"text"`
}

// Refusal is a pick that can't be a step now.
type Refusal struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
	Name string `json:"name"` // the item's, "" when it isn't on its list any more
	Why  string `json:"why"`
}

var errStale = apperr.New(apperr.Stale, "The plan changed since it was made. Review it, then apply it again.")

// Plan makes the plan the picks take. A pick of no such list or fix is
// refused whole; an item that can't be a step now is listed with why.
func (t *Tend) Plan(ctx context.Context, picks []Pick) (Plan, error) {
	if len(picks) == 0 {
		return Plan{}, apperr.Invalidf("items", "Select at least one item.")
	}
	if len(picks) > maxPicks {
		return Plan{}, apperr.Invalidf("items", "A plan can include at most %d items.", maxPicks)
	}
	p, err := t.plan(ctx, picks)
	if err != nil {
		return Plan{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for c, m := range t.plans {
		if now.Sub(m.made) > planLife {
			delete(t.plans, c)
		}
	}
	t.plans[p.Confirm] = madePlan{picks: slices.Clone(picks), made: now}
	for len(t.plans) > plansKept {
		oldest := ""
		for c, m := range t.plans {
			if oldest == "" || m.made.Before(t.plans[oldest].made) {
				oldest = c
			}
		}
		delete(t.plans, oldest)
	}
	return p, nil
}

// plan makes a plan of picks as things are now.
func (t *Tend) plan(ctx context.Context, picks []Pick) (Plan, error) {
	pl, err := t.places(ctx)
	if err != nil {
		return Plan{}, err
	}
	var deletes []int64
	for _, pk := range picks {
		if pk.Kind == Space && pk.Fix == "delete" {
			deletes = append(deletes, pk.ID)
		}
	}
	if len(deletes) > 0 {
		if pl.deletes, err = t.opts.Library.DeletePreviews(ctx, deletes); err != nil {
			return Plan{}, err
		}
	}
	out := Plan{Steps: []Step{}, Refused: []Refusal{}, waited: func() {
		clear(pl.ran)
		clear(pl.hashed)
	}}
	seen := map[string]bool{}
	for _, pk := range picks {
		l, ok := t.lists[pk.Kind]
		if !ok {
			return Plan{}, apperr.Invalidf("items", "There is no list called %q.", pk.Kind)
		}
		k := fmt.Sprintf("%s\x00%d", pk.Kind, pk.ID)
		if seen[k] {
			continue // once: the first fix picked
		}
		seen[k] = true
		s, why, err := l.plan(ctx, pl, pk.ID, pk.Fix, pk.Reason)
		if err != nil {
			return Plan{}, err
		}
		if why != "" {
			out.Refused = append(out.Refused, Refusal{Kind: pk.Kind, ID: pk.ID, Name: s.Name, Why: why})
			continue
		}
		s.Kind, s.ID = pk.Kind, pk.ID
		if s.Files == nil {
			s.Files = []File{}
		}
		if s.Checks == nil {
			s.Checks = []Check{}
		}
		out.Steps = append(out.Steps, s)
	}
	// A step relying on a copy that another step deletes can't stand: it is
	// refused, and again until none is left (a refused step deletes nothing).
	for refused := true; refused; {
		refused = false
		removed := map[int64]bool{}
		for _, s := range out.Steps {
			if s.removes != 0 {
				removed[s.removes] = true
			}
		}
		kept := out.Steps[:0]
		for _, s := range out.Steps {
			why := ""
			for id, name := range s.keeps {
				if removed[id] && id != s.removes {
					why = fmt.Sprintf("the copy it relies on, %s, is also deleted in this plan", name)
					break
				}
			}
			if why != "" {
				out.Refused = append(out.Refused, Refusal{Kind: s.Kind, ID: s.ID, Name: s.Name, Why: why})
				refused = true
				continue
			}
			kept = append(kept, s)
		}
		out.Steps = kept
	}
	for _, s := range out.Steps {
		out.Files += len(s.Files)
		out.Frees += s.Frees
		if filesChecked[s.Op] {
			out.Before = beforeEach
		}
	}
	sum := sha256.New()
	fmt.Fprintf(sum, "%s\n", out.Before)
	for _, s := range out.Steps {
		fmt.Fprintf(sum, "%s\x00%s\x00%d\x00%s\n", s.Op, s.Kind, s.ID, s.sum)
		for _, f := range s.Files {
			fmt.Fprintf(sum, "%s\x00%s\x00%d\x00%s\n", f.Place, f.Name, f.Size, f.Does)
		}
		for _, c := range s.Checks {
			fmt.Fprintf(sum, "%s\x00%s\n", c.Check, c.Text)
		}
	}
	for _, r := range out.Refused {
		fmt.Fprintf(sum, "refused\x00%s\x00%d\x00%s\x00%s\n", r.Kind, r.ID, r.Name, r.Why)
	}
	out.Confirm = hex.EncodeToString(sum.Sum(nil)[:16])
	out.Text = planText(out)
	return out, nil
}

// beforeEach is what a step that changes a file checks just before it runs,
// whatever else it checks: said once, above the steps.
const beforeEach = "Before each step, the app checks the file is unchanged and that no other app has it open."

// filesChecked are the steps beforeEach is said for.
var filesChecked = map[string]bool{"delete": true, "link": true, "separate": true}

// planText is the plan as Copy as text gives it.
func planText(p Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan: %s", plural(len(p.Steps), "step"))
	if p.Files > 0 {
		fmt.Fprintf(&b, ", %s", plural(p.Files, "file"))
	}
	switch {
	case p.Frees > 0:
		fmt.Fprintf(&b, ", frees %s", queue.SizeText(p.Frees))
	case p.Frees < 0:
		fmt.Fprintf(&b, ", uses %s", queue.SizeText(-p.Frees))
	}
	b.WriteString("\n")
	if p.Before != "" {
		b.WriteString(p.Before + "\n")
	}
	for i, s := range p.Steps {
		fmt.Fprintf(&b, "\n%d. %s\n", i+1, s.Title)
		for _, f := range s.Files {
			// Plain text, read in any editor: the file and where it is, then
			// its role and size in parentheses, with no dots between.
			at := f.Name
			if f.Place != "" {
				at += " in " + f.Place
			}
			fmt.Fprintf(&b, "   %s %s (%s, %s)\n", fileVerb(f.Does), at, f.Role, queue.SizeText(f.Size))
		}
		for _, c := range s.Checks {
			fmt.Fprintf(&b, "   Checks: %s\n", c.Text)
		}
	}
	if len(p.Refused) > 0 {
		b.WriteString("\nNot in the plan:\n")
		for _, r := range p.Refused {
			name := r.Name
			if name == "" {
				name = fmt.Sprintf("%s %d", r.Kind, r.ID)
			}
			fmt.Fprintf(&b, "   %s: %s\n", name, r.Why)
		}
	}
	return b.String()
}

// fileVerb says what a step does to a file, for the plan's text.
func fileVerb(does string) string {
	switch does {
	case "trash":
		return "Moved to the Recycle Bin:"
	case "link":
		return "Replaced with a hard link:"
	case "separate":
		return "Given its own copy:"
	case "relink":
		return "Becomes the missing model:"
	case "identify":
		return "Hashed and looked up:"
	case "write":
		return "May be written:"
	}
	return does + ":"
}

// Apply applies the plan the person was shown, made again now from the same
// picks: a plan that changed since is refused as stale. Its steps run as a
// disk job for the person, each checked again just before it runs.
func (t *Tend) Apply(ctx context.Context, confirm string) (jobs.Job, error) {
	if t.opts.Jobs == nil {
		return jobs.Job{}, apperr.New(apperr.Conflict, "Plans can't be applied here.")
	}
	// Taken out at once, so a second Apply of the same plan (a double press)
	// is stale, not applied twice. Too old a plan is only dropped when
	// another is made, so its age is read here.
	t.mu.Lock()
	made, ok := t.plans[confirm]
	delete(t.plans, confirm)
	t.mu.Unlock()
	if !ok || confirm == "" || t.now().Sub(made.made) > planLife {
		return jobs.Job{}, errStale
	}
	p, err := t.plan(ctx, made.picks)
	if err != nil {
		return jobs.Job{}, err
	}
	if p.Confirm != confirm {
		return jobs.Job{}, errStale
	}
	title := "Applying a plan: " + plural(len(p.Steps), "step")
	return t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "apply", Lane: jobs.Disk, Title: title, ByPerson: true},
		func(ctx context.Context, task *jobs.Task) error {
			t.mu.Lock()
			t.applying++
			t.mu.Unlock()
			defer func() {
				t.mu.Lock()
				t.applying--
				t.mu.Unlock()
				t.poke() // a rule held back meanwhile
			}()
			return t.apply(ctx, task, p, "tend.applied", "")
		})
}

// apply runs a plan's steps in order and says in Activity (an entry of kind,
// its text after lead) what it did, even when it did nothing: the page waits
// for the entry.
func (t *Tend) apply(ctx context.Context, task *jobs.Task, p Plan, kind, lead string) error {
	var (
		done    int
		freed   int64
		skips   []skip
		stopped error
		touched = map[string]bool{}
	)
	turns := task.GaveWay()
	for i, s := range p.Steps {
		if err := task.GiveWay(ctx); err != nil {
			stopped = err
			break
		}
		// What the steps share of the disk holds for steps that follow each
		// other. A background job that gave way waited for the job it gave
		// way to, which may have changed any folder: the steps read again.
		if n := task.GaveWay(); n != turns && p.waited != nil {
			turns = n
			p.waited()
		}
		task.Progress(jobs.Progress{Done: int64(i), Total: int64(len(p.Steps)), Note: s.Title})
		why, err := s.run(ctx, task)
		touched[s.Kind] = true
		if err != nil {
			stopped = err
			break
		}
		if why != "" {
			t.log.Info("a step of a plan was skipped", "op", s.Op, "kind", s.Kind, "id", s.ID, "why", why)
			skips = append(skips, skip{s.Name, why})
			continue
		}
		done++
		freed += s.Frees
	}
	task.Progress(jobs.Progress{Done: int64(len(p.Steps)), Total: int64(len(p.Steps))})
	if touched[Space] {
		// At once, so the list read after the job's events is as it left it.
		if _, err := t.refreshSpace(context.WithoutCancel(ctx)); err != nil {
			t.log.Warn("couldn't work the Space list out", "err", err)
		}
	}
	for _, k := range t.kinds {
		if touched[k] {
			t.changed(k)
		}
	}
	text := lead + appliedText(done, len(p.Steps), freed, skips)
	if stopped != nil && ctx.Err() != nil {
		text = "Stopped. " + text
	}
	if _, err := t.opts.Jobs.AddActivity(context.Background(), kind, text, jobs.Ref{"job": task.ID()}); err != nil {
		t.log.Warn("couldn't add a plan to the activity list", "err", err)
	}
	return stopped
}

// skip is a step a plan's job passed over, and why.
type skip struct {
	name, why string
}

// appliedText says what applying a plan did.
func appliedText(done, of int, freed int64, skips []skip) string {
	var b strings.Builder
	switch {
	case done == 0:
		b.WriteString("None of the plan's steps were done.")
	case done == of:
		fmt.Fprintf(&b, "Applied the plan: %s", plural(done, "step"))
	default:
		fmt.Fprintf(&b, "Applied %s of the plan's %s", count(done), plural(of, "step"))
	}
	if done > 0 {
		switch {
		case freed > 0:
			fmt.Fprintf(&b, ", freeing %s", queue.SizeText(freed))
		case freed < 0:
			fmt.Fprintf(&b, ", using %s", queue.SizeText(-freed))
		}
		b.WriteString(".")
	}
	if n := len(skips); n > 0 {
		if n == 1 {
			b.WriteString(" 1 step was skipped: ")
		} else {
			fmt.Fprintf(&b, " %s steps were skipped: ", count(n))
		}
		for i, s := range skips[:min(n, 3)] {
			if i > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "%s (%s)", s.name, s.why)
		}
		if n > 3 {
			fmt.Fprintf(&b, "; and %s more", count(n-3))
		}
		b.WriteString(".")
	}
	return b.String()
}
