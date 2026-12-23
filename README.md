# pumasi

**Your coding agents share the machines you own.**

Three agents in three worktrees, each running `cargo test`. The fans are on, the editor stutters, the disk fills with three copies of the build, and every agent waits longer because of the other two. The workstation in the next room is idle.

```sh
pumasi run -- cargo test
```

Now the tests run there, in your working tree as it is, uncommitted changes and new files included. The agent sees the output as it comes and gets the exit code, as if it had run here.

```
$ pumasi run -- cargo test
pumasi: r-4de7752fea8e on box, goes on from this worktree's last run
...
test result: ok. 387 passed; 0 failed
```

## Does this sound familiar?

| Today | With pumasi |
|---|---|
| **One laptop, several agents.** Builds fight for the cores and you cannot work beside them. | Agents, logins and editor stay here. The builds, the tests and their gigabytes are on the other machines. |
| **"Push it and see what CI says."** A commit and a queue, to learn that it does not compile. | No commit, no push. A one-file change to a repository of 32,579 files took 0.8 s to arrive. |
| **Your own rsync and ssh script.** Until two agents sync into the same directory, or the connection drops at minute 20. | Two different trees never run in one checkout at the same time. The command goes on without you, and its output is picked up where it broke off. |
| **Every new worktree builds from zero.** | It starts from what another worktree built. With one file different: 4.8 s instead of 43.8 s. With 234 files different: 17 s instead of 22 s. |
| **An agent's build ruined the benchmark.** Or took the GPU someone else was using. | Commands wait for the locks you name and say whom they wait for. A running build can pause until the benchmark is over. |
| **A cloud sandbox for each agent**: another bill, usually an empty machine, and your models and data are not on it. | The machines you already own, with what is on them. |

An agent needs a shell and [one page of instructions](cmd/pumasi/SKILL.md). You need not size anything: pumasi learns what a command uses.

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

`--work /big/disk/pumasi` puts the checkouts on another disk. The host checks what it needs, joins, and dials the hub from then on. It opens no port. It must reach the hub's port 7411 over the same network, a VPN or a tailnet. A cloud VM is a host like any other once it is on that VPN or tailnet; starting it and switching it off stays with you. The toolchains are the host's own: commands get the `PATH` of the shell the line ran in.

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

Browser tests and other servers: each command has ten ports of its own, from `$PUMASI_PORT` on, so that agents who test the same application at once do not meet.

```sh
pumasi run --get playwright-report -- sh -c 'PORT=$PUMASI_PORT pnpm exec playwright test'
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

## How it shares

**Moving the tree**
- Only what changed travels, as git objects.
- The same tree always finds the same checkout, so what one command built is there for the next.
- A host's disk stays in bounds: 50 GB by default (`--disk`). The checkout not used for longest goes first.

**Choosing a machine**
- By free cores and memory, by where the repository is built already, and by what the command used the last ten times. You write no sizes.
- With no room anywhere it waits, and says why: `gpu is in use: r-16b6 (bash gate.sh) for 4m10s, usually 5m40s`.

**Making way**
- A machine someone sits at (`--desktop`; the default on a Mac) takes nothing new while there was input in the last 15 minutes.
- The owner of a machine names in `host.yaml` the locks and files that mean "taken". Nothing starts meanwhile, and with `pause: true` what already runs stops and goes on afterwards.
- `--use gpu` and `--exclusive` give one command the card, or the whole machine.

**Surviving**
- The command goes on when your connection, the hub or the agent process ends. Its output is picked up where it broke off.

## Safety

A command runs as your user on that machine. By default it can write in that user's home only to its checkout and to toolchain caches (`sandbox-exec` on macOS, Landlock on Linux 5.19 and later). `pumasi hosts` names the hosts where that does not work, and `--open-home` turns it off.

**This is protection against accidents, not against malice.** A command can still read what the user can read (`~/.ssh` too), use the network, write outside the home where the user may, and fill caches with what it likes. An agent that may use `pumasi run -- <anything>` can do on that host what it could do in a shell there. Give it the commands you would give it here, for example `Bash(pumasi run -- cargo test:*)` in Claude Code, and run nothing you do not trust.

Whoever has an unused invite can join a machine, which then receives your working trees. An invite works once, for an hour.

## Measured

All on 2026-12-23, once each unless it says otherwise.

| Rust workspace, `cargo build -j6`, Mac to a 4-core Linux container on it | all of `pumasi run` |
|---|---|
| First build | 43.8 s, 0.7 s of it moving |
| Nothing changed | 0.4 s |
| One file edited | 4.1 s |
| First build in another worktree, one file edited | 4.8 s |

Between two physical machines, a lint of another Rust workspace took 2 s with nothing changed and 39 s with one file edited. The rsync and ssh script it replaces took 4 s and 41 s. A slow link shows in the first send of a big repository, and hardly after it.

More, and a comparison with building in place, is in [docs/design.md](docs/design.md#measured).

## What it does not do

- **Submodules with content, and git LFS**: refused, with exit code 125.
- **A terminal or input**: stdin is empty.
- **Dependencies outside the repository** (`path = "../lib"`): not sent.
- **Git history on the host**: `git log` and `git describe` find a single commit.
- **Limits by itself**: without `--mem` or the host's `max_mem`, a command that grows past its learned size is only counted.
- **GPU memory**: `--use gpu` is a place in a line, not a measurement.
- **Windows as a host**, other than through WSL.

## Status

Early. One Rust and CUDA project can send its builds, tests and GPU tests through pumasi; its agents have yet to do so in their daily work.

- **Tried on real machines**: a Mac as the hub, a 64-thread x86-64 workstation with a discrete GPU, and a 20-core Arm machine whose GPU shares its memory. Builds, tests and GPU tests ran on both, and on the workstation a build paused for benchmarks and went on.
- **Tried in tests only**: many worktrees at work at once.
- **Not tried**: coming back after a reboot, a cloud VM, a Mac as a remote host, WSL.

What changed, and what pumasi was before: [CHANGELOG.md](CHANGELOG.md).

[MIT](LICENSE) © 2026 midagedev
