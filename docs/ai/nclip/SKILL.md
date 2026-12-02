---
name: nclip
description: Read and search the user's clipboard history on Windows with the nclip command, and put text into it. Use when the user says "look at nclip 3f", "search nclip for …", "it's in my clipboard history", "copy that to my clipboard", or names an entry by a short hex number.
---

# nclip

nclip keeps everything the user copies on Windows: text, links, file paths, pictures. Each entry has a number of five hex digits such as `0a3f2`, a type, a time, the program it came from (`#app:`) and who copied it (`@`).

## First: say who you are

Set `NCLIP_AS` to your own name, once, for every call:

```sh
export NCLIP_AS=kowalski          # PowerShell: $env:NCLIP_AS = 'kowalski'
```

or add `--as kowalski` to a single call. What you store is then yours (`@kowalski`), and nclip knows it is talking to an AI.

From WSL the command is `nclip.exe`, and Windows programs do not see WSL's environment: there, use `--as kowalski` on every call, or pass the variable across with `export WSLENV=NCLIP_AS:$WSLENV`.

## What the user says, and what you run

| The user says | You run |
| --- | --- |
| "look at nclip 3f" | `nclip get 3f` |
| "search nclip for invoice" | `nclip invoice` |
| "what did I copy last?" | `nclip get last` |
| "the screenshot I just copied" | `nclip get --image last -o shot.png`, then read the file |
| "what did I copy from Firefox yesterday?" | `nclip '#app:firefox' '@!yesterday'` |
| "put that on my clipboard" | `printf '%s' "$text" \| nclip '#fromkowalski'` |

`nclip` alone lists the newest entries, one line each: number, type, date and time, the start of the content. `-n 50` shows more, `-l` adds copier, tags and window title.

**Close the input when you list.** nclip stores whatever is piped into it, and the tool that runs your commands may hand it an input that stays open and silent. `nclip` alone, or with nothing but tags, then waits for something to store and never answers. End those two calls with `< /dev/null` (`< NUL` in cmd): `nclip < /dev/null`, `nclip '#invoice' < /dev/null`. A call with a word, a date, a copier, a number or a command such as `get` never waits.

## Searching

Terms are separated by spaces and all must hold:

- words: `invoice müller`
- tags: `'#invoice'`, `'#app:firefox'`, `'#type:picture'` (types: text, picture, link, file)
- who copied it: `'@wojtek'`, `'@kowalski'`
- when: `'@!today'`, `'@!yesterday'`, `'@!now-2h'`, `'@!now-7d'`, `'@!2026-12-02'`
- an entry number: `0x3f`

Quote terms that start with `#` or `@` (single quotes in bash, zsh and PowerShell), or write a backslash in front, which works in every shell, cmd included: `\#invoice`, `\@wojtek`. Exit code 1 and "nothing found" mean just that.

## Reading an entry

`nclip get 3f` prints the entry's text exactly, without anything added. Numbers work with or without leading zeros and `0x`. A picture is a PNG: `nclip get 3f -o name.png` (or `> name.png` in bash, zsh and cmd).

## Storing

Pipe text in, with your tags if you have any:

```sh
dmesg | grep -i error | nclip '#error' '#dmesg'
```

It becomes a new entry and is put on the user's live clipboard, ready to paste. There is no other way to add an entry. `nclip tag 3f '#invoice'` adds tags to an existing entry.

## #secret entries are not yours to read

Passwords, keys and tokens are tagged `#secret`. With `NCLIP_AS` set they do not exist for you: they are in no list and no search, and `nclip get` answers `entry … is secret`. That is the answer; tell the user the entry is secret and stop there. Do not unset `NCLIP_AS`, do not use `--reveal`, and do not go to the history's files to get around it. If the user wants you to have a secret, they will give it to you themselves.

The same goes for `nclip recovery` and `nclip restore`: the recovery words open the whole history and are for the user alone.
