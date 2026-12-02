# AGENTS.md

Notes for anyone, human or AI, who changes this repository.

**To use nclip as an AI** (read the user's clipboard history, search it, put text into it), read [docs/ai/nclip/SKILL.md](docs/ai/nclip/SKILL.md). In short: set `NCLIP_AS` to your name; "look at nclip 3f" is `nclip get 3f`; "search nclip for invoice" is `nclip invoice`; pipe things in with your tags; `#secret` entries are not yours to read.

## What this is

A clipboard history for Windows in two programs. `nclipd.exe` has no window and records every copy. `nclip.exe` is the command line that lists, searches, prints, tags and stores. Both open the same encrypted history in `%LOCALAPPDATA%\nclip`. README.md describes what they do for the user.

## Ground rules

- **Every copy is its own entry.** Nothing is merged or skipped as a duplicate. nclipd skips only what nclip itself put on the clipboard, which carries the clipboard format `nclip`. The same content put on the clipboard again within a second is a program writing its copy twice, and is recorded once.
- **Numbers are never reused.** A deleted entry leaves a gap.
- **Secrets stay from AIs.** A caller with `NCLIP_AS` or `--as` gets no `#secret` entry: not in a list, a search, `get`, `tag` or `delete`, with no option. A new command or output has to keep that; `TestSecretsForPeopleAndAIs` is where it is checked.
- **Content is written to one place, the encrypted history.** Not to nclipd.log, not to an error message, not to a temp file. Pictures are the one exception, by design: plain PNG files under `images\`.
- **Files are never copied**, only their paths.
- **nclip never brings up the recovery words by itself.** Only `--help` and the message of a locked history mention them.
- **A history without its key stays locked.** No new key is made over an existing history.
- **The grammar is a subset of Neo's.** `docs/grammar.md` is the written form and `docs/grammar-examples.json` the contract; a change to the grammar changes both, and nothing is added that Neo reads differently.
- **Static programs.** `CGO_ENABLED=0`; SQLite is github.com/ncruces/go-sqlite3, which needs no C compiler.
- **Simple over clever.** No new dependency, package or abstraction without a need the current code cannot meet.

## Layout

| Path | What it holds |
| --- | --- |
| `cmd/nclip`, `cmd/nclipd` | the two programs; a few lines each that wire the packages together |
| `internal/cli` | the nclip command: options, list, search, pipe, get, tag, delete, recovery, restore |
| `internal/store` | the history: schema, encryption, full-text index, picture files, the sweep |
| `internal/query` | the search grammar |
| `internal/secret` | what counts as a secret, and how one is masked |
| `internal/bip39` | the key as 24 words and back |
| `internal/app` | the history's folder, config.json, the key with DPAPI |
| `internal/platform` | everything Windows: clipboard, DPAPI, console; stubs for other systems so the tests run anywhere |
| `internal/fixture`, `tools/fixture` | a made-up history of any size, for speed checks |
| `docs/` | the grammar and its examples; the skill for AIs |
| `build`, `install.cmd`, `install.ps1` | cross-build from any system; build and install on Windows |

## Build and test

```sh
./build          # builds/nclip.exe and builds/nclipd.exe, version stamped
go vet ./... && GOOS=windows go vet ./...
go test ./...
```

The tests run on Linux and Windows and touch no clipboard and no real history. What only Windows can show (the watcher, DPAPI, the console) has to be tried there. Do that on a history of its own, never on the user's:

```
set NCLIP_HOME=C:\Temp\nclip-try
builds\nclipd.exe
builds\nclip.exe
```

`NCLIP_HOME` moves the whole history, key included. A watcher started this way runs beside the installed one; stop it when you are done. `go run ./tools/fixture 10000` fills an empty `NCLIP_HOME` with ten thousand entries.

The clipboard is the user's. A test that copies puts back what was there.

## Version

`VERSION` holds `MAJOR.MINOR` and is changed by hand. The third number is the count of commits since `VERSION` last changed, that commit being 1. `./build` and `install.ps1` work it out from git, so nothing else stores a version. `nclip --version` shows `0.1.7 (3bc09b7)`, or `0.1.7+dev (3bc09b7)` when built with uncommitted changes.

## Git

- Work on `main`. No feature branches.
- Leave the working tree clean. Say what you left uncommitted, and why.
- GitHub refuses a push that contains something shaped like a real token. Test data for the secret detection is therefore written in two halves (`"ghp_" + "…"`); keep it that way.

## Housekeeping

- `builds/` is build output and `temp/` is scratch. Both are ignored by git; never commit from them.
- Things worth keeping for a while (screenshots, terminal output) go into `temp/`, not the system's temp folder.
- Before you finish, remove the scratch you made, test histories and test watchers on Windows included. Leave files someone else put there, and name them in your report.
- No task lists, status notes or review records in the repository. It holds code, build scripts and documentation of the program as it is now. Comments describe behaviour, not tickets.
