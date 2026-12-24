# Changelog

## 0.1.0 (2026-12-24)

**pumasi is something else now.** Until December 2026 it was a fleet of runners for GitHub Actions, with a dashboard. Both are gone. It now runs commands of coding agents, and yours, on the machines you own. Nothing of the old configuration carries over; the old code is in the git history.

### Running a command
- `pumasi run -- <command>` runs it in the working tree as it is, on a machine with room, with its output and exit code.
- `runs`, `logs`, `attach`, `get` and `stop` for commands that go on by themselves (`-d`).
- `--get` brings files back, `--with` sends an ignored one, `--or-local` falls back to this machine, `--wait` gives up (exit code 75).
- `--as` names a command that a wrapper script hides.
- `.pumasi.yaml` keeps a repository's flags, and rules for the commands they match.
- Commands on Linux hosts run with `LANG=C.UTF-8`, whatever the machine's language is; `--env LANG=...` or `env` in `host.yaml` changes it.
- On Linux a stopped background process is gone, not a zombie until the command ends.
- Firefox starts in tests on Linux hosts.
- `$PUMASI_PORT` and the nine ports after it belong to one command alone, so that several agents can test their servers on one machine.
- `--each host|os|arch` runs a command on each at the same time, `--shards N` splits one over the hosts.
- `--failover 2m` starts a command again on another host when its own is gone.
- `--forward 5173` and `pumasi forward ID` bring a server on a host to a port here.
- Commands of one tree that start together send it once.
- `--arch`, and `--tool` for a program the host must have. A host without the command's own program is passed over.
- `config.yaml` says which repositories may go to which hosts, or nowhere.
- `pumasi skill update` renews installed skills, and `make install` does it. An edited one is left alone.
- `pumasi skill install` follows `CLAUDE_CONFIG_DIR`.
- `pumasi skill` prints or installs the instructions for an agent.

### Sharing a machine
- Sizes are learned from earlier runs. A machine is chosen by room and by where the repository is built already.
- A host where the same command takes much longer than elsewhere is used last.
- The same tree goes to the same checkout; worktrees share build output.
- `--use gpu`, `--exclusive`, `--first`, `--priority`, and `--mem` as an enforced limit, which also counts GPU memory where the GPU shares the machine's.
- `host.yaml`: the locks, files and commands that say a machine is taken, a hold for others to see, limits on cores, memory, disk and priority.
- `pause: true` stops running commands while others have the machine. `$PUMASI_TIMEOUT` is a `timeout` that does not count the pause.

### What a host may do
- Files brought back are those `--get` named, and nothing in `.git`. `--get '*'` leaves `.git` alone.
- Another name for a joined host takes a new invite.
- `config.yaml` knows a directory through links and in another case (macOS), and a remote as `git` writes it, `insteadOf` included. A pattern that could never match is a mistake.
- Ctrl-C while the checkout is made stops the command, too.
- A command killed by `pumasi stop` ends with 137, and `--failover` does not start it again.

### Machines
- `install.sh` installs or updates from a release, without Go. `pumasi version` says which one it is.
- A service that presses against a memory limit of its own no longer closes the whole machine.
- `pumasi invite` prints one line that joins a Linux machine or a Mac. It dials the hub and opens no port.
- The hub and the hosts run as services (launchd, systemd), and hosts fetch a new build from the hub.
- Commands can write in the home only to their checkout and to toolchain caches.
