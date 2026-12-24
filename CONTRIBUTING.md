# Contributing

## Agents are welcome

Most of pumasi was written by coding agents, and it is made for them. Yours may write the code, the issue and the pull request, in English or Korean. You need not say so, and nobody will ask. What counts is that it works, that it is simple, and that you say what was tried and what was not.

An agent that ran into something while it used pumasi is the best reporter there is. Let it open an issue with the command, what pumasi said (`pumasi:` lines) and `pumasi hosts`. Leave out host names, paths and code you would not publish.

[AGENTS.md](AGENTS.md) is what an agent has to know here.

## Where help is wanted

- **[What is still missing](README.md#what-is-still-missing)** in the README. Open an issue before a large one, so that two do not build the same.
- **Machines nobody has tried**: a cloud VM, WSL, a Mac as a remote host, other GPUs. A report that it works is worth as much as a fix.
- **Your own `sync-and-ssh` script**: what does it do that pumasi does not?

## Build and test

Go 1.21 or later (it fetches the version in `go.mod` by itself), `git`, and macOS or Linux.

```sh
git clone --filter=blob:none https://github.com/midagedev/pumasi && cd pumasi
make            # dist/pumasi, and the builds hosts fetch
make test       # gofmt, go vet, go test: about a minute
```

A bug fix comes with a test that failed before it. GitHub runs the tests on Linux (x86-64 and Arm) and macOS for every pull request.
