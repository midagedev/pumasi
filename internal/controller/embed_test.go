package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// A host page mounts the dashboard under a path of its own, through a proxy
// that strips it: every file and every API the classic page asks for is
// relative, so it lands under the same path (its api/ beside it, at
// /classic/api/, is the same API). A page of the same origin may frame it.
// app_test.go does the same for the page at /.
func TestDashboardUnderASubPath(t *testing.T) {
	const prefix = "/x/y/pumasi"
	srv := httptest.NewServer(http.StripPrefix(prefix, NewDemo(1).Handler()))
	defer srv.Close()
	get := func(u string) (*http.Response, string) {
		t.Helper()
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	base, _ := url.Parse(srv.URL + prefix + "/classic/?embed=1&theme=dark")
	resp, page := get(base.String())
	if resp.StatusCode != 200 || !strings.Contains(page, `<canvas id="scene"`) {
		t.Fatalf("index under %s: %d", prefix, resp.StatusCode)
	}
	// framed by its own origin (the host page's, through the proxy), not by another site's
	if v := resp.Header.Get("Content-Security-Policy"); v != "frame-ancestors 'self'" {
		t.Errorf("Content-Security-Policy %q, want frame-ancestors 'self'", v)
	}
	if v := resp.Header.Get("X-Frame-Options"); v != "SAMEORIGIN" {
		t.Errorf("X-Frame-Options %q, want SAMEORIGIN", v)
	}
	under := func(ref string, from *url.URL) *url.URL {
		t.Helper()
		u, err := from.Parse(ref)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(u.Path, prefix+"/") {
			t.Errorf("%q from %s resolves to %s, outside %s", ref, from.Path, u.Path, prefix)
		}
		return u
	}
	// the page's files, and the modules they import
	files := regexp.MustCompile(`(?:href|src)="([^"#]+)"`).FindAllStringSubmatch(page, -1)
	if len(files) < 2 {
		t.Fatalf("index refers to %d files", len(files))
	}
	var modules []*url.URL
	for _, m := range files {
		u := under(m[1], base)
		if r, _ := get(u.String()); r.StatusCode != 200 {
			t.Errorf("%s: %d", u.Path, r.StatusCode)
		}
		if strings.HasSuffix(u.Path, ".js") {
			modules = append(modules, u)
		}
	}
	imports := regexp.MustCompile(`from "(\.[^"]+)"`)
	apis := regexp.MustCompile(`["` + "`" + `](/?api/[a-z/-]*)`)
	seen := map[string]bool{}
	asked := map[string]bool{}
	for len(modules) > 0 {
		m := modules[0]
		modules = modules[1:]
		if seen[m.Path] {
			continue
		}
		seen[m.Path] = true
		r, src := get(m.String())
		if r.StatusCode != 200 {
			t.Errorf("%s: %d", m.Path, r.StatusCode)
			continue
		}
		for _, im := range imports.FindAllStringSubmatch(src, -1) {
			modules = append(modules, under(im[1], m))
		}
		for _, a := range apis.FindAllStringSubmatch(src, -1) {
			if strings.HasPrefix(a[1], "/") {
				t.Errorf("%s asks for %s from the site's root, not beside the page", m.Path, a[1])
			}
			asked[strings.TrimSuffix(a[1], "/")] = true
		}
	}
	if len(seen) < 4 {
		t.Errorf("only %d modules reached", len(seen))
	}
	for _, a := range []string{"api/state", "api/jobs", "api/series", "api/explain", "api/priority"} {
		if !asked[a] {
			t.Errorf("no module asks for %s", a)
		}
		u := under(a, base)
		if r, _ := get(u.String()); r.StatusCode != 200 {
			t.Errorf("%s: %d", u.Path, r.StatusCode)
		}
	}
}

// Behind a host page's proxy on the same machine every request comes from
// loopback: with a token set, the proxy's token is what lets a write
// through, and the change is recorded as the user the proxy names.
func TestWritesBehindAProxy(t *testing.T) {
	const token = "0123456789abcdef0123"
	r, _ := opsRig(t)
	r.cfg.Dashboard, r.cfg.DashboardToken = "127.0.0.1:7420", token
	ctl := httptest.NewServer(r.webHandler())
	defer ctl.Close()
	target, _ := url.Parse(ctl.URL)
	proxy := func(send string) *httptest.Server {
		rp := httputil.NewSingleHostReverseProxy(target)
		d := rp.Director
		rp.Director = func(q *http.Request) {
			d(q)
			q.Host = target.Host
			q.Header.Set("X-Pumasi-Client", "web")
			q.Header.Set("X-Pumasi-User", "alice")
			if send != "" {
				q.Header.Set("Authorization", "Bearer "+send)
			}
		}
		mux := http.NewServeMux()
		mux.Handle("/x/y/pumasi/", http.StripPrefix("/x/y/pumasi", rp))
		return httptest.NewServer(mux)
	}
	mode := func(p *httptest.Server) (int, string) {
		resp, err := http.Post(p.URL+"/x/y/pumasi/api/mode", "application/json", strings.NewReader(`{"name":"high-only","for":"30m"}`))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	without := proxy("")
	defer without.Close()
	if code, body := mode(without); code != 401 || !strings.Contains(body, "from this machine too") {
		t.Errorf("a proxy without the token: %d %s", code, body)
	}
	with := proxy(token)
	defer with.Close()
	code, body := mode(with)
	if code != 200 || !strings.Contains(body, `"by":"web alice@127.0.0.1"`) {
		t.Errorf("a proxy with the token: %d %s", code, body)
	}
	// the classic page writes to api/ beside it: /classic/api/, the same API with the same guard
	resp, err := http.Post(without.URL+"/x/y/pumasi/classic/api/mode", "application/json", strings.NewReader(`{"name":"normal"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("the classic page's write without the token: %d", resp.StatusCode)
	}
	resp, err = http.Post(with.URL+"/x/y/pumasi/classic/api/mode", "application/json", strings.NewReader(`{"name":"normal"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Errorf("the classic page's write with the token: %d", resp.StatusCode)
	}
}
