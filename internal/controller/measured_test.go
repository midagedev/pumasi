package controller

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/api"
	"github.com/midagedev/pumasi/internal/config"
	"github.com/midagedev/pumasi/internal/ledger"
	"github.com/midagedev/pumasi/internal/size"
)

// The margin comes off once. A start keeps the estimate with its margin in
// the ledger; what a measured runner counts on a cpu budget is taken from
// that row each round, the margin off: never off a figure already without it.
func TestMeasuredCoresTakeTheMarginOffOnce(t *testing.T) {
	r := newRig(t)
	k := ledger.KeyOf("o/r", "o/r/.github/workflows/ci.yml", "build")
	r.ag.Sample(context.Background())
	r.classes[0].cfg.OS = r.ag.Snapshot().OS
	if err := r.ledger.InsertRunner("small-h1-old", "small", r.classes[0].cfg.Platform(), "h1", *r.now, size.Estimate{CPUs: 1, MemBytes: gbs}); err != nil {
		t.Fatal(err)
	}
	r.finished("small-h1-old", k, 0.5, 2*gbs, 0) // 0.5 cores measured: 0.6 with the margin
	if err := r.ledger.UpsertDemand(ledger.Job{ID: "j2", Class: "small", Repo: k.Repo, Workflow: k.Workflow + "@refs/heads/x", Name: k.Job}, *r.now); err != nil {
		t.Fatal(err)
	}
	r.Evaluate(context.Background())
	r.starts.Wait()
	live, err := r.ledger.LiveRunners()
	if err != nil || len(live) != 1 {
		t.Fatalf("live runners %+v (%v)", live, err)
	}
	lr := live[0]
	if lr.EstCPUs != 0.6 || lr.EstRuns != 1 {
		t.Fatalf("the ledger holds %gcpu from %d runs, want 0.6 (the estimate, margin on) from 1", lr.EstCPUs, lr.EstRuns)
	}
	// Each round reads the row again: the same 0.5, however many rounds.
	for range 3 {
		if m := size.MeasuredCPUs(size.Estimate{CPUs: lr.EstCPUs, Runs: lr.EstRuns}, 0); math.Abs(m-0.5) > 1e-9 {
			t.Fatalf("measured %g, want 0.5", m)
		}
	}
}

// The status holds what placement counts: on a host with a cpu budget and
// no cpu pressure to show, a measured runner's cores without the margin; on
// one that shows cpu pressure, the estimate as it is.
func TestStatusHoldsMeasuredCores(t *testing.T) {
	l, err := ledger.Open(filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	now := time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC)
	if err := l.InsertRunner("mac-r", "macos", "macos/native", "mac", now, size.Estimate{CPUs: 5.4, MemBytes: 4 * gbs, Runs: 3}); err != nil {
		t.Fatal(err)
	}
	h := config.Host{Name: "mac"}
	h.Budget.CPUs, h.Budget.Memory = 8, config.Bytes(24*gbs)
	cfg := &config.Config{Hosts: []config.Host{h}, Classes: []config.Class{{Name: "macos", OS: "macos", CPUs: 2, Memory: config.Bytes(4 * gbs)}}}
	held := func(snap *api.Snapshot) float64 {
		t.Helper()
		st, err := CollectState(cfg, l, Status{Hosts: map[string]*api.Snapshot{"mac": snap}}, true, now)
		if err != nil || len(st.Runners) != 1 {
			t.Fatalf("state %+v (%v)", st.Runners, err)
		}
		return st.Runners[0].HeldCPUs
	}
	if c := held(&api.Snapshot{OS: "macos", CPUs: 10, MemBytes: 32 * gbs}); math.Abs(c-4.5) > 1e-9 {
		t.Errorf("no cpu pressure shown: holds %g, want 4.5 (5.4 without the margin)", c)
	}
	if c := held(&api.Snapshot{OS: "linux", CPUs: 10, MemBytes: 32 * gbs, PSI: map[string]float64{"cpu": 3}}); c != 5.4 {
		t.Errorf("cpu pressure shown: holds %g, want 5.4", c)
	}
}
