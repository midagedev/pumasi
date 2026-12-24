# Design

Many agents, few machines, and people who use those machines too. Three rules follow, and most of what is below serves one of them:

1. **As if it ran here.** Whatever works for a local command in a shell works for `pumasi run`: output, exit code, signals.
2. **Warm.** State stays where it was built. A run goes to the state, not the state to the run.
3. **Considerate.** Others who have a machine come first, pumasi's commands among themselves take turns, and whoever waits is told for whom.

## Parts

One binary.

| | Where | Keeps |
|---|---|---|
| `pumasi run` and the other commands | the machine you work at | snapshots of each worktree (`client/`) |
| `pumasi up`, the hub | the same machine | its key, who joined, learned sizes (`hub/`) |
| `pumasi agent` | every host | checkouts, runs, their output (`agent/work/`) |

All of it is under `~/.local/share/pumasi` (`PUMASI_DIR` moves it). Hosts dial the hub over TLS pinned to its key, and the hub speaks HTTP to them over that connection. The commands reach the hub on a unix socket only this user can open.

The hosts hold the truth about runs. A hub that ends loses only its waiting line.

**Why a CLI and a skill, and no MCP server.** An agent that works on code has a shell. There, output, exit codes, pipes, time limits, background tasks and permission rules work for `pumasi run` as for any command. An MCP server would do each of these again, and cost context in every session.

## Moving the tree

1. The index is copied, `git add -A` runs on the copy, and the tree becomes a commit. The repository is only read: new objects go to a repository of pumasi's own that borrows the project's objects. What `.gitignore` names stays behind, except what `--with` names.
2. The host says which snapshots it has. The client sends what it lacks as one thin pack.
3. The host checks the snapshot out into a *slot*.

Commands of the same tree that start together send it once: the others wait for the first (a lock file at the client, for each host). While a host has nothing of a repository, that goes for all its worktrees.

The snapshot has no parent and always the same date, so the same tree is the same commit.

## Slots

A host keeps up to three checkouts of a repository (`--slots`). The same tree of a worktree always goes to the checkout it had, beside a run that is still in it: what one command built is what the next one finds, and two commands of one tree share a build. Another state of the tree takes the free one its worktree used last, else one no other worktree used in the last ten minutes, the one that differs in the fewest files, else a new one. `$PUMASI_CHECKOUT` tells the command which it was: `tree`, `worktree`, `other` or `new`. Only files that differ are written, so what earlier runs built stays and stays valid. Untracked files that `.gitignore` does not name are removed before each run. Ignored ones (`target`, `node_modules`) stay.

So worktrees share build output. cargo, for one, tells what is stale by file times and content, and gave the right output in twelve runs of two worktrees in turn. A tool that trusts ignored files blindly can see another worktree's.

A checkout goes when nothing used it for a month, when all of them take more than `--disk`, or when less than a tenth of the disk (at most 20 GB) is free: the one not used for longest first, never one in use. Finished runs and their output go after a week.

## A run

Each run has a supervisor, a small process of its own (`internal/remote/supervise.go`). It holds the slot's lock, waits for what the command needs, runs it, and writes the exit code to a file. It needs neither the agent nor the hub: they can end, be replaced by a new build, and find the run again. Output is two files; a client reads them from an offset, so a broken connection loses nothing. After the command ends, everything left of its session is killed, whatever process groups it made. On Linux that includes what it detached with `setsid`: the supervisor adopts it. Who adopts must also do init's other duty, or a test that stops a daemon and looks whether it is gone finds a zombie: a small process above the command (`pumasi reap`) does that.

**Ports.** Commands on a host share its network. Two worktrees of one project start their test servers at the same port, and the second fails, or worse, tests the first one's application. So the supervisor takes ten ports for each run (from 21000 up, a lock file for each ten), after trying that nothing else on the machine has them, and names the first in `$PUMASI_PORT`. A network namespace for each run would need no change in the project, but takes privileges, does not exist on macOS, and cuts the command off from the host's own services.

The first Ctrl-C stops the command. SIGKILL and a lost connection do not.

`--get` paths are packed before the slot is given up, whatever the exit code, and unpacked without ever leaving the working tree.

## Choosing a host

`internal/hub/place.go` is a pure function of the hosts' last state (read every two seconds) and the places given out and not yet used.

A host is out while it is not connected, of another OS or architecture, not one the user allows for the repository, without a program the command needs, has someone at it, is short of disk or memory (kernel pressure, while less than a quarter is available: the kernel also counts a service that only fills its own cgroup), has no free slot, or has less free than the command needs. *Free* is the machine less what everything else on it uses and a small reserve, less for each run the larger of its expected and its present use.

Among the others: the one with the fewest commands of the same `--shards`, then one that has this very tree, then not one known to be much slower, then one where this worktree ran, then one that has the repository, then a server before a desktop, then the most free cores.

**Slower** is judged by the very same command, in the same directory, on hosts where it succeeded at least twice: 1.5 times the median of the fastest. That is before warmth, since a warm checkout is a gain once and a slow machine a loss every time.

**Programs.** `cargo` in `pumasi run -- cargo test` is looked for on the `PATH` commands get on each host, before the place is chosen. In a script nobody looks; `--tool` or `tools` in `.pumasi.yaml` name what it needs. With `--first`, which may install it, nobody looks either.

**What stays.** `config.yaml` at the hub is read by `pumasi run` before the tree is touched. A repository is known by the working tree's directory, by that of the repository it is a worktree of, and by its remotes, so that a worktree elsewhere does not slip through. A file with a mistake lets nothing go. An alias of `~/.ssh/config` is a host of its own to it (`work:acme/x` is `work/acme/x`), so it needs an entry, or `*/acme`.

What a command needs is learned from the last ten runs of its kind in the repository (`cargo test`, or the whole script for `sh -c`), else guessed from the repository's other commands, else 2 cores and 4 GB. Cores are capped at half a machine: a build is only slower with fewer. `--cpus` and `--mem` say otherwise.

When there is no room the command waits. Smaller ones may pass it for two minutes. After that the hosts it could use are kept for it.

## Several at once

`--each` and `--shards` are one snapshot and several ordinary runs, started and followed by one `pumasi run`. The hosts and the hub know only that they belong together (`Needs.Group`), to spread them. Each has its own size, place in the line, output and id. `--shards` beyond the number of hosts share a checkout, as two commands of one tree always do.

## A lost host

`--failover` watches the hub's list of hosts. It counts only looks at which this run's host was away and another was there; so neither the sleep of the machine you work at nor its lost network moves a command. A host that comes back and says that the run ended without an exit code went down, and that counts at once. The same snapshot then starts on another host. When it ends, the first run is stopped if its host is back. Until then both may run: hence only on request.

## A port of a run

`--forward` listens at 127.0.0.1 here. Each connection becomes an HTTP upgrade through the hub to the host, over the connection the host keeps, and there to `$PUMASI_PORT` or one of the nine after it. The host opens nothing, and connects to no other port than the run's own.

## Resources, the machine alone, and the locks of others

These are decided on the host, by the supervisors, with `flock`: a lock is gone when its process is, however it ended. The hub looks at the same things first only to send a command where it need not wait.

- **A resource** (`--use gpu`) is a lock file for each unit, besides the locks `host.yaml` names. A run takes all it needs or nothing, so two runs cannot wait for each other.
- **`--exclusive`**: the run takes the machine's lock, which keeps other commands from starting, and waits until those that run have ended. Every other run first marks itself active and then looks at that lock, so one of the two always sees the other.
- **The line**: a waiting run has a file in `queue/`, named by priority and time and locked by the run. It waits for those before it that want the same.
- **`--first`** runs in the slot the main command will use, and holds neither. Of two separate runs the second finds the same checkout as long as the tree did not change, unless another worktree needed it in between, which `$PUMASI_CHECKOUT` tells.
- **Others** are asked with a shared lock, which other askers do not refuse. `quiet` covers scripts that let go of a lock for seconds between two steps.

## Pausing

With `pause: true` the supervisor looks once a second whether `always` is busy, stops the command's processes with SIGSTOP, and continues them when it has been quiet for long enough. Two things must not be stopped:

- **What someone waits for.** A stopped process that holds the benchmark's own lock would block the benchmark for good. So a run with `--use` or `--exclusive` goes on, and on Linux one that has a named lock file, cargo's download lock or a GPU open. *Open* stands for *locked* here. That was wrong once: cargo keeps `.package-cache-mutate` open for the whole build, and no build paused until that file was left out.
- **A clock.** `timeout` goes on counting. `$PUMASI_TIMEOUT` adds up the time it runs itself, and it is stopped along with the command.

Seen on a workstation: a cargo build stopped for 14 minutes and again for 8, and then finished. A command with a limit of 120 s stopped for 4 minutes and ended with 0.

## Memory limits

`--mem` and `max_mem` are enforced. Where `systemd-run --scope` works the kernel does it, in a cgroup without swap. Everywhere the supervisor also adds up the memory of the command's processes twice a second and kills them over the limit. Files a process maps do not count: a mapped model is cache.

A GPU that shares the machine's memory is a hole in this. On a DGX Spark, 2 GB of `cuMemAlloc` showed as 84 MB in the cgroup and 107 MB resident. The kernel counts it to nobody. There the supervisor adds what `nvidia-smi` says of each process. That is asked once a second, so a command that allocates very fast can pass its limit for that long. `cuMemAllocManaged` and `cuMemAllocHost` do count, and the kernel stopped both.

## Home protection

The command can write in the host user's home only to its slot, its repository's git directory, its run directory, and the caches in `internal/remote/confine.go`, together with directories that variables such as `CARGO_HOME` named when the host joined. macOS: a `sandbox-exec` profile. Linux: Landlock, applied by `pumasi confined`, which then becomes the command. It needs no privilege and no package. bubblewrap was tried first, and the kernel here refused it to an ordinary user.

With Landlock a command cannot create new entries directly in `/` or `/home`, cannot mount, and cannot gain privileges (`sudo` fails). A program that must make a directory of its own in the home does not get it. Firefox then hangs without a message, so the host makes that directory, empty, when it starts.

## Measured

All on 2026-12-23.

**One Mac as both sides, no network** (14 cores, load 13–20 from other work; before the hub was there, so without choosing a host). A Rust workspace of 1,709 files, `cargo build -j6`:

| | In place | `pumasi run` |
|---|---|---|
| First build | 23.3 s | 25.1 s |
| Nothing changed | 0.09 s | 0.42 s |
| Core crate edited (3 pairs) | 2.98, 2.77, 2.65 s | 3.08, 3.09, 2.94 s |
| Another worktree, never built (234 files differ) | 22.2 s | 17.3 s |

The two worktrees took 1.6 + 1.3 GB in place and 2.5 GB in the slot they shared.

A repository of 32,579 files, moving only. rsync ran with `-a --delete` and `.gitignore` as its filter, untuned:

| | `pumasi run` | rsync |
|---|---|---|
| First time | 9.7 s (216 MB) | 17.0 s |
| One file changed (3 times) | 0.86, 0.83, 0.79 s | 4.6, 3.3, 3.6 s |

**Mac to a Linux container (4 cores) in a VM on it**, through the hub, the same workspace with a newer commit, once each: first build 43.8 s, nothing changed 0.4 s, one file edited 4.1 s, first build in another worktree with one file edited 4.8 s. The second worktree was at the same commit as the first, which is the best case: compare 17.3 s above, where 234 files differed.

**Mac to a workstation** (64 threads, shared with other work, 12 jobs at `nice` 19), a lint of another Rust workspace, once each. The other column is the rsync and ssh script the project used before:

| | `pumasi run` | rsync and ssh |
|---|---|---|
| Nothing changed | 2 s | 4 s |
| One file edited | 39 s | 41 s |

The first run is left out: pumasi had sent the tree and built some crates before.

**Breaking it**, in the container: during a 20-second command the hub was killed with SIGKILL and started again, then the agent. The client printed all 20 lines once and ended with the command's exit code.

## Not solved

- Files changed with skip-worktree or assume-unchanged are sent as the index has them.
- A file named by `--with` is stored on the host, in the snapshot, until its objects are dropped.
- The first run after a lockfile change installs packages again in every slot.
- On macOS a command can pass its memory limit for up to half a second.
- `always` has no exception for the one whose hold it is: who holds the machine by hand runs by hand, or uses `--exclusive`.
