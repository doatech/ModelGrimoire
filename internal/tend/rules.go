package tend

// The automatic rules (docs/spec.md, § 7 "Automatic rules"): each a setting,
// each a background job that says in Activity what it did, even nothing. The
// daily update check asks as Check every model now does; the others make a
// plan of their list's safe items only (exact duplicates on one drive to
// hard-link, once a scan's duplicates are proven, from the Space list worked
// out then; leftovers older than the days set, after a whole scan) and apply
// it as Apply does, each step checked again as it runs. Their jobs give way
// to the person's, and none starts while one of the person's plans is being
// applied.

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/settings"
)

// The rules.
const (
	RuleUpdates   = "updates"
	RuleLinks     = "links"
	RuleLeftovers = "leftovers"
)

// updatesEvery is how often the update check runs.
const updatesEvery = 24 * time.Hour

// Rule is when an automatic rule last ran, and what a rule that changes
// files would change now.
type Rule struct {
	Rule string     `json:"rule"`
	Ran  *time.Time `json:"ran"` // null when it never ran
	// Would is, for the links and leftovers rules, how many files the rule
	// would change if it ran now: the safe items its plan would take, the
	// leftovers by the days set, or by the 30 switching it on sets. A
	// switch says so before it is turned on (docs/spec.md, § 7).
	Would *int `json:"would,omitempty"`
}

// leftoverDaysOn is the days the leftovers rule takes when it is switched
// on without a number of its own.
const leftoverDaysOn = 30

// Rules says when each rule last ran, and what the links and leftovers rules
// would change now.
func (t *Tend) Rules(ctx context.Context) ([]Rule, error) {
	out := []Rule{{Rule: RuleUpdates}, {Rule: RuleLinks}, {Rule: RuleLeftovers}}
	links, err := t.safe(ctx, Space, ReasonDuplicate, "link", func(Item) bool { return true })
	if err != nil {
		return nil, err
	}
	days := leftoverDaysOn
	if t.opts.Settings != nil && t.opts.Settings().Background.LeftoverDays > 0 {
		days = t.opts.Settings().Background.LeftoverDays
	}
	before := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	old, err := t.safe(ctx, Leftovers, "", "delete", func(it Item) bool { return it.Time != nil && it.Time.Before(before) })
	if err != nil {
		return nil, err
	}
	out[1].Would, out[2].Would = new(len(links)), new(len(old))
	for i := range out {
		var ms int64
		err := t.db.Read().QueryRowContext(ctx, `SELECT ran_ms FROM tend_rules WHERE rule = ?`, out[i].Rule).Scan(&ms)
		switch {
		case err == nil:
			at := time.UnixMilli(ms).UTC()
			out[i].Ran = &at
		case err != sql.ErrNoRows:
			return nil, err
		}
	}
	return out, nil
}

// ran keeps that a rule ran now.
func (t *Tend) ran(ctx context.Context, rule string) {
	err := t.db.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO tend_rules (rule, ran_ms) VALUES (?, ?)
			ON CONFLICT (rule) DO UPDATE SET ran_ms = excluded.ran_ms`, rule, time.Now().UnixMilli())
		return err
	})
	if err != nil {
		t.log.Warn("couldn't keep when a rule ran", "rule", rule, "err", err)
		return
	}
	t.hub.Publish("tend.rules", map[string]string{"rule": rule})
}

// poke asks Run to see to the rules soon.
func (t *Tend) poke() {
	select {
	case t.poked <- struct{}{}:
	default:
	}
}

// rules starts what the rules ask for now, as the settings say: Run's.
func (t *Tend) rules(ctx context.Context) {
	if t.opts.Jobs == nil || t.opts.Settings == nil {
		return
	}
	s := t.opts.Settings().Background
	t.mu.Lock()
	if t.applying > 0 {
		t.mu.Unlock()
		return // when the person's plan is done
	}
	links := t.linksDue && !t.hashing(ctx)
	leftovers := t.leftoversDue
	t.linksDue = t.linksDue && !links
	t.leftoversDue = false
	t.mu.Unlock()

	if s.CheckModelUpdates && t.opts.Sources != nil && t.due(ctx, RuleUpdates) && !t.live(ctx, t.updatesJob) {
		// Kept as run now, so one the person stops waits a day, and again
		// when it runs, which may be later: its lane may be busy.
		t.ran(ctx, RuleUpdates)
		j, err := t.CheckUpdates(ctx, library.Selection{Query: new(string)}, false)
		if err != nil {
			t.log.Warn("couldn't start the daily update check", "err", err)
		}
		t.updatesJob = j.ID
	}
	if links && s.HardLinkDupes {
		t.ruleJob(ctx, RuleLinks, "Hard-linking exact duplicates", func(bg settings.Background) (string, bool, func(context.Context) ([]Pick, error)) {
			return "Hard-linking exact duplicates after a scan. ", bg.HardLinkDupes, func(ctx context.Context) ([]Pick, error) {
				// Worked out again first: Run's last pass may have read
				// the models before the hashes were written, and found
				// the hash job ended when it came here (issue #255).
				changed, err := t.refreshSpace(ctx)
				if err != nil {
					return nil, err
				}
				if changed {
					t.changed(Space)
				}
				return t.safe(ctx, Space, ReasonDuplicate, "link", func(Item) bool { return true })
			}
		})
	}
	if leftovers && s.LeftoverDays > 0 {
		t.ruleJob(ctx, RuleLeftovers, "Removing old leftovers", func(bg settings.Background) (string, bool, func(context.Context) ([]Pick, error)) {
			before := time.Now().Add(-time.Duration(bg.LeftoverDays) * 24 * time.Hour)
			lead := "Removing old leftovers. " // switched off: no days to say
			if bg.LeftoverDays > 0 {
				lead = "Removing leftovers older than " + plural(bg.LeftoverDays, "day") + ". "
			}
			return lead, bg.LeftoverDays > 0, func(ctx context.Context) ([]Pick, error) {
				return t.safe(ctx, Leftovers, "", "delete", func(it Item) bool { return it.Time != nil && it.Time.Before(before) })
			}
		})
	}
}

// due says whether the update check last ran a day ago or more, or never.
func (t *Tend) due(ctx context.Context, rule string) bool {
	var ms int64
	err := t.db.Read().QueryRowContext(ctx, `SELECT ran_ms FROM tend_rules WHERE rule = ?`, rule).Scan(&ms)
	return err == sql.ErrNoRows || err == nil && time.Since(time.UnixMilli(ms)) >= updatesEvery
}

// hashing says whether the duplicates' hash job waits or runs: the links
// rule waits for what it proves.
func (t *Tend) hashing(ctx context.Context) bool {
	t.hash.mu.Lock()
	id, busy := t.hash.job, t.hash.busy
	t.hash.mu.Unlock()
	return busy && t.live(ctx, id)
}

// live says whether a job waits or runs: by its state, as one stopped
// before it ran never ran its end.
func (t *Tend) live(ctx context.Context, id int64) bool {
	if id == 0 {
		return false
	}
	j, err := t.opts.Jobs.Get(ctx, id)
	return err == nil && (j.State == jobs.Queued || j.State == jobs.Running)
}

// safe picks, for fix, the items of a list (of a reason, or all) Select the
// safe ones would pick and keep takes, as they are when the rule's job runs.
func (t *Tend) safe(ctx context.Context, kind, reason, fix string, keep func(Item) bool) ([]Pick, error) {
	var out []Pick
	for offset := 0; len(out) < maxPicks; offset += MaxWindow {
		w, err := t.List(ctx, kind, reason, offset, MaxWindow)
		if err != nil {
			return nil, err
		}
		for _, it := range w.Items {
			if it.Safe && len(it.Fixes) > 0 && it.Fixes[0] == fix && keep(it) && len(out) < maxPicks {
				out = append(out, Pick{Kind: kind, ID: it.ID, Fix: fix, Reason: it.Reason})
			}
		}
		if offset+MaxWindow >= w.Total {
			return out, nil
		}
	}
	return out, nil
}

// ruleJob queues a rule's background disk job. When it runs it reads the
// settings again (a rule switched off since it was queued does nothing),
// makes its plan from picks as the list is then, applies it as Apply does,
// and says in Activity what it did after its lead, whatever it did.
func (t *Tend) ruleJob(ctx context.Context, rule, title string, now func(settings.Background) (lead string, on bool, picks func(context.Context) ([]Pick, error))) {
	_, err := t.opts.Jobs.Add(ctx, jobs.Spec{Kind: "rule", Lane: jobs.Disk, Title: title},
		func(ctx context.Context, task *jobs.Task) error {
			lead, on, picks := now(t.opts.Settings().Background)
			say := func(text string) {
				if _, err := t.opts.Jobs.AddActivity(context.Background(), "tend.rule", lead+text, jobs.Ref{"job": task.ID()}); err != nil {
					t.log.Warn("couldn't add a rule to the activity list", "err", err)
				}
			}
			if !on {
				say("The rule was switched off before it ran, so nothing was done.")
				return nil
			}
			t.ran(context.WithoutCancel(ctx), rule)
			pk, err := picks(ctx)
			var p Plan
			if err == nil && len(pk) > 0 {
				p, err = t.plan(ctx, pk)
			}
			switch {
			case err != nil:
				say("The rule couldn't run: " + strings.TrimSuffix(apperr.Said(apperr.From(err).Message), ".") + ".")
				return err
			case len(pk) == 0:
				say("There was nothing to do.")
				return nil
			}
			return t.apply(ctx, task, p, "tend.rule", lead)
		})
	if err != nil {
		t.log.Warn("couldn't start a rule", "rule", rule, "err", err)
	}
}
