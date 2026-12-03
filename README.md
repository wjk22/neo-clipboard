# nclip

**A clipboard history that finds things.** Press **Ctrl+`**, type a few letters, press Enter, and it's pasted. Every text, link, picture and file path you copy is kept, with its time, the program it came from and the window you were in. Search it from the popup, from the command line, from WSL, or let your AI teammates search it for you.

```
> nclip
0a3f4  picture   2026-12-02 18:21  Tasks – Roundtable — Mozilla Firefox · 1280×400
0a3f3  link      2026-12-02 18:20  https://github.com/wjk22/neo-clipboard
0a3f2  text:148  2026-12-02 18:14  goroutine 1 [running]: main.main() /home/wjk/src/…
0a3f1  secret    2026-12-02 18:02  ghp_…4a
0a3f0  file      2026-12-02 17:55  C:\Users\wjk\Downloads\offer.pdf (+2 more)
```

What makes it different:

| | |
| --- | --- |
| **Keyboard first** | The popup opens at your mouse pointer with the cursor in the search field. Lower case searches, capitals are commands, Enter pastes. The mouse works too, but you never need it. |
| **Search that knows when and who** | Words, `#tags`, `@who-copied`, `@!yesterday`, `@!now-2h`, entry numbers. Found words light up in yellow. |
| **Every copy counts** | No merging and no "duplicate skipped". Copy the same thing twice and you have two entries, each with its own number and time. |
| **Encrypted, with recovery words** | The whole history is one encrypted file, its key locked to your Windows login, and 24 recovery words bring it back on a new machine. |
| **Secrets stay secret** | Passwords, keys and tokens are recognised, masked as `ghp_…4a` and kept away from AIs. |
| **Pictures you can find** | Screenshots are plain PNG files, one folder per month, named by date and time. Open them in Explorer, or find them by the window they came from. |
| **A command line that pipes** | `nclip invoice`, `nclip get 3f`, `dmesg \| nclip \#error`. Works in cmd, PowerShell, bash, zsh and WSL. |
| **Built for AI teammates** | AIs read and search your history with one skill file, store things for you under their own name, and never see a `#secret`. |
| **Small and local** | Two Go programs, no installer wizard, no administrator rights, no account, no cloud, no telemetry. No Node, no Electron. |

## Install

Windows 10 or 11.

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
install
```

That builds `nclip.exe` and `nclipd.exe`, copies them to `%LOCALAPPDATA%\Programs\nclip`, puts that folder on your PATH, and starts `nclipd` now and at every login. `nclipd` is the part that records what you copy; it owns the popup and the tray icon. The installer asks nothing and needs no administrator rights. If Go is not installed, it fetches Go from go.dev into the clone for the build.

From bash or zsh (Git Bash, MSYS), run `./install.cmd` or `cmd //c install`: a plain `install` there is the Unix tool of the same name.

To update: `git pull`, then `install` again. To remove: `install -Uninstall`; your history stays.

## The popup

Press **Ctrl+`** in any program. The history opens at the mouse pointer, on the screen the pointer is on, moved inward near an edge so all of it is visible. The cursor is in the search field and the newest entry is selected.

Type to search, **↑ ↓** to choose, **Enter** to paste into the program you came from, at its cursor. **Esc** closes the popup and you are back where you were.

What you type in lower case is the search, with the same words, `#tags`, `@copiers`, `@!dates` and `0xnumbers` as on the command line, and no backslashes needed. Capitals are commands:

| | |
| --- | --- |
| **Tab** | switch between one plain line per entry and two columns: the content on two lines, beside it the number in bold, the type, date and time, and the tags. The type word has its colour: picture magenta, link cyan, file blue, secret red. nclip remembers your choice. |
| **Shift+P** | preview the whole entry: text with syntax colouring, a picture at full size. ↑ ↓ go to the previous and next entry, PgUp PgDn scroll, Esc goes back. |
| **Shift+D** | details: the exact time, the program, the window, the size, a picture's file, who copied it, its number and tags |
| **Shift+T** | tag it: type tags in the line that opens, Tab completes tags you used before, Enter adds them |
| **Shift+R** | show a secret in full, until the popup closes |
| **Shift+Tab** | whose copies: all, then each of your personas (see [Who copied](#who-copied)) |
| **PgUp PgDn, Ctrl+Home, Ctrl+End** | move further |

Because capitals are commands, the search field never holds one: a date with a time is typed with a small t, `@!2026-12-02t18:00`. While the search can't be read yet, for example a date half typed, the list stays as it was, the last row says what is missing, and Enter pastes nothing.

The preview is as large as what it shows: a short line gives a small window, a long text or a big picture one of up to most of the screen. Move it by its top row and resize it by its edges. It comes back there the next time and is never larger than you made it. This is remembered per screen; if that screen is gone, it opens in the middle of the one you are on.

**Pasting gives the original:** a text as it was copied, a picture as a picture, copied files as files (or as their paths, in a program that takes text). nclip types the paste only into the window you came from. If another window has come to the front meanwhile, something else was copied, or you still hold Ctrl, Shift, Alt or Win, it types nothing: the entry is on the clipboard and Ctrl+V pastes it. The same goes for windows that run as administrator.

The popup follows Windows' dark or light setting.

### Another hotkey

Put it in `%LOCALAPPDATA%\nclip\config.json`; it counts from the next start of `nclipd`:

```json
{
  "hotkey": "Ctrl+Alt+V"
}
```

`Ctrl`, `Alt`, `Shift` and `Win` with a letter, a digit, `F1`–`F24` or `Space`. The `` ` `` is the key left of the 1, whatever your keyboard prints on it. A plain key, or one with Shift only, is a key you type and is refused as a hotkey (function keys are the exception). If another program holds the hotkey already, `nclipd.log` says so and the tray icon still opens the popup. Ctrl+` is also the terminal key in VS Code and Windows Terminal; while nclipd runs, it is nclip's.

### The tray icon

A click opens the popup; pointing at it shows the persona your copies are recorded for. A right click offers your personas, **Pause** and **Quit**. While paused, nothing you copy is recorded and the icon turns grey with a pause sign; what you pipe into `nclip` yourself is still stored. nclipd always starts recording. Windows tucks new tray icons behind the **^**; drag it out to keep it in view.

## The command line

| | |
| --- | --- |
| `nclip` | the newest entries |
| `nclip invoice müller` | search for words |
| `nclip \#app:firefox \@!yesterday` | what you copied from Firefox yesterday |
| `nclip get a3f2` | print entry 0a3f2 exactly |
| `nclip get a3f4 > error.png` | a picture, as a PNG file |
| `nclip get --image last -o error.png` | the newest picture (use `-o` in Windows PowerShell 5, whose `>` damages pictures) |
| `nclip tag a3f2 \#invoice` | add a tag |
| `nclip delete a3f2` | delete an entry for good, with its picture file |
| `dmesg \| grep error \| nclip \#error` | store what comes through the pipe, tagged, and put it on the clipboard |

Each line shows the entry's number, its type, when it was copied and how it starts. A text of three lines or more shows its line count, `text:148`. `-l` adds a second line with who copied it, its tags and the window title; `-n 50` shows more than the usual twenty. Output into a pipe or a file is plain text without colour codes.

Numbers are five hex digits, count up and are never reused. Every copy is its own entry; only a program that puts the same copy on the clipboard twice within a second (the Snipping Tool does) is recorded once. When you copy something you tagged before, the new entry gets the same tags.

### Searching

A query is words, tags, copiers, dates and numbers, in any order, and all of them must hold.

| | |
| --- | --- |
| `invoice` | a word in the content, the window title or a tag starts with *invoice* |
| `#invoice` | tagged *invoice*; nclip itself sets `#type:…` and `#app:…` |
| `@wojtek` | copied by wojtek, or by a persona such as wojtek-work |
| `@!today` `@!yesterday` `@!now-7d` `@!now-2h` `@!2026-12-02` `@!2026-11` | when it was copied |
| `0xa3f2` | entry 0a3f2 |

Shells have their own use for `#`, `@` and `!`, so put a backslash in front: `nclip \#invoice \@wojtek \@!now-7d`. nclip takes the backslash off, and this works the same in cmd, PowerShell, bash and zsh (where `!` wants one too: `\@\!now-7d`). The whole grammar is in [docs/grammar.md](docs/grammar.md); it is a subset of Neo's.

Two shell notes. Windows PowerShell 5 turns every non-ASCII character into `?` before handing text to another program, so `Müller` arrives as `M?ller`; put `$OutputEncoding = [Text.UTF8Encoding]::new($false)` into your profile. PowerShell 7 and cmd need nothing. And since nclip stores whatever is piped into it, a script that starts `nclip` with an input that stays open makes it wait; close the input for a list: `nclip < NUL` in cmd, `nclip < /dev/null` in bash and zsh.

## WSL

nclip works from WSL today, through Windows interop. WSL adds the Windows PATH by default, so the command is there as `nclip.exe`:

```sh
alias nclip=nclip.exe                    # in ~/.zshrc or ~/.bashrc

nclip                                    # the newest entries
nclip build log                          # search
nclip get 3f                             # print an entry
nclip get --image last > shot.png        # the newest screenshot, into your Linux folder
make 2>&1 | nclip \#build                # store a build log, tagged, and put it on the clipboard
```

What you pipe in from WSL lands on the Windows clipboard, ready to paste in any Windows program, and everything you copied in Windows is searchable from your Linux shell. `>` in bash and zsh writes pictures byte for byte, so it is the easy way to get a screenshot into a Linux folder.

Windows programs don't see WSL's environment. For `NCLIP_AS` (see [AI teammates](#ai-teammates)), pass it across once:

```sh
export WSLENV=NCLIP_AS:$WSLENV
```

## AI teammates

nclip is made to share with the AIs you work with. You say "look at nclip 3f" or "search nclip for the invoice", and they run `nclip get 3f` or `nclip invoice`. You copy an error in a browser, and your coding agent reads it without you pasting it into the chat. They copy a result for you, and it is on your clipboard and in your history, under their name.

**Give them the skill.** [docs/ai/nclip/SKILL.md](docs/ai/nclip/SKILL.md) is everything an AI needs, in Claude's skill format. For Claude Code, copy the folder to `~/.claude/skills/nclip/`. For other agents, put the file where they read their instructions, or point them to it from their AGENTS.md.

**They say who they are.** An AI sets `NCLIP_AS` to its own name (`export NCLIP_AS=kowalski`) or adds `--as kowalski` to a call. What it stores is then its own, `@kowalski`, so you always see who put what on your clipboard, and `\@kowalski` finds all of it.

| You say | The AI runs |
| --- | --- |
| "look at nclip 3f" | `nclip get 3f` |
| "search nclip for invoice" | `nclip invoice` |
| "what did I copy last?" | `nclip get last` |
| "the screenshot I just took" | `nclip get --image last -o shot.png`, then reads the picture |
| "what did I copy from Firefox yesterday?" | `nclip '#app:firefox' '@!yesterday'` |
| "put that on my clipboard" | `printf '%s' "$text" \| nclip '#fromkowalski'` |

**They never see your secrets.** For a caller with `NCLIP_AS` or `--as`, a `#secret` entry does not exist: it is in no list and no search, `nclip get` answers only that the entry is secret, and the recovery words are not theirs to ask for. The skill tells them to stop there.

To be clear about what that is: an agreement with the AI, not a wall. Windows does not enforce it. A program running as you can call nclip without `NCLIP_AS`, and can read the key and the picture files just as you can. For AIs that follow their instructions, it keeps your passwords out of their context.

## Who copied

Out of the box, everything you copy belongs to your Windows user name. To keep work and private apart, list your personas in `%LOCALAPPDATA%\nclip\config.json` and name the active one:

```json
{
  "personas": ["wojtek-work", "wojtek-private"],
  "active": "wojtek-work"
}
```

`@wojtek` then finds both, `@wojtek-work` one. Switch with **Shift+Tab** in the popup or from the tray menu. The chosen persona filters the list and records what you copy from then on; the corner of the popup names it. "all" lists everyone's copies, AIs' included, and keeps recording for the persona you had: `all · copying as wojtek-work`.

## Secrets

What looks like a password, a key or a token is tagged `#secret`, and so is whatever a password manager marks as confidential when it copies. Recognition is a best effort: it knows the common token formats and what a password usually looks like. Anything it misses you tag yourself, `nclip tag a3f2 \#secret` or Shift+T.

You see a secret as its first four and last two characters, `ghp_…4a`, or as `••••••` when it is short. Shift+R in the popup or `nclip get --reveal a3f1` shows it whole. A picture tagged `#secret` is shown only after Shift+R, and `nclip get` gives it only with `--reveal`. A secret you pipe into nclip goes onto the clipboard the way a password manager puts it there: kept out of Windows' clipboard history, its cloud clipboard and other clipboard managers.

## Where it is kept

Everything is in `%LOCALAPPDATA%\nclip`:

| | |
| --- | --- |
| `history.db` | the history and its search index, the whole file encrypted |
| `key` | the key to it, locked by Windows (DPAPI) to your login |
| `images\2026\12\2026-12-02 18-21-07 0a3f4.png` | pictures, one PNG each, a folder per month, **not encrypted**, so you can open them from Explorer |
| `config.json` | your personas and the hotkey |
| `state.json` | the popup's view and persona as you left them, and where the preview was |
| `nclipd.log` | what went wrong, never what was copied |

Copied files are not kept, only their paths.

### The recovery words

The key exists once: on this computer, for this Windows login. After a new Windows installation, or on a new computer, only the key's 24 recovery words open the history again.

```
nclip recovery           shows the 24 words
nclip recovery --copy    puts them on the clipboard instead, kept out of
                         nclip's history and Windows' clipboard history
nclip restore            asks for the 24 words and opens the history again
```

Write them down or keep them in your password manager. nclip will never remind you. To move to a new computer, copy `history.db` and `images\` into `%LOCALAPPDATA%\nclip` there and run `nclip restore`.

## Coming

nclip for **KDE Plasma** on Linux, the same popup, hotkey and paste. A native **WSL bridge**, so WSL talks to nclipd directly. **Text in pictures**: search screenshots by what's written in them, and Shift+Enter pastes a picture's text. **Marks**: mark entries and paste, tag or delete them together. **#pin** to keep entries at the top, a way to take a tag off, and **/?** for help in the popup. The Mac comes later.

## Building it yourself

`./build` cross-compiles both programs into `builds/` from Linux, macOS or Windows; it needs Go and nothing else. `go test ./...` runs the tests. [AGENTS.md](AGENTS.md) has the notes for anyone, human or AI, who changes the code.

MIT licence.
