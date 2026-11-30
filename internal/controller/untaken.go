package controller

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/midagedev/pumasi/internal/config"
)

// Untaken: the jobs GitHub holds for a class's labels that no runner has
// taken and this controller was never given.
//
// A class with overflow takes only what fits, and GitHub says nothing to a
// scale set of the jobs beyond that number: no message, and its statistics
// count none (docs/verified.md). Where another runner serves the labels,
// those jobs run there. Where none does, or all of them are busy, they wait
// at GitHub, and a controller that counts only the jobs it holds says "1
// waiting" over a queue of thirty. So it asks GitHub's REST API which jobs
// are queued, and keeps those whose labels one of its overflow classes
// serves and that it does not hold itself.
//
// GitHub has no list of queued jobs: the runs that are queued or in
// progress are listed (two calls a repository), and each run's jobs asked
// for (one call a run). A run is asked again when GitHub says it changed,
// or after a while when it does not say; the asking as a whole slows down
// to stay within untakenPerHour calls, and stops while the credential has
// few calls left.

const (
	untakenEvery   = time.Minute      // the least time between two askings
	untakenPerHour = 600              // REST calls an hour the asking may spend
	untakenFloor   = 500              // not asked while the credential has fewer calls left
	untakenGrace   = 45 * time.Second // a job queued for less may still be on its way to a runner
	untakenRuns    = 100              // runs listed for a repository and a status
	untakenMoving  = 3 * time.Minute  // a run in progress that says no change is asked again after this
	untakenStill   = 15 * time.Minute // and a run nothing of which has started, after this
	untakenRepos   = 24 * time.Hour   // the repositories: those the ledger saw jobs of in this long
	untakenRetry   = 5 * time.Minute  // after GitHub did not answer
)

// untaken is what the last asking found.
type untaken struct {
	mu   sync.Mutex
	at   time.Time // when GitHub last answered in full
	jobs []JobWait
	note string // why there is no answer, or what the answer leaves out
	runs map[untakenRun]untakenSeen
}

type untakenRun struct {
	repo string
	id   int64
}

// untakenSeen is a run's jobs as last asked.
type untakenSeen struct {
	updated time.Time // the run's updated_at then
	asked   time.Time
	jobs    []ghJob
}

type ghRun struct {
	ID        int64     `json:"id"`
	Path      string    `json:"path"`
	UpdatedAt time.Time `json:"updated_at"`
}

// untakenLoop asks while the controller runs, when a class takes only what fits.
func (c *Controller) untakenLoop(ctx context.Context) {
	if !slices.ContainsFunc(c.classes, func(cl *class) bool { return cl.cfg.Overflow }) {
		return
	}
	for {
		calls, err := c.askUntaken(ctx)
		wait := max(untakenEvery, time.Duration(calls)*time.Hour/untakenPerHour)
		if err != nil {
			wait = max(wait, untakenRetry)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// askUntaken asks GitHub once and reports how many calls it made. When
// GitHub does not answer, the last answer stays, with a note.
func (c *Controller) askUntaken(ctx context.Context) (calls int, err error) {
	now := c.now()
	u := &c.untaken
	fail := func(note string, err error) (int, error) {
		u.mu.Lock()
		u.note = note
		u.mu.Unlock()
		return calls, err
	}
	if left := c.ghLeft.Load(); left > 0 && left-1 < untakenFloor && now.Unix() < c.ghReset.Load() {
		return fail(fmt.Sprintf("not asked: the credential has %d GitHub API calls left until %s", left-1, time.Unix(c.ghReset.Load(), 0).Format("15:04")), nil)
	}
	repos, err := c.untakenRepos(now)
	if err != nil {
		return fail("the ledger could not be read: "+err.Error(), err)
	}
	open, err := c.ledger.OpenDemand()
	if err != nil {
		return fail("the ledger could not be read: "+err.Error(), err)
	}
	type held struct {
		repo string
		run  int64
		job  string
	}
	here := map[held]bool{}
	for _, d := range open {
		here[held{d.Repo, d.RunID, d.Job}] = true
	}

	var jobs []JobWait
	var more []string
	seen := map[untakenRun]untakenSeen{}
	for _, repo := range repos {
		for _, status := range []string{"queued", "in_progress"} {
			var page struct {
				Total int     `json:"total_count"`
				Runs  []ghRun `json:"workflow_runs"`
			}
			cctx, cancel := context.WithTimeout(ctx, linesTimeout)
			err := c.githubGet(cctx, fmt.Sprintf("/repos/%s/actions/runs?status=%s&per_page=%d", repo, status, untakenRuns), &page)
			cancel()
			calls++
			if err != nil {
				return fail(fmt.Sprintf("GitHub did not list the runs of %s: %v", repo, err), err)
			}
			if page.Total > len(page.Runs) {
				more = append(more, fmt.Sprintf("%d more %s runs of %s were not looked at", page.Total-len(page.Runs), strings.ReplaceAll(status, "_", " "), repo))
			}
			for _, run := range page.Runs {
				k := untakenRun{repo, run.ID}
				u.mu.Lock()
				s, ok := u.runs[k]
				u.mu.Unlock()
				again := untakenStill
				if status == "in_progress" {
					again = untakenMoving
				}
				if !ok || !s.updated.Equal(run.UpdatedAt) || now.Sub(s.asked) >= again {
					var jp struct {
						Jobs []ghJob `json:"jobs"`
					}
					cctx, cancel := context.WithTimeout(ctx, linesTimeout)
					err := c.githubGet(cctx, fmt.Sprintf("/repos/%s/actions/runs/%d/jobs?filter=latest&per_page=100", repo, run.ID), &jp)
					cancel()
					calls++
					if err != nil {
						return fail(fmt.Sprintf("GitHub did not list the jobs of run %d of %s: %v", run.ID, repo, err), err)
					}
					s = untakenSeen{updated: run.UpdatedAt, asked: now, jobs: jp.Jobs}
					u.mu.Lock()
					if u.runs == nil {
						u.runs = map[untakenRun]untakenSeen{}
					}
					u.runs[k] = s // kept even if a later call fails: this run is not asked twice for it
					u.mu.Unlock()
				}
				seen[k] = s
				for _, j := range s.jobs {
					if j.Status != "queued" || now.Sub(j.CreatedAt) < untakenGrace || here[held{repo, run.ID, j.Name}] {
						continue
					}
					classes := c.overflowFor(j.Labels)
					if len(classes) == 0 {
						continue
					}
					jobs = append(jobs, JobWait{Class: classes[0], Classes: classes, Labels: j.Labels, Repo: repo, Workflow: path.Base(run.Path),
						Job: j.Name, RunID: run.ID, GithubJobID: j.ID, WaitedSeconds: int64(now.Sub(j.CreatedAt).Seconds())})
				}
			}
		}
	}
	sort.SliceStable(jobs, func(i, k int) bool { return jobs[i].WaitedSeconds > jobs[k].WaitedSeconds })
	u.mu.Lock()
	u.at, u.jobs, u.note, u.runs = now, jobs, strings.Join(more, "; "), seen
	u.mu.Unlock()
	c.untakenIncidents(jobs)
	return calls, nil
}

// untakenRepos are the repositories asked about: the one the controller is
// registered to, or under an organization those the ledger saw jobs of lately.
func (c *Controller) untakenRepos(now time.Time) ([]string, error) {
	if u, err := url.Parse(c.cfg.URL); err == nil {
		if parts := strings.Split(strings.Trim(u.Path, "/"), "/"); len(parts) == 2 && parts[0] != "enterprises" {
			return []string{parts[0] + "/" + parts[1]}, nil
		}
	}
	rows, err := c.ledger.RunJobs(now.Add(-untakenRepos))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rows {
		if r.Repo != "" && !slices.Contains(out, r.Repo) {
			out = append(out, r.Repo)
		}
	}
	sort.Strings(out)
	return out, nil
}

// overflowFor are the classes that take only what fits and whose scale set
// a job of these runs-on labels may come to, in the config's order.
func (c *Controller) overflowFor(labels []string) []string {
	var out []string
	for _, cl := range c.classes {
		if cl.cfg.Overflow && servesLabels(cl.cfg, labels) {
			out = append(out, cl.cfg.Name)
		}
	}
	return out
}

// servesLabels: all of a job's runs-on labels are among the class's.
func servesLabels(cl config.Class, labels []string) bool {
	if len(labels) == 0 {
		return false
	}
	own := cl.RunsOn()
	for _, l := range labels {
		if !slices.ContainsFunc(own, func(o string) bool { return strings.EqualFold(o, l) }) {
			return false
		}
	}
	return true
}

// untakenIncidents opens a problem for a class whose untaken jobs have
// waited past waitAlert, and closes it when none has.
func (c *Controller) untakenIncidents(jobs []JobWait) {
	type late struct {
		n      int
		oldest int64
		with   []string
	}
	by := map[string]*late{}
	for _, j := range jobs {
		l := by[j.Class]
		if l == nil {
			l = &late{with: j.Classes}
			by[j.Class] = l
		}
		l.n++
		l.oldest = max(l.oldest, j.WaitedSeconds)
	}
	for _, cl := range c.classes {
		key := "untaken/" + cl.cfg.Name
		l := by[cl.cfg.Name]
		if l == nil || c.cfg.WaitAlert <= 0 || time.Duration(l.oldest)*time.Second < c.cfg.WaitAlert {
			c.book.resolve(key)
			continue
		}
		takes := "class " + l.with[0] + " takes"
		if len(l.with) > 1 {
			takes = "classes " + strings.Join(l.with, ", ") + " take"
		}
		c.book.open(key, "job-untaken", cl.cfg.Name, fmt.Sprintf(
			"%d jobs wait at GitHub for the labels of %s, the oldest for %s: no runner has taken them, and %s only what fits here",
			l.n, cl.cfg.Name, (time.Duration(l.oldest)*time.Second).Round(time.Second), takes))
	}
}

// untakenNow is the last answer, for the status.
func (c *Controller) untakenNow() (jobs []JobWait, at time.Time, note string) {
	u := &c.untaken
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.jobs), u.at, u.note
}
