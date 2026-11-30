# ui: the Overview

The dashboard's Overview, in Svelte 5 and TypeScript, built with Vite into
`internal/controller/web/next/`. The binary embeds that directory with the rest
of `web/`, so the Overview is served at `/next/` beside the dashboard (and
under whatever path a host page mounts it at: every URL in it is relative).

The build is committed, because pumasi builds with Go alone (`make`). After a
change here:

```sh
make ui          # npm ci, then the build into internal/controller/web/next
make test        # go test checks the build is of these sources; ui tests and svelte-check when node is here
```

`go test` fails when `web/next/source.txt` is not the hash of the files here
(see `scripts/stamp.ts` and `internal/controller/next_test.go`), so a change
committed without its build does not pass.

- `npm --prefix ui run dev` serves it with the API of a controller at
  `PUMASI_API` (default `http://127.0.0.1:7420`); `pumasi open --demo` gives one.
- Languages: `src/i18n/en.ts` has every key, `src/i18n/ko.ts` the same keys
  (the type checks it). The page takes `?lang=ko|en`, then the one chosen
  before, then the browser's. Text the controller writes (wait reasons,
  problems, findings) is shown as the controller wrote it.
- `?embed=1` drops the name in the header for a host page; `?theme=dark|light`.
