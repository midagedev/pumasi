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
| **"Works on my Mac."** The Arm and the x86 box find out later, one ssh at a time. | `pumasi run --each arch -- cargo test`: every architecture you own, at the same time. |
| **A cloud sandbox for each agent**: another bill, usually an empty machine, and your models and data are not on it. | The machines you already own, with what is on them. |

An agent needs a shell and [one page of instructions](cmd/pumasi/SKILL.md). You need not size anything: pumasi learns what a command uses.

*pumasi* (품앗이) is the Korean custom of neighbours taking turns to work each other's fields.

## Set up

macOS or Linux, on x86-64 or Arm, and `git` on every machine.

**1. The hub**, on the machine you work at:

```sh
curl -fsSL https://raw.githubusercontent.com/midagedev/pumasi/main/install.sh | sh
pumasi service install            # or `pumasi up` in a terminal
```

The [script](install.sh) checks the download against its checksum, puts it into `~/.local/share/pumasi/bin` with a link in `~/.local/bin`, and starts nothing. The same two lines update pumasi; hosts then fetch the new build by themselves. To build it yourself, with Go 1.21 or later:

```sh
git clone --depth 1 https://github.com/midagedev/pumasi && cd pumasi && make install
```

**2. A host.** `pumasi invite` prints one line. Run it in a shell on the machine that should help (Linux, macOS, or WSL on Windows):

```sh
curl -fsSk --pinnedpubkey 'sha256//...' https://10.0.0.5:7411/join.sh | PUMASI_TOKEN=... sh -s --
```

`--work /big/disk/pumasi` puts the checkouts on another disk. The host checks what it needs, joins, and dials the hub from then on. It opens no port. It must reach the hub's port 7411 over the same network, a VPN or a tailnet. A cloud VM is a host like any other once it is on that VPN or tailnet; starting it and switching it off stays with you. The toolchains are the host's own: commands get the `PATH` of the shell the line ran in. When that changes, run the line of a new invite there again.

**3. Your agents.** They use pumasi only if they know of it. The skill tells them when and how; its first lines are always in their view, the rest is read when it is needed.

| For | Run |
|---|---|
| Claude Code, all your projects | `pumasi skill install` |
| Claude Code, one repository and whoever clones it | `pumasi skill install .claude/skills`, and commit it |
| Codex, all your projects | `pumasi skill install ~/.agents/skills` |
| Codex, one repository | `pumasi skill install .agents/skills`, and commit it |
| An agent that reads `AGENTS.md` | `pumasi skill >>AGENTS.md` |

- **Look whether it arrived**: a new session of Claude Code lists `pumasi` under `/skills`. Ask it to run the tests on another machine.
- **Let it run without asking**, for the commands you choose, in `.claude/settings.json`: `{"permissions": {"allow": ["Bash(pumasi run -- cargo test *)"]}}`. Read [Safety](#safety) first.
- **Agents that start other agents** often pass on only what they write into the request. One line there helps: *Run tests with `pumasi run -- <command>`.*
- **A new version**: an update of pumasi renews the installed skills (`pumasi skill update` does only that) and leaves alone what you edited. To remove one, delete its `pumasi` directory.

**4. What must not leave this machine.** The skill for all projects is also seen in those of your employer. Say where each repository may go in `~/.local/share/pumasi/config.yaml`:

```yaml
repos:                                       # the first that matches counts; the others go anywhere
  - match: [~/work, github.com/acme]         # a directory, or a remote; worktrees elsewhere count too
    hosts: []                                # nowhere: `pumasi run` refuses
  - match: [github.com/me/app]
    hosts: [box]
```

## Use

```sh
pumasi run -- pnpm test                          # wherever there is room
pumasi run --os linux -- cargo test              # or --os macos, --arch arm64, --host NAME
pumasi run --with .env -- make e2e               # also send a file .gitignore names
pumasi run --get Cargo.lock -- cargo update      # bring files back
pumasi run --or-local -- go test ./...           # here, when there is no room there
id=$(pumasi run -d -- cargo test --workspace)    # do not wait for it
pumasi logs $id --tail 40; pumasi attach $id; pumasi stop $id
pumasi runs; pumasi hosts                        # --json for programs
```

Several machines for one command:

```sh
pumasi run --each arch -- cargo test             # once on each architecture; also --each os, --each host
pumasi run --shards 4 -- sh -c 'pnpm exec playwright test --shard=$PUMASI_SHARD/$PUMASI_SHARDS'
```

Each line of output says whose it is, and the end sums up:

```
pumasi: [linux/amd64] on box: ok, 41s
pumasi: [linux/arm64] on spark: exit 101, 38s
```

What `--get` names comes to `pumasi-out/`, a directory for each.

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

A server on a host in the browser here, and a host that may not last:

```sh
pumasi run --forward 5173 -- sh -c 'pnpm dev --port $PUMASI_PORT --strictPort'    # http://127.0.0.1:5173
pumasi run --failover 2m -- cargo test           # its host is gone for 2 minutes: again, on another
```

What a host has, and which locks of others to respect, its owner writes in `host.yaml`: [docs/hosts.md](docs/hosts.md).

A repository can keep flags of its own in `.pumasi.yaml`:

```yaml
os: linux
tools: [node]            # programs a host must have (the command's own is looked for anyway)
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
- Not one that lacks the command's program, and rather not one where this very command took half as long again as elsewhere.
- Commands of one `--shards` go to different hosts while there is room.
- With no room anywhere it waits, and says why: `gpu is in use: r-16b6 (bash gate.sh) for 4m10s, usually 5m40s`.

**Making way**
- A machine someone sits at (`--desktop`; the default on a Mac) takes nothing new while there was input in the last 15 minutes.
- The owner of a machine names in `host.yaml` the locks and files that mean "taken". Nothing starts meanwhile, and with `pause: true` what already runs stops and goes on afterwards.
- `--use gpu` and `--exclusive` give one command the card, or the whole machine.

**Surviving**
- The command goes on when your connection, the hub or the agent process ends. Its output is picked up where it broke off.
- With `--failover` it starts again elsewhere when its host does not come back. Not by itself: a command that may run twice is for you to know. A laptop that slept or lost its own network does not count as a lost host.

## Safety

A command runs as your user on that machine. By default it can write in that user's home only to its checkout and to toolchain caches (`sandbox-exec` on macOS, Landlock on Linux 5.19 and later). `pumasi hosts` names the hosts where that does not work, and `--open-home` turns it off.

**This is protection against accidents, not against malice.** A command can still read what the user can read (`~/.ssh` too), use the network, write outside the home where the user may, and fill caches with what it likes. An agent that may use `pumasi run -- <anything>` can do on that host what it could do in a shell there. Give it the commands you would give it here, for example `Bash(pumasi run -- cargo test *)` in Claude Code, and run nothing you do not trust.

Whoever has an unused invite can join a machine, which then receives your working trees. An invite works once, for an hour. Which repositories go to which hosts is in [config.yaml](#set-up). That too is against accidents: an agent that may edit the file can change it.

**What a host can do to the machine you work at.** It sees the trees it is sent, and answers with output and with the files `--get` named. It cannot send others, nor anything into `.git`, nor take another host's name without an invite. What it does send can be wrong: a built program from a host you do not trust is not to be trusted either.

The hub's port answers anyone who reaches it, and does nothing for them without an invite or a host's secret. Keep it on a private network all the same.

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

## What is still missing

What people with several machines want, and pumasi does not do yet:

| You want | Today |
|---|---|
| **Start commands from a second laptop, or from an agent on a host** | Only the machine with the hub can. |
| **Wake a sleeping machine, start a cloud VM when it is needed** | You do that. |
| **Models and data where the command goes** | Only what is in the tree travels. Put them on the hosts, and name them as a resource in [host.yaml](docs/hosts.md) so that `--use` finds the host. |
| **The same versions everywhere** | A host is asked whether it has the program, not which version. |
| **Look around where it failed** | Only what `--get` named comes back. |
| **Containers** | `docker run` works, but what the container uses is not counted or limited, and it can outlive the command. |
| **A build cache for all hosts** | Each host builds from zero once. Worktrees on one host share. |
| **A machine far away used last** | A slow link counts for nothing in the choice. It costs once for a repository, and little for each change after it. `pumasi run -v` shows the time. |
| **Shards of equal length** | Your test runner splits. pumasi does not know which part is slow. |

And limits that are here to stay for now:

- **Submodules with content, and git LFS**: refused, with exit code 125.
- **A terminal or input**: stdin is empty.
- **Dependencies outside the repository** (`path = "../lib"`): not sent.
- **Git history on the host**: `git log` and `git describe` find a single commit.
- **Limits by itself**: without `--mem` or the host's `max_mem`, a command that grows past its learned size is only counted.
- **GPU memory**: `--use gpu` is a place in a line, not a measurement.
- **Windows as a host**, other than through WSL.

## Status

Early. The agents of one project run its Rust and browser tests through pumasi. Another, in Rust and CUDA, can send its builds, tests and GPU tests; its agents have yet to do so in their daily work.

- **Tried on real machines**: a Mac as the hub, a 64-thread x86-64 workstation with a discrete GPU, and a 20-core Arm machine whose GPU shares its memory. Builds, tests and GPU tests ran on both, and on the workstation a build paused for benchmarks and went on.
- **Tried in tests only**: many worktrees at work at once.
- **Not tried**: coming back after a reboot, a cloud VM, a Mac as a remote host, WSL.

What changed, and what pumasi was before: [CHANGELOG.md](CHANGELOG.md).

## Contributing

**Contributions by coding agents are welcome**: issues, code and pull requests, in English or Korean. If your agent ran into something while it used pumasi, let it say so. [CONTRIBUTING.md](CONTRIBUTING.md) has where help is wanted, [AGENTS.md](AGENTS.md) what an agent has to know, [SECURITY.md](SECURITY.md) how to report a hole.

[MIT](LICENSE) © 2026 midagedev
