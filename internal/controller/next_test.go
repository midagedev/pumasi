package controller

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The Overview (ui/, Svelte) is built into web/next and that build is
// committed: people build pumasi with Go alone. The build writes a hash of
// ui/'s sources as web/next/source.txt (ui/scripts/stamp.ts); this hashes
// them the same way, so a change to ui/ without `make ui` fails here.
func TestOverviewBundleIsBuiltFromTheSources(t *testing.T) {
	root := filepath.Join("..", "..", "ui")
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	all := sha256.New()
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")))
		fmt.Fprintf(all, "%s\n%s\n", f, hex.EncodeToString(sum[:]))
	}
	want := hex.EncodeToString(all.Sum(nil))
	got, err := fs.ReadFile(webFiles, "web/next/source.txt")
	if err != nil {
		t.Fatal("web/next/source.txt: ", err, " (run `make ui`)")
	}
	if strings.TrimSpace(string(got)) != want {
		t.Fatalf("web/next was built from other sources than ui/ has now: run `make ui` and commit web/next")
	}
}

// The bundle's file names stay within what a host's proxy lets through, and
// the Overview works under a host page's sub-path like the dashboard does.
func TestOverviewUnderASubPath(t *testing.T) {
	names := regexp.MustCompile(`^[A-Za-z0-9._~/-]+$`)
	fs.WalkDir(webFiles, "web/next", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !names.MatchString(p) {
			t.Errorf("bundle file %q: a name outside [A-Za-z0-9._~/-]", p)
		}
		return nil
	})

	const prefix = "/x/y/pumasi"
	srv := httptest.NewServer(http.StripPrefix(prefix, NewDemo(1).Handler()))
	defer srv.Close()
	get := func(u string) (int, string) {
		t.Helper()
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	base, _ := url.Parse(srv.URL + prefix + "/next/?embed=1&lang=ko")
	code, page := get(base.String())
	if code != 200 || !strings.Contains(page, `<div id="app">`) {
		t.Fatalf("/next/ under %s: %d", prefix, code)
	}
	refs := regexp.MustCompile(`(?:href|src|content)="(\.[^"#]*)"`).FindAllStringSubmatch(page, -1)
	if len(refs) < 3 {
		t.Fatalf("the page refers to %d files (script, style, api)", len(refs))
	}
	for _, m := range refs {
		u, _ := base.Parse(m[1])
		if !strings.HasPrefix(u.Path, prefix+"/") {
			t.Errorf("%q resolves to %s, outside %s", m[1], u.Path, prefix)
		}
		if strings.HasSuffix(u.Path, "/api/") {
			u, _ = u.Parse("state")
		}
		if c, _ := get(u.String()); c != 200 {
			t.Errorf("%s: %d", u.Path, c)
		}
	}
}
