package controller

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/decide"
	"github.com/midagedev/pumasi/internal/ghauth"
	"github.com/midagedev/pumasi/internal/size"
)

const linesYAML = `
name: CI
on: push
jobs:
  changes:
    runs-on: ubuntu-latest
  build:
    name: Build
    needs: changes
  test:
    name: test (${{ matrix.os }})
    needs: [build]
    strategy: {matrix: {os: [linux, mac]}}
  e2e:
    uses: ./.github/workflows/e2e.yml
    needs: [build]
  ship:
    needs: [test, e2e, nowhere]
`

// A workflow's jobs in the order written, with names and needs (one or a list).
func TestParseWorkflow(t *testing.T) {
	wf, err := parseWorkflow([]byte(linesYAML))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, j := range wf {
		got = append(got, j.ID+"="+j.Name+":"+strings.Join(j.Needs, ","))
	}
	for i, w := range []string{"changes=:", "build=Build:changes", "test=test (${{ matrix.os }}):build", "e2e=:build", "ship=:test,e2e,nowhere"} {
		if i >= len(got) || got[i] != w {
			t.Errorf("job %d: %v, want %s", i, got, w)
		}
	}
	if _, err := parseWorkflow([]byte("on: push\n")); err == nil {
		t.Error("a file without jobs read as a workflow")
	}
}

// GitHub's job names find their station: a matrix under its job, a reusable
// workflow's jobs under the job that calls it, a name with an expression by
// its fixed start, else by id.
func TestStationOf(t *testing.T) {
	wf, _ := parseWorkflow([]byte(linesYAML))
	for name, want := range map[string]string{
		"changes":            "changes",
		"Build":              "build",
		"test (linux)":       "test",
		"test (mac)":         "test",
		"e2e / chromium":     "e2e",
		"e2e / webkit (1/2)": "e2e",
		"ship":               "ship",
	} {
		i := stationOf(wf, name)
		if i < 0 || wf[i].ID != want {
			t.Errorf("%q: %d, want %s", name, i, want)
		}
	}
	if i := stationOf(wf, "lint"); i >= 0 {
		t.Errorf("lint found %s", wf[i].ID)
	}
	for in, want := range map[string]string{"test (a, b)": "test", "call (x) / inner (y)": "call", "plain": "plain", "e2e / chromium": "e2e"} {
		if g := groupKey(in); g != want {
			t.Errorf("groupKey(%q) = %q, want %q", in, g, want)
		}
	}
}

func ghj(id int64, name, status, concl, runner string, created time.Time) ghLineJob {
	return ghLineJob{ID: id, Name: name, Status: status, Conclusion: concl, RunnerName: runner, CreatedAt: created,
		StartedAt: created.Add(10 * time.Second), HTMLURL: "https://github.com/o/r/actions/runs/7/job/" + name, HeadSHA: "abc", RunAttempt: 1, WorkflowName: "CI"}
}

// A run's line: stations in the order the needs set, a matrix and a
// reusable workflow one station each, a station not yet asked for pending,
// the runner pumasi placed told from GitHub's own.
func TestBuildLine(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 7, 0, 0, 0, time.UTC)
	wf, _ := parseWorkflow([]byte(linesYAML))
	jobs := []ghLineJob{
		ghj(1, "changes", "completed", "success", "GitHub Actions 3", t0),
		ghj(2, "Build", "completed", "success", "pumasi-small-1", t0.Add(time.Minute)),
		ghj(3, "test (linux)", "in_progress", "", "pumasi-small-2", t0.Add(3*time.Minute)),
		ghj(4, "test (mac)", "queued", "", "", t0.Add(3*time.Minute)),
		ghj(5, "e2e / chromium", "completed", "failure", "pumasi-small-3", t0.Add(3*time.Minute)),
	}
	l := buildLine(lineMeta{repo: "o/r", runID: 7, path: ".github/workflows/ci.yml"}, jobs, wf, nil, func(n string) (string, bool) {
		return "h1", strings.HasPrefix(n, "pumasi-")
	})
	var got []string
	for _, s := range l.Stations {
		got = append(got, s.ID+"@"+string(rune('0'+s.Depth))+":"+s.Status)
	}
	if strings.Join(got, " ") != "changes@0:success build@1:success test@2:running e2e@2:failure ship@3:pending" {
		t.Errorf("stations %v", got)
	}
	if l.Edges != "workflow" || l.Workflow != "CI" || l.URL != "https://github.com/o/r/actions/runs/7" || l.Waiting != 1 || l.Status != "in_progress" {
		t.Errorf("line %+v", l)
	}
	if n := l.Stations[4].Needs; strings.Join(n, ",") != "test,e2e" {
		t.Errorf("ship needs %v: a need naming no job is dropped", n)
	}
	if j := l.Stations[0].Jobs[0]; j.Pumasi || j.Runner != "GitHub Actions 3" {
		t.Errorf("changes ran on %+v", j)
	}
	if j := l.Stations[2].Jobs; len(j) != 2 || !j[0].Pumasi || j[0].Host != "h1" || !j[1].Started.IsZero() {
		t.Errorf("test jobs %+v", j)
	}
}

// Without the workflow file the needs are the order pumasi learned; a loop
// among learned pairs is cut, and with none the stations stand in one column.
func TestBuildLineLearned(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 7, 0, 0, 0, time.UTC)
	jobs := []ghLineJob{
		ghj(1, "check", "completed", "success", "pumasi-a", t0),
		ghj(2, "package (amd64)", "in_progress", "", "pumasi-b", t0.Add(time.Minute)),
		ghj(3, "package (arm64)", "queued", "", "", t0.Add(time.Minute)),
	}
	m := lineMeta{repo: "o/r", runID: 7, path: ".github/workflows/rel.yml"}
	learned := []decide.Need{
		{Workflow: "o/r/.github/workflows/rel.yml", After: "check", Job: "package (amd64)"},
		{Workflow: "o/r/.github/workflows/rel.yml", After: "package (arm64)", Job: "check"}, // makes a loop
		{Workflow: "o/r/.github/workflows/other.yml", After: "x", Job: "check"},
	}
	l := buildLine(m, jobs, nil, learned, nil)
	if l.Edges != "learned" || len(l.Stations) != 2 {
		t.Fatalf("%+v", l)
	}
	for _, s := range l.Stations {
		if s.Depth < 0 || s.Depth > 1 {
			t.Errorf("%s at depth %d", s.ID, s.Depth)
		}
	}
	if l := buildLine(m, jobs, nil, nil, nil); l.Edges != "none" || l.Stations[0].Depth != 0 || l.Stations[1].Depth != 0 {
		t.Errorf("no learned order: %+v", l)
	}
}

// linesGitHub is GitHub for the lines: a run's jobs and the workflow file,
// counting what is asked.
type linesGitHub struct {
	mu       sync.Mutex
	jobs     map[string][]ghLineJob // run id -> jobs
	contents int                    // the status the contents API answers
	hits     map[string]int
	slow     time.Duration
	url      string
}

func (g *linesGitHub) serve(t *testing.T, r *rig) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		time.Sleep(g.slow)
		g.mu.Lock()
		defer g.mu.Unlock()
		g.hits[q.URL.Path]++
		switch {
		case strings.HasPrefix(q.URL.Path, "/repos/o/r/contents/"):
			if g.contents != 200 {
				http.Error(w, "no", g.contents)
				return
			}
			if q.URL.Query().Get("ref") != "abc" {
				t.Errorf("contents at %q, want the run's commit", q.URL.Query().Get("ref"))
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(linesYAML))})
		case strings.HasSuffix(q.URL.Path, "/jobs"):
			id := strings.TrimSuffix(strings.TrimPrefix(q.URL.Path, "/repos/o/r/actions/runs/"), "/jobs")
			_ = json.NewEncoder(w).Encode(map[string]any{"jobs": g.jobs[id]})
		default:
			http.NotFound(w, q)
		}
	}))
	t.Cleanup(srv.Close)
	old := githubAPI
	githubAPI, g.url = srv.URL, srv.URL
	t.Cleanup(func() { githubAPI = old })
	r.auth = ghauth.Auth{Token: "tok"}
}

func (g *linesGitHub) count(path string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hits[path]
}

// However many look, GitHub is asked once per run for its jobs and once per
// commit for its workflow file; a run still going again after linesLive, a
// finished one after linesDone.
func TestLinesAskGitHubOnce(t *testing.T) {
	r := newRig(t)
	r.waits("j1", "small", "Build", 7, 5*time.Minute)
	r.waits("j2", "small", "test (linux)", 7, 2*time.Minute)
	r.waits("j3", "small", "check", 8, 10*time.Minute)
	if err := r.ledger.InsertRunner("pumasi-small-1", "small", "linux/docker", "h1", *r.now, size.Estimate{}); err != nil {
		t.Fatal(err)
	}
	t0 := r.now.Add(-6 * time.Minute)
	g := &linesGitHub{contents: 200, hits: map[string]int{}, slow: 50 * time.Millisecond, jobs: map[string][]ghLineJob{
		"7": {ghj(1, "changes", "completed", "success", "GitHub Actions 3", t0), ghj(2, "Build", "completed", "success", "pumasi-small-1", t0),
			ghj(3, "test (linux)", "in_progress", "", "pumasi-small-1", t0)},
		"8": {ghj(9, "check", "completed", "success", "pumasi-small-1", t0)},
	}}
	g.jobs["8"][0].CompletedAt = t0
	g.serve(t, r)
	h := r.webHandler()
	var wg sync.WaitGroup
	var bad atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/api/lines", nil))
			var v LinesView
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Lines) != 2 {
				bad.Add(1)
			}
		}()
	}
	wg.Wait()
	if bad.Load() > 0 {
		t.Fatalf("%d answers were not two lines", bad.Load())
	}
	if n := g.count("/repos/o/r/actions/runs/7/jobs"); n != 1 {
		t.Errorf("run 7's jobs asked %d times by 8 viewers", n)
	}
	if n := g.count("/repos/o/r/contents/.github/workflows/ci.yml"); n != 1 {
		t.Errorf("the workflow file asked %d times (both runs are of it, at one commit)", n)
	}
	v, _ := r.linesView(*r.now)
	l := v.Lines[0]
	if l.RunID != 7 || l.Edges != "workflow" || l.Stations[1].Jobs[0].Host != "h1" || !l.Stations[1].Jobs[0].Pumasi || l.Stations[0].Jobs[0].Pumasi {
		t.Errorf("line %+v", l)
	}
	*r.now = r.now.Add(linesLive + time.Second)
	_, _ = r.linesView(*r.now)
	if n := g.count("/repos/o/r/actions/runs/7/jobs"); n != 2 {
		t.Errorf("a running run asked %d times after %s", n, linesLive)
	}
	if n := g.count("/repos/o/r/actions/runs/8/jobs"); n != 1 {
		t.Errorf("a finished run asked %d times within %s", n, linesDone)
	}
	if n := g.count("/repos/o/r/contents/.github/workflows/ci.yml"); n != 1 {
		t.Errorf("the workflow file at one commit asked %d times", n)
	}
}

// A credential without contents: read: the edges are the learned order, the
// line says so, and the file is not asked for again at every look.
func TestLinesWithoutContents(t *testing.T) {
	r := newRig(t)
	r.waits("j1", "small", "Build", 7, 5*time.Minute)
	t0 := r.now.Add(-6 * time.Minute)
	g := &linesGitHub{contents: 403, hits: map[string]int{}, jobs: map[string][]ghLineJob{
		"7": {ghj(2, "Build", "in_progress", "", "", t0)},
	}}
	g.serve(t, r)
	v, err := r.linesView(*r.now)
	if err != nil || len(v.Lines) != 1 {
		t.Fatal(err, v)
	}
	if l := v.Lines[0]; l.Edges != "none" || !strings.Contains(l.EdgesNote, "contents: read") || !strings.Contains(l.EdgesNote, "403") {
		t.Errorf("line %+v", l)
	}
	*r.now = r.now.Add(linesLive + time.Second)
	_, _ = r.linesView(*r.now)
	if n := g.count("/repos/o/r/contents/.github/workflows/ci.yml"); n != 1 {
		t.Errorf("a 403 asked again: %d", n)
	}
}

// GitHub not answering: the ledger's rows stand for the jobs, and the line says why.
func TestLinesWithoutGitHub(t *testing.T) {
	r := newRig(t)
	r.waits("j1", "small", "Build", 7, 5*time.Minute)
	g := &linesGitHub{contents: 200, hits: map[string]int{}, jobs: map[string][]ghLineJob{}}
	g.serve(t, r)
	githubAPI = "http://127.0.0.1:1" // nothing listens
	v, err := r.linesView(*r.now)
	if err != nil || len(v.Lines) != 1 {
		t.Fatal(err, v)
	}
	l := v.Lines[0]
	if l.Error == "" || len(l.Stations) != 1 || l.Stations[0].Name != "Build" || l.Stations[0].Status != "waiting" {
		t.Errorf("line %+v", l)
	}
	// and it is not asked again at every look: GitHub comes back, the
	// failure is kept until linesLive
	githubAPI = g.url
	*r.now = r.now.Add(10 * time.Second)
	_, _ = r.linesView(*r.now)
	if n := g.count("/repos/o/r/actions/runs/7/jobs"); n != 0 {
		t.Errorf("asked again %d times within %s of a failure", n, linesLive)
	}
	*r.now = r.now.Add(linesLive)
	if v, _ := r.linesView(*r.now); g.count("/repos/o/r/actions/runs/7/jobs") != 1 || v.Lines[0].Error != "" {
		t.Errorf("not asked again after %s: %+v", linesLive, v.Lines[0])
	}
}

// The demo's lines: plausible runs through buildLine, a GitHub-hosted job
// among pumasi's, and one workflow whose file is taken as unreadable.
func TestDemoLines(t *testing.T) {
	now := time.Date(2026, 11, 27, 7, 0, 0, 0, time.UTC)
	v := NewDemo(1).view(1740, now).lines()
	if len(v.Lines) != linesRuns {
		t.Fatalf("%d lines", len(v.Lines))
	}
	var hosted, pumasi, deep, release bool
	for _, l := range v.Lines {
		for _, s := range l.Stations {
			deep = deep || s.Depth >= 2
			for _, j := range s.Jobs {
				hosted = hosted || j.Runner != "" && !j.Pumasi
				pumasi = pumasi || j.Pumasi && j.Host != ""
			}
		}
		release = release || l.Workflow == "Release" && len(l.Stations) == 2 && l.Stations[1].Depth == 1
	}
	if !hosted || !pumasi || !deep || !release {
		t.Errorf("hosted %v pumasi %v deep %v release %v", hosted, pumasi, deep, release)
	}
}
