---
name: pumasi
description: Run builds, tests, linters and other heavy commands on another of the user's machines instead of this one, in the current working tree as it is (uncommitted changes included). Use before running anything slow or heavy (cargo build/test, pnpm test, go test, e2e, type checks over a large repository), when this machine is short of CPU, memory or disk, when several agents work at once, or when a command needs Linux or macOS.
---

# pumasi

`pumasi run -- <command>` runs the command on a machine with room and gives you its output and exit code, as if it had run here.

```sh
pumasi run -- cargo test -p core
pumasi run -- sh -c 'pnpm install --frozen-lockfile && pnpm test'
```

Do not commit, push or copy anything first: tracked files as they are now and new files go along. Run it from the directory you would run the command in.

## What to know

- **Only for commands whose result is their output.** Files the command writes stay on the host. To have them here, name them: `--get Cargo.lock --get 'coverage/*.json'` (paths from where you are). Formatters, code generators and `--fix` need `--get`, or run them here.
- **Ignored files do not go.** If the command needs `.env` or the like: `--with .env`. Installed packages (`node_modules`, `.venv`) are the host's own: put the install step in the command. It is quick after the first time, since the host keeps them.
- **Pipes and `&&` need a shell**: `sh -c '...'`. Without one, `pumasi run -- a && b` runs `b` here.
- **stdin is empty and there is no terminal.** Use the non-interactive form of a command.
- **Variables do not go** unless named: `--env CI=1`, `--env API_URL`.
- **Exit code 125** is pumasi's own failure (no hub, no host, a tree that cannot be sent); the reason is on stderr. 75: `--wait` was over before the command began. Any other code is the command's.
- Lines on stderr that begin with `pumasi:` are not the command's output.

## Several machines at once

```sh
pumasi run --each arch -- cargo test        # once on every architecture (or --each os, --each host)
pumasi run --shards 4 -- sh -c 'cargo nextest run --partition count:$PUMASI_SHARD/$PUMASI_SHARDS'
```

- Use `--each` when a change may behave differently on another system: `cfg`, `unsafe`, SIMD, paths, line ends.
- Use `--shards` when a suite takes minutes and its runner can split it. In single quotes, as above. With few hosts several shards share one: more shards than hosts gain little for a suite that uses every core.
- Lines begin with `[name]`; the last lines on stderr say how each ended. The exit code is the first that is not 0.
- `--get` files come to `pumasi-out/<name>/`, which is emptied at each start and is not part of the tree.
- An `--each` waits for a host that is taken or away. Bound it with `--wait 10m`; such a one ends with 75 and is **not tested**: say so.

## A GPU, a benchmark, much memory

- `--use gpu`: the command gets the card to itself among pumasi's commands and any lock the host's owner named. `pumasi hosts` lists what a host has.
- **Do not build while holding the card.** Build in `--first`, which runs before in the same checkout without it:
  `pumasi run --use gpu --first 'cargo build --release --bin gate' -- target/release/gate`.
  Two calls work too, as long as no file of the tree changed between them: the same tree goes to the same checkout. `$PUMASI_CHECKOUT` in the command is `tree` then; anything else means what is built there is of another state of the files.
- `--exclusive`: nothing else of pumasi runs on the host meanwhile. For timing. At the end stderr says how quiet the machine was; read it before you trust the numbers.
- `--mem 100G` for a command that needs much memory: that much is kept for it, and it is ended (137) when it uses more.
- `--priority high` only when the user wants it before others' commands.
- If the repository has `.pumasi.yaml`, its rules add such flags by themselves. `this repository wants --env X=...` means: decide X, do not guess it away.

## Servers and browser tests

Commands on a host share its ports, and another agent may run the same tests there now. **Never use a fixed port.** `$PUMASI_PORT` is one that only this command has, and so are the nine after it. Let the configuration read it, with the usual port for a run without pumasi:

```ts
// playwright.config.ts
const port = Number(process.env.PUMASI_PORT ?? 4173)
export default defineConfig({
  use: { baseURL: `http://127.0.0.1:${port}` },
  webServer: {
    command: `pnpm preview --port ${port} --strictPort`,
    url: `http://127.0.0.1:${port}`,
    reuseExistingServer: false, // true could test the app of another agent
  },
})
```

```sh
pumasi run --get playwright-report --get test-results -- sh -c 'pnpm install --frozen-lockfile && pnpm exec playwright install chromium && pnpm exec playwright test --reporter=html'
pumasi run -- sh -c 'PORT=$PUMASI_PORT npm run e2e'     # when the project reads another name
```

- In single quotes: `$PUMASI_PORT` has its value on the host, not here.
- Headless only. Browsers are downloaded once and kept there; `--project` in a run for each browser, all at once with one `--output` directory each, is quicker than one run. When Playwright says that system libraries are missing, tell the user: `playwright install-deps` needs root.
- `--get` brings the report and the traces back also when tests fail.
- Screenshots differ between macOS and Linux. Make the baselines on the system that compares them: `--os linux --get tests/__screenshots__`.
- **For the user to look at in their browser**: `pumasi run --forward 5173 -- sh -c 'pnpm dev --port $PUMASI_PORT --strictPort'` in the background; http://127.0.0.1:5173 here is that server while the command runs. `pumasi forward ID 5173` does it for one that runs already.
- Databases and containers on the host are shared as well. Name yours after `$PUMASI_RUN`, and remove them at the end.

## Long commands

A command longer than your tool's time limit is stopped when the tool stops `pumasi run`. Start it detached instead:

```sh
id=$(pumasi run -d -- cargo test --workspace)
pumasi logs $id --tail 40     # so far; says on stderr whether it has ended
pumasi attach $id             # wait for the end; its exit code
pumasi stop $id
```

If the connection breaks, the command goes on there; `pumasi attach` picks it up. A host that dies takes the command with it: `--failover 2m` starts it again on another host when its own is gone that long. Only for commands that may run twice (builds, tests), never for a deployment or a migration: the first one may still be running.

## When it waits or refuses

- `pumasi: waiting: <host>: <reason>`: it waits, and starts by itself. The reason names who has what is needed and for how long; a line comes at least once a minute, so a silent command is not a waiting one. `pumasi runs` shows the whole line. Let it wait, or use `--wait 2m`. Use `--or-local` only if running it on this machine is acceptable.
- `pumasi: paused: <reason>`: someone else has the machine for now. The command is stopped and goes on by itself. Do not stop or restart it.
- A command under `timeout` can run out during a pause. In a script use `"${PUMASI_TIMEOUT:-timeout}" -k 10 900 <command>`, which does not count it.
- `pumasi hosts` shows the machines and why one takes nothing. `--os linux`, `--os macos`, `--arch arm64` or `--host NAME` choose.
- `this repository stays on this machine`: the user does not want this code elsewhere. Run the command here. Do not change `config.yaml`, copy the code to another directory, or remove its remote.
- `not all of this working tree can be sent`: a submodule with content or git LFS. Run the command here.
- `has no <program>`: that host is passed over. When no host has it, tell the user what is not installed where. Do not install system software yourself. For a program inside `sh -c`, say it: `--tool node`.
- `Operation not permitted` or `Read-only file system` outside the checkout: commands may write only to the checkout, tool caches and temporary directories.

Commands run as the user's own account on that machine. Treat `pumasi run -- <command>` with the same care, and the same need for permission, as running `<command>` here.
