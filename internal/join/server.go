package join

import (
	"cmp"
	"context"
	"crypto/tls"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/yamux"
)

//go:embed join.sh
var joinScript string

// Member is a host that joined, as the hub remembers it across restarts.
type Member struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	CPUs       float64   `json:"cpus"`
	Mem        int64     `json:"mem"`
	SecretHash string    `json:"secretHash"`
	JoinedAt   time.Time `json:"joinedAt"`
	From       string    `json:"from"`
}

func membersPath(dir string) string { return filepath.Join(dir, "hosts.json") }

// ReadMembers lists the hosts that joined the hub keeping its state in dir.
func ReadMembers(dir string) []Member {
	var ms []Member
	if b, err := os.ReadFile(membersPath(dir)); err == nil {
		_ = json.Unmarshal(b, &ms)
	}
	return ms
}

// Server is the hub's side: the listener hosts connect to.
type Server struct {
	Dir  string // the hub's state directory: key pair, token, members
	Dist string // holds pumasi-<os>-<arch>, handed to hosts
	// Changed is called after a host joined, left, connected or dropped.
	Changed func()
	Log     *slog.Logger

	reg     sync.Mutex // one registration at a time
	mu      sync.Mutex
	members []Member
	peers   map[string]*Peer // by member id
	id      Identity
	srv     *http.Server
	version map[string]versionOf // by file path
}

type versionOf struct {
	mod  time.Time
	size int64
	sha  string
}

// NewServer loads the members of dir. It does not listen yet.
func NewServer(dir, dist string, log *slog.Logger) *Server {
	return &Server{Dir: dir, Dist: dist, Log: log, members: ReadMembers(dir), peers: map[string]*Peer{},
		version: map[string]versionOf{}, Changed: func() {}}
}

// Listen starts answering hosts on addr and returns the address it bound.
func (s *Server) Listen(addr string) (net.Addr, error) {
	id, err := LoadIdentity(s.Dir)
	if err != nil {
		return nil, err
	}
	pruneTokens(s.Dir, time.Now())
	// http/1.1 only: the session takes the connection over, which h2 cannot give.
	ln, err := tls.Listen("tcp", addr, &tls.Config{Certificates: []tls.Certificate{id.Cert},
		MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /join.sh", s.script(joinScript, "text/x-shellscript"))
	mux.HandleFunc("GET /dl/{file}", s.download)
	mux.HandleFunc("POST /v1/join", s.register)
	mux.HandleFunc("POST /v1/leave", s.leave)
	mux.HandleFunc("POST /v1/session", s.session)
	s.mu.Lock()
	s.id = id
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		IdleTimeout: 30 * time.Second, ConnState: (&strangers{}).state, ErrorLog: slog.NewLogLogger(discard{}, slog.LevelError)}
	s.mu.Unlock()
	go func() { _ = s.srv.Serve(ln) }()
	return ln.Addr(), nil
}

// strangers counts connections that are not a host's session yet, by address.
// Anyone who reaches the port can open one; no address may use up the hub.
type strangers struct {
	mu   sync.Mutex
	from map[string]int
	all  map[net.Conn]string
}

const strangersMost = 32 // of an address

func (s *strangers) state(c net.Conn, st http.ConnState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch st {
	case http.StateNew:
		if s.from == nil {
			s.from, s.all = map[string]int{}, map[net.Conn]string{}
		}
		ip, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		if s.from[ip]++; s.from[ip] > strangersMost {
			go c.Close()
		}
		s.all[c] = ip
	case http.StateHijacked, http.StateClosed:
		ip, ok := s.all[c]
		if !ok {
			return
		}
		delete(s.all, c)
		if s.from[ip]--; s.from[ip] <= 0 {
			delete(s.from, ip)
		}
	}
}

// discard drops the http server's own lines (TLS handshake noise from port scans).
type discard struct{}

func (discard) Enabled(context.Context, slog.Level) bool  { return false }
func (discard) Handle(context.Context, slog.Record) error { return nil }
func (d discard) WithAttrs([]slog.Attr) slog.Handler      { return d }
func (d discard) WithGroup(string) slog.Handler           { return d }

// Close stops listening and drops every session.
func (s *Server) Close() {
	s.mu.Lock()
	srv := s.srv
	peers := make([]*Peer, 0, len(s.peers))
	for _, p := range s.peers {
		peers = append(peers, p)
	}
	s.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	for _, p := range peers {
		p.drop(nil, "hub stopped")
	}
}

// Members is every host that joined, connected or not.
func (s *Server) Members() []Member {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.members)
}

// Peer is the live side of a member: its session when it has one.
func (s *Server) Peer(id string) *Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.peers[id]
	if p == nil {
		p = &Peer{up: make(chan struct{})}
		s.peers[id] = p
	}
	return p
}

// Forget removes a member: its secret no longer opens a session.
func (s *Server) Forget(id string) {
	s.mu.Lock()
	s.members = slices.DeleteFunc(s.members, func(m Member) bool { return m.ID == id })
	p := s.peers[id]
	delete(s.peers, id)
	err := s.save()
	s.mu.Unlock()
	if err != nil {
		s.Log.Error("join: save members", "err", err)
	}
	if p != nil {
		p.drop(nil, "host left")
	}
	s.Changed()
}

func (s *Server) save() error {
	b, err := json.MarshalIndent(s.members, "", "  ")
	if err != nil {
		return err
	}
	tmp := membersPath(s.Dir) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, membersPath(s.Dir))
}

func (s *Server) member(id string) (Member, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.members, func(m Member) bool { return m.ID == id })
	if i < 0 {
		return Member{}, false
	}
	return s.members[i], true
}

// The Host header ends up inside the script it asks for.
var hostHeaderRE = regexp.MustCompile(`^([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$`)

func (s *Server) script(text, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !hostHeaderRE.MatchString(r.Host) {
			http.Error(w, "bad Host header", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", contentType)
		// r.Host is the address this host reached the hub at; it keeps using it.
		_, _ = strings.NewReplacer("{{hub}}", r.Host, "{{pin}}", s.id.Pin).WriteString(w, text)
	}
}

// download serves /dl/pumasi-<os>-<arch> and the same name with .sha256.
func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	file, sum := strings.CutSuffix(r.PathValue("file"), ".sha256")
	goos, arch, ok := splitDist(file)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !sum {
		http.ServeFile(w, r, filepath.Join(s.Dist, file))
		return
	}
	v := s.wanted(goos, arch)
	if v == "" {
		http.NotFound(w, r)
		return
	}
	fmt.Fprintln(w, v)
}

// splitDist reads the system out of a dist file name.
func splitDist(file string) (goos, arch string, ok bool) {
	m := distRE.FindStringSubmatch(file)
	if m == nil || DistName(m[1], m[2]) != file {
		return "", "", false
	}
	return m[1], m[2], true
}

// wanted is the build the hub hands to hosts of a system ("" = it has none).
func (s *Server) wanted(goos, arch string) string {
	name := DistName(goos, arch)
	if name == "" {
		return ""
	}
	path := filepath.Join(s.Dist, name)
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	s.mu.Lock()
	v, ok := s.version[path]
	s.mu.Unlock()
	if ok && v.mod.Equal(fi.ModTime()) && v.size == fi.Size() {
		return v.sha
	}
	v = versionOf{mod: fi.ModTime(), size: fi.Size(), sha: FileVersion(path)}
	s.mu.Lock()
	s.version[path] = v
	s.mu.Unlock()
	return v.sha
}

// Names are typed at a prompt and shown in a table.
var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
var idRE = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var reg Registration
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&reg); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	switch {
	case !idRE.MatchString(reg.ID) || len(reg.Secret) < 16:
		http.Error(w, "bad host id or secret", http.StatusBadRequest)
		return
	case !nameRE.MatchString(reg.Name):
		http.Error(w, fmt.Sprintf("name %q: use letters, digits, '.', '_' or '-' (pass --name)", reg.Name), http.StatusBadRequest)
		return
	case reg.Kind != "server" && reg.Kind != "desktop":
		http.Error(w, "kind must be server or desktop", http.StatusBadRequest)
		return
	case reg.CPUs < 0 || reg.Mem < 0:
		http.Error(w, "--cpus and --mem must not be negative (leave them out to lend what is free)", http.StatusBadRequest)
		return
	}
	known, isMember := s.member(reg.ID)
	bySecret := isMember && same(hashSecret(reg.Secret), known.SecretHash)
	// One registration at a time: a token that admits one host admits one.
	s.reg.Lock()
	defer s.reg.Unlock()
	byToken, bound, why := checkToken(s.Dir, reg.Token, reg.Name, false, time.Now())
	if !byToken && !bySecret {
		if why == "" {
			why = "this host is not known to the hub"
		}
		http.Error(w, why, http.StatusUnauthorized)
		return
	}
	// A name may be what config.yaml lets a repository go to.
	if !byToken && reg.Name != known.Name {
		http.Error(w, fmt.Sprintf("this host joined as %s; another name takes a new invite (`pumasi invite` on the hub)", known.Name), http.StatusUnauthorized)
		return
	}
	// A token made for this name says the machine that had it is this one now.
	vouched := byToken && bound == reg.Name
	from, _, _ := net.SplitHostPort(r.RemoteAddr)
	s.mu.Lock()
	var replaced []string
	for _, m := range s.members {
		if m.Name == reg.Name && m.ID != reg.ID {
			if vouched {
				replaced = append(replaced, m.ID) // the same machine, having lost what it was
				continue
			}
			s.mu.Unlock()
			http.Error(w, fmt.Sprintf("name %s is taken by another host (joined %s from %s); pass --name",
				reg.Name, m.JoinedAt.Format("01-02 15:04"), m.From), http.StatusConflict)
			return
		}
	}
	if reg.Probe {
		s.mu.Unlock()
		return
	}
	if byToken {
		if ok, _, why := checkToken(s.Dir, reg.Token, reg.Name, true, time.Now()); !ok {
			s.mu.Unlock()
			http.Error(w, why, http.StatusUnauthorized)
			return
		}
	}
	for _, id := range replaced {
		s.members = slices.DeleteFunc(s.members, func(m Member) bool { return m.ID == id })
		if p := s.peers[id]; p != nil {
			delete(s.peers, id)
			go p.drop(nil, "replaced by the host joining again")
		}
	}
	m := Member{ID: reg.ID, Name: reg.Name, Kind: reg.Kind, CPUs: reg.CPUs, Mem: reg.Mem,
		SecretHash: hashSecret(reg.Secret), JoinedAt: time.Now(), From: from}
	if i := slices.IndexFunc(s.members, func(x Member) bool { return x.ID == reg.ID }); i >= 0 {
		s.members[i] = m
	} else {
		s.members = append(s.members, m)
	}
	err := s.save()
	s.mu.Unlock()
	if err != nil {
		http.Error(w, "the hub could not save the host: "+err.Error(), http.StatusInternalServerError)
		return
	}
	s.Changed()
}

// leave is a host saying goodbye by itself (`pumasi leave`).
func (s *Server) leave(w http.ResponseWriter, r *http.Request) {
	var reg Registration
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&reg); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if m, ok := s.member(reg.ID); !ok || !same(hashSecret(reg.Secret), m.SecretHash) {
		http.Error(w, "this host is not known to the hub", http.StatusUnauthorized)
		return
	}
	s.Forget(reg.ID)
}

// session turns the request's connection into the host's session.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get(hdrID)
	m, ok := s.member(id)
	if !ok || !same(hashSecret(r.Header.Get(hdrSecret)), m.SecretHash) {
		http.Error(w, "this host is not known to the hub; run the invite line again (`pumasi invite`)", http.StatusUnauthorized)
		return
	}
	version, stay := r.Header.Get(hdrVersion), r.Header.Get(hdrStay)
	goos := r.Header.Get(hdrOS)
	if goos == "" {
		goos = "linux"
	}
	if want := s.wanted(goos, r.Header.Get(hdrArch)); want != "" && want != version && stay == "" {
		w.Header().Set(hdrVersion, want)
		http.Error(w, "the hub serves another build", http.StatusUpgradeRequired)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "cannot take over the connection", http.StatusInternalServerError)
		return
	}
	conn, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if _, err := conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: pumasi\r\n\r\n")); err != nil {
		conn.Close()
		return
	}
	wc := watch(conn, buf.Reader)
	// The host serves HTTP, so the hub is the side that opens streams.
	sess, err := yamux.Client(wc, muxConfig())
	if err != nil {
		conn.Close()
		return
	}
	p := s.Peer(id)
	p.attach(sess, version, stay, r.Header.Get(hdrWhy), r.Header.Get(hdrNote))
	s.Changed()
	go func() {
		<-sess.CloseChan()
		if p.drop(sess, wc.why(WhyExited)) {
			s.Changed()
		}
	}()
}

// Peer holds the session of one member, if it has one right now.
type Peer struct {
	mu        sync.Mutex
	sess      *yamux.Session
	up        chan struct{} // closed while connected
	since     time.Time
	version   string
	stay      string
	why       string // why the last session ended
	droppedAt time.Time
}

// attach makes sess the peer's session. hostWhy is why the host says its
// previous one ended ("" = it does not know: a new process), hostNote what the
// host had to do with that itself (it was stalled, or asleep).
func (p *Peer) attach(sess *yamux.Session, version, stay, hostWhy, hostNote string) {
	p.mu.Lock()
	old := p.sess
	p.sess, p.version, p.stay, p.since = sess, version, stay, time.Now()
	switch {
	case old != nil:
		// This side had not noticed yet; only the host knows why it dialed again.
		p.why, p.droppedAt = cmp.Or(hostWhy, WhyReplaced), time.Now()
	case hostWhy != "" && p.why == WhyExited:
		// The host closed the connection, but not because its agent ended.
		p.why = hostWhy
	case hostNote != "" && p.why == WhyKeepalive:
		// This side gave up on a host that knows why it did not answer.
		p.why += " (" + hostNote + ")"
	}
	if old == nil {
		close(p.up)
	}
	p.mu.Unlock()
	if old != nil {
		// The host dialed again before this side noticed the old connection was dead.
		_ = old.Close()
	}
}

// drop ends sess (nil = whichever is current) and records why. It reports
// whether that was the current session.
func (p *Peer) drop(sess *yamux.Session, why string) bool {
	p.mu.Lock()
	if p.sess == nil || (sess != nil && sess != p.sess) {
		p.mu.Unlock()
		return false
	}
	cur := p.sess
	p.sess, p.up, p.why, p.droppedAt = nil, make(chan struct{}), why, time.Now()
	p.mu.Unlock()
	_ = cur.Close()
	return true
}

// Dial opens a stream to the host; it fits http.Transport.DialContext.
func (p *Peer) Dial(context.Context, string, string) (net.Conn, error) {
	p.mu.Lock()
	sess, why := p.sess, p.why
	p.mu.Unlock()
	if sess == nil {
		if why == "" {
			return nil, errors.New("the host has not connected")
		}
		return nil, fmt.Errorf("the host is not connected (%s)", why)
	}
	return sess.Open()
}

// Wait blocks until the host is connected or ctx ends, and reports which.
func (p *Peer) Wait(ctx context.Context) bool {
	p.mu.Lock()
	up := p.up
	p.mu.Unlock()
	select {
	case <-up:
		return true
	case <-ctx.Done():
		return false
	}
}

// Link is what a peer's connection looks like from outside.
type Link struct {
	Connected bool
	Since     time.Time // connected since
	Version   string    // the host's build
	Stay      string    // why the host could not switch to the hub's build
	Why       string    // why the last session ended
	DroppedAt time.Time
}

func (p *Peer) Link() Link {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Link{Connected: p.sess != nil, Since: p.since, Version: p.version, Stay: p.stay, Why: p.why, DroppedAt: p.droppedAt}
}
