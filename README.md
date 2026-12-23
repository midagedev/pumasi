# pumasi

**Run a command on whichever of your machines has room, in your working tree as it is.**

```sh
pumasi run -- cargo test
```

Uncommitted changes and new files go along. You get the command's output as it comes, and its exit code. Nothing is committed, nothing is pushed, and no CI service is involved.

It is made for coding agents: several of them building and testing in several worktrees fill one laptop quickly. With pumasi the agents, their logins and your editor stay on the machine you sit at, and the builds, the build output and the tests are elsewhere. An agent needs a shell and [one page of instructions](cmd/pumasi/SKILL.md).

*pumasi* (품앗이) is the Korean custom of neighbours taking turns to work each other's fields.

## Set up

You need Go 1.27 to build, and `git` on every machine.

**1. The hub**, on the machine you work at:

```sh
git clone https://github.com/midagedev/pumasi && cd pumasi
make install      # to ~/.local/share/pumasi/bin, linked from ~/.local/bin
pumasi service install            # or `pumasi up` in a terminal
```

**2. A host.** `pumasi invite` prints one line. Run it in a shell on the machine that should help (Linux, macOS, or WSL on Windows):

```sh
curl -fsSk --pinnedpubkey 'sha256//...' https://10.0.0.5:7411/join.sh | PUMASI_TOKEN=... sh -s --
```

`--work /big/disk/pumasi` puts the checkouts on another disk. The host checks what it needs, joins, and dials the hub from then on. It opens no port. It must reach the hub's port 7411 over the same network, a VPN or a tailnet. The toolchains are the host's own: commands get the `PATH` of the shell the line ran in.

**3. Your agent:**

```sh
pumasi skill install              # ~/.claude/skills/pumasi/SKILL.md
pumasi skill >>AGENTS.md          # for agents that read that instead
```

## Use

```sh
pumasi run -- pnpm test                          # wherever there is room
pumasi run --os linux -- cargo test              # or --os macos, --host NAME
pumasi run --with .env -- make e2e               # also send a file .gitignore names
pumasi run --get Cargo.lock -- cargo update      # bring files back
pumasi run --or-local -- go test ./...           # here, when there is no room there
id=$(pumasi run -d -- cargo test --workspace)    # do not wait for it
pumasi logs $id --tail 40; pumasi attach $id; pumasi stop $id
pumasi runs; pumasi hosts                        # --json for programs
```

Machines with a GPU, benchmarks, and commands that must not disturb each other:

```sh
pumasi run --use gpu --first 'cargo build --release' -- target/release/gate   # build without the card, run with it
pumasi run --exclusive -- ./bench.sh             # alone on the host; says how quiet it was
pumasi run --mem 100G -- ./load-model            # kept for it, and ended when it uses more
```

What a host has, and which locks of others to respect, its owner writes in `host.yaml`: [docs/hosts.md](docs/hosts.md).

A repository can keep flags of its own in `.pumasi.yaml`:

```yaml
os: linux
with: [.env.test]        # sent when it is there
get: [Cargo.lock]
env: [CI=1, API_URL]     # a value, or the value it has here
rules:                   # flags for the commands they match, so that nobody forgets them
  - match: "*gpu-gate.sh*"
    use: [gpu]
    need_env: [TIER]     # refused without --env TIER=...
```

## What it does for you

- **Moves only what changed.** The tree travels as git objects. In a repository of 32,579 files a change to one file took 0.8 s to arrive.
- **Keeps build output on the host.** The next run goes on from the last one. A new worktree starts from what another worktree built: 4.8 s instead of 43.8 s in the Rust workspace below.
- **Picks the host.** By free cores and memory, by where the repository is built already, and by what the command used the last ten times. You write no sizes.
- **Waits and says why** when no host has room.
- **Leaves people alone.** A machine someone sits at (`--desktop`; the default on a Mac) takes nothing new while there was input in the last 15 minutes, and what runs there runs at low priority.
- **Survives.** The command goes on when your connection, the hub or the agent process ends, and its output is picked up where it broke off.
- **Keeps its disk in bounds.** 50 GB a host by default (`--disk`). The checkout not used for longest goes first.

## Safety

A command runs as your user on that machine. By default it can write in that user's home only to its checkout and to toolchain caches (`sandbox-exec` on macOS, Landlock on Linux 5.19 and later). `pumasi hosts` names the hosts where that does not work, and `--open-home` turns it off.

**This is protection against accidents, not against malice.** A command can still read what the user can read (`~/.ssh` too), use the network, write outside the home where the user may, and fill caches with what it likes. An agent that may use `pumasi run -- <anything>` can do on that host what it could do in a shell there. Give it the commands you would give it here, for example `Bash(pumasi run -- cargo test:*)` in Claude Code, and run nothing you do not trust.

Whoever has an unused invite can join a machine, which then receives your working trees. An invite works once, for an hour.

## Measured

Rust workspace, `cargo build -j6`, from a Mac to a Linux container with 4 cores in a VM on the same Mac, 2026-12-23, once each. The time is all of `pumasi run`:

| | |
|---|---|
| First build | 43.8 s, 0.7 s of it moving |
| Nothing changed | 0.4 s |
| One file edited | 4.1 s |
| First build in another worktree, one file edited | 4.8 s |

More, with a comparison to building in place and to rsync, is in [docs/design.md](docs/design.md#measured). **Not measured: a real network between the machines.**

## What it does not do

- **Submodules with content, and git LFS**: refused, with exit code 125.
- **A terminal or input**: stdin is empty.
- **Dependencies outside the repository** (`path = "../lib"`): not sent.
- **Git history on the host**: `git log` and `git describe` find a single commit.
- **Limits by itself**: without `--mem` or the host's `max_mem`, a command that grows past its learned size is only counted.
- **GPU memory**: `--use gpu` is a place in a line, not a measurement.
- **Windows as a host**, other than through WSL.

## Status

Early. Tried end to end on macOS and in a Linux container. Not yet tried: a separate physical Linux host, `pumasi service install`, more than one host at work at once outside the tests.

Until December 2026 pumasi was a runner fleet for GitHub Actions. That is in the history before this version, and gone from here.

[MIT](LICENSE) © 2026 midagedev
