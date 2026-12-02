# neo-clipboard

nclip is a clipboard history for Windows. **Ctrl+`** brings it up over whatever you are working in, to search and paste with the keyboard; `nclip` on the command line lists and searches the same history. It keeps everything you copy: text, links, pictures and the paths of copied files, each with its time, the program it came from and the title of the window you were in.

```
> nclip
0a3f4  picture   2026-12-02 18:21  Tasks – Roundtable — Mozilla Firefox · 1280×400
0a3f3  link      2026-12-02 18:20  https://github.com/wjk22/neo-clipboard
0a3f2  text:148  2026-12-02 18:14  goroutine 1 [running]: main.main() /home/wjk/src/…
0a3f1  secret    2026-12-02 18:02  ghp_…4a
0a3f0  file      2026-12-02 17:55  C:\Users\wjk\Downloads\offer.pdf (+2 more)
```

## Install

Windows 10 or 11.

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
install
```

That builds `nclip.exe` and `nclipd.exe`, copies them to `%LOCALAPPDATA%\Programs\nclip`, puts that folder on your PATH, and starts `nclipd`, now and at every login. `nclipd` is the part that records what you copy; it has the popup and an icon in the tray. It asks nothing and needs no administrator rights. If Go is not installed, the installer fetches it from go.dev into the clone for the build.

To update: `git pull`, then `install` again. To remove: `install -Uninstall`; your history stays.

## The popup

Press **Ctrl+`** in any program. The history comes up at the mouse pointer, on the screen the pointer is on, with the cursor in the search field and the newest entry selected; near an edge of the screen it is moved inward, so that all of it is seen. Type to search, **↑ ↓** to select, **Enter** to paste the selected entry into the program you came from, at its cursor. **Esc** closes the popup and you are back where you were. Everything works from the keyboard; the mouse works too (a click selects, a double click pastes).

What you type in lower case is the search, with the same words, `#tags`, `@copiers`, `@!dates` and `0xnumbers` as on the command line, and no backslashes. What the search found is marked in yellow: the words where they start a word, the tags you named, in the list, the preview and the details. Capitals are commands:

| | |
| --- | --- |
| **Shift+P** | preview the selected entry whole: text with its syntax coloured, a picture at full size. ↑ ↓ go to the previous and next entry, PgUp PgDn scroll, Esc goes back. |
| **Shift+D** | its details: when it was copied to the second, the program, the window, its size, a picture's file, who copied it, its number and tags |
| **Shift+T** | tag it: type tags in the one line that opens, Tab completes a tag you used before, Enter adds them |
| **Shift+R** | show a secret in full, until the popup closes. A picture you tagged `#secret` is not shown in the preview before. |
| **Tab** | switch between one plain line per entry and two columns: the content on two lines, and beside it the number, the type, date and time, and the tags. nclip remembers which you used last. |
| **Shift+Tab** | whose copies: all, then each of your personas (see [Who copied](#who-copied)) |
| **PgUp PgDn, Ctrl+Home, Ctrl+End** | move further |

Because capitals are commands, the search field holds none: a date with a time is typed with a small t, `@!2026-12-02t18:00`. While the search can't be read, as a date half typed, the list stays as it was and the last row says what is wrong; Enter pastes nothing then.

The preview's window is as large as what it shows: a short line gives a small window, a long text or a large picture one of up to most of the screen. You can move it with the mouse by its top row and resize it by its edges. It comes up there the next time, and is then never larger than you made it. Until you move it, it is in the middle of the screen. This is remembered for each screen you call the popup on; if the screen you left the preview on is gone, it opens in the middle of the one you are on.

Pasting gives the original: a text as it was copied, a picture as the picture, copied files as files (or as their paths, in a program that takes text). What you paste stays on the clipboard. nclip types the paste only into the window you came from: if another window is in front by then, if something else was copied meanwhile, or if you keep Ctrl, Shift, Alt or the Windows key down, it types nothing; the entry is on the clipboard, and Ctrl+V pastes it. The same goes for a window that runs as administrator, which takes no paste from nclip.

The popup follows Windows' dark or light setting.

Another hotkey goes into `%LOCALAPPDATA%\nclip\config.json` and counts from the next start of `nclipd`:

```json
{
  "hotkey": "Ctrl+Alt+V"
}
```

`Ctrl`, `Alt`, `Shift` and `Win` with a letter, a digit, `F1` to `F24` or `Space`; the `` ` `` is the key left of the 1, whatever your keyboard prints on it. A key alone or with Shift only is a key you type, and no hotkey (function keys are the exception); `nclipd.log` says so, and there is no hotkey then. If another program has the hotkey already, `nclipd.log` says so, and the tray icon still opens the popup. (Ctrl+` is also what VS Code and Windows Terminal use for their terminal; while nclipd runs, the key is nclip's.)

### The tray icon

The clipboard icon in the tray opens the popup with a click; pointing at it shows the persona your copies are recorded for. A right click offers your personas, **Pause** and **Quit**. While paused, nothing you copy is recorded, and the icon turns grey with a pause sign; what you pipe into `nclip` yourself is still stored. Pause lasts until you end it or nclipd starts again: it always starts recording. Windows puts new icons behind the **^** of the tray; drag it out to keep it in view.

## The command line

| | |
| --- | --- |
| `nclip` | the newest entries |
| `nclip invoice müller` | search for words |
| `nclip \#app:firefox \@!yesterday` | what you copied from Firefox yesterday |
| `nclip get a3f2` | print entry 0a3f2 |
| `nclip get a3f4 > error.png` | a picture, as a PNG file |
| `nclip get --image last -o error.png` | the newest picture (use `-o` in Windows PowerShell 5, whose `>` damages pictures) |
| `nclip tag a3f2 \#invoice` | add a tag |
| `nclip delete a3f2` | delete an entry for good, with its picture file |
| `dmesg \| grep error \| nclip \#error` | store what comes through the pipe, tagged, and put it on the clipboard |

Each line of the list shows the entry's number, its type, when it was copied and how it starts. A text of three lines or more shows its line count: `text:148`. `-l` adds a second line with who copied it, its tags and the window title; `-n 50` shows more than the usual twenty.

Every copy is its own entry, with its own number; copying the same thing twice gives two entries. (Some programs put a copy on the clipboard twice within a moment, the Snipping Tool for one; that is recorded once.) Windows tells nclipd that the clipboard changed, and nclipd reads it a moment later, once the program has finished writing: of copies that follow each other within that moment, about a tenth of a second, only the last is there to be read. Numbers are five hex digits, count up and are never used again. When you copy something you tagged before, the new entry gets the same tags.

### Searching

A query is words, tags, copiers, dates and numbers, in any order, and all of them must hold.

| | |
| --- | --- |
| `invoice` | a word in the content, the window title or a tag starts with *invoice* |
| `#invoice` | tagged *invoice*; nclip itself sets `#type:…` and `#app:…` |
| `@wojtek` | copied by wojtek, or by a persona such as wojtek-work |
| `@!today` `@!yesterday` `@!now-7d` `@!now-2h` `@!2026-12-02` `@!2026-11` | when it was copied |
| `0xa3f2` | entry 0a3f2 |

Shells have their own use for `#`, `@` and `!`, so write a backslash in front: `nclip \#invoice \@wojtek \@!now-7d`. nclip takes the backslash off, and it works the same in cmd, PowerShell, bash and zsh (where the `!` wants one too: `\@\!now-7d`). The whole grammar is in [docs/grammar.md](docs/grammar.md); it is a subset of Neo's.

Output into a pipe or a file is plain text without colour codes.

Windows PowerShell 5 turns every character outside ASCII into `?` before it hands text to another program, nclip included: `Müller` arrives as `M?ller`. Put `$OutputEncoding = [Text.UTF8Encoding]::new($false)` into your PowerShell profile and it arrives whole. PowerShell 7 and cmd need nothing.

nclip stores whatever is piped into it, so when a script or another program starts `nclip` alone or with nothing but tags, and leaves it an input that stays open, nclip waits for something to store. Close the input for a list: `nclip < NUL` in cmd, `nclip < /dev/null` in bash and zsh.

### Who copied

Out of the box everything you copy belongs to your Windows user name. If you want to keep work and private apart, list your personas in `%LOCALAPPDATA%\nclip\config.json` and name the active one:

```json
{
  "personas": ["wojtek-work", "wojtek-private"],
  "active": "wojtek-work"
}
```

`@wojtek` then finds both, `@wojtek-work` one. The change counts from the next copy.

You switch persona in the popup with **Shift+Tab**, or in the tray icon's menu. In the popup the chosen persona does two things: the list shows only its copies, and what you copy from then on is recorded for it. The corner of the popup names it. "all" lists everyone's copies again, AIs' included, and leaves new copies with the persona they had; the corner then reads `all · copying as wojtek-work`.

AIs say who they are with `NCLIP_AS=kowalski` in their environment, or `--as kowalski` on a call, and what they store is theirs: `@kowalski`. [docs/ai/nclip/SKILL.md](docs/ai/nclip/SKILL.md) is the instruction for them, in Claude's skill format.

### Secrets

What looks like a password, a key or a token, and whatever a password manager marks as one when it copies, is kept and tagged `#secret`. You can tag anything `#secret` yourself: `nclip tag a3f2 \#secret`.

- You see a secret as its first four and last two characters, `ghp_…4a`; a short one as `••••••`. `nclip get --reveal a3f1` prints it whole. A picture you tagged `#secret` has no such short form: `nclip get` gives it with `--reveal` only.
- A secret you pipe into nclip goes onto the clipboard the way a password manager puts it there: marked to stay out of Windows' clipboard history, its cloud clipboard and other clipboard managers.
- For an AI (anyone calling with `NCLIP_AS` or `--as`) a `#secret` entry does not exist: it is in no list and no search, and `nclip get` only answers that the entry is secret.

This keeps secrets out of what an AI reads through nclip. It is not a wall, and Windows does not enforce it: `NCLIP_AS` is an agreement with the AI. A program that runs as you can call nclip without it, and can read the key and the picture files as you can.

## Where it is kept

Everything is in `%LOCALAPPDATA%\nclip`:

| | |
| --- | --- |
| `history.db` | the history, with its search index. The whole file is encrypted. |
| `key` | the key to it, locked by Windows (DPAPI) to your login |
| `images\2026\12\2026-12-02 18-21-07 0a3f4.png` | pictures, one PNG each in a folder for each month, **not encrypted**, so you can open them from Explorer |
| `config.json` | your personas and the hotkey |
| `state.json` | the popup's view and persona, as you left them, and where you left the preview |
| `nclipd.log` | what went wrong, never what was copied |

Copied files are not kept, only their paths.

### The recovery words

The key exists once: on this computer, for this Windows login. After a new Windows installation, or on a new computer, the history can only be opened with the key's 24 recovery words.

```
nclip recovery           shows the 24 words
nclip recovery --copy    puts them on the clipboard instead, kept out of
                         nclip's history and Windows' clipboard history
nclip restore            asks for the 24 words and opens the history again
```

Write them down, or keep them in your password manager. nclip will not remind you. To move to a new computer, copy `history.db` and `images\` into `%LOCALAPPDATA%\nclip` there and run `nclip restore`.

## Not there yet

A bridge for WSL, and text recognition in pictures. There is also no way yet to take a tag off an entry.

## Building it yourself

`./build` cross-compiles both programs into `builds/` from Linux, macOS or Windows; it needs Go and nothing else. `go test ./...` runs the tests. [AGENTS.md](AGENTS.md) has the notes for changing the code.

MIT licence.
