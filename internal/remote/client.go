package remote

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Client asks one host. Base is the address in front of /v1/run.
type Client struct {
	Sent func(int64) // told how much of a pack has gone out, as it goes
	HTTP *http.Client
	Base string
	// Locks is a directory of this host's: commands that send the same thing at
	// once take turns by files in it ("" = they do not). Turn is told when one has to wait.
	Locks string
	Turn  func()
}

// ErrLost: the host has no exit code for the run.
var ErrLost = errors.New("the run ended without an exit code")

func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		return nil, &Refused{Code: resp.StatusCode, Why: strings.TrimSpace(string(b))}
	}
	return resp, nil
}

// Refused is the host saying no.
type Refused struct {
	Code int
	Why  string
}

func (r *Refused) Error() string { return r.Why }

// Send brings the snapshot to the host and returns how many bytes that took.
func (c *Client) Send(ctx context.Context, s *Snapshot) (int64, error) {
	tips, err := c.tips(ctx, s.Repo)
	if err != nil || slices.Contains(tips, s.Commit) {
		return 0, err
	}
	if c.Locks != "" {
		// Several commands of one tree start together: one sends it, the others
		// find it there. While the host knows nothing of the repository that goes
		// for all its worktrees, since what they have in common is most of it.
		key := s.Commit
		if len(tips) == 0 {
			key = s.Repo
		}
		unlock, waited, err := lockSend(ctx, filepath.Join(c.Locks, key), c.Turn)
		if err != nil {
			return 0, err
		}
		defer unlock()
		if waited {
			if tips, err = c.tips(ctx, s.Repo); err != nil || slices.Contains(tips, s.Commit) {
				return 0, err
			}
		}
	}
	pr, pw := io.Pipe()
	n := &counter{w: pw, tell: c.Sent}
	// A failed pack-objects breaks the request off, so the host never takes half a pack for a whole one.
	go func() { pw.CloseWithError(s.Pack(ctx, tips, n)) }()
	resp, err := c.do(ctx, http.MethodPut, "/v1/run/pack?"+url.Values{"repo": {s.Repo}, "commit": {s.Commit}}.Encode(), pr)
	pr.Close()
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return n.n, nil
}

type counter struct {
	w    io.Writer
	n    int64
	tell func(int64)
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if c.tell != nil {
		c.tell(c.n)
	}
	return n, err
}

func (c *Client) Start(ctx context.Context, r StartRequest) (Started, error) {
	var out Started
	b, err := json.Marshal(r)
	if err != nil {
		return out, err
	}
	resp, err := c.do(ctx, http.MethodPost, "/v1/run/start", bytes.NewReader(b))
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, err
	}
	if !runRE.MatchString(out.ID) { // it becomes the name of a file here
		return Started{}, errors.New("the host's answer makes no sense")
	}
	return out, nil
}

var runRE = regexp.MustCompile(`^r-[0-9a-f]{12}$`)

// Plain is a host's text for a terminal: without what would steer it.
func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		if (r < ' ' && r != '\n' && r != '\t') || (r >= 0x7f && r < 0xa0) {
			return -1
		}
		return r
	}, s)
}

// Stop ends the run's processes: asked first, killed after a few seconds.
func (c *Client) Stop(ctx context.Context, id string) error {
	resp, err := c.do(ctx, http.MethodPost, "/v1/run/"+url.PathEscape(id)+"/stop", nil)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

// Follow copies the run's output from its beginning until it ends and returns
// its exit code. A lost connection is taken up again where it broke: the run
// goes on at the host meanwhile. waiting is told of each time it broke.
func (c *Client) Follow(ctx context.Context, id string, stdout, stderr io.Writer, waiting func(error)) (int, error) {
	var nout, nerr int64
	for wait := 200 * time.Millisecond; ; wait = min(wait*2, 10*time.Second) {
		before := nout + nerr
		code, done, err := c.follow(ctx, id, stdout, stderr, &nout, &nerr)
		var no *Refused
		// 502 and 503 are the hub's: the host is not connected just now.
		if done || ctx.Err() != nil || (errors.As(err, &no) && no.Code != http.StatusBadGateway && no.Code != http.StatusServiceUnavailable) {
			return code, err
		}
		if nout+nerr > before {
			wait = 200 * time.Millisecond
		}
		waiting(err)
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(wait):
		}
	}
}

// Output copies what the run has printed so far. ended = it is over, with code.
func (c *Client) Output(ctx context.Context, id string, stdout, stderr io.Writer) (code int, ended bool, err error) {
	var nout, nerr int64
	code, ended, err = c.follow(ctx, id+"?now=1", stdout, stderr, &nout, &nerr)
	if errors.Is(err, io.EOF) {
		err = nil // it is still running
	}
	return code, ended, err
}

// Files unpacks what the run left of its Get paths into dir. want is what was
// asked for, as this side knows it: a host may send nothing else.
func (c *Client) Files(ctx context.Context, id, dir string, want []string) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/v1/run/"+url.PathEscape(id)+"/files", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return unpack(resp.Body, dir, want)
}

// InGit: the path leads into a repository's own directory, where a file can be
// a command that git runs. macOS takes .GIT for it, and ignores some characters.
func InGit(p string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(p), "/") {
		part = strings.Map(func(r rune) rune {
			if r > 126 {
				return -1
			}
			return r
		}, part)
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}

// wanted: name, or a directory it is in, is one of the patterns.
func wanted(name string, patterns []string) bool {
	for p := name; ; p = path.Dir(p) {
		for _, w := range patterns {
			w = path.Clean(w)
			if ok, _ := path.Match(w, p); ok || w == p {
				return true
			}
		}
		if p == "." || p == "/" {
			return false
		}
	}
}

// mayWrite refuses what a host has no business to send. A link that is in the
// tree already, or came just before, may lead into .git as well.
func mayWrite(dir, name string, want []string) error {
	if !filepath.IsLocal(name) || InGit(name) || !wanted(name, want) {
		return errors.New("the host sent a file that was not asked for")
	}
	top, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	for p := path.Dir(name); ; p = path.Dir(p) {
		real, err := filepath.EvalSymlinks(filepath.Join(top, p))
		if errors.Is(err, os.ErrNotExist) && p != "." {
			continue
		}
		if err != nil {
			return err
		}
		if rel, err := filepath.Rel(top, real); err != nil || InGit(rel) {
			return errors.New("the host sent a file for a place that was not asked for")
		}
		return nil
	}
}

// unpack writes a tar's files under dir and nowhere else: a name or a link
// that leads out of it is an error (os.Root), and so is one not wanted.
func unpack(r io.Reader, dir string, want []string) ([]string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var names []string
	for tr := tar.NewReader(r); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return names, nil
		}
		if err != nil {
			return names, err
		}
		name := path.Clean(h.Name)
		if err := mayWrite(dir, name, want); err != nil {
			return names, fmt.Errorf("%q: %w", h.Name, err)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			if err = root.MkdirAll(path.Dir(name), 0o755); err != nil {
				break
			}
			// Beside the file and then in its place: a link that is there is
			// replaced, not written through.
			tmp := name + ".pumasi-tmp"
			_ = root.Remove(tmp)
			var f *os.File
			if f, err = root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, h.FileInfo().Mode().Perm()); err != nil {
				break
			}
			_, err = io.Copy(f, tr)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err == nil {
				err = root.Rename(tmp, name)
			}
			if err != nil {
				_ = root.Remove(tmp)
			}
			names = append(names, name)
		case tar.TypeSymlink:
			if err = root.MkdirAll(path.Dir(name), 0o755); err == nil {
				_ = root.Remove(name)
				err = root.Symlink(h.Linkname, name)
			}
			names = append(names, name)
		}
		if err != nil {
			return names, fmt.Errorf("%s: %w", h.Name, err)
		}
	}
}

func (c *Client) follow(ctx context.Context, id string, stdout, stderr io.Writer, nout, nerr *int64) (code int, done bool, err error) {
	id, more, _ := strings.Cut(id, "?")
	resp, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/v1/run/%s/follow?out=%d&err=%d&%s", url.PathEscape(id), *nout, *nerr, more), nil)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	head := make([]byte, 5)
	for {
		if _, err := io.ReadFull(br, head); err != nil {
			return 0, false, err
		}
		n := int64(binary.BigEndian.Uint32(head[1:]))
		w, at := stdout, nout
		switch head[0] {
		case frameOut:
		case frameErr:
			w, at = stderr, nerr
		case frameExit, frameLost:
			b, err := io.ReadAll(io.LimitReader(br, n))
			if err != nil || int64(len(b)) < n {
				return 0, false, errors.Join(err, io.ErrUnexpectedEOF)
			}
			if head[0] == frameLost {
				return 0, true, fmt.Errorf("%w: %s", ErrLost, b)
			}
			code, err := strconv.Atoi(string(b))
			return code, true, err
		default:
			return 0, true, fmt.Errorf("the host sent a frame of kind %q", head[0])
		}
		m, err := io.CopyN(w, br, n)
		*at += m
		if err != nil {
			return 0, false, err
		}
	}
}

// tips is the snapshots of a repository the host has.
func (c *Client) tips(ctx context.Context, repo string) ([]string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/v1/run/tips?repo="+repo, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var t Tips
	err = json.NewDecoder(resp.Body).Decode(&t)
	return t.Commits, err
}

// lockSend takes the lock file p, which goes with this process at the latest.
func lockSend(ctx context.Context, p string, turn func()) (unlock func(), waited bool, err error) {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, false, err
	}
	for {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, false, err
		}
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
			// Whoever had it removed the file: only the one that is there now counts.
			a, err1 := f.Stat()
			b, err2 := os.Stat(p)
			if err1 == nil && err2 == nil && os.SameFile(a, b) {
				return func() { _ = os.Remove(p); f.Close() }, waited, nil
			}
		}
		f.Close()
		if !waited && turn != nil {
			turn()
		}
		waited = true
		select {
		case <-ctx.Done():
			return nil, true, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
