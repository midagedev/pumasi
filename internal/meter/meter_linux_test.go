package meter

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	st, ok := parseStat("42 (a) b) S 7 40 39 0 -1 4194560 1 2 0 0 10 5 3 2 20 0 1 0 9000 1000000 256 184")
	if !ok || st.ppid != 7 || st.group != 39 || st.born != 9000 || st.usec != 200000 || st.mem == 0 {
		t.Errorf("stat: %+v %v", st, ok)
	}
	if _, ok := parseStat("42 (x) Z 7 40 39 0 -1 4194560 1 2 0 0 10 5 3 2 20 0 1 0 9000 0 0 0"); ok {
		t.Error("a zombie counts")
	}
	if b := parseBusy("cpu  100 1 50 9999 777 2 3 4 60 5\ncpu0 1"); b != 160*tick {
		t.Errorf("busy %d", b)
	}
	if p, err := parsePressure("some avg10=12.50 avg60=0 avg300=0 total=1\nfull avg10=1.0 avg60=0 avg300=0 total=1"); err != nil || p != 12.5 {
		t.Errorf("pressure %v %v", p, err)
	}
}

func TestShortage(t *testing.T) {
	if p := shortage(40, 251<<30, 234<<30); p != 0 {
		t.Errorf("a service at its own limit: %v", p)
	}
	if p := shortage(40, 251<<30, 20<<30); p != 40 {
		t.Errorf("a machine that is short: %v", p)
	}
}

func TestSessionsIdle(t *testing.T) {
	now := time.Unix(1000, 0)
	if d := sessionsIdle([]string{"Type=tty\nActive=yes\nIdleHint=no"}, now); d != nil {
		t.Errorf("a tty: %v", *d)
	}
	if d := sessionsIdle([]string{"Type=wayland\nActive=yes\nRemote=no\nIdleHint=yes\nIdleSinceHint=400000000"}, now); d == nil || *d != 600*time.Second {
		t.Errorf("idle: %v", d)
	}
}

func TestParseOwn(t *testing.T) {
	got, ok := parseOwn("Name:\tserve\nVmRSS:\t 9000 kB\nRssAnon:\t 100 kB\nRssFile:\t 8000 kB\nRssShmem:\t 20 kB\n")
	if !ok || got != 120<<10 {
		t.Fatal(got, ok)
	}
}

func TestParseApps(t *testing.T) {
	got := parseApps("1634802, 2218\n77, [N/A]\n1634802, 2\n\n")
	if len(got) != 1 || got[1634802] != 2220<<20 {
		t.Fatal(got)
	}
}
