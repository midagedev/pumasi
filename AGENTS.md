# For agents that work on this repository

pumasi runs commands of coding agents on the user's other machines. [docs/design.md](docs/design.md) says how and why; read the part you change.

**Never try things on the pumasi that is installed here.** People's work runs through it. Do not run `make install`, `pumasi service`, `pumasi leave` or `pumasi up` without a directory of your own:

```sh
make && export PUMASI_DIR=$(mktemp -d /tmp/pm.XXXX)      # short: a socket's path has a limit
dist/pumasi up -listen 127.0.0.1:17411 &                 # a hub of your own
dist/pumasi invite --address 127.0.0.1:17411             # has the pin and the token for the next line
PUMASI_DIR=$PUMASI_DIR/a PUMASI_TOKEN=... dist/pumasi join --name a --server --no-service 127.0.0.1:17411 'sha256//...'
PUMASI_DIR=$PUMASI_DIR/a dist/pumasi agent &             # a host of your own, on this machine
```

Stop both when you are done, by their pids.

## Where things are

| | |
|---|---|
| `cmd/pumasi` | the command line; `run.go` is what matters most, `SKILL.md` what agents read |
| `internal/hub` | chooses the host; `place.go` is a pure function with a table of tests |
| `internal/remote` | both ends of a run: snapshot, checkouts, supervisor, home protection |
| `internal/join` | how a host joins and stays connected |

## Rules

- `make test` passes. A fix has a test that failed before.
- What runs on one system only is in `*_linux.go` or `*_darwin.go`; check the other with `GOOS=linux go vet ./...`.
- Exit codes, output and signals are the command's own. Everything pumasi says goes to stderr and begins with `pumasi:`.
- A reason to wait names who has what, and since when.
- No new dependency without a word on why. There are three.
- A change that users see goes into `CHANGELOG.md`, and into `SKILL.md` if agents should act on it. Every line there costs every agent: keep it short.
- Say in documents only what was measured or tried, and what was not.
- No names of hosts, people or companies, no paths of your machine, no tokens.
