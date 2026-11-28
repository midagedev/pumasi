package controller

import (
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/api"
	"github.com/midagedev/pumasi/internal/config"
	"github.com/midagedev/pumasi/internal/decide"
)

// The state says a host's free cpu as placement counts it: on a server whose
// cores runners share, cpuOvercommit times the cores; on a desktop, once.
func TestHostFreeCountsSharedCores(t *testing.T) {
	cfg := &config.Config{CPUOvercommit: 1.5, PSICPUThreshold: 40}
	h := decide.Host{Kind: "server", CPUs: 32, MemBytes: 128 << 30, NonRunnerCPU: 2, KeepMem: 4 << 30, CPUPressureKnown: true}
	cpu, mem, share := hostFree(cfg, h, 40, 64<<30)
	if share != 1.5 || cpu != 6 || mem != 60<<30 {
		t.Fatalf("server: %v cpu %v mem share %v", cpu, mem, share)
	}
	h.Kind = "desktop"
	if cpu, _, share := hostFree(cfg, h, 20, 64<<30); share != 0 || cpu != 10 {
		t.Fatalf("desktop: %v cpu share %v", cpu, share)
	}
}

// The snapshot says how long a host has been over a pressure threshold
// without a break: 0 at the first look over, then the time since; a look
// under ends it.
func TestPressedForCountsWithoutABreak(t *testing.T) {
	r := newRig(t)
	r.cfg.PSIIOThreshold, r.cfg.PressureGrace = 50, 30*time.Second
	h := r.hosts[0]
	look := func(io float64, after time.Duration) time.Duration {
		*r.now = r.now.Add(after)
		h.snap = &api.Snapshot{CPUs: 8, MemBytes: 16 << 30, PSI: map[string]float64{"io": io}}
		s := r.decideSnapshot(*r.now, nil)
		if s.PressureGrace != 30*time.Second {
			t.Fatalf("grace %v", s.PressureGrace)
		}
		return s.Hosts[0].PressedFor
	}
	for i, c := range []struct {
		io    float64
		after time.Duration
		want  time.Duration
	}{{52, 0, 0}, {55, 10 * time.Second, 10 * time.Second}, {45, 30 * time.Second, 40 * time.Second}, {30, 10 * time.Second, 0}, {60, 10 * time.Second, 0}} {
		if got := look(c.io, c.after); got != c.want {
			t.Fatalf("look %d (io %v): pressed for %v, want %v", i, c.io, got, c.want)
		}
	}
}
