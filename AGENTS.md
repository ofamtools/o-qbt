# o-qbt: agent guide

The qBittorrent family tool (`o-qbt`, so `o qbt`). An oden app on ochazuke/cli's shell (`ocli.NewApp`, ochazuke v1.31.0, oden v1.1.0). Read `README.md`, then `../ochazuke/AGENTS.md` and `../o-inventory/{main.go,nouns.go,tui.go}`, the port it follows.

| Concern | File |
|---|---|
| `Tool`, `main`, the oden app (`NewApp` + this tool's nouns; config joins the shell's group), shortcuts, the filter-word fallback | `main.go` |
| The verb table: `verb`, `call`, running a verb (reveal the `--target`, confirm, print a person's text or JSON), the history kinds | `verbs.go` |
| The command line the v0 shell read: `param`, `--json ARGS`, `--target`, `--yes`, positional words; the JSON printer | `cliargs.go` |
| The nouns and their verbs: app, torrent, tracker, transfer, guard, category, config; `present` (the output switch) | `nouns.go` |
| The things the nouns read and the v0 standard verbs (get, list, show, yank, history; the unavailable ones) | `things.go` |
| The extension manifest (`catalog`: schemas qbt.NOUN, commands qbt.NOUN.VERB with history, saved filters) and `query` | `manifest.go` |
| The TUI: one held `table.Model` per list, every verb a command, the detail and confirm windows | `tui.go` |
| The `?` window | `help.go` |
| `--smoke`: a scripted session over a stand-in qBittorrent; the test driver | `smoke.go` |
| Key rows as data (`bindings.json`, v1 rows `{scope, mode, keys, command, args}`), modes, command specs | `bindings.go`, `bindings.json` |
| The user's bindings.json, themes.json, settings.json; `config export` | `settings.go` |
| `Version` (`-ldflags -X main.Version=`, else the build info) | `version.go` |
| Settings file, env overrides, the password prompt | `config.go` |
| The Web API session: one login per process, stop/pause fallback | `client.go` |
| What each verb asks qBittorrent; records and tables | `qbt.go` |
| Aggregations: summary per status, overview | `report.go` |
| The output engine: `Table`, formats (table, json, jsonl, tsv, csv, md, toon), humanisers | `format.go` |
| Each record type as a `Table`; the overview's rendering | `tables.go` |
| Filter words (`o qbt avz completed inactive`): the tracker table, the categories and words, word resolution, `--tracker`/`--name` patterns, tracker counts, the saved filters | `filter.go` |
| `--match`'s matcher (substring words, fuzzy, regex; smart case) | `match.go` |
| The filter's verbs (`torrent find`, `torrent vocabulary`, `tracker registry`, `tracker counts`, `guard disk`) | `filterverbs.go` |
| `complete` (filter words at the top level, verbs, flags, values) and `completion` | `complete.go` |
| `o qbt space`: free space and the guard's numbers, one number per FIELD | `space.go` |
| The guard: floor and allowance modes, baseline, marker, log, df over ssh, launchd agent | `guard.go` |
| Fake qBittorrent and the test tool; output goldens in `testdata/` (`go test -update`) | `fake_test.go` |

## Plans and todos

Family plans, todos and the roadmap live in `~/hub/o-plans/` (`README.md` is the index). Read it before planning work; add or update items there. Do not add a TODO.md or docs/plans/ to this repo.

## Invariants

- Never retry a failed login: qBittorrent bans the IP. `Client.login` runs once per process; tests pin it.
- Tests never reach the NAS or a real qBittorrent: `testTool` injects the URL, `df`, the clock and external commands.
- The password is never printed and never read from argv.
- `testdata/catalog.golden` pins the catalog (the manifest); every list noun is a schema its list command names.
- Every verb declares its history kind (`History: historyFetch` on a read, `historyChange` on a verb that acts on qBittorrent, the guard or a file, `historyAction` on one that only moves the UI); `TestEveryVerbDeclaresItsHistory` fails on one without.
- Keys are `bindings.json` rows, never key switches in code; `binding check` exits 0 (`TestBindingCheck`). Never bind function keys.
- Any visible TUI change gets a setting that turns it off (`settings.go`).

## Every commit

`gofmt -l . && GOWORK=off go vet ./... && GOWORK=off timeout 300 go test -count=1 ./... && GOWORK=off go run . --smoke && GOWORK=off go run . binding check`, and `o proj check`. Conventional commits on main, never amend.
