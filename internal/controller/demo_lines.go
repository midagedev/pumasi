package controller

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The demo's lines: its runs as GitHub would list their jobs, through the
// same buildLine as the controller's. The pull request checks start with a
// short job on a GitHub-hosted runner that every check needs, and end with
// one that needs them all, so a line shows runners pumasi did not place.
// The iOS workflow's file is taken as unreadable, as with a credential
// without contents: read, so that fallback shows too.

// demoWorkflows: the demo repo's workflow files, as parseWorkflow reads them.
var demoWorkflows = map[string][]wfJob{
	"pr-checks.yml": {
		{ID: "changes"},
		{ID: "lint", Needs: []string{"changes"}},
		{ID: "typecheck", Needs: []string{"changes"}},
		{ID: "unit-tests", Needs: []string{"changes"}},
		{ID: "e2e", Name: "e2e (${{ matrix.browser }})", Needs: []string{"changes"}},
		{ID: "build-image", Needs: []string{"changes"}},
		{ID: "all-green", Needs: []string{"lint", "typecheck", "unit-tests", "e2e", "build-image"}},
	},
	"pr-labels.yml":   {{ID: "label-check"}, {ID: "size-report"}},
	"docs.yml":        {{ID: "docs-preview"}},
	"nightly.yml":     {{ID: "soak-1", Name: "nightly-soak 1/3"}, {ID: "soak-2", Name: "nightly-soak 2/3"}, {ID: "soak-3", Name: "nightly-soak 3/3"}},
	"deploy-prod.yml": {{ID: "deploy-api"}, {ID: "deploy-web"}, {ID: "deploy-worker"}},
	"release.yml":     {{ID: "release-check"}, {ID: "package", Name: "package (${{ matrix.arch }})", Needs: []string{"release-check"}}},
}

// demoUnreadable: workflow files the demo's credential is taken not to read.
var demoUnreadable = map[string]bool{"ios.yml": true}

func (v demoView) lines() LinesView {
	type run struct {
		id       int64
		workflow string
		jobs     []ghLineJob
		first    float64 // the first of its jobs to come
		last     float64 // the last
		runners  map[string]string
	}
	runs := map[string]*run{}
	runnerHost := map[string]string{}
	// pr-labels.yml shares its push with the checks: on GitHub it is a run of its own
	runOf := func(sp demoSpec) int64 {
		if sp.k().workflow == "pr-labels.yml" {
			return sp.runID + 500
		}
		return sp.runID
	}
	add := func(sp demoSpec, came float64, j ghLineJob) {
		k := sp.k()
		id := runOf(sp)
		key := k.workflow + "#" + strconv.FormatInt(id, 10)
		r := runs[key]
		if r == nil {
			r = &run{id: id, workflow: k.workflow, first: came, last: came}
			runs[key] = r
		}
		r.first, r.last = min(r.first, came), max(r.last, came)
		_, branch, sha, _ := demoRunFacts(sp)
		j.ID = 40_000_000_000 + int64(sp.id)
		j.Name = k.job
		j.CreatedAt = v.ts(came)
		j.HeadSHA, j.HeadBranch, j.RunAttempt = sha, branch, 1
		j.WorkflowName = demoWorkflowName(k.workflow)
		j.HTMLURL = fmt.Sprintf("https://github.com/%s/actions/runs/%d/job/%d", demoRepo, id, j.ID)
		r.jobs = append(r.jobs, j)
	}
	for _, f := range v.w.finished {
		if f.finished > v.t {
			continue
		}
		concl := map[string]string{"succeeded": "success", "failed": "failure", "canceled": "cancelled"}[f.result]
		runnerHost[f.r.name] = f.r.host
		add(f.r.job.spec, f.r.job.firstSeen, ghLineJob{Status: "completed", Conclusion: cmp.Or(concl, "success"), RunnerName: f.r.name,
			StartedAt: v.ts(f.r.started), CompletedAt: v.ts(f.finished)})
	}
	for _, r := range v.w.runners {
		if !r.busy() {
			continue
		}
		runnerHost[r.name] = r.host
		add(r.job.spec, r.job.firstSeen, ghLineJob{Status: "in_progress", RunnerName: r.name, StartedAt: v.ts(r.started)})
	}
	for _, j := range v.w.demand {
		add(j.spec, j.firstSeen, ghLineJob{Status: "queued"})
	}
	order := make([]*run, 0, len(runs))
	for _, r := range runs {
		order = append(order, r)
	}
	slices.SortFunc(order, func(a, b *run) int {
		return cmp.Or(cmp.Compare(b.last, a.last), cmp.Compare(b.id, a.id), strings.Compare(a.workflow, b.workflow))
	})
	order = order[:min(len(order), linesRuns)]
	out := LinesView{At: v.now, Lines: []Line{}}
	pumasi := func(name string) (string, bool) {
		h, ok := runnerHost[name]
		return h, ok
	}
	for _, r := range order {
		wf := slices.Clone(demoWorkflows[r.workflow])
		if r.workflow == "pr-checks.yml" {
			r.jobs = append(r.jobs, v.prChecksEnds(r.id, r.first, r.jobs)...)
		}
		// build-image and size-report run for some pushes only (an if: on
		// GitHub): a run without one has no such station
		for _, opt := range []string{"build-image", "size-report"} {
			if !slices.ContainsFunc(r.jobs, func(j ghLineJob) bool { return j.Name == opt }) {
				wf = slices.DeleteFunc(wf, func(w wfJob) bool { return w.ID == opt })
			}
		}
		m := lineMeta{repo: demoRepo, runID: r.id, path: ".github/workflows/" + r.workflow, settled: jobsGood(r.jobs, v.now) == linesDone}
		if demoUnreadable[r.workflow] {
			wf = nil
		}
		l := buildLine(m, r.jobs, wf, v.w.needs, pumasi)
		if wf == nil {
			l.EdgesNote = "the GitHub credential cannot read the workflow file (403; it needs contents: read); pumasi has not seen this workflow's jobs follow one another yet, so the stations are in the order they came"
		}
		l.Fetched = v.now
		out.Lines = append(out.Lines, l)
	}
	if len(out.Lines) == 0 {
		out.Note = "no workflow run has asked pumasi for a runner yet"
	}
	return out
}

// prChecksEnds: the checks' first job, on a GitHub-hosted runner, done just
// before the checks came; and the last, once every check has ended.
func (v demoView) prChecksEnds(run int64, first float64, jobs []ghLineJob) []ghLineJob {
	_, branch, sha, _ := demoRunFacts(demoSpec{kind: "lint", runID: run})
	mk := func(n int64, name string, came float64) ghLineJob {
		id := 41_000_000_000 + run*2 + n
		return ghLineJob{ID: id, Name: name, CreatedAt: v.ts(came), HeadSHA: sha, HeadBranch: branch, RunAttempt: 1,
			WorkflowName: demoWorkflowName("pr-checks.yml"), RunnerName: "GitHub Actions " + strconv.Itoa(1+int(run+n)%40),
			HTMLURL: fmt.Sprintf("https://github.com/%s/actions/runs/%d/job/%d", demoRepo, run, id)}
	}
	ch := mk(0, "changes", first-26)
	ch.Status, ch.Conclusion, ch.StartedAt, ch.CompletedAt = "completed", "success", v.ts(first-23), v.ts(first-3)
	out := []ghLineJob{ch}
	var end time.Time
	failed := false
	for _, j := range jobs {
		if j.Status != "completed" {
			return out
		}
		if j.CompletedAt.After(end) {
			end = j.CompletedAt
		}
		failed = failed || j.Conclusion != "success"
	}
	came := v.t + end.Sub(v.now).Seconds() + 2
	if came > v.t {
		return out
	}
	g := mk(1, "all-green", came)
	switch el := v.t - came; {
	case el < 4:
		g.Status = "queued"
	case el < 11:
		g.Status, g.StartedAt = "in_progress", v.ts(came+4)
	default:
		g.Status, g.StartedAt, g.CompletedAt, g.Conclusion = "completed", v.ts(came+4), v.ts(came+11), "success"
		if failed {
			g.Conclusion = "failure"
		}
	}
	return append(out, g)
}

func demoWorkflowName(file string) string {
	return map[string]string{"pr-checks.yml": "PR checks", "pr-labels.yml": "PR labels", "docs.yml": "Docs", "ios.yml": "iOS",
		"nightly.yml": "Nightly", "deploy-prod.yml": "Deploy production", "release.yml": "Release"}[file]
}
