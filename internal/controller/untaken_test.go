package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/config"
	"github.com/midagedev/pumasi/internal/ghauth"
	"github.com/midagedev/pumasi/internal/ledger"
)

// untakenGitHub is GitHub's REST API for the asking: the runs of o/r by
// status and each run's jobs, counting the calls.
type untakenGitHub struct {
	mu    sync.Mutex
	runs  map[string][]ghRun // status -> runs
	total map[string]int     // status -> total_count when more than listed
	jobs  map[int64][]ghJob
	hits  map[string]int
	left  string // X-RateLimit-Remaining
	reset int64
	fail  bool
}

func (g *untakenGitHub) serve(t *testing.T, c *Controller) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.hits[q.URL.Path]++
		if g.left != "" {
			w.Header().Set("X-RateLimit-Remaining", g.left)
			w.Header().Set("X-RateLimit-Reset", fmt.Sprint(g.reset))
		}
		switch {
		case g.fail:
			http.Error(w, "no", http.StatusBadGateway)
		case q.URL.Path == "/repos/o/r/actions/runs":
			st := q.URL.Query().Get("status")
			_ = json.NewEncoder(w).Encode(map[string]any{"total_count": max(g.total[st], len(g.runs[st])), "workflow_runs": g.runs[st]})
		case strings.HasSuffix(q.URL.Path, "/jobs"):
			var id int64
			fmt.Sscanf(strings.TrimPrefix(q.URL.Path, "/repos/o/r/actions/runs/"), "%d/jobs", &id)
			_ = json.NewEncoder(w).Encode(map[string]any{"jobs": g.jobs[id]})
		default:
			http.NotFound(w, q)
		}
	}))
	t.Cleanup(srv.Close)
	old := githubAPI
	githubAPI = srv.URL
	t.Cleanup(func() { githubAPI = old })
	c.auth = ghauth.Auth{Token: "tok"}
}

func (g *untakenGitHub) calls() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, h := range g.hits {
		n += h
	}
	return n
}

// Thirty jobs wait at GitHub for the labels of two classes that take only
// what fits, and the controller holds one job: it says so, and what it says
// is not what it holds.
func TestUntakenJobsAreCounted(t *testing.T) {
	c, now, _ := testBook(t)
	c.cfg.URL, c.cfg.WaitAlert = "https://github.com/o/r", 10*time.Minute
	c.classes = []*class{
		{cfg: config.Class{Name: "mac-diag", Overflow: true, Labels: []string{"self-hosted", "macOS", "ARM64", "diag"}}},
		{cfg: config.Class{Name: "diag", Overflow: true, After: "mac-diag", Labels: []string{"self-hosted", "Linux", "X64", "diag"}}},
		{cfg: config.Class{Name: "deploy", Labels: []string{"self-hosted", "deploy"}}}, // takes every job: none of its labels' is untaken
	}
	g := &untakenGitHub{runs: map[string][]ghRun{}, total: map[string]int{}, jobs: map[int64][]ghJob{}, hits: map[string]int{}}
	g.serve(t, c)
	at := func(ago time.Duration) time.Time { return now.Add(-ago) }
	want := []string{"self-hosted", "diag"}
	// Run 1: nothing of it has started; its one job waits for diag's labels.
	g.runs["queued"] = []ghRun{{ID: 1, Path: ".github/workflows/pr.yml", UpdatedAt: at(2 * time.Hour)}}
	g.jobs[1] = []ghJob{{ID: 11, RunID: 1, Name: "review", Status: "queued", Labels: want, CreatedAt: at(2 * time.Hour)}}
	// Run 2 is going: one job runs, one waits that the controller holds, one
	// waits that it does not, one for labels nobody here serves, one for the
	// class that takes all, and one queued a moment ago.
	g.runs["in_progress"] = []ghRun{{ID: 2, Path: ".github/workflows/ci.yml", UpdatedAt: at(time.Minute)}}
	g.jobs[2] = []ghJob{
		{ID: 21, RunID: 2, Name: "build", Status: "in_progress", Labels: want, CreatedAt: at(20 * time.Minute)},
		{ID: 22, RunID: 2, Name: "held here", Status: "queued", Labels: want, CreatedAt: at(15 * time.Minute)},
		{ID: 23, RunID: 2, Name: "lint", Status: "queued", Labels: []string{"Self-Hosted", "DIAG"}, CreatedAt: at(12 * time.Minute)},
		{ID: 24, RunID: 2, Name: "hosted", Status: "queued", Labels: []string{"ubuntu-latest"}, CreatedAt: at(12 * time.Minute)},
		{ID: 25, RunID: 2, Name: "ship", Status: "queued", Labels: []string{"self-hosted", "deploy"}, CreatedAt: at(12 * time.Minute)},
		{ID: 26, RunID: 2, Name: "just came", Status: "queued", Labels: want, CreatedAt: at(10 * time.Second)},
		{ID: 27, RunID: 2, Name: "linux only", Status: "queued", Labels: []string{"self-hosted", "Linux", "diag"}, CreatedAt: at(11 * time.Minute)},
	}
	if err := c.ledger.UpsertDemand(ledger.Job{ID: "j22", Class: "diag", Repo: "o/r", Name: "held here", RunID: 2}, *now); err != nil {
		t.Fatal(err)
	}

	calls, err := c.askUntaken(context.Background())
	if err != nil || calls != 4 {
		t.Fatalf("asked with %d calls, err %v; want 4 (two lists, two runs)", calls, err)
	}
	jobs, askedAt, note := c.untakenNow()
	if len(jobs) != 3 || note != "" || !askedAt.Equal(*now) {
		t.Fatalf("untaken %+v, note %q, at %v", jobs, note, askedAt)
	}
	if j := jobs[0]; j.Job != "review" || j.Class != "mac-diag" || strings.Join(j.Classes, ",") != "mac-diag,diag" || j.WaitedSeconds != 7200 || j.Workflow != "pr.yml" || j.GithubJobID != 11 || j.RunID != 1 {
		t.Fatalf("the oldest: %+v", j)
	}
	if jobs[1].Job != "lint" || jobs[2].Job != "linux only" || strings.Join(jobs[2].Classes, ",") != "diag" {
		t.Fatalf("the others: %+v", jobs[1:])
	}

	// Past waitAlert it is a problem of the class the jobs would come to first.
	open, _ := c.ledger.OpenIncidents()
	var kinds []string
	for _, in := range open {
		kinds = append(kinds, in.Key+": "+in.Detail)
	}
	if len(open) != 2 || !strings.Contains(strings.Join(kinds, "\n"), "untaken/mac-diag: 2 jobs wait at GitHub for the labels of mac-diag, the oldest for 2h0m0s: no runner has taken them, and classes mac-diag, diag take only what fits here") ||
		!strings.Contains(strings.Join(kinds, "\n"), "untaken/diag: 1 jobs wait at GitHub") {
		t.Fatalf("open problems:\n%s", strings.Join(kinds, "\n"))
	}

	// The state says them apart from the jobs that wait here, each wait
	// brought to now, less a job the controller has been given since.
	if err := c.ledger.UpsertDemand(ledger.Job{ID: "j23", Class: "diag", Repo: "o/r", Name: "lint", RunID: 2}, *now); err != nil {
		t.Fatal(err)
	}
	live := Status{}
	live.Untaken, live.UntakenAt, live.UntakenNote = c.untakenNow()
	st, err := CollectState(c.cfg, c.ledger, live, true, now.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.WaitingJobs) != 2 || len(st.Untaken) != 2 || st.Untaken[0].WaitedSeconds != 7230 || st.Untaken[1].Job != "linux only" {
		t.Fatalf("state: waiting %+v, untaken %+v", st.WaitingJobs, st.Untaken)
	}

	// A minute on, nothing has changed: the run that has not started is not
	// asked for again, the one in progress says no change either.
	*now = now.Add(time.Minute)
	if calls, _ := c.askUntaken(context.Background()); calls != 2 {
		t.Fatalf("an unchanged queue cost %d calls, want the two lists", calls)
	}
	// The run in progress changed: it alone is asked for.
	g.mu.Lock()
	g.runs["in_progress"][0].UpdatedAt = *now
	g.jobs[2] = nil
	g.mu.Unlock()
	*now = now.Add(time.Minute)
	if calls, _ := c.askUntaken(context.Background()); calls != 3 {
		t.Fatalf("one changed run cost %d calls, want 3", calls)
	}
	if jobs, _, _ := c.untakenNow(); len(jobs) != 1 || jobs[0].Job != "review" {
		t.Fatalf("after the run moved on: %+v", jobs)
	}
	// And one that says no change is asked again after a while all the same.
	*now = now.Add(untakenMoving)
	if calls, _ := c.askUntaken(context.Background()); calls != 3 {
		t.Fatalf("after %s: %d calls, want 3", untakenMoving, calls)
	}

	// The queue empties: the problems close.
	g.mu.Lock()
	g.runs["queued"] = nil
	g.mu.Unlock()
	*now = now.Add(time.Minute)
	if _, err := c.askUntaken(context.Background()); err != nil {
		t.Fatal(err)
	}
	if open, _ := c.ledger.OpenIncidents(); len(open) != 0 {
		t.Fatalf("problems left open: %+v", open)
	}
	if jobs, _, _ := c.untakenNow(); len(jobs) != 0 {
		t.Fatalf("untaken %+v", jobs)
	}
}

// GitHub not answering, more runs than one page, and a credential nearly
// out of calls are each said, and none of them loses the last answer.
func TestUntakenSaysWhatItCouldNotSee(t *testing.T) {
	c, now, _ := testBook(t)
	c.cfg.URL = "https://github.com/o/r"
	c.classes = []*class{{cfg: config.Class{Name: "diag", Overflow: true, Labels: []string{"self-hosted", "diag"}}}}
	g := &untakenGitHub{runs: map[string][]ghRun{}, total: map[string]int{"queued": 140}, jobs: map[int64][]ghJob{}, hits: map[string]int{}}
	g.serve(t, c)
	g.runs["queued"] = []ghRun{{ID: 1, UpdatedAt: *now}}
	g.jobs[1] = []ghJob{{ID: 11, RunID: 1, Name: "review", Status: "queued", Labels: []string{"self-hosted", "diag"}, CreatedAt: now.Add(-time.Hour)}}
	if _, err := c.askUntaken(context.Background()); err != nil {
		t.Fatal(err)
	}
	jobs, at, note := c.untakenNow()
	if len(jobs) != 1 || note != "139 more queued runs of o/r were not looked at" {
		t.Fatalf("untaken %+v, note %q", jobs, note)
	}

	g.mu.Lock()
	g.fail = true
	g.mu.Unlock()
	*now = now.Add(time.Minute)
	if _, err := c.askUntaken(context.Background()); err == nil {
		t.Fatal("GitHub answered 502 and no error came")
	}
	if jobs, at2, note := c.untakenNow(); len(jobs) != 1 || !at2.Equal(at) || !strings.HasPrefix(note, "GitHub did not list the runs of o/r") {
		t.Fatalf("after a failed asking: %+v at %v, note %q", jobs, at2, note)
	}

	g.mu.Lock()
	g.fail, g.left, g.reset = false, "120", now.Add(20*time.Minute).Unix()
	g.mu.Unlock()
	if _, err := c.askUntaken(context.Background()); err != nil { // this answer says 120 are left
		t.Fatal(err)
	}
	before := g.calls()
	*now = now.Add(time.Minute)
	if calls, err := c.askUntaken(context.Background()); err != nil || calls != 0 || g.calls() != before {
		t.Fatalf("asked with 120 calls left: %d calls, err %v", calls, err)
	}
	if jobs, _, note := c.untakenNow(); len(jobs) != 1 || !strings.HasPrefix(note, "not asked: the credential has 120 GitHub API calls left until ") {
		t.Fatalf("with few calls left: %+v, note %q", jobs, note)
	}
	*now = now.Add(20 * time.Minute) // the count has started over
	if calls, _ := c.askUntaken(context.Background()); calls == 0 {
		t.Fatal("not asked after the count started over")
	}
}

func TestUntakenReposUnderAnOrganization(t *testing.T) {
	c, now, _ := testBook(t)
	c.cfg.URL = "https://github.com/o"
	for i, repo := range []string{"o/b", "o/a", "o/b"} {
		if err := c.ledger.UpsertDemand(ledger.Job{ID: fmt.Sprint("j", i), Class: "c", Repo: repo, Name: fmt.Sprint("job", i), RunID: int64(i + 1)}, *now); err != nil {
			t.Fatal(err)
		}
	}
	if repos, err := c.untakenRepos(*now); err != nil || strings.Join(repos, ",") != "o/a,o/b" {
		t.Fatalf("repos %v, err %v", repos, err)
	}
	c.cfg.URL = "https://github.com/o/r"
	if repos, _ := c.untakenRepos(*now); strings.Join(repos, ",") != "o/r" {
		t.Fatalf("repos %v", repos)
	}
}
