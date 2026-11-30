package controller

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"

	"github.com/midagedev/pumasi/internal/api"
	"github.com/midagedev/pumasi/internal/decide"
)

// What placement counted a host's runners at goes to its agent with a start.
func TestHostHolds(t *testing.T) {
	s := decide.Snapshot{Runners: []decide.Runner{
		{Name: "a", Host: "h1", CPUs: 1.1, MemBytes: 3 << 30, State: "busy"},
		{Name: "b", Host: "h1", CPUs: 1.1, MemBytes: 6 << 30, State: "idle"},
		{Name: "c", Host: "h2", CPUs: 2, MemBytes: 1 << 30, State: "busy"},
		{Name: "over", Host: "h1", CPUs: 1, MemBytes: 1 << 30, State: "busy", Container: "exited"}, // holds nothing
		{Name: "unsized", Host: "h1", State: "starting"},                                           // the agent keeps what it started it with
	}}
	got := hostHolds(s)
	want := map[string][]api.Hold{
		"h1": {{Name: "a", CPUs: 1.1, MemBytes: 3 << 30}, {Name: "b", CPUs: 1.1, MemBytes: 6 << 30}},
		"h2": {{Name: "c", CPUs: 2, MemBytes: 1 << 30}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("holds %+v", got)
	}
}

func TestLaunchTellsTheAgentWhatRunnersHold(t *testing.T) {
	r := newRig(t)
	var sent api.StartRequest
	see := func(w http.ResponseWriter, q *http.Request) bool {
		if q.Method == http.MethodPost {
			b, _ := io.ReadAll(q.Body)
			_ = json.Unmarshal(b, &sent)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
			return true
		}
		return false
	}
	r.answer.Store(&see)
	holds := []api.Hold{{Name: "small-h1-aaaa", CPUs: 1, MemBytes: 1 << 30}}
	r.start(context.Background(), decide.Start{Class: "small", Host: "h1"}, *r.now, holds)
	r.starts.Wait()
	if !reflect.DeepEqual(sent.Holds, holds) {
		t.Fatalf("the start request carried holds %+v", sent.Holds)
	}
}
