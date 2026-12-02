# neo-clipboard

nclip is a clipboard history for Windows that you search from the command line. It keeps everything you copy: text, links, pictures and the paths of copied files, each with its time, the program it came from and the title of the window you were in.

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

That builds `nclip.exe` and `nclipd.exe`, copies them to `%LOCALAPPDATA%\Programs\nclip`, puts that folder on your PATH, and starts `nclipd`, now and at every login. It asks nothing and needs no administrator rights. If Go is not installed, the installer fetches it from go.dev into the clone for the build.

To update: `git pull`, then `install` again. To remove: `install -Uninstall`; your history stays.

## Use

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

Every copy is its own entry, with its own number; copying the same thing twice gives two entries. (Some programs put a copy on the clipboard twice within a moment, the Snipping Tool for one; that is recorded once.) Numbers are five hex digits, count up and are never used again. When you copy something you tagged before, the new entry gets the same tags.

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

AIs say who they are with `NCLIP_AS=kowalski` in their environment, or `--as kowalski` on a call, and what they store is theirs: `@kowalski`. [docs/ai/nclip/SKILL.md](docs/ai/nclip/SKILL.md) is the instruction for them, in Claude's skill format.

### Secrets

What looks like a password, a key or a token, and whatever a password manager marks as one when it copies, is kept and tagged `#secret`. You can tag anything `#secret` yourself: `nclip tag a3f2 \#secret`.

- You see a secret as its first four and last two characters, `ghp_…4a`; a short one as `••••••`. `nclip get --reveal a3f1` prints it whole.
- For an AI (anyone calling with `NCLIP_AS` or `--as`) a `#secret` entry does not exist: it is in no list and no search, and `nclip get` only answers that the entry is secret.

This keeps secrets out of what an AI reads through nclip. It is not a wall: a program that runs as you can call nclip without `NCLIP_AS`.

## Where it is kept

Everything is in `%LOCALAPPDATA%\nclip`:

| | |
| --- | --- |
| `history.db` | the history, with its search index. The whole file is encrypted. |
| `key` | the key to it, locked by Windows (DPAPI) to your login |
| `images\2026\12\02\2026-12-02 18-21-07 0a3f4.png` | pictures, one PNG each, **not encrypted**, so you can open them from Explorer |
| `config.json` | your personas |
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

A popup to pick an entry with the keyboard, a tray icon, a bridge for WSL, and text recognition in pictures. There is also no command yet to take a tag off an entry.

## Building it yourself

`./build` cross-compiles both programs into `builds/` from Linux, macOS or Windows; it needs Go and nothing else. `go test ./...` runs the tests. [AGENTS.md](AGENTS.md) has the notes for changing the code.

MIT licence.
