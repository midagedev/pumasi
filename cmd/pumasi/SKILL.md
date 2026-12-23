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
- **Exit code 125** is pumasi's own failure (no hub, no host, a tree that cannot be sent); the reason is on stderr. Any other code is the command's.
- Lines on stderr that begin with `pumasi:` are not the command's output.

## Long commands

A command longer than your tool's time limit is stopped when the tool stops `pumasi run`. Start it detached instead:

```sh
id=$(pumasi run -d -- cargo test --workspace)
pumasi logs $id --tail 40     # so far; says on stderr whether it has ended
pumasi attach $id             # wait for the end; its exit code
pumasi stop $id
```

If the connection breaks, the command goes on there; `pumasi attach` picks it up.

## When it waits or refuses

- `pumasi: waiting: <host>: <reason>`: there is no room now, and it starts by itself. Let it wait, or use `--wait 2m`. Use `--or-local` only if running it on this machine is acceptable.
- `pumasi hosts` shows the machines and why one takes nothing. `--os linux`, `--os macos` or `--host NAME` choose.
- `not all of this working tree can be sent`: a submodule with content or git LFS. Run the command here.
- A command that is missing on the host: tell the user what is not installed there. Do not install system software yourself.
- `Operation not permitted` or `Read-only file system` outside the checkout: commands may write only to the checkout, tool caches and temporary directories.

Commands run as the user's own account on that machine. Treat `pumasi run -- <command>` with the same care, and the same need for permission, as running `<command>` here.
