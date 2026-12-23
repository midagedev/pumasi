//go:build darwin || linux

package remote

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Hold is a file that others look at before they start: it is there while
// commands run. In Text, {since} and {until} are epoch seconds; {until} is a
// little ahead and moves on, so that a hold left by a crash ends by itself.
type Hold struct {
	File string `yaml:"file" json:"file"`
	Text string `yaml:"text" json:"text"`
}

const (
	holdFor   = 20 * time.Minute
	holdRenew = 5 * time.Minute
)

// ours is locks/hold.json: what pumasi last wrote into the file.
type ours struct {
	Since int64  `json:"since"`
	Text  string `json:"text"`
}

var untilRE = regexp.MustCompile(`(?:^|\s)until=(\d+)`)

// takeHold puts the file up, or joins the runs that have it up. Whoever puts
// one up looks at the others again after it, and gives way to them.
func (s *supervisor) takeHold() (why string, err error) {
	if s.Hold == nil || s.hold != nil {
		return "", nil
	}
	if why, err = s.putHold(); why != "" || err != nil {
		return why, err
	}
	if w := s.watch.busy(s.Always); w != "" {
		return w, nil // drop takes the hold down
	}
	go s.renewHold(s.hold)
	return "", nil
}

func (s *supervisor) putHold() (string, error) {
	mx, err := s.holdMutex()
	if err != nil {
		return "", err
	}
	defer mx.Close()
	users, err := os.OpenFile(s.lockPath("hold.users"), os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return "", err
	}
	first := syscall.Flock(int(users.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	if first {
		if b, err := os.ReadFile(s.Hold.File); err == nil && !s.stale(string(b)) {
			users.Close()
			return s.Hold.File + " is up: " + strings.TrimSpace(string(b)), nil
		}
		if err := s.writeHold(time.Now().Unix()); err != nil {
			users.Close()
			return "", err
		}
	}
	if err := syscall.Flock(int(users.Fd()), syscall.LOCK_SH); err != nil {
		users.Close()
		return "", err
	}
	s.hold = users
	return "", nil
}

// stale: no run holds the file, so it is a leftover of ours, or one past its end.
func (s *supervisor) stale(text string) bool {
	if o, err := readJSON[ours](s.lockPath("hold.json")); err == nil && o.Text == text {
		return true
	}
	m := untilRE.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	until, err := strconv.ParseInt(m[1], 10, 64)
	return err == nil && until <= time.Now().Unix()
}

func (s *supervisor) writeHold(since int64) error {
	text := strings.NewReplacer("{since}", strconv.FormatInt(since, 10),
		"{until}", strconv.FormatInt(time.Now().Add(holdFor).Unix(), 10)).Replace(s.Hold.Text) + "\n"
	if err := writeJSON(s.lockPath("hold.json"), ours{since, text}); err != nil {
		return err
	}
	return os.WriteFile(s.Hold.File, []byte(text), 0o644)
}

func (s *supervisor) renewHold(mine *os.File) {
	for {
		time.Sleep(holdRenew)
		mx, err := s.holdMutex()
		if err != nil {
			return
		}
		if _, err := mine.Stat(); errors.Is(err, os.ErrClosed) {
			mx.Close()
			return
		}
		if o, err := readJSON[ours](s.lockPath("hold.json")); err == nil {
			_ = s.writeHold(o.Since)
		}
		mx.Close()
	}
}

// dropHold gives this run's share back; the last one takes the file down.
func (s *supervisor) dropHold() {
	if s.hold == nil {
		return
	}
	if mx, err := s.holdMutex(); err == nil {
		defer mx.Close()
	}
	if syscall.Flock(int(s.hold.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		b, err := os.ReadFile(s.Hold.File)
		if o, e := readJSON[ours](s.lockPath("hold.json")); err == nil && e == nil && o.Text == string(b) {
			_ = os.Remove(s.Hold.File)
		}
	}
	s.hold.Close()
	s.hold = nil
}

func (s *supervisor) holdMutex() (*os.File, error) {
	f, err := os.OpenFile(s.lockPath("hold.mutex"), os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
