//go:build darwin || linux

package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/midagedev/pumasi/internal/join"
	"github.com/midagedev/pumasi/internal/remote"
)

func TestMain(m *testing.M) {
	remote.Inner(os.Args[1:])                            // the hosts start themselves
	if len(os.Args) == 2 && os.Args[1] == "serve-here" { // what a run of TestAPortOfARun is
		_ = http.ListenAndServe("127.0.0.1:"+os.Getenv("PUMASI_PORT"), http.FileServer(http.Dir(".")))
		os.Exit(1)
	}
	os.Exit(m.Run())
}

type rig struct {
	t     *testing.T
	dir   string
	hub   *Hub
	addr  string
	srv   *httptest.Server
	state string
}

func newRig(t *testing.T) *rig {
	t.Parallel()
	r := &rig{t: t, dir: t.TempDir(), state: t.TempDir()}
	r.up("127.0.0.1:0")
	return r
}

func (r *rig) up(addr string) (stop func()) {
	h, err := New(r.dir, r.t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		r.t.Fatal(err)
	}
	for range 50 { // another test's connection may have the port for a moment
		if r.addr, err = h.Listen(addr); err == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	r.hub, r.srv = h, httptest.NewServer(h.Handler())
	srv := r.srv
	stop = func() { cancel(); srv.CloseClientConnections(); srv.Close(); <-done }
	r.t.Cleanup(stop)
	return stop
}

// host joins one with n checkouts per repository.
func (r *rig) host(name string, n int) {
	r.t.Helper()
	id, err := join.LoadIdentity(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	hc := join.HostConfig{Hub: r.addr, Pin: id.Pin, Name: name, Kind: "server"}
	hc.ID, hc.Secret = join.NewHostID()
	token, _ := join.NewToken(r.dir, "", 1, time.Hour)
	if err := hc.Register(context.Background(), token, false); err != nil {
		r.t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	h := &remote.Host{Root: r.t.TempDir(), Slots: n, OpenHome: true, Log: log}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go h.Loop(ctx)
	go func() { (&join.Host{Config: hc, Handler: idle(h.Handler()), Log: log}).Run(ctx); close(done) }()
	r.t.Cleanup(func() { h.StopAll(); cancel(); <-done; time.Sleep(50 * time.Millisecond) })
}

// idle hides what else runs on the machine the test is on: a busy one would
// rightly be given nothing.
func idle(api http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/state" {
			api.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, r)
		var s remote.State
		_ = json.Unmarshal(rec.Body.Bytes(), &s)
		s.CPUs, s.Mem, s.OthersCPU, s.OthersMem, s.Pressure, s.Closed, s.DiskFree = 8, 16*g, 0, 0, nil, "", 100*g
		_ = json.NewEncoder(w).Encode(s)
	})
}

func repo(t *testing.T) string {
	dir := t.TempDir()
	cmd := exec.Command("sh", "-ec", `git init -q .; echo one >a; git add a; git -c user.name=a -c user.email=a@b commit -qm x`)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return dir
}

// place asks and returns the lines as they come.
func (r *rig) place(n Need) (<-chan Placed, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	b, _ := json.Marshal(n)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, r.srv.URL+"/place", bytes.NewReader(b))
	out := make(chan Placed, 16)
	go func() {
		defer close(out)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		for d := json.NewDecoder(resp.Body); ; {
			var p Placed
			if d.Decode(&p) != nil {
				return
			}
			out <- p
		}
	}()
	return out, cancel
}

func (r *rig) next(c <-chan Placed) Placed {
	r.t.Helper()
	select {
	case p := <-c:
		return p
	case <-time.After(15 * time.Second):
		r.t.Fatal("no answer")
		return Placed{}
	}
}

// placed waits for a host.
func (r *rig) placed(c <-chan Placed) Placed {
	r.t.Helper()
	for {
		p := r.next(c)
		if p.Error != "" || (p.Wait == "" && p.Host == "") {
			r.t.Fatalf("%+v", p)
		}
		if p.Host != "" {
			return p
		}
	}
}

func (r *rig) start(dir string, argv ...string) (host string, st remote.Started) {
	r.t.Helper()
	ctx := context.Background()
	s, err := remote.Take(ctx, dir, r.state, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	n := Need{Repo: s.Repo, Worktree: s.Worktree, Key: Key(argv)}
	c, release := r.place(n)
	defer release()
	p := r.placed(c)
	cl := &remote.Client{HTTP: http.DefaultClient, Base: r.srv.URL + "/on/" + p.Host}
	if _, err := cl.Send(ctx, s); err != nil {
		r.t.Fatal(err)
	}
	st, err = cl.Start(ctx, remote.StartRequest{Repo: s.Repo, Worktree: s.Worktree, Commit: s.Commit, Argv: argv, Key: n.Key, CPUs: p.Size.CPUs, Mem: p.Size.Mem})
	if err != nil {
		r.t.Fatal(err)
	}
	return p.Host, st
}

func (r *rig) follow(id string) (int, string) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	code, err := (&remote.Client{HTTP: http.DefaultClient, Base: r.srv.URL}).Follow(ctx, id, &out, io.Discard, func(error) {})
	if err != nil {
		r.t.Fatal(err)
	}
	return code, out.String()
}

func TestRunsWaitsAndLearns(t *testing.T) {
	r, dir := newRig(t), repo(t)
	c, _ := r.place(Need{Repo: "x"})
	if p := r.next(c); !strings.Contains(p.Error, "no host has joined") {
		t.Fatalf("%+v", p)
	}
	r.host("one", 1)
	host, st := r.start(dir, "sh", "-c", "cat a; sleep 3; exit 5")
	if host != "one" {
		t.Fatal(host)
	}
	s, _ := remote.Take(context.Background(), dir, r.state, nil)
	// Its only checkout is in use: the next one waits, says why, and gets it.
	c, release := r.place(Need{Repo: s.Repo, Worktree: s.Worktree, Key: "x"})
	if p := r.next(c); !strings.Contains(p.Wait, "one: all 1 checkouts") {
		t.Errorf("%+v", p)
	}
	if code, out := r.follow(st.ID); code != 5 || out != "one\n" {
		t.Errorf("%d %q", code, out)
	}
	if p := r.placed(c); p.Host != "one" {
		t.Errorf("%+v", p)
	}
	// It holds the place without having started anything, until it lets go.
	c2, release2 := r.place(Need{Repo: s.Repo, Worktree: s.Worktree, Key: "x"})
	defer release2()
	if p := r.next(c2); p.Wait == "" {
		t.Errorf("a held place was given away: %+v", p)
	}
	release()
	r.placed(c2)

	r.hub.mu.Lock()
	est := r.hub.estimate(Need{Repo: s.Repo, Key: Key([]string{"sh", "-c", "cat a; sleep 3; exit 5"})})
	r.hub.mu.Unlock()
	if est.CPUs > 1 || est.Mem > g || est.Mem == 0 {
		t.Errorf("a command that slept is taken for %+v", est)
	}
	c, _ = r.place(Need{Repo: s.Repo, OS: "plan9"})
	if p := r.next(c); p.Error == "" {
		t.Errorf("%+v", p)
	}
}

func TestTheHubMayRestart(t *testing.T) {
	r, dir := newRig(t), repo(t)
	r.host("one", 2)
	_, st := r.start(dir, "sh", "-c", "echo a; sleep 3; echo b; exit 6")
	r.hub.join.Close()
	r.srv.CloseClientConnections()
	r.srv.Close()
	r.up(r.addr) // another process on the same directory and port
	if code, out := r.follow(st.ID); code != 6 || out != "a\nb\n" {
		t.Errorf("%d %q", code, out)
	}
	if rs := r.hub.runs(); len(rs) != 1 || rs[0].Host != "one" {
		t.Errorf("%+v", rs)
	}
}

func TestAProgramNoHostHas(t *testing.T) {
	r := newRig(t)
	r.host("one", 1)
	c, release := r.place(Need{Repo: "x", Tools: []string{"sh"}})
	r.placed(c)
	release()
	c, _ = r.place(Need{Repo: "x", Tools: []string{"sh", "no-such-program"}})
	if p := r.next(c); !strings.Contains(p.Error, "one: has no no-such-program") {
		t.Errorf("%+v", p)
	}
}

func TestTimesByHost(t *testing.T) {
	h := &Hub{times: map[string]map[string][]float64{}}
	ok, bad := 0, 1
	run := func(host string, sec float64, exit *int) {
		h.time(host, remote.Run{Repo: "r", Argv: []string{"cargo", "test"}, MainSec: sec, Exit: exit})
	}
	for _, s := range []float64{90, 100, 110} {
		run("slow", s, &ok)
	}
	run("fast", 20, &ok)
	run("fast", 6, &bad)
	n := Need{Repo: "r", Cmd: Exact("", "", []string{"cargo", "test"})}
	if got := h.secs(n); len(got) != 1 || got["slow"] != 100 {
		t.Errorf("%v", got) // one run says too little, and a failed one nothing
	}
	run("fast", 30, &ok)
	if got := h.secs(n); got["fast"] != 30 {
		t.Errorf("%v", got)
	}
	if got := h.secs(Need{Repo: "r", Cmd: Exact("sub", "", []string{"cargo", "test"})}); len(got) != 0 {
		t.Errorf("of another command: %v", got)
	}
}

// A server in a run is reached through the hub and the host's connection.
func TestAPortOfARun(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r, dir := newRig(t), repo(t)
	r.host("one", 1)
	_, st := r.start(dir, exe, "serve-here")
	c := &remote.Client{HTTP: http.DefaultClient, Base: r.srv.URL}
	for range 2 {
		conn, err := c.Port(context.Background(), st.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET /a HTTP/1.0\r\n\r\n")
		b, _ := io.ReadAll(conn)
		conn.Close()
		if !strings.HasSuffix(string(b), "\r\n\r\none\n") {
			t.Errorf("%q", b)
		}
	}
	for n, why := range map[int]string{1: "nothing listens", 10: "bad port", -1: "bad port"} {
		if conn, err := c.Port(context.Background(), st.ID, n); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%d: %v %v", n, conn, err)
		}
	}
	_ = c.Stop(context.Background(), st.ID)
	r.follow(st.ID)
	if _, err := c.Port(context.Background(), st.ID, 0); err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Error(err)
	}
}

// A host may say what it likes; it must not spoil what is known of the others.
func TestAbsurdFiguresAreNotLearned(t *testing.T) {
	h, err := New(t.TempDir(), t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	now, zero := time.Now(), 0
	ok := remote.Run{ID: "r-1", Repo: "aa", Key: "x", EndedAt: &now, Exit: &zero, CPUSec: 4, BusySec: 2, MainSec: 2}
	for i, spoil := range []func(*remote.Run){
		func(r *remote.Run) { r.CPUSec, r.BusySec = 1e308, 1e-9 },
		func(r *remote.Run) { r.CPUSec = -1 },
		func(r *remote.Run) { r.MemPeak = -1 },
		func(r *remote.Run) { r.MainSec = 1e300 },
	} {
		bad := ok
		if spoil(&bad); h.learn(bad) {
			t.Errorf("%d was learned", i)
		}
	}
	if !h.learn(ok) {
		t.Error("a usual run was not")
	}
}
