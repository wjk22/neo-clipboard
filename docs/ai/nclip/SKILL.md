---
name: nclip
description: Read and search the user's clipboard history on Windows, Linux or a Mac with the nclip command, and put text into it. Use when the user says "look at nclip 3f", "search nclip for …", "it's in my clipboard history", "copy that to my clipboard", or names an entry by a short hex number.
---

# nclip

nclip keeps everything the user copies, on Windows, on Linux with KDE Plasma or on a Mac: text, links, file paths, pictures. Each entry has a number of five hex digits such as `0a3f2`, a type, a time, the program it came from (`#app:`) and who copied it (`@`).

## First: say who you are

Set `NCLIP_AS` to your own name, once, for every call:

```sh
export NCLIP_AS=kowalski          # PowerShell: $env:NCLIP_AS = 'kowalski'
```

or add `--as kowalski` to a single call. What you store is then yours (`@kowalski`), and nclip knows it is talking to an AI.

From WSL the command is `nclip.exe`, and Windows programs do not see WSL's environment: there, use `--as kowalski` on every call, or pass the variable across with `export WSLENV=NCLIP_AS:$WSLENV`.

On Linux the command is `nclip` and takes the variable as it is. There `#app:` names the program whose window was in front when the copy was made, which for a copy made in the background is not the program that made it.

On a Mac the command is `nclip` too. Most entries have no `#app:` there, because macOS does not tell which program copied. In a session from another computer, over ssh, nclip says that the history is locked, since the login keychain is closed there; tell the user, and do not ask for their password to open it.

## What the user says, and what you run

| The user says | You run |
| --- | --- |
| "look at nclip 3f" | `nclip 0x3f` |
| "search nclip for invoice" | `nclip invoice` |
| "what did I copy last?" | `nclip -l` |
| "and the one before that?" | `nclip -l 2` |
| "the last invoice I copied" | `nclip -l invoice` |
| "the screenshot I just copied" | `nclip -l --image -o shot.png`, then read the file |
| "what does my screenshot say?" | `nclip -l --text` |
| "what did I copy from Firefox yesterday?" | `nclip '#app:firefox' '@!yesterday'` |
| "the link I copied this morning" | `nclip -v '#type:link' '@!today'` |
| "put that on my clipboard" | `printf '%s' "$text" \| nclip '#fromkowalski'` |

`nclip` alone lists the newest entries, one line each: how each one starts, and nothing else. **Add `-v` when you need the numbers**: then each line begins with the entry's number, its type, the date and the time, as in `0003f  text  2026-12-02 18:21  …`. `-vv` adds a second line with who copied it, its tags and the window title. `-n 50` shows more than the usual twenty. The same goes for a search: `nclip -v invoice`.

**Close the input when you list.** nclip stores whatever is piped into it, and the tool that runs your commands may hand it an input that stays open and silent. `nclip` alone, or with nothing but tags and `-v`, then waits for something to store and never answers. End those calls with `< /dev/null` (`< NUL` in cmd): `nclip -v < /dev/null`, `nclip '#invoice' < /dev/null`. A call with a word, a date, a copier, a number, `-l`, `-b` or a command such as `tag` never waits.

## Searching

Terms are separated by spaces and all must hold:

- words: `invoice müller`; a word that is written in a picture finds the picture too
- tags: `'#invoice'`, `'#app:firefox'`, `'#type:picture'` (types: text, picture, link, file), `'#format:json'` (formats nclip is sure of: json, yaml, diff, log, go, sql, shell), `'#pin'` (what the user keeps at the top of their popup), `'#keep'` (what they keep for good); a tag that starts with `mem-`, as `'#mem-home'`, is something the user pastes often
- a type, short: `/t` texts, `/p` pictures, `/l` links, `/f` files, the same as `'#type:text'` and so on. In Git Bash write the tag: a word that starts with a slash becomes a path there
- who copied it: `'@wojtek'`, `'@kowalski'`
- when: `'@!today'`, `'@!yesterday'`, `'@!now-2h'`, `'@!now-7d'`, `'@!2026-12-02'`
- an entry number: `0x3f`

Quote terms that start with `#` or `@` (single quotes in bash, zsh and PowerShell), or write a backslash in front, which works in every shell, cmd included: `\#invoice`, `\@wojtek`. Exit code 1 and "nothing found" mean just that.

## Reading an entry

`nclip 0x3f` prints entry 0003f whole: its text exactly, without anything added. The number is all there is in that call; with a word beside it, `nclip 0x3f invoice`, it is a search and lists. Leading zeros don't matter. `nclip -l` prints the newest entry the same way, `nclip -l 2` the one before it, and `nclip -l invoice` the newest that the search finds. (`nclip last` is a search for the word "last".)

A picture comes to you as a PNG, because your output is no terminal: `nclip 0x3f -o name.png` (or `> name.png` in bash, zsh and cmd), `nclip -l --image -o shot.png` for the newest picture. `-b` gives any entry's bytes exactly as they are: `nclip -b 0x3f > name.png`.

`nclip --text 0x3f` prints what is written in a picture, as the system's text recognition read it; `nclip -l --text` is the text of the newest picture. It prints nothing for a picture without text. When the words are all you need, this is quicker than reading the picture. The recognition can misread a letter, so for a number or a name that matters, look at the picture as well.

## Storing

Pipe text in, with your tags if you have any:

```sh
dmesg | grep -i error | nclip '#error' '#dmesg'
```

It becomes a new entry and is put on the user's live clipboard, ready to paste. There is no other way to add an entry. `nclip tag 3f '#invoice'` adds tags to an existing entry, and `nclip untag 3f '#invoice'` takes them off. `#pin` and `#keep` are the user's way of holding on to an entry: give or take them only when asked. Text over 1 MB is not stored; nclip says so.

## #secret entries are not yours to read

Passwords, keys and tokens are tagged `#secret`, and so is a picture with one written in it. With `NCLIP_AS` set they do not exist for you: they are in no list and no search, `-l` passes over them, and asked for by number, with `--text`, `--image` or `-b` too, nclip answers `entry … is secret`. That is the answer; tell the user the entry is secret and stop there. Do not unset `NCLIP_AS`, do not use `--reveal`, and do not go to the history's files to get around it. If the user wants you to have a secret, they will give it to you themselves.

A picture can turn out to be a secret only once nclip has read what is written in it, which happens a moment after it is copied. Until then it is not in your lists and searches. Asked for by its number or with `-l`, it is read first, so that call can take a second or two. If it answers that the picture could not be read, that is the answer as well: say so, and do not fetch the file another way.

The same goes for `nclip recovery` and `nclip restore`, with a file as without: the recovery words open the whole history and are for the user alone.

## The trash is not yours either

What the user threw away in the popup is in a trash until they empty it. For you it is gone: in no list and no search, and asked for by its number nclip answers `there is no entry …`. `nclip --trash`, which shows the trash, and `nclip -gc`, which empties it, answer that the trash is not for AIs. Leave it at that. `nclip delete` deletes an entry for good, past the trash; use it only on an entry the user told you to delete.

## The rest is the user's

`nclip config` tells you where the settings file is (`config.json`: personas, hotkey, apps to ignore, days to keep). Read it if the user asks about their settings; change it only when they ask you to. The popup, with its marks, its panel and its settings page, is theirs alone: nothing in it is something you run.
