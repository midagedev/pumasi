package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Snapshot is a working tree written as one commit.
type Snapshot struct {
	Commit   string
	Repo     string // the same for every worktree of a repository
	Worktree string
	Dir      string // the caller's directory within the tree, "" = its top
	Top      string

	env []string // makes git read and write the snapshot's objects
}

// Top is the top directory of the working tree dir is in, and dir's path from
// there ("" = it is the top), slash-separated.
func Top(ctx context.Context, dir string) (top, prefix string, err error) {
	out, err := git(ctx, dir, nil, nil, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return "", "", err
	}
	l := strings.Split(string(out), "\n")
	return l[0], strings.TrimSuffix(l[1], "/"), nil
}

// ErrIncomplete: the snapshot would lack something the tree has.
var ErrIncomplete = errors.New("not all of this working tree can be sent")

// Take writes the working tree dir is in as a commit: tracked files as they
// are now, new files that .gitignore does not name, and the files of with,
// which it may name (paths from the top of the tree). The repository is only
// read. Its index is copied, and the new objects go to a repository of
// pumasi's own under state.
func Take(ctx context.Context, dir, state string, with []string) (*Snapshot, error) {
	out, err := git(ctx, dir, nil, nil, "rev-parse", "--path-format=absolute",
		"--show-toplevel", "--git-common-dir", "--git-path", "index", "--git-path", "objects", "--show-prefix")
	if err != nil {
		return nil, err
	}
	l := strings.Split(string(out), "\n")
	if len(l) < 5 {
		return nil, fmt.Errorf("git rev-parse answered %q", out)
	}
	top, common, index, objects := l[0], l[1], l[2], l[3]
	s := &Snapshot{Repo: digest(common), Worktree: digest(top), Dir: strings.TrimSuffix(l[4], "/"), Top: top}

	own := filepath.Join(state, "repos", s.Repo)
	if err := makeOwn(ctx, own, objects); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(state, "index-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	s.env = []string{"GIT_OBJECT_DIRECTORY=" + filepath.Join(own, "objects"), "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + objects}
	env := append([]string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}, s.env...)
	if err := copyIndex(index, filepath.Join(tmp, "index")); err != nil {
		return nil, err
	}

	// add.ignoreErrors off: a file that cannot be read must stop the run, not be left out.
	if _, err := git(ctx, top, env, nil, "-c", "core.fsmonitor=false", "-c", "add.ignoreErrors=false",
		"-c", "advice.addEmbeddedRepo=false", "add", "-A"); err != nil {
		return nil, err
	}
	if len(with) > 0 {
		var there []string
		for _, w := range with {
			if !filepath.IsLocal(w) {
				return nil, fmt.Errorf("--with %s: not inside the working tree", w)
			}
			if _, err := os.Lstat(filepath.Join(top, w)); err != nil {
				return nil, fmt.Errorf("--with %s: %w", w, err)
			}
			there = append(there, ":(top,literal)"+filepath.ToSlash(w))
		}
		if _, err := git(ctx, top, env, nil, append([]string{"add", "-A", "-f", "--"}, there...)...); err != nil {
			return nil, err
		}
	}
	if err := complete(ctx, top, env); err != nil {
		return nil, err
	}
	tree, err := git(ctx, top, env, nil, "write-tree")
	if err != nil {
		return nil, err
	}
	// Always the same author and time: the same tree is the same commit, so a
	// build that puts HEAD into its output does not start over for nothing.
	id := []string{"GIT_AUTHOR_NAME=pumasi", "GIT_AUTHOR_EMAIL=pumasi@localhost", "GIT_AUTHOR_DATE=1000000000 +0000",
		"GIT_COMMITTER_NAME=pumasi", "GIT_COMMITTER_EMAIL=pumasi@localhost", "GIT_COMMITTER_DATE=1000000000 +0000"}
	commit, err := git(ctx, top, append(id, env...), nil, "-c", "commit.gpgSign=false",
		"commit-tree", "-m", "pumasi run", strings.TrimSpace(string(tree)))
	if err != nil {
		return nil, err
	}
	s.Commit = strings.TrimSpace(string(commit))
	// The ref keeps the objects for as long as the next snapshot may be sent as
	// a difference to this one; what no ref keeps, git drops after two weeks.
	if _, err := git(ctx, own, nil, nil, "update-ref", "refs/worktrees/"+s.Worktree, s.Commit); err != nil {
		return nil, err
	}
	// It fails when the project dropped objects an old snapshot borrowed. The
	// next snapshot takes that one's place.
	_, _ = git(ctx, own, nil, nil, "gc", "--auto", "--quiet")
	return s, nil
}

// makeOwn makes the repository the snapshots' objects go to. It borrows the
// project's objects rather than copying them.
func makeOwn(ctx context.Context, own, objects string) error {
	if _, err := os.Stat(filepath.Join(own, "HEAD")); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		return err
	}
	// Made aside: two first commands of a repository may come at once.
	tmp, err := os.MkdirTemp(filepath.Dir(own), "new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if _, err := git(ctx, tmp, nil, nil, "init", "-q", "--bare", "."); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "objects", "info", "alternates"), []byte(objects+"\n"), 0o600); err != nil {
		return err
	}
	err = os.Rename(tmp, own)
	if _, e := os.Stat(filepath.Join(own, "HEAD")); e == nil {
		return nil // whoever was first
	}
	return err
}

// complete refuses a tree whose snapshot would hold a stand-in for a file:
// the command would fail on the host, or worse, pass without it.
func complete(ctx context.Context, top string, env []string) error {
	out, err := git(ctx, top, env, nil, "ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	for _, e := range bytes.Split(out, []byte{0}) {
		if bytes.HasPrefix(e, []byte("160000 ")) {
			_, name, _ := bytes.Cut(e, []byte{'\t'})
			if in, err := os.ReadDir(filepath.Join(top, string(name))); err != nil || len(in) == 0 {
				continue // a submodule never fetched: the host has as much of it as this machine
			}
			return fmt.Errorf("%w: %s is a repository of its own (a submodule)", ErrIncomplete, name)
		}
	}
	out, err = git(ctx, top, env, nil, "ls-files", "-z", "--", ":(top,attr:filter=lfs)")
	if err != nil {
		return err
	}
	if name, _, ok := bytes.Cut(out, []byte{0}); ok {
		return fmt.Errorf("%w: %s is kept in git LFS", ErrIncomplete, name)
	}
	return nil
}

// Pack writes the objects of the snapshot that a host with the commits have
// lacks. Commits this machine does not know are passed over.
func (s *Snapshot) Pack(ctx context.Context, have []string, w io.Writer) error {
	revs := s.Commit + "\n"
	if len(have) > 0 {
		out, err := git(ctx, s.Top, s.env, strings.NewReader(strings.Join(have, "\n")+"\n"), "cat-file", "--batch-check=%(objectname) %(objecttype)")
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(out), "\n") {
			if c, ok := strings.CutSuffix(line, " commit"); ok {
				revs += "^" + c + "\n"
			}
		}
	}
	// Snapshots have no parents. Only with --shallow does git look into commits
	// it is told of that no history leads to, and leave out what they hold.
	cmd := gitCmd(ctx, s.Top, s.env, "pack-objects", "--revs", "--thin", "--shallow", "--stdout", "--delta-base-offset", "-q")
	cmd.Stdin, cmd.Stdout = strings.NewReader(revs), w
	return run(cmd)
}

// copyIndex keeps the modification time: git takes a file changed in the same
// second as the index was written for possibly changed, and looks inside. With
// a newer time on the copy it would trust the entry and miss the change.
func copyIndex(from, to string) error {
	fi, err := os.Stat(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil // nothing was ever added
	}
	if err != nil {
		return err
	}
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, b, 0o600); err != nil {
		return err
	}
	return os.Chtimes(to, fi.ModTime(), fi.ModTime())
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// gitCmd is git without the variables a hook or a wrapping git may have left
// in the environment, which would point it at another repository.
func gitCmd(ctx context.Context, dir string, env []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	return cmd
}

func git(ctx context.Context, dir string, env []string, in io.Reader, args ...string) ([]byte, error) {
	cmd := gitCmd(ctx, dir, env, args...)
	var out bytes.Buffer
	cmd.Stdin, cmd.Stdout = in, &out
	err := run(cmd)
	return out.Bytes(), err
}

func run(cmd *exec.Cmd) error {
	var msg bytes.Buffer
	cmd.Stderr = &msg
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", strings.Join(cmd.Args[1:], " "), err, strings.TrimSpace(msg.String()))
	}
	return nil
}
