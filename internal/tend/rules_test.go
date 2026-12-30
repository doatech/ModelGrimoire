package tend

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
)

// withRules sets the rules' settings: the update check, the links rule and
// the leftovers' days.
func (f *fixture) withRules(updates, links bool, days int) {
	s := settings.Defaults()
	s.Background.CheckModelUpdates, s.Background.HardLinkDupes, s.Background.LeftoverDays = updates, links, days
	f.t.opts.Settings = func() settings.Settings { return s }
}

// ruled runs the rules as Run would after a scan, and answers the jobs they
// started, each with its Activity entry, once ended.
func (f *fixture) ruled(t *testing.T) map[string]string {
	t.Helper()
	f.t.mu.Lock()
	f.t.linksDue, f.t.leftoversDue = true, true
	f.t.mu.Unlock()
	f.t.rules(t.Context())
	added, ended, said := map[int64]string{}, map[int64]bool{}, map[int64]string{}
	// rules adds its jobs before it returns, so their job.added are waiting
	// here already: the window is for what a job may add after.
	quiet := time.After(100 * time.Millisecond)
	for deadline := time.After(time.Minute); ; {
		select {
		case e := <-f.sub.C():
			var j jobs.Job
			var a jobs.Entry
			switch {
			case e.Type == "job.added" && json.Unmarshal(e.Data, &j) == nil && (j.Kind == "rule" || j.Kind == "update-check"):
				if j.ByPerson {
					t.Fatalf("a rule's job is the person's: %+v", j)
				}
				added[j.ID] = j.Title
			case e.Type == "job.done" && json.Unmarshal(e.Data, &j) == nil:
				if j.State != jobs.Done && added[j.ID] != "" {
					t.Fatalf("%s ended %s: %+v", j.Title, j.State, j.Error)
				}
				ended[j.ID] = true
			case e.Type == "activity.added" && json.Unmarshal(e.Data, &a) == nil:
				said[a.Ref["job"]] = a.Text
			}
			continue
		case <-quiet:
			quiet = nil
		case <-deadline:
			t.Fatalf("the rules' jobs %v didn't end", added)
		}
		all := true
		for id := range added {
			all = all && ended[id]
		}
		if quiet == nil && all {
			break
		}
		quiet = time.After(50 * time.Millisecond)
	}
	out := map[string]string{}
	for id, title := range added {
		out[title] = said[id]
	}
	return out
}

// Each rule, switched on, runs at its time, applies only its safe items, and
// says in Activity what it did, even nothing; switched off, none runs, nor
// while the person's plan is being applied (issue #84's Done when).
func TestTheRulesRunAtTheirTimeOnTheirSafeItems(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the trash, on Linux
	f := newFixture(t)
	f.withServices(t)
	f.root(t, "models")
	f.root(t, "other")
	same := weights("F16", 9, 64<<10)
	keeper := f.file(t, "models/x/d.safetensors", same)
	copyOf := f.file(t, "models/y/d.safetensors", same)           // on the drive of the copy kept: safe to link
	f.file(t, "other/z/d.safetensors", weights("F16", 9, 64<<10)) // another library folder, the same drive here
	old := f.file(t, "models/x/old.safetensors.part", "left over")
	aged(t, old, 40*24*time.Hour)
	recent := f.file(t, "models/x/recent.safetensors.part", "left over")
	aged(t, recent, 10*24*time.Hour)
	f.civitai(t, "models/x/d.safetensors", 5000, 555, 9555, "v3.0", "SDXL")
	f.scan(t)
	f.waitKind(t, "hash")
	f.refresh(t)

	f.withRules(false, false, 0)
	// Switched off, the links rule would link both copies on the kept
	// file's drive, and the leftovers rule, at the 30 days switching it on
	// sets, the old leftover alone; the update check says nothing.
	if rules, err := f.t.Rules(t.Context()); err != nil || rules[0].Would != nil || rules[1].Would == nil || *rules[1].Would != 2 || rules[2].Would == nil || *rules[2].Would != 1 {
		t.Fatalf("what the rules would do now: %+v %v", rules, err)
	}
	f.withRules(false, false, 5)
	if rules, err := f.t.Rules(t.Context()); err != nil || *rules[2].Would != 2 {
		t.Fatalf("the leftovers rule at 5 days would clear both: %+v %v", rules, err)
	}
	f.withRules(false, false, 0)
	if got := f.ruled(t); len(got) != 0 {
		t.Fatalf("rules switched off ran: %v", got)
	}
	f.withRules(true, true, 30)
	f.t.mu.Lock()
	f.t.applying = 1
	f.t.mu.Unlock()
	if got := f.ruled(t); len(got) != 0 {
		t.Fatalf("rules ran while the person's plan was applied: %v", got)
	}
	f.t.mu.Lock()
	f.t.applying = 0
	f.t.mu.Unlock()

	got := f.ruled(t)
	if text := got["Removing old leftovers"]; text != "Removing leftovers older than 30 days. Applied the plan: 1 step, freeing 9 B." {
		t.Fatalf("the leftovers rule: %q (all %v)", text, got)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("the old leftover stays")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatal("a leftover newer than the days set went")
	}
	if text := got["Hard-linking exact duplicates"]; !strings.HasPrefix(text, "Hard-linking exact duplicates after a scan. Applied the plan: 2 steps") {
		t.Fatalf("the links rule: %q", text)
	}
	if !sameFile(t, keeper, copyOf) {
		t.Fatal("the duplicate isn't a hard link")
	}
	if text := got["Checking d.safetensors for updates"]; !strings.HasPrefix(text, "Daily update check: checked") {
		t.Fatalf("the update check: %q", text)
	}
	rules, err := f.t.Rules(t.Context())
	if err != nil || len(rules) != 3 || rules[0].Rule != RuleUpdates || rules[0].Ran == nil || rules[2].Ran == nil {
		t.Fatalf("rules %+v %v", rules, err)
	}
	if *rules[1].Would != 0 || *rules[2].Would != 0 {
		t.Fatalf("the rules ran and would still do something: links %d, leftovers %d", *rules[1].Would, *rules[2].Would)
	}

	// Again at once: the update check isn't due for a day, and with nothing
	// left to do the others say so.
	got = f.ruled(t)
	if _, ok := got["Checking d.safetensors for updates"]; ok || got["Removing old leftovers"] != "Removing leftovers older than 30 days. There was nothing to do." ||
		got["Hard-linking exact duplicates"] != "Hard-linking exact duplicates after a scan. There was nothing to do." {
		t.Fatalf("again: %v", got)
	}
	f.exec(t, `UPDATE tend_rules SET ran_ms = ? WHERE rule = 'updates'`, time.Now().Add(-25*time.Hour).UnixMilli())
	if _, ok := f.ruled(t)["Checking d.safetensors for updates"]; !ok {
		t.Fatal("the update check didn't run a day later")
	}
}

// Run sees to the rules after a scan, the links rule once the scan's
// duplicates are proven.
func TestRunAppliesTheRulesAfterAScan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		same := weights("F16", 7, 64<<10)
		keeper := f.file(t, "models/x/d.safetensors", same)
		copyOf := f.file(t, "models/y/d.safetensors", same)
		f.withRules(false, true, 0)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go f.t.Run(ctx)
		f.scan(t)
		j := f.waitKind(t, "rule")
		if j.State != jobs.Done || !sameFile(t, keeper, copyOf) {
			t.Fatalf("the rule %+v; linked %v", j, sameFile(t, keeper, copyOf))
		}
	})
}

// The links rule works the Space list out before it picks from it. Run's
// last pass may have read the models before the hashes that prove the
// duplicates were written, and found the hash job ended by the time it saw
// to the rules: the rule then said "Nothing to do" and wasn't run again
// (issue #255). Here the list was never worked out since the hashes.
func TestTheLinksRuleWorksItsListOutFirst(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	same := weights("F16", 7, 64<<10)
	keeper := f.file(t, "models/x/d.safetensors", same)
	copyOf := f.file(t, "models/y/d.safetensors", same)
	f.scan(t)
	f.waitKind(t, "hash")
	f.withRules(false, true, 0)
	got := f.ruled(t)
	if text := got["Hard-linking exact duplicates"]; !strings.HasPrefix(text, "Hard-linking exact duplicates after a scan. Applied the plan: 1 step") {
		t.Fatalf("the links rule: %q", text)
	}
	if !sameFile(t, keeper, copyOf) {
		t.Fatal("the duplicate isn't a hard link")
	}
}

// A rule's picks name the reason of the row each was taken from, as the
// page's do: its plan is made under that reason and no other.
func TestARulesPicksNameTheirReason(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	same := weights("F16", 7, 64<<10)
	f.file(t, "models/x/d.safetensors", same)
	f.file(t, "models/y/d.safetensors", same)
	aged(t, f.file(t, "models/x/b.safetensors.part", "partial"), 48*time.Hour)
	f.scan(t)
	f.waitKind(t, "hash")
	f.refresh(t)
	all := func(Item) bool { return true }
	for _, tc := range []struct{ kind, reason, fix, want string }{
		{Space, ReasonDuplicate, "link", ReasonDuplicate},
		{Leftovers, "", "delete", library.LeftPartial},
	} {
		pk, err := f.t.safe(t.Context(), tc.kind, tc.reason, tc.fix, all)
		if err != nil || len(pk) != 1 || pk[0].Kind != tc.kind || pk[0].Fix != tc.fix || pk[0].Reason != tc.want {
			t.Fatalf("%s: picks %+v %v, want one of reason %q", tc.kind, pk, err, tc.want)
		}
	}
}

// A rule switched off after its job was queued does nothing when the job
// runs, and says so (the backend review's finding: it deleted anyway).
func TestARuleSwitchedOffBeforeItRunsDoesNothing(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the trash, on Linux
	f := newFixture(t)
	f.root(t, "models")
	old := f.file(t, "models/x/old.safetensors.part", "left over")
	aged(t, old, 40*24*time.Hour)
	f.scan(t)
	var mu sync.Mutex
	s := settings.Defaults()
	s.Background.LeftoverDays = 30
	f.t.opts.Settings = func() settings.Settings {
		mu.Lock()
		defer mu.Unlock()
		return s
	}
	// The person's job holds the disk lane while the rule waits behind it.
	hold := make(chan struct{})
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "move", Lane: jobs.Disk, Title: "The person's", ByPerson: true},
		func(ctx context.Context, _ *jobs.Task) error { <-hold; return nil }); err != nil {
		t.Fatal(err)
	}
	f.t.mu.Lock()
	f.t.leftoversDue = true
	f.t.mu.Unlock()
	f.t.rules(t.Context())
	mu.Lock()
	s.Background.LeftoverDays = 0
	mu.Unlock()
	close(hold)
	if j := f.waitKind(t, "rule"); j.State != jobs.Done {
		t.Fatalf("the rule's job %+v", j)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("a rule switched off removed a leftover")
	}
	entries, err := f.jobs.Activity(t.Context(), 0, 10)
	if err != nil || len(entries) == 0 || entries[0].Text != "Removing old leftovers. The rule was switched off before it ran, so nothing was done." {
		t.Fatalf("activity %+v %v", entries, err)
	}
}

// A scan that ends while the duplicates' hash job waits has its duplicates
// hashed too, and the links rule waits for them: the job's models were fixed
// when it was queued, so the second scan's stayed unproven and the rule
// linked the first's alone (issue #260).
func TestAScanEndingWhileTheHashJobIsLiveHasItsDuplicatesHashed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFixture(t)
		f.root(t, "models")
		same := weights("F16", 7, 64<<10)
		a := f.file(t, "models/x/d.safetensors", same)
		b := f.file(t, "models/y/d.safetensors", same)
		f.withRules(false, true, 0)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		go f.t.Run(ctx)

		// The person's job waits behind the first scan, so the hash job the
		// scan queues waits behind it in turn.
		first := f.hold(t)
		scan, err := f.lib.Scan(t.Context(), true)
		if err != nil {
			t.Fatal(err)
		}
		held := func() chan struct{} {
			c := make(chan struct{})
			if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "hold", Lane: jobs.Disk, Title: "Holding the lane", ByPerson: true},
				func(context.Context, *jobs.Task) error { <-c; return nil }); err != nil {
				t.Fatal(err)
			}
			return c
		}
		second := held()
		first()
		if done, _ := f.waitJob(t, scan); done.State != jobs.Done {
			t.Fatalf("the first scan ended %s", done.State)
		}

		// The second scan goes ahead of the hash job, and finds two more;
		// another of the person's jobs keeps the hash job waiting as it ends.
		other := weights("F16", 8, 64<<10)
		c := f.file(t, "models/x/e.safetensors", other)
		d := f.file(t, "models/y/e.safetensors", other)
		if scan, err = f.lib.Scan(t.Context(), true); err != nil {
			t.Fatal(err)
		}
		third := held()
		close(second)
		if done, _ := f.waitJob(t, scan); done.State != jobs.Done {
			t.Fatalf("the second scan ended %s", done.State)
		}
		if !f.t.hashing(t.Context()) {
			t.Fatal("the hash job isn't live as the second scan ends: the test proves nothing")
		}
		close(third)

		j := f.waitKind(t, "rule")
		left, err := space{f.t}.unproven(t.Context())
		if err != nil || len(left) != 0 || f.t.hashing(t.Context()) {
			t.Fatalf("left unproven %d %v, hashing %v", len(left), err, f.t.hashing(t.Context()))
		}
		if j.State != jobs.Done || !sameFile(t, a, b) || !sameFile(t, c, d) {
			t.Fatalf("the rule %+v; linked %v and %v", j, sameFile(t, a, b), sameFile(t, c, d))
		}
	})
}

// The hash job reads what is left unproven until nothing is, and tries a
// file once: one that changed since its scan stays unproven, and the job
// ends all the same.
func TestTheHashJobEndsOverAFileItCantProve(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	same := weights("F16", 7, 64<<10)
	f.file(t, "models/x/d.safetensors", same)
	changed := f.file(t, "models/y/d.safetensors", same)
	release := f.hold(t)
	scan, err := f.lib.Scan(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	second := make(chan struct{})
	if _, err := f.jobs.Add(t.Context(), jobs.Spec{Kind: "hold", Lane: jobs.Disk, Title: "Holding the lane", ByPerson: true},
		func(context.Context, *jobs.Task) error { <-second; return nil }); err != nil {
		t.Fatal(err)
	}
	release()
	f.waitJob(t, scan)
	aged(t, changed, time.Hour) // not the file the scan read: no hash is kept for it
	close(second)
	if j := f.waitKind(t, "hash"); j.State != jobs.Done {
		t.Fatalf("the hash job %+v", j)
	}
	left, err := space{f.t}.unproven(t.Context())
	if err != nil || len(left) != 1 || f.t.hashing(t.Context()) {
		t.Fatalf("left unproven %d %v, hashing %v", len(left), err, f.t.hashing(t.Context()))
	}
}
