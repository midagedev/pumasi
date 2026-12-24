package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

const unitName = "pumasi.service"

// Root's units are the system's own: they need no login and start at boot.
func root() bool { return os.Getuid() == 0 }

func unitPath() string {
	if root() {
		return "/etc/systemd/system/" + unitName
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "systemd", "user", unitName)
}

func systemctl(args ...string) error {
	if root() {
		return exec.Command("systemctl", args...).Run()
	}
	return userSystemctl(args...).Run()
}

func unitKind() string {
	if root() {
		return "the systemd unit "
	}
	return "the systemd user unit "
}

func wantedBy() string {
	if root() {
		return "multi-user.target"
	}
	return "default.target"
}

// userSystemctl is `systemctl --user`. A shell that is not a login session
// (ssh into WSL, a command run through another program) has no
// XDG_RUNTIME_DIR, and without it systemctl does not find the user's systemd
// although it runs: a join there would start a second agent beside the unit,
// a leave would not stop the unit.
func userSystemctl(args ...string) *exec.Cmd {
	cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	if os.Getenv("XDG_RUNTIME_DIR") == "" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		dir := "/run/user/" + strconv.Itoa(os.Getuid())
		if _, err := os.Stat(filepath.Join(dir, "systemd", "private")); err == nil {
			cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+dir)
		}
	}
	return cmd
}

// lingering reports whether this user's systemd units run without a login
// session: root's do. Without it a user unit dies when the ssh session that started it
// ends, which is worse than no unit.
func lingering() bool {
	if systemctl("show-environment") != nil {
		return false
	}
	if root() {
		return true
	}
	u, err := user.Current()
	if err != nil {
		return false
	}
	out, err := exec.Command("loginctl", "show-user", u.Username, "-p", "Linger", "--value").Output()
	return err == nil && strings.TrimSpace(string(out)) == "yes"
}

// unitEnv: a system unit has no HOME, and PUMASI_DIR must be the one it was installed with.
func unitEnv() string {
	home, _ := os.UserHomeDir()
	s := "Environment=\"HOME=" + home + "\"\n"
	if d := os.Getenv("PUMASI_DIR"); d != "" {
		s += "Environment=\"PUMASI_DIR=" + d + "\"\n"
	}
	return s
}

// installService (re)starts the agent so that it stays up: as a systemd user
// unit where those outlive the login, otherwise as a detached restart loop.
// It returns what it chose and, for the loop, what that does not cover.
func installService(p hostPaths, exe string) (how, note string, err error) {
	stopService(p, true)
	if lingering() {
		unit := fmt.Sprintf(`[Unit]
Description=pumasi agent (runs commands for a pumasi hub)

[Service]
ExecStart="%s" agent -join
Restart=on-failure
RestartSec=2
# The runs are processes of this unit and go on without the agent.
KillMode=process
OOMPolicy=continue
%s
[Install]
WantedBy=%s
`, strings.ReplaceAll(exe, "%", "%%"), unitEnv(), wantedBy())
		if err := os.MkdirAll(filepath.Dir(unitPath()), 0o755); err != nil {
			return "", "", err
		}
		if err := os.WriteFile(unitPath(), []byte(unit), 0o644); err != nil {
			return "", "", err
		}
		_ = systemctl("daemon-reload")
		if err := systemctl("enable", "--now", unitName); err != nil {
			return "", "", fmt.Errorf("systemctl enable --now %s: %w", unitName, err)
		}
		return unitKind() + unitName, "", nil
	}
	if err := startLoop(p, exe); err != nil {
		return "", "", err
	}
	return loopHow,
		"note: it does not come back after a reboot. This user's systemd units do not outlive the login here;\n" +
			"after `loginctl enable-linger`, running the invite line again makes it a service.", nil
}

func serviceRunning(p hostPaths) (bool, string) {
	if _, err := os.Stat(unitPath()); err == nil {
		return systemctl("is-active", "--quiet", unitName) == nil, unitKind() + unitName
	}
	return loopPid(p) != 0, loopHow
}

// stopService stops the agent however it runs and removes the unit. With
// kill false the caller is the agent itself and ends on its own.
func stopService(p hostPaths, kill bool) {
	if _, err := os.Stat(unitPath()); err == nil {
		if kill {
			_ = systemctl("disable", "--now", unitName)
		} else {
			_ = systemctl("disable", unitName)
		}
		_ = os.Remove(unitPath())
		_ = systemctl("daemon-reload")
		_ = systemctl("reset-failed", unitName) // stopping the agent by signal counts as a failure there
	}
	stopLoop(p, kill)
}

// preflightHost: nothing is special to Linux.
func preflightHost(context.Context, func(bool, string, ...any) bool, func(string, ...any)) {}

const hubUnit = "pumasi-hub.service"

func hubUnitPath() string { return filepath.Join(filepath.Dir(unitPath()), hubUnit) }

// keepHub makes the hub a systemd user unit.
func keepHub(exe, listen, _ string) (string, error) {
	if systemctl("show-environment") != nil {
		return "", errors.New("no systemd answers for this user; keep `pumasi up` running some other way")
	}
	if !lingering() {
		return "", errors.New("this user's systemd units end with the login; `loginctl enable-linger` (once) lets them stay")
	}
	unit := fmt.Sprintf(`[Unit]
Description=pumasi hub (places commands on the hosts that joined)

[Service]
ExecStart="%s" up -listen %s
Restart=always
RestartSec=5
%s
[Install]
WantedBy=%s
`, strings.ReplaceAll(exe, "%", "%%"), listen, unitEnv(), wantedBy())
	if err := os.MkdirAll(filepath.Dir(hubUnitPath()), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(hubUnitPath(), []byte(unit), 0o644); err != nil {
		return "", err
	}
	_ = systemctl("daemon-reload")
	if err := systemctl("enable", hubUnit); err != nil {
		return "", fmt.Errorf("systemctl enable %s: %w", hubUnit, err)
	}
	if err := systemctl("restart", hubUnit); err != nil {
		return "", fmt.Errorf("systemctl restart %s: %w", hubUnit, err)
	}
	return unitKind() + hubUnit + " (log: journalctl -u " + hubUnit + ")", nil
}

func dropHub() error {
	if _, err := os.Stat(hubUnitPath()); err != nil {
		return nil
	}
	if err := systemctl("disable", "--now", hubUnit); err != nil {
		return fmt.Errorf("systemctl disable --now %s: %w", hubUnit, err)
	}
	_ = os.Remove(hubUnitPath())
	return systemctl("daemon-reload")
}
