//go:build darwin || linux

package remote

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestRunsHavePortsOfTheirOwn(t *testing.T) {
	r, tmp := ruled(t, 2, "")
	dir := repo(t)
	end := filepath.Join(tmp, "end")
	wait := `echo $PUMASI_PORT; until [ -e ` + end + ` ]; do sleep 0.05; done`
	// Two at once in one checkout, where nothing else would keep them apart.
	a, b := r.launch(dir, StartRequest{}, wait), r.launch(dir, StartRequest{}, wait)
	r.until(a.ID, PhaseMain)
	r.until(b.ID, PhaseMain)
	_ = os.WriteFile(end, nil, 0o600)
	port := func(id string) int {
		_, out, errs := r.follow(id)
		n, err := strconv.Atoi(out[:max(len(out)-1, 0)])
		if err != nil || n < portsFrom {
			t.Fatalf("%q %q", out, errs)
		}
		return n
	}
	if p, q := port(a.ID), port(b.ID); p == q {
		t.Errorf("both have %d", p)
	}

	// The first command has the same ones as the main one, and --env wins.
	st := r.launch(dir, StartRequest{First: `echo $PUMASI_PORT >port`}, `[ "$(cat port)" = "$PUMASI_PORT" ]`)
	if code, _, errs := r.follow(st.ID); code != 0 {
		t.Errorf("%d %q", code, errs)
	}
	st = r.launch(dir, StartRequest{Env: map[string]string{"PUMASI_PORT": "7"}}, `echo $PUMASI_PORT`)
	if _, out, _ := r.follow(st.ID); out != "7\n" {
		t.Errorf("%q", out)
	}
}

func TestPortsInUseAreLeftOut(t *testing.T) {
	locks := t.TempDir()
	first, f, err := takePorts(locks)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	// The last of the ten, at each address a server may choose.
	for _, at := range []string{"127.0.0.1", "0.0.0.0", "::1", "::"} {
		l, err := net.Listen("tcp", net.JoinHostPort(at, strconv.Itoa(first+portsEach-1)))
		if err != nil {
			t.Logf("%s: %v", at, err) // no IPv6 here
			continue
		}
		got, f, err := takePorts(locks)
		l.Close()
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		if got == first {
			t.Errorf("%d was given out with a server at %s", got, at)
		}
	}
}
