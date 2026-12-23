# `pumasi run`: a command on another machine, in the tree as it is

    pumasi run -- cargo test

It runs the command in a copy of this working tree, uncommitted changes and new files included, prints its output as it comes, and ends with its exit code. GitHub is not involved.

**This is a first slice, to be measured.** It works on one machine: `pumasi lend` serves it on a unix socket. It is not yet connected to the hosts that join a controller, does not choose a host, learn sizes, limit disk, or fetch files back.

## How the tree gets there

1. The index is copied, `git add -A` runs on the copy, and the tree becomes a commit. The repository is only read: new objects go to pumasi's own directory. What `.gitignore` names stays behind.
2. The host says which snapshots it has. The client sends the objects it lacks as one pack.
3. The host has up to two checkouts ("slots") of a repository. It takes the one this worktree used last, else the free one that differs in the fewest files, else a new one. Only files that differ are written, so build output stays and stays valid.
4. The command runs in its own session. It goes on when the client or `lend` goes away; `pumasi run --attach <id>` shows it again. Ctrl-C stops it.

The snapshot has no parent and always the same date, so the same tree is the same commit. Within the checkout there is no history: `git describe` and `git log` do not show the project's.

## Measured

One Apple silicon Mac as both sides, 14 cores, load 13–20 from other work, 2026-12-23. **No network is in these numbers, and no Linux host was tried.**

A Rust workspace (1,709 files; `cargo build -j6`, debug):

| | In place | `pumasi run` | of which moving |
|---|---|---|---|
| First build | 23.3 s | 25.1 s | 0.6 s |
| Nothing changed | 0.09 s | 0.42 s | 0.3 s |
| Core crate edited (3 pairs) | 2.98, 2.77, 2.65 s | 3.08, 3.09, 2.94 s | 0.3 s |
| Another worktree, 6 days older, never built (234 files differ) | 22.2 s | 17.3 s | 0.5 s |
| Back to the first worktree | not measured | 3.4 s | 0.5 s |

The two worktrees took 1.6 + 1.3 GB in place, and 2.5 GB in the one slot they shared.

A repository of 32,579 files, moving only:

| | `pumasi run` | rsync to a plain directory |
|---|---|---|
| First time | 9.7 s (216 MB sent) | 17.0 s |
| Nothing changed | 1.5 s | not measured |
| One file changed | 0.86, 0.83, 0.79 s (0.6 KB sent) | 4.6, 3.3, 3.6 s |
| Another worktree (456 files differ) | 2.0 s | not measured |

rsync ran with `-a --delete` and `.gitignore` as its filter, and was not tuned. The checkout was compared with the source by `diff -r`: the same.

Two worktrees that differ in one source file, run in turn 6 times each in one slot, each printed its own output every time.

## Not solved

- **Files `.gitignore` names** (`.env`) do not go. A `--with` list is needed.
- **Submodules with content and git LFS** are refused, not left out in silence. A path dependency outside the repository fails in the build.
- **Files changed with skip-worktree or assume-unchanged** are sent as the index has them.
- **Results** (coverage, snapshots, a lockfile) stay on the host.
- **Disk**: nothing is removed yet: slots, run logs, old objects on either side.
- **Isolation**: the command is this user's process on the host. It gets only `HOME`, `PATH`, the locale and the like, and what `--env` names, but can read and delete what the user can.
- **Ignored output is shared between worktrees.** cargo tells by file times; a tool that does not may use another worktree's output.
- **No terminal and no input**: stdin is empty.
