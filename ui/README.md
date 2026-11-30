# ui: the dashboard page

The page the binary serves at `/`, in Svelte 5 and TypeScript, built with Vite
into `internal/controller/web/app/`. Three views: Overview (the default), Map
and List. The page before it is at `/classic/` for one release
(`internal/controller/web/classic/`, frozen).

The build is committed, because pumasi builds with Go alone (`make`). After a
change here:

```sh
make ui          # npm ci, then the build into internal/controller/web/app
make test        # go test checks the build is of these sources; ui tests and svelte-check when node is here
```

`go test` fails when `web/app/source.txt` is not the hash of the files here
(see `scripts/stamp.ts` and `internal/controller/app_test.go`), so a change
committed without its build does not pass.

- `npm --prefix ui run dev` serves it with the API of a controller at
  `PUMASI_API` (default `http://127.0.0.1:7420`); `pumasi open --demo` gives one.
- `src/legacy/` is the map's drawing (iso, world, draw) and the words it and
  the panels share (util), as the classic page has them. Plain JavaScript,
  tested by `test/legacy.test.ts`; the classic page keeps its own copy until it goes.
- Languages: `src/i18n/en.ts` has every key, `src/i18n/ko.ts` the same keys
  (the type checks it). The page takes `?lang=ko|en`, then the one chosen
  before, then the browser's. Text the controller writes (wait reasons,
  problems, findings), the map's own drawing and the longer sentences of
  `src/legacy/util.js` are English as written.
- Query: `?view=map|list|priority`, `?embed=1` (a host page's frame: no name
  in the header, no name or token fields), `?theme=dark|light`, `?motion=off`,
  `?lang=`, `?at=` (the demo's clock), `?host= ?class= ?runner= ?job=
  ?panel=explain` (open those details), `?legend=on|off`, `?stress=n`.
