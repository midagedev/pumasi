package controller

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/midagedev/pumasi/internal/decide"
	"github.com/midagedev/pumasi/internal/ledger"
)

// Lines: a workflow run drawn as a production line. Its stations are the
// run's jobs left to right in the order their needs set; each says how it
// went, on which runner, and whether pumasi placed it. GET /api/lines.
//
// The jobs come from GitHub (one call per run), the needs from the workflow
// file at the run's commit (one more, once per commit). A credential that
// may not read the repository's contents gets 403 or 404 there: then the
// edges are the order pumasi learned from its ledger (decide.LearnNeeds),
// and the line says so.

const (
	linesRuns    = 6                // the runs shown
	linesSince   = 24 * time.Hour   // how far back the ledger is read for them
	linesLive    = 45 * time.Second // a run still going is asked again after this
	linesDone    = 30 * time.Minute // a finished run, a workflow file at a commit
	linesSettle  = 2 * time.Minute  // a run whose last job ended this long ago is done
	linesLearn   = 10 * time.Minute // the learned order is worked out again after this
	linesTimeout = 8 * time.Second  // one call to GitHub
	linesKeep    = 48               // entries each cache keeps
)

// LinesView is what /api/lines answers.
type LinesView struct {
	At    time.Time `json:"at"`
	Lines []Line    `json:"lines"`
	// Note: why there are none, or what is missing for all of them.
	Note string `json:"note,omitempty"`
}

// Line is one workflow run.
type Line struct {
	Repo     string `json:"repo"`
	RunID    int64  `json:"runId"`
	Attempt  int    `json:"attempt,omitempty"`
	Workflow string `json:"workflow"` // its name, or its file's when GitHub did not say
	Path     string `json:"path,omitempty"`
	Branch   string `json:"branch,omitempty"`
	SHA      string `json:"sha,omitempty"`
	URL      string `json:"url,omitempty"`
	// Status: queued, in_progress or completed, of the run as its jobs show;
	// Conclusion once completed: success, failure, cancelled.
	Status     string `json:"status"`
	Conclusion string `json:"conclusion,omitempty"`
	// Edges: where the needs between stations came from — "workflow" (the
	// file at the run's commit), "learned" (the order pumasi saw jobs follow
	// one another) or "none"; EdgesNote says why when not the file.
	Edges     string    `json:"edges"`
	EdgesNote string    `json:"edgesNote,omitempty"`
	Stations  []Station `json:"stations"`
	Waiting   int       `json:"waiting"` // jobs queued for a runner now
	// Error: GitHub did not answer for this run; the stations are the
	// last answer, or what the ledger knows.
	Error   string    `json:"error,omitempty"`
	Fetched time.Time `json:"fetched,omitzero"`
}

// Station is a job of the workflow file: one GitHub job, or the jobs of a
// matrix, or those a reusable workflow it calls runs.
type Station struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Needs []string `json:"needs,omitempty"` // station ids
	Depth int      `json:"depth"`           // its column: the longest chain of needs before it
	// Status: pending (not asked for yet: its needs have not ended),
	// waiting, running, success, failure, cancelled, skipped, notrun (the
	// run is over and GitHub lists no job of it).
	Status string       `json:"status"`
	Jobs   []StationJob `json:"jobs"`
}

// StationJob is one GitHub job of a station.
type StationJob struct {
	ID         int64     `json:"id,omitempty"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion,omitempty"`
	Runner     string    `json:"runner,omitempty"`
	Pumasi     bool      `json:"pumasi"`         // the runner is one pumasi started
	Host       string    `json:"host,omitempty"` // and the host it ran on
	Queued     time.Time `json:"queued,omitzero"`
	Started    time.Time `json:"started,omitzero"`
	Completed  time.Time `json:"completed,omitzero"`
	URL        string    `json:"url,omitempty"`
}

// ghLineJob is a job as GitHub lists a run's jobs.
type ghLineJob struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Status       string    `json:"status"`
	Conclusion   string    `json:"conclusion"`
	RunnerName   string    `json:"runner_name"`
	CreatedAt    time.Time `json:"created_at"`
	StartedAt    time.Time `json:"started_at"`
	CompletedAt  time.Time `json:"completed_at"`
	HTMLURL      string    `json:"html_url"`
	HeadSHA      string    `json:"head_sha"`
	HeadBranch   string    `json:"head_branch"`
	RunAttempt   int       `json:"run_attempt"`
	WorkflowName string    `json:"workflow_name"`
}

// wfJob is a job of a workflow file, in the order it is written.
type wfJob struct {
	ID, Name string
	Needs    []string
}

// parseWorkflow reads the jobs of a workflow file: their ids in order, their
// names and needs (one or a list).
func parseWorkflow(b []byte) ([]wfJob, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("not a workflow")
	}
	top := doc.Content[0]
	var jobs *yaml.Node
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == "jobs" {
			jobs = top.Content[i+1]
		}
	}
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return nil, errors.New("a workflow without jobs")
	}
	var out []wfJob
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		j := wfJob{ID: jobs.Content[i].Value}
		body := jobs.Content[i+1]
		for k := 0; body.Kind == yaml.MappingNode && k+1 < len(body.Content); k += 2 {
			v := body.Content[k+1]
			switch body.Content[k].Value {
			case "name":
				j.Name = v.Value
			case "needs":
				if v.Kind == yaml.ScalarNode {
					j.Needs = []string{v.Value}
				}
				for _, n := range v.Content {
					j.Needs = append(j.Needs, n.Value)
				}
			}
		}
		out = append(out, j)
	}
	return out, nil
}

// groupKey is the station a GitHub job's name belongs to: a reusable
// workflow's job ("caller / inner") under its caller, a matrix's
// ("test (linux, 20)") under the matrix.
func groupKey(name string) string {
	if i := strings.Index(name, " / "); i > 0 {
		name = name[:i]
	}
	if strings.HasSuffix(name, ")") {
		if i := strings.LastIndex(name, " ("); i > 0 {
			name = name[:i]
		}
	}
	return name
}

// shownName is a workflow job's name as far as it does not depend on an
// expression: "test (${{ matrix.os }})" is "test".
func shownName(j wfJob) (name string, prefix bool) {
	n := j.Name
	if n == "" {
		return j.ID, false
	}
	if i := strings.Index(n, "${{"); i >= 0 {
		n = strings.TrimRight(strings.TrimSuffix(strings.TrimRight(n[:i], " "), "("), " ")
		return n, true
	}
	return n, false
}

// stationOf finds the workflow job a GitHub job is of: by its whole name, by
// its group's, by id, then by the fixed start of a name with an expression.
func stationOf(wf []wfJob, name string) int {
	key := groupKey(name)
	for _, try := range []func(wfJob) bool{
		func(j wfJob) bool { n, p := shownName(j); return !p && n == name },
		func(j wfJob) bool { n, p := shownName(j); return !p && n == key },
		func(j wfJob) bool { return j.ID == name || j.ID == key },
	} {
		for i, j := range wf {
			if try(j) {
				return i
			}
		}
	}
	best, bestLen := -1, 0
	for i, j := range wf {
		if n, p := shownName(j); p && n != "" && strings.HasPrefix(name, n) && len(n) > bestLen {
			best, bestLen = i, len(n)
		}
	}
	return best
}

// lineMeta is what is known of a run before its jobs.
type lineMeta struct {
	repo  string
	runID int64
	path  string // .github/workflows/x.yml
	// settled: every job GitHub lists ended a while ago (linesSettle); a
	// station of the file with no job then did not run (an if:, a name not
	// matched, past the first 100 jobs) rather than waits for its needs
	settled bool
}

// buildLine makes a run's line from its jobs, and its edges from the
// workflow file (wf) or, without one, the learned order. pumasi says whether
// a runner is one pumasi started, and on which host.
func buildLine(m lineMeta, jobs []ghLineJob, wf []wfJob, learned []decide.Need, pumasi func(runner string) (string, bool)) Line {
	l := Line{Repo: m.repo, RunID: m.runID, Path: m.path, Stations: []Station{}}
	if m.path != "" {
		l.Workflow = path.Base(m.path)
	}
	// filter=latest gives each job's latest execution: after "re-run failed
	// jobs" the ones that passed keep their first attempt, so none is dropped
	for _, j := range jobs {
		l.Attempt = max(l.Attempt, j.RunAttempt)
	}
	at := map[string]int{} // station id -> index
	add := func(id, name string, needs []string) int {
		if i, ok := at[id]; ok {
			return i
		}
		at[id] = len(l.Stations)
		l.Stations = append(l.Stations, Station{ID: id, Name: name, Needs: needs, Jobs: []StationJob{}})
		return len(l.Stations) - 1
	}
	for _, w := range wf {
		n, _ := shownName(w)
		add(w.ID, cmpOr(n, w.ID), slices.Clone(w.Needs))
	}
	sorted := slices.Clone(jobs)
	slices.SortStableFunc(sorted, func(a, b ghLineJob) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for _, j := range sorted {
		if j.WorkflowName != "" {
			l.Workflow = j.WorkflowName
		}
		l.Branch, l.SHA = cmpOr(j.HeadBranch, l.Branch), cmpOr(j.HeadSHA, l.SHA)
		if u, _, ok := strings.Cut(j.HTMLURL, "/job/"); ok && l.URL == "" {
			l.URL = u
		}
		i := -1
		if wf != nil {
			if w := stationOf(wf, j.Name); w >= 0 {
				i = at[wf[w].ID]
			}
		}
		if i < 0 {
			k := groupKey(j.Name)
			i = add(k, k, nil)
		}
		lj := StationJob{ID: j.ID, Name: j.Name, Status: j.Status, Conclusion: j.Conclusion, Runner: j.RunnerName,
			Queued: realTime(j.CreatedAt), Started: realTime(j.StartedAt), Completed: realTime(j.CompletedAt), URL: j.HTMLURL}
		if lj.Status == "queued" || lj.Status == "waiting" || lj.Status == "pending" || lj.Status == "requested" {
			lj.Started = time.Time{} // GitHub puts the creation there until a runner has it
			l.Waiting++
		}
		if lj.Runner != "" && pumasi != nil {
			lj.Host, lj.Pumasi = pumasi(lj.Runner)
		}
		l.Stations[i].Jobs = append(l.Stations[i].Jobs, lj)
	}
	switch {
	case wf != nil:
		l.Edges = "workflow"
	default:
		l.Edges = "none"
		for _, n := range learned {
			if n.Workflow != "" && !strings.HasSuffix(n.Workflow, "/"+m.path) {
				continue
			}
			a, b := groupKey(n.After), groupKey(n.Job)
			ia, okA := at[a]
			ib, okB := at[b]
			if !okA || !okB || ia == ib || slices.Contains(l.Stations[ib].Needs, a) {
				continue
			}
			l.Stations[ib].Needs = append(l.Stations[ib].Needs, a)
			l.Edges = "learned"
		}
	}
	// needs that name no station (a typo, a job of another file) are dropped
	for i := range l.Stations {
		l.Stations[i].Needs = slices.DeleteFunc(l.Stations[i].Needs, func(id string) bool { _, ok := at[id]; return !ok || id == l.Stations[i].ID })
	}
	depths(l.Stations, at)
	slices.SortStableFunc(l.Stations, func(a, b Station) int { return a.Depth - b.Depth })
	for i := range l.Stations {
		l.Stations[i].Status = stationStatus(l.Stations[i].Jobs)
		if m.settled && len(l.Stations[i].Jobs) == 0 {
			l.Stations[i].Status = "notrun"
		}
	}
	l.Status, l.Conclusion = runStatus(l.Stations)
	return l
}

// depths sets each station's column: one more than the deepest of its
// needs. A loop (learned pairs can make one) is cut where it closes.
func depths(ss []Station, at map[string]int) {
	const unseen, visiting = -1, -2
	d := make([]int, len(ss))
	for i := range d {
		d[i] = unseen
	}
	var walk func(i int) int
	walk = func(i int) int {
		switch d[i] {
		case visiting:
			return -1
		case unseen:
		default:
			return d[i]
		}
		d[i] = visiting
		deep := 0
		for _, n := range ss[i].Needs {
			deep = max(deep, walk(at[n])+1)
		}
		d[i] = deep
		return deep
	}
	for i := range ss {
		ss[i].Depth = walk(i)
	}
}

func waitingStatus(s string) bool {
	return s == "queued" || s == "waiting" || s == "pending" || s == "requested"
}

// stationStatus is how a station's jobs stand together.
func stationStatus(js []StationJob) string {
	if len(js) == 0 {
		return "pending"
	}
	var running, waiting, failed, cancelled, skipped int
	for _, j := range js {
		switch {
		case j.Status == "in_progress":
			running++
		case waitingStatus(j.Status):
			waiting++
		case j.Conclusion == "failure" || j.Conclusion == "timed_out" || j.Conclusion == "startup_failure":
			failed++
		case j.Conclusion == "cancelled":
			cancelled++
		case j.Conclusion == "skipped":
			skipped++
		}
	}
	switch {
	case running > 0:
		return "running"
	case waiting > 0:
		return "waiting"
	case failed > 0:
		return "failure"
	case cancelled > 0:
		return "cancelled"
	case skipped == len(js):
		return "skipped"
	}
	return "success"
}

// runStatus is the run's status as its stations show it.
func runStatus(ss []Station) (string, string) {
	if len(ss) == 0 {
		return "queued", ""
	}
	var running, waiting, done bool
	concl := "success"
	for _, s := range ss {
		switch s.Status {
		case "running":
			running = true
		case "waiting", "pending":
			waiting = true
		default:
			done = true
		}
		switch {
		case s.Status == "failure":
			concl = "failure"
		case s.Status == "cancelled" && concl != "failure":
			concl = "cancelled"
		}
	}
	switch {
	case running || waiting && done:
		return "in_progress", ""
	case waiting:
		return "queued", ""
	}
	return "completed", concl
}

// ---------------------------------------------------------------- the cache

// cached is one answer kept: its value, the error of the last ask (the value
// is then the one before, if any), until when it is good, and the ask in
// flight that every other asker waits for.
type cached[T any] struct {
	v     T
	have  bool
	err   error
	at    time.Time // of the value: the last ask that was answered
	asked time.Time // the last ask, answered or not
	until time.Time
	used  time.Time
	wait  chan struct{}
}

// ttlCache keeps answers by key, at most keep of them, and asks once for a
// key however many ask at the same time.
type ttlCache[T any] struct {
	mu   sync.Mutex
	m    map[string]*cached[T]
	keep int
}

// get answers from the cache while the entry is good and fresh(e) says so;
// else it asks fetch, which says how long its answer is good. A failed ask
// keeps the value before and is not asked again before its until either.
func (c *ttlCache[T]) get(key string, now time.Time, fresh func(*cached[T]) bool, fetch func() (T, time.Time, error)) (T, time.Time, error) {
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]*cached[T]{}
	}
	e := c.m[key]
	if e != nil && e.wait != nil {
		ch := e.wait
		c.mu.Unlock()
		<-ch
		c.mu.Lock()
		defer c.mu.Unlock()
		return e.v, e.at, e.err
	}
	if e != nil && now.Before(e.until) && (fresh == nil || fresh(e)) {
		e.used = now
		defer c.mu.Unlock()
		return e.v, e.at, e.err
	}
	if e == nil {
		e = &cached[T]{}
		c.m[key] = e
	}
	// in flight and just used before evict looks: the entry asked for now is never the one dropped
	e.wait = make(chan struct{})
	e.used = now
	c.evict()
	c.mu.Unlock()

	v, until, err := fetch()

	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil || !e.have {
		e.v = v
	}
	e.have = e.have || err == nil
	if err == nil {
		e.at = now
	}
	e.err, e.until, e.asked = err, until, now
	close(e.wait)
	e.wait = nil
	return e.v, e.at, e.err
}

// evict drops the entries least lately used past keep, none in flight.
func (c *ttlCache[T]) evict() {
	for len(c.m) > c.keep {
		var old string
		var oldAt time.Time
		for k, e := range c.m {
			if e.wait == nil && (old == "" || e.used.Before(oldAt)) {
				old, oldAt = k, e.used
			}
		}
		if old == "" {
			return
		}
		delete(c.m, old)
	}
}

// lineCaches: GitHub's answers for the lines, shared by every viewer.
type lineCaches struct {
	jobs    ttlCache[[]ghLineJob]
	files   ttlCache[wfFile]
	paths   ttlCache[string]
	learned ttlCache[[]decide.Need]

	mu     sync.Mutex
	denied map[string]time.Time // repos whose contents the credential may not read, until when
}

func (lc *lineCaches) deniedAt(repo string, now time.Time) bool {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	return now.Before(lc.denied[repo])
}

func (lc *lineCaches) deny(repo string, until time.Time) {
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.denied == nil {
		lc.denied = map[string]time.Time{}
	}
	for k, t := range lc.denied {
		if !until.Before(t.Add(linesDone)) {
			delete(lc.denied, k) // long past
		}
	}
	lc.denied[repo] = until
}

// wfFile is a workflow file at a commit, or why there is none.
type wfFile struct {
	jobs []wfJob
	why  string // set when jobs is nil
}

func (c *Controller) lineCache() *lineCaches {
	c.linesOnce.Do(func() {
		c.lines = &lineCaches{}
		c.lines.jobs.keep, c.lines.files.keep, c.lines.paths.keep, c.lines.learned.keep = linesKeep, linesKeep, linesKeep, 1
	})
	return c.lines
}

// linesView is the most recent runs pumasi saw jobs of, as lines.
func (c *Controller) linesView(now time.Time) (LinesView, error) {
	v := LinesView{At: now, Lines: []Line{}}
	rows, err := c.ledger.RunJobs(now.Add(-linesSince))
	if err != nil {
		return v, err
	}
	type run struct {
		meta  lineMeta
		last  time.Time
		rows  []ledger.RunJob
		mixed bool // its rows name more than one file, or a reusable workflow's job
	}
	byRun := map[string]*run{}
	var order []*run
	for _, j := range rows {
		k := fmt.Sprintf("%s#%d", j.Repo, j.RunID)
		r := byRun[k]
		if r == nil {
			p := strings.TrimPrefix(j.Workflow, j.Repo+"/")
			r = &run{meta: lineMeta{repo: j.Repo, runID: j.RunID, path: p}}
			byRun[k] = r
			order = append(order, r)
		}
		r.rows = append(r.rows, j)
		if strings.TrimPrefix(j.Workflow, j.Repo+"/") != r.meta.path || strings.Contains(j.Job, " / ") {
			r.mixed = true
		}
		if j.Came.After(r.last) {
			r.last = j.Came
		}
	}
	slices.SortStableFunc(order, func(a, b *run) int { return b.last.Compare(a.last) })
	order = order[:min(len(order), linesRuns)]
	if len(order) == 0 {
		v.Note = "no workflow run has asked pumasi for a runner in the last 24 hours"
		return v, nil
	}
	v.Lines = make([]Line, len(order))
	var wg sync.WaitGroup
	for i, r := range order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := r.meta
			if r.mixed {
				// a job of a called workflow names the called file: the run's own is the run's path
				m.path = c.runPath(now, m.repo, m.runID)
			}
			v.Lines[i] = c.lineOf(now, m, r.rows, r.last)
		}()
	}
	wg.Wait()
	return v, nil
}

// lineOf is one run's line: its jobs from GitHub (a running run asked
// linesLive apart, a finished one linesDone), the needs from its workflow
// file or the learned order. GitHub failing leaves the last answer, or the
// ledger's rows, and an error on the line.
func (c *Controller) lineOf(now time.Time, m lineMeta, rows []ledger.RunJob, last time.Time) Line {
	lc := c.lineCache()
	key := fmt.Sprintf("%s#%d", m.repo, m.runID)
	jobs, at, err := lc.jobs.get(key, now,
		// a job of the run came after the answer (a re-run): ask again
		func(e *cached[[]ghLineJob]) bool { return !last.After(e.asked) },
		func() ([]ghLineJob, time.Time, error) {
			ctx, cancel := context.WithTimeout(context.Background(), linesTimeout)
			defer cancel()
			var page struct {
				Jobs []ghLineJob `json:"jobs"`
			}
			if err := c.githubGet(ctx, fmt.Sprintf("/repos/%s/actions/runs/%d/jobs?filter=latest&per_page=100", m.repo, m.runID), &page); err != nil {
				return nil, now.Add(linesLive), err
			}
			return page.Jobs, now.Add(jobsGood(page.Jobs, now)), nil
		})
	if jobs == nil {
		jobs = ledgerJobs(rows)
	}
	m.settled = jobsGood(jobs, now) == linesDone
	sha := ""
	for _, j := range jobs {
		sha = cmpOr(sha, j.HeadSHA)
	}
	wf, why := c.workflowAt(now, m.repo, m.path, sha)
	var learned []decide.Need
	if wf == nil {
		learned = c.learnedNeeds(now)
	}
	l := buildLine(m, jobs, wf, learned, func(name string) (string, bool) {
		r, err := c.ledger.Runner(name)
		return r.Host, err == nil
	})
	if wf == nil {
		l.EdgesNote = why
		if l.Edges == "none" {
			l.EdgesNote += "; pumasi has not seen this workflow's jobs follow one another yet, so the stations are in the order they came"
		} else {
			l.EdgesNote += "; the needs drawn are the order pumasi saw these jobs follow one another"
		}
	}
	if err != nil {
		l.Error = "GitHub did not answer for this run (" + firstLine(err.Error()) + ")"
		if at.IsZero() {
			l.Error += ": the stations are what pumasi's ledger knows"
		}
	}
	l.Fetched = at
	return l
}

// jobsGood: how long a run's jobs are good for. A run still going changes;
// one whose jobs all ended a while ago does not.
func jobsGood(jobs []ghLineJob, now time.Time) time.Duration {
	var last time.Time
	for _, j := range jobs {
		if j.Status != "completed" {
			return linesLive
		}
		if j.CompletedAt.After(last) {
			last = j.CompletedAt
		}
	}
	if len(jobs) == 0 || now.Sub(last) < linesSettle {
		return linesLive
	}
	return linesDone
}

// ledgerJobs is a run's jobs as the ledger saw them, for a line without
// GitHub's answer: started means a pumasi runner had it.
func ledgerJobs(rows []ledger.RunJob) []ghLineJob {
	var out []ghLineJob
	for _, r := range rows {
		j := ghLineJob{Name: r.Job, Status: "queued", CreatedAt: r.Came, StartedAt: r.Started, CompletedAt: r.Ended}
		switch {
		case !r.Ended.IsZero():
			j.Status = "completed"
		case !r.Started.IsZero():
			j.Status = "in_progress"
		}
		out = append(out, j)
	}
	return out
}

// runPath is a run's workflow file as GitHub says (the run's path), asked
// once in a run's life: the one call beyond its jobs, made only for a run
// whose ledger rows do not say it plainly. "" when GitHub did not answer.
func (c *Controller) runPath(now time.Time, repo string, runID int64) string {
	p, _, _ := c.lineCache().paths.get(fmt.Sprintf("%s#%d", repo, runID), now, nil, func() (string, time.Time, error) {
		ctx, cancel := context.WithTimeout(context.Background(), linesTimeout)
		defer cancel()
		var run struct {
			Path string `json:"path"`
		}
		if err := c.githubGet(ctx, fmt.Sprintf("/repos/%s/actions/runs/%d", repo, runID), &run); err != nil {
			return "", now.Add(linesLive), err
		}
		// a called workflow's path may carry "@ref"
		p, _, _ := strings.Cut(run.Path, "@")
		return p, now.Add(linesSince), nil
	})
	return p
}

// workflowAt is the jobs of a workflow file at a commit, nil with why when
// it cannot be read. A 403 or 404 is kept for the repo, so its other runs
// do not ask again before linesDone.
func (c *Controller) workflowAt(now time.Time, repo, p, sha string) ([]wfJob, string) {
	if p == "" || sha == "" {
		return nil, "the run's workflow file or commit is not known yet"
	}
	lc := c.lineCache()
	if lc.deniedAt(repo, now) {
		return nil, "the GitHub credential cannot read this repository's contents (it needs contents: read)"
	}
	f, _, err := lc.files.get(repo+"/"+p+"@"+sha, now, nil, func() (wfFile, time.Time, error) {
		ctx, cancel := context.WithTimeout(context.Background(), linesTimeout)
		defer cancel()
		var body struct {
			Content  string `json:"content"`
			Encoding string `json:"encoding"`
		}
		err := c.githubGet(ctx, fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, p, sha), &body)
		var ge ghError
		if errors.As(err, &ge) && ge.code == http.StatusForbidden {
			lc.deny(repo, now.Add(linesDone))
			return wfFile{why: "the GitHub credential cannot read the workflow file (403; it needs contents: read)"}, now.Add(linesDone), nil
		}
		if errors.As(err, &ge) && ge.code == http.StatusNotFound {
			// this file only: a path of another repository, or a credential GitHub hides the repository's contents from
			return wfFile{why: "GitHub did not find the workflow file at the run's commit (404: not there, or the credential cannot read contents; reading it needs contents: read)"}, now.Add(linesDone), nil
		}
		if err != nil {
			return wfFile{why: "the workflow file did not come (" + firstLine(err.Error()) + ")"}, now.Add(linesLive), nil
		}
		if body.Encoding != "base64" {
			return wfFile{why: "the workflow file is too large to read through the API"}, now.Add(linesDone), nil
		}
		b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(body.Content, "\n", ""))
		if err != nil {
			return wfFile{why: "the workflow file came garbled"}, now.Add(linesDone), nil
		}
		jobs, err := parseWorkflow(b)
		if err != nil {
			return wfFile{why: "the workflow file does not read as a workflow (" + firstLine(err.Error()) + ")"}, now.Add(linesDone), nil
		}
		return wfFile{jobs: jobs}, now.Add(linesDone), nil
	})
	if err != nil {
		return nil, "the workflow file did not come"
	}
	return f.jobs, f.why
}

// learnedNeeds is which job follows which, as the ledger's last week shows
// (decide.LearnNeeds), worked out again linesLearn apart. The decide loop
// keeps its own; this one is the handler's, ahead on or off.
func (c *Controller) learnedNeeds(now time.Time) []decide.Need {
	ns, _, _ := c.lineCache().learned.get("", now, nil, func() ([]decide.Need, time.Time, error) {
		jobs, err := c.ledger.RunJobs(now.Add(-needHistory))
		if err != nil {
			return nil, now.Add(linesLive), err
		}
		var runs []decide.Ran
		for _, j := range jobs {
			runs = append(runs, ranOf(j))
		}
		return decide.LearnNeeds(runs), now.Add(linesLearn), nil
	})
	return ns
}
