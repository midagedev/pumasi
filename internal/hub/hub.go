//go:build darwin || linux

// Package hub is `pumasi up`: the one place the command line asks. It keeps
// the hosts' connections, picks the host for each command, and learns from
// what finished runs used. The hosts keep everything about the runs
// themselves, so a hub that ends loses nothing.
package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/midagedev/pumasi/internal/join"
	"github.com/midagedev/pumasi/internal/remote"
	"github.com/midagedev/pumasi/internal/size"
)

// HostInfo is one host of GET /hosts.
type HostInfo struct {
	Name      string        `json:"name"`
	Kind      string        `json:"kind"` // server | desktop
	Connected bool          `json:"connected"`
	Since     *time.Time    `json:"since,omitempty"` // connected, or not, since
	Why       string        `json:"why,omitempty"`   // why it is not connected, or takes nothing now
	Note      string        `json:"note,omitempty"`
	MaxCPUs   float64       `json:"maxCpus,omitempty"`
	MaxMem    int64         `json:"maxMem,omitempty"`
	State     *remote.State `json:"state,omitempty"` // as last heard
}

// RunInfo is one run of GET /runs.
type RunInfo struct {
	remote.Run
	Host string `json:"host"`
}

// Placed is a line of the answer to POST /place. Lines with Wait come while
// there is no room, each time the reason changes; the one with Host is the
// last. The place is kept for as long as the request is open.
type Placed struct {
	Wait string        `json:"wait,omitempty"`
	Host string        `json:"host,omitempty"`
	Size size.Estimate `json:"size,omitzero"`
	// Error: no host will ever take it as it stands.
	Error string `json:"error,omitempty"`
}

// Waiting is one command of GET /waiting, in the order they are looked at.
type Waiting struct {
	Need  Need      `json:"need"`
	Since time.Time `json:"since"`
	Why   string    `json:"why"`
}

type Hub struct {
	dir  string
	join *join.Server
	log  *slog.Logger

	mu      sync.Mutex
	hosts   map[string]*host // by member id
	waiting []*waiter
	sizes   map[string][]learned            // by repo, then Key
	times   map[string]map[string][]float64 // seconds the newest runs took, by repo and Need.Cmd, then host
	kick    chan struct{}
}

type learned struct {
	Run string `json:"run"`
	size.Sample
}

type host struct {
	m      join.Member
	peer   *join.Peer
	proxy  *httputil.ReverseProxy
	client *http.Client
	state  *remote.State
	held   map[*waiter]Need
	lacks  map[string]bool
	asking sync.Mutex
}

type waiter struct {
	need  Need
	est   size.Estimate
	since time.Time
	why   string
	out   chan Placed // of one; the newest answer
}

// digits is what changes in a reason that stays the same.
var digits = regexp.MustCompile(`, seen for [0-9.a-z]+|[0-9.]+[a-z]*`)

// longWait: a command that waited this long keeps the hosts it could use
// from the ones that came after it.
const longWait = 2 * time.Minute

func New(dir, dist string, log *slog.Logger) (*Hub, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	h := &Hub{dir: dir, log: log, join: join.NewServer(dir, dist, log), hosts: map[string]*host{}, sizes: map[string][]learned{}, times: map[string]map[string][]float64{}, kick: make(chan struct{}, 1)}
	if b, err := os.ReadFile(h.sizesPath()); err == nil {
		if err := json.Unmarshal(b, &h.sizes); err != nil {
			log.Warn("the learned sizes are unreadable; starting without", "err", err)
		}
	}
	if b, err := os.ReadFile(h.timesPath()); err == nil {
		if err := json.Unmarshal(b, &h.times); err != nil {
			log.Warn("the learned times are unreadable; starting without", "err", err)
		}
	}
	h.join.Changed = func() { h.sync(); h.wake() }
	h.sync()
	return h, nil
}

func (h *Hub) sizesPath() string { return filepath.Join(h.dir, "sizes.json") }
func (h *Hub) timesPath() string { return filepath.Join(h.dir, "times.json") }

// Listen opens the port the hosts dial.
func (h *Hub) Listen(addr string) (string, error) {
	a, err := h.join.Listen(addr)
	if err != nil {
		return "", err
	}
	return a.String(), nil
}

// Run asks the hosts for their state and serves the waiting line until ctx ends.
func (h *Hub) Run(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	defer h.join.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, x := range h.list() {
				go h.ask(ctx, x)
			}
		case <-h.kick:
		}
		h.evaluate()
	}
}

func (h *Hub) wake() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

func (h *Hub) list() []*host {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*host, 0, len(h.hosts))
	for _, x := range h.hosts {
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b *host) int { return strings.Compare(a.m.Name, b.m.Name) })
	return out
}

// member is who x is now: it may join again under another name. Not for callers that hold mu.
func (h *Hub) member(x *host) join.Member {
	h.mu.Lock()
	defer h.mu.Unlock()
	return x.m
}

// sync makes the hosts follow the members.
func (h *Hub) sync() {
	members := h.join.Members()
	h.mu.Lock()
	defer h.mu.Unlock()
	is := map[string]bool{}
	for _, m := range members {
		is[m.ID] = true
		if x := h.hosts[m.ID]; x != nil {
			x.m = m // it may have joined again with another name or limit
			continue
		}
		p := h.join.Peer(m.ID)
		tr := &http.Transport{DialContext: p.Dial, DisableKeepAlives: true}
		h.hosts[m.ID] = &host{m: m, peer: p, held: map[*waiter]Need{}, lacks: map[string]bool{}, client: &http.Client{Transport: tr, Timeout: 20 * time.Second},
			proxy: &httputil.ReverseProxy{Transport: tr, FlushInterval: -1, ErrorLog: slog.NewLogLogger(h.log.Handler(), slog.LevelDebug),
				Rewrite: func(r *httputil.ProxyRequest) { r.Out.URL.Scheme, r.Out.URL.Host = "http", "host" },
				ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
					http.Error(w, err.Error(), http.StatusBadGateway)
				}}}
	}
	for id := range h.hosts {
		if !is[id] {
			delete(h.hosts, id)
		}
	}
}

// ask reads a host's state and learns from the runs that ended there.
func (h *Hub) ask(ctx context.Context, x *host) {
	if !x.peer.Link().Connected || !x.asking.TryLock() {
		return
	}
	defer x.asking.Unlock()
	h.read(ctx, x)
}

// refresh asks every host now, for an answer someone reads. A slow one is
// shown as last heard.
func (h *Hub) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, x := range h.list() {
		wg.Go(func() { h.ask(ctx, x) })
	}
	wg.Wait()
}

func (h *Hub) read(ctx context.Context, x *host) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://host/v1/state", nil)
	resp, err := x.client.Do(req)
	if err != nil {
		h.log.Debug("ask host", "host", h.member(x).Name, "err", err)
		return
	}
	defer resp.Body.Close()
	var s remote.State
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&s); err != nil || resp.StatusCode != http.StatusOK {
		h.log.Warn("the host's state is unreadable", "host", h.member(x).Name, "status", resp.Status, "err", err)
		return
	}
	if (s.OS != "linux" && s.OS != "macos") || remote.ArchName(s.Arch) != s.Arch { // directories are named after them
		h.log.Warn("the host is of no known system", "host", h.member(x).Name, "os", s.OS, "arch", s.Arch)
		return
	}
	h.mu.Lock()
	x.state = &s
	news := false
	for _, r := range s.Runs {
		if h.learn(r) {
			h.time(x.m.Name, r)
			news = true
		}
	}
	if news {
		h.saveSizes()
	}
	h.mu.Unlock()
	h.wake()
}

func sizeKey(repo, key string) string { return repo + " " + key }

// learn takes a finished run once. Callers hold mu.
func (h *Hub) learn(r remote.Run) bool {
	secs := r.BusySec
	// A run that was stopped or never got going says nothing of what it needs.
	if r.EndedAt == nil || r.Exit == nil || *r.Exit > 125 || r.Key == "" || secs <= 0 || r.CPUSec == 0 {
		return false
	}
	one := size.Sample{CPUs: r.CPUSec / secs, Mem: r.MemPeak, Sec: r.MainSec}
	if !(one.CPUs >= 0 && one.CPUs <= 1e4 && one.Mem >= 0 && one.Mem <= 1<<50 && one.Sec >= 0 && one.Sec <= 1e8) { // no machine is like that
		return false
	}
	k := sizeKey(r.Repo, r.Key)
	runs := h.sizes[k]
	if slices.ContainsFunc(runs, func(l learned) bool { return l.Run == r.ID }) {
		return false
	}
	// Hosts tell of runs for a week: one that has left the window is older than those in it.
	if len(runs) == size.Window && !newer(h.seen(k), r) {
		return false
	}
	runs = append(runs, learned{Run: r.ID, Sample: one})
	h.sizes[k] = runs[max(0, len(runs)-size.Window):]
	return true
}

const (
	timesKept  = 5    // of a command on a host
	timesAlike = 2    // from this many on they say something
	timesMost  = 2000 // commands
)

// time notes how long a run took on its host. Callers hold mu.
func (h *Hub) time(host string, r remote.Run) {
	if r.MainSec < 5 || r.Exit == nil || *r.Exit != 0 { // too short to tell, or it broke off
		return
	}
	k := sizeKey(r.Repo, Exact(r.Dir, r.First, r.Argv))
	if h.times[k] == nil {
		for old := range h.times {
			if len(h.times) < timesMost {
				break
			}
			delete(h.times, old)
		}
		h.times[k] = map[string][]float64{}
	}
	l := append(h.times[k][host], r.MainSec)
	h.times[k][host] = l[max(0, len(l)-timesKept):]
}

// secs is how long n took on each host that ran it often enough, half the times. Callers hold mu.
func (h *Hub) secs(n Need) map[string]float64 {
	out := map[string]float64{}
	for host, l := range h.times[sizeKey(n.Repo, n.Cmd)] {
		if len(l) >= timesAlike {
			l = slices.Sorted(slices.Values(l))
			out[host] = l[len(l)/2]
		}
	}
	return out
}

// seen is when the newest run learned under k ended, as far as hosts still know.
func (h *Hub) seen(k string) time.Time {
	var at time.Time
	ids := h.sizes[k]
	for _, x := range h.hosts {
		if x.state == nil {
			continue
		}
		for _, r := range x.state.Runs {
			if r.EndedAt != nil && r.EndedAt.After(at) && slices.ContainsFunc(ids, func(l learned) bool { return l.Run == r.ID }) {
				at = *r.EndedAt
			}
		}
	}
	return at
}

func newer(than time.Time, r remote.Run) bool { return r.EndedAt.After(than) }

func (h *Hub) saveSizes() {
	for p, v := range map[string]any{h.sizesPath(): h.sizes, h.timesPath(): h.times} {
		b, err := json.Marshal(v)
		if err == nil {
			err = os.WriteFile(p+".tmp", b, 0o600)
		}
		if err == nil {
			err = os.Rename(p+".tmp", p)
		}
		if err != nil {
			h.log.Warn("save what was learned", "err", err)
		}
	}
}

// estimate is what n is expected to use. Callers hold mu.
func (h *Hub) estimate(n Need) size.Estimate {
	samples := func(ls []learned) (out []size.Sample) {
		for _, l := range ls {
			out = append(out, l.Sample)
		}
		return out
	}
	own := samples(h.sizes[sizeKey(n.Repo, n.Key)])
	var others []size.Sample
	for k, ls := range h.sizes {
		if strings.HasPrefix(k, n.Repo+" ") {
			others = append(others, samples(ls)...)
		}
	}
	e := size.Learn(own, others)
	if n.CPUs > 0 {
		e.CPUs, e.From = n.CPUs, "as asked"
	}
	if n.MemAsked {
		e.Mem, e.From = n.Mem, "as asked"
	}
	return e
}

func (h *Hub) views() []view {
	var vs []view
	for _, x := range h.hosts {
		ln := x.peer.Link()
		v := view{name: x.m.Name, desktop: x.m.Kind == "desktop", maxCPUs: x.m.CPUs, maxMem: x.m.Mem, connected: ln.Connected, why: ln.Why, state: x.state, lacks: maps.Clone(x.lacks)}
		if v.state != nil && ln.Connected && time.Since(v.state.At) > 5*time.Minute {
			v.connected, v.why = false, "it has not answered for minutes"
		}
		for _, n := range x.held {
			v.held = append(v.held, n)
		}
		vs = append(vs, v)
	}
	slices.SortFunc(vs, func(a, b view) int { return strings.Compare(a.name, b.name) })
	return vs
}

// evaluate goes through the waiting line, the oldest first.
func (h *Hub) evaluate() {
	h.mu.Lock()
	defer h.mu.Unlock()
	vs := h.views()
	// By class, and within one by time.
	slices.SortStableFunc(h.waiting, func(a, b *waiter) int { return a.need.Class - b.need.Class })
	var left []*waiter
	for _, w := range h.waiting {
		name, no := place(w.need, vs)
		if name != "" {
			for _, x := range h.hosts {
				if x.m.Name == name {
					x.held[w] = w.need
				}
			}
			i := slices.IndexFunc(vs, func(v view) bool { return v.name == name })
			vs[i].held = append(vs[i].held, w.need)
			w.tell(Placed{Host: name, Size: w.est})
			continue
		}
		if len(vs) == 0 {
			w.tell(Placed{Error: "no host has joined (`pumasi invite` prints the line to run on one)"})
			continue
		}
		if h := w.need.Host; h != "" && !slices.ContainsFunc(vs, func(v view) bool { return v.name == h }) {
			w.tell(Placed{Error: "no host is named " + h + " (`pumasi hosts` lists them)"})
			continue
		}
		if !slices.ContainsFunc(no, func(r refusal) bool { return !r.never }) {
			w.tell(Placed{Error: "no host can take it: " + reasons(no)})
			continue
		}
		if time.Since(w.since) > longWait {
			for _, r := range no {
				if r.room {
					i := slices.IndexFunc(vs, func(v view) bool { return v.name == r.host })
					vs[i].barred = true
				}
			}
		}
		w.why = reasons(slices.DeleteFunc(slices.Clone(no), func(r refusal) bool { return r.never && !r.tell }))
		w.tell(Placed{Wait: w.why})
		left = append(left, w)
	}
	h.waiting = left
}

func reasons(no []refusal) string {
	var out []string
	for _, r := range no {
		out = append(out, r.host+": "+r.why)
	}
	return strings.Join(out, "; ")
}

// tell replaces an answer nobody has read yet.
func (w *waiter) tell(p Placed) {
	select {
	case <-w.out:
	default:
	}
	w.out <- p
}

// forget takes w out of the line and gives back the place it held.
func (h *Hub) forget(w *waiter) {
	h.mu.Lock()
	h.waiting = slices.DeleteFunc(h.waiting, func(x *waiter) bool { return x == w })
	var at *host
	for _, x := range h.hosts {
		if _, ok := x.held[w]; ok {
			at = x
		}
	}
	h.mu.Unlock()
	if at == nil {
		return
	}
	// The run it was held for counts from now on: read it before the place is given back.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	at.asking.Lock()
	h.read(ctx, at)
	at.asking.Unlock()
	h.mu.Lock()
	delete(at.held, w)
	h.mu.Unlock()
	h.wake()
}

// Handler is what the command line talks to, on a socket only this user can open.
func (h *Hub) Handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("GET /hosts", func(w http.ResponseWriter, _ *http.Request) { h.refresh(); reply(w, h.Hosts()) })
	mux.HandleFunc("GET /runs", func(w http.ResponseWriter, _ *http.Request) { h.refresh(); reply(w, h.runs()) })
	mux.HandleFunc("GET /waiting", func(w http.ResponseWriter, _ *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		out := []Waiting{}
		for _, x := range h.waiting {
			out = append(out, Waiting{Need: x.need, Since: x.since, Why: x.why})
		}
		reply(w, out)
	})
	mux.HandleFunc("DELETE /hosts/{name}", func(w http.ResponseWriter, r *http.Request) {
		for _, x := range h.list() {
			if h.member(x).Name == r.PathValue("name") {
				h.join.Forget(h.member(x).ID)
				reply(w, struct{}{})
				return
			}
		}
		http.Error(w, "no such host", http.StatusNotFound)
	})
	mux.HandleFunc("POST /place", h.place)
	// A host's own API, by the host's name.
	mux.HandleFunc("/on/{name}/", func(w http.ResponseWriter, r *http.Request) {
		for _, x := range h.list() {
			if h.member(x).Name == r.PathValue("name") {
				http.StripPrefix("/on/"+h.member(x).Name, x.proxy).ServeHTTP(w, r)
				return
			}
		}
		http.Error(w, "no such host", http.StatusNotFound)
	})
	// A run's, wherever it is.
	mux.HandleFunc("/v1/run/{id}/", func(w http.ResponseWriter, r *http.Request) {
		x, err := h.where(r.Context(), r.PathValue("id"))
		if err != nil {
			code := http.StatusNotFound
			if errors.Is(err, errNotAll) {
				code = http.StatusServiceUnavailable
			}
			http.Error(w, err.Error(), code)
			return
		}
		x.proxy.ServeHTTP(w, r)
	})
	return mux
}

var errNotAll = errors.New("not every host is connected")

// where finds the host of a run.
func (h *Hub) where(ctx context.Context, id string) (*host, error) {
	find := func() *host {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, x := range h.hosts {
			if x.state != nil && slices.ContainsFunc(x.state.Runs, func(r remote.Run) bool { return r.ID == id }) {
				return x
			}
		}
		return nil
	}
	if x := find(); x != nil {
		return x, nil
	}
	var away []string
	for _, x := range h.list() { // it may have started since they were last asked
		if !x.peer.Link().Connected {
			away = append(away, h.member(x).Name)
			continue
		}
		x.asking.Lock()
		h.read(ctx, x)
		x.asking.Unlock()
	}
	if x := find(); x != nil {
		return x, nil
	}
	if len(away) > 0 {
		return nil, fmt.Errorf("no connected host knows %s; %w: %s", id, errNotAll, strings.Join(away, ", "))
	}
	return nil, fmt.Errorf("no host knows %s (finished runs are kept for a week)", id)
}

// findTools asks every host whether it has the programs. One that does not
// answer is taken to have them: the command then says so itself.
func (h *Hub) findTools(ctx context.Context, names []string) {
	if len(names) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	q := url.Values{"name": names}.Encode()
	var wg sync.WaitGroup
	for _, x := range h.list() {
		if !x.peer.Link().Connected {
			continue
		}
		wg.Go(func() {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://host/v1/has?"+q, nil)
			var a remote.Has
			if resp, err := x.client.Do(req); err == nil {
				if resp.StatusCode == http.StatusOK {
					_ = json.NewDecoder(resp.Body).Decode(&a)
				}
				resp.Body.Close()
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			for _, n := range names {
				if x.lacks[n] = slices.Contains(a.Lacks, n); !x.lacks[n] {
					delete(x.lacks, n)
				}
			}
		})
	}
	wg.Wait()
}

func (h *Hub) place(w http.ResponseWriter, r *http.Request) {
	var n Need
	if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	h.findTools(r.Context(), n.Tools)
	h.mu.Lock()
	n.secs = h.secs(n)
	est := h.estimate(n)
	n.CPUs, n.Mem = est.CPUs, est.Mem
	if n.MemAsked && n.CPUs == 0 {
		n.CPUs = size.First.CPUs
	}
	me := &waiter{need: n, est: est, since: time.Now(), out: make(chan Placed, 1)}
	h.waiting = append(h.waiting, me)
	h.mu.Unlock()
	defer h.forget(me)
	h.wake()
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	last, said := "", time.Time{}
	for {
		select {
		case <-r.Context().Done():
			return
		case p := <-me.out:
			// Only its numbers changed: said again once a minute.
			if what := digits.ReplaceAllString(p.Wait, ""); p.Wait != "" && what == last && time.Since(said) < time.Minute {
				continue
			} else {
				last, said = what, time.Now()
			}
			if enc.Encode(p) != nil || rc.Flush() != nil || p.Error != "" {
				return
			}
			if p.Host != "" {
				<-r.Context().Done() // the place is kept until the client lets go
				return
			}
		}
	}
}

// Hosts is every host with what it would say to a small command now.
func (h *Hub) Hosts() []HostInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []HostInfo{}
	for _, v := range h.views() {
		i := HostInfo{Name: v.name, Kind: "server", Connected: v.connected, MaxCPUs: v.maxCPUs, MaxMem: v.maxMem, State: v.state}
		if v.desktop {
			i.Kind = "desktop"
		}
		if _, r := fits(Need{CPUs: 1, Mem: 1 << 30}, v); r != nil {
			i.Why = r.why
		}
		for _, x := range h.hosts {
			if x.m.Name == v.name {
				ln := x.peer.Link()
				at := ln.Since
				if !ln.Connected {
					at = ln.DroppedAt
				}
				if !at.IsZero() {
					i.Since = &at
				}
				if ln.Stay != "" {
					i.Note = "runs another build of pumasi and could not switch: " + ln.Stay
				}
			}
		}
		out = append(out, i)
	}
	return out
}

func (h *Hub) runs() []RunInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []RunInfo{}
	for _, x := range h.hosts {
		if x.state != nil {
			for _, r := range x.state.Runs {
				out = append(out, RunInfo{Run: r, Host: x.m.Name})
			}
		}
	}
	slices.SortFunc(out, func(a, b RunInfo) int { return a.StartedAt.Compare(b.StartedAt) })
	return out
}
