# nclip

**Everything you copied, one keystroke away.** A clipboard history for people who live on the keyboard: press **Ctrl+`**, type a few letters, press Enter, and it is pasted. The same search works from the command line, from WSL, and for the AIs you work with.

```
> nclip -v
0a3f4  picture   2026-12-02 18:21  Tasks – Roundtable — Mozilla Firefox · 1280×400
0a3f3  link      2026-12-02 18:20  https://github.com/wjk22/neo-clipboard
0a3f2  text:148  2026-12-02 18:14  goroutine 1 [running]: main.main() /home/wjk/src/…
0a3f1  secret    2026-12-02 18:02  s^2********3t
0a3f0  file      2026-12-02 17:55  C:\Users\wjk\Downloads\offer.pdf (+2 more)
```

> ### Memories
>
> Your address. Your IBAN. That one long command. Things you paste every week should be one tag away, so make them a memory:
>
> 1. Select the entry in the popup and press **Shift+T**.
> 2. Type `mem-home keep`, press **Enter**.
> 3. From now on, in any program: **Ctrl+`** `#mem-home` **Enter**. Pasted.
>
> `#keep` holds the entry however old it gets. Nothing to set up and nothing new to learn: a memory is a plain tag. [More in the manual.](docs/manual.md#memories)

## Why it's different

- **It answers in a blink.** The list follows every letter you type. A search over ten thousand entries takes a few milliseconds, and nclip's own tests fail if one ever takes a tenth of a second.
- **Your hand never leaves the keyboard.** Lower case searches, capitals are commands. **←** shows an entry's details, **→** its picture or its whole text, beside the list while you keep typing; **← ←** and **→ →** go from one to the other. The mouse works. You never need it.
- **A screenshot is found by a word written in it.** The text in every picture you copy is read on your computer, by Windows' own recognition, by macOS's, or on Linux by Tesseract. Type the word and there is the screenshot; Shift+Enter pastes its text instead of the picture.
- **It translates as you copy.** `/nuts en-pl` in the popup, and every text you copy is translated the moment you copy it: the preview shows it with its translation, under it or side by side, Polish into English and anything else into Polish. `/nuts en` translates everything into English instead, and a text that is English already says so. Shift+Enter pastes the translation, Ctrl+Tab turns the way round, and the tray icon switches it off and on again. Chinese, Russian, Arabic: copy a line in English and paste it in a script you can't type. Behind it is nuts, our own small translator, with a model on your own server; nuts goes open source soon. Without nuts, nclip shows no trace of it. [More in the manual.](docs/manual.md#translating)
- **Your AI teammates use it too.** Say "look at nclip 3f", and your coding agent reads what you copied, without you pasting it into the chat. What it copies for you is on your clipboard and in your history, under its own name. One [skill file](docs/ai/nclip/SKILL.md) teaches it all of that.
- **Secrets look like `s^2********3t`.** Passwords, keys and tokens are recognised, in a screenshot too. They are masked wherever they show, and the AIs that search your history get none of them.
- **The same search everywhere.** What you type in the popup is what you type in a shell: `nclip invoice`, `nclip /p \@!yesterday`, `make 2>&1 | nclip \#build`. In cmd, PowerShell, Git Bash and WSL, and in bash and zsh on Linux and on a Mac.
- **Two small programs, no bloat.** Written in Go. No account, no Node, no Electron, no browser engine. One command installs them into your own user folder.
- **Nothing leaves the machine.** The history is one encrypted file. Its key stays on your computer, on Windows and on a Mac locked to your login, and 24 recovery words bring the history back on a new one, Windows, Linux or Mac. No cloud, no sync, no telemetry. Translation, if you turn it on, sends to the server nuts uses every text you copy while it is on, and a text you preview or paste translated with Shift+Enter; never a secret, a picture, files or a link.
- **Every copy counts.** Nothing is merged or skipped as a duplicate. Each copy has its number, its time, the program it came from and who copied it, you or one of your AIs.

## Install

Windows 10 or 11:

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
install
```

That builds the two programs, puts them on your PATH and starts recording. It asks nothing and needs no administrator rights.

Linux with KDE Plasma 6 on Wayland:

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
./install
```

A guided install: a few questions with suggestions that Enter takes, then one **Deploy**. It installs into your own account; only apt asks for a password, and only for what is missing: the build's headers, and Tesseract to read pictures. KDE then asks you two things, once each: whether nclip may have its hotkey, and whether it may type the paste. [What is different on Linux](docs/manual.md#linux).

macOS:

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
./install
```

The same guided install, without a password. nclip is built on your Mac, which takes Apple's command line tools; macOS installs them if you agree. macOS then asks you one thing, once: whether nclipd may type the paste. [What is different on a Mac](docs/manual.md#macos).

[The details](docs/manual.md#install) for all three, updating and removing included.

## Try this first

Copy a few things: a line of text, a link, a screenshot. Then, three keystrokes:

1. **Ctrl+`** and the history is at your mouse pointer.
2. A few letters of what you want, and the list is down to it.
3. **Enter**, and it is pasted where you were.

Then try **→** on a screenshot, `/p` for the pictures alone, a word that is written in one of them, and `/?` for every key. In a terminal: `nclip`, `nclip -l`, `nclip /l`.

## How it compares

Checked on 3 December 2026, the row on translating on 6 December, against each tool's own documentation and source: Ditto 3.25, Windows 11's clipboard history, CopyQ 17.0, Maccy 2.8 and Ortu 2.1. ✓ is yes. – is no, which for most cells means that nothing of it is in the tool's documentation or source. A cell is empty where those don't settle it.

| | nclip | Ditto | Win+V | CopyQ | Maccy | Ortu |
| --- | --- | --- | --- | --- | --- | --- |
| Runs on | Windows, Linux (KDE Plasma), macOS | Windows | Windows | Windows, Linux, macOS | macOS | Windows, Linux, macOS |
| Usable from a WSL shell | ✓ | – | – | | – | – |
| A command line on every system it runs on | ✓ | – ¹ | – | ✓ ² | – | – |
| Made for AI teammates | ✓ ³ | – | | – ³ | – ³ | – |
| Used without the mouse | ✓ | ✓ | | ✓ | ✓ | ✓ |
| Finds text inside pictures | ✓ | – | | – | ✓ | – |
| Translates what you copy, with your own model | ✓ ⁸ | – | – | – ⁹ | – | – |
| Secrets masked | ✓ | – | ⁴ | – ⁴ | – ⁴ | optional ⁵ |
| History encrypted on disk | ✓ ⁶ | – | | optional | | secrets only, optional |
| The history stays on the machine | ✓ | ✓ ⁷ | cloud sync optional | ✓ | ✓ | ✓ |
| One binary, no Node | two, no Node | several files, no Node | built in | many files (Qt), no Node | one app, no Node | one, drawn by the system's web view |

1. Ditto's switches open, close and paste in its running window; none lists or searches the history.
2. CopyQ has a real command line on all three systems, with a scripting language behind it. It adds items and reads them by their position; its documentation prints a whole list with a short script.
3. An AI calls nclip under its own name, and one skill file tells it how. What it stores is marked as its own, and your secrets and the trash don't exist for it. That is an agreement with the AI and no wall, as [the manual](docs/manual.md#ai-teammates) says. An AI can run CopyQ's command line as anyone can, and other people have written MCP servers for CopyQ and for Maccy; neither project has anything of its own for an AI.
4. Windows, CopyQ and Maccy don't record a copy that a password manager marks as confidential. nclip records it, masked. To have a program's copies left out altogether, put it on nclip's ignore list.
5. Ortu recognises secrets; masking them is a setting that is off by default.
6. Texts, with the text read from pictures, are in the encrypted file. Pictures are plain PNG files beside it, so you can open them like any other picture.
7. Ditto can sync between computers you name, over your own network; it is off unless you set it up.
8. With nuts, on Windows and Linux; on a Mac not yet. nuts asks a model on a server of your own, so a text goes there and nowhere else, and only while translation is on.
9. CopyQ's command examples have one, "Translate to English", that opens Google Translate in the browser with the text: online, and one text at a time.

These are good tools. If you want scripting, take CopyQ.

## The manual

[docs/manual.md](docs/manual.md) has all of it:

- [The popup](docs/manual.md#the-popup): every key, the panel, marks, pins, [Memories](docs/manual.md#memories), the trash, Settings
- [The command line](docs/manual.md#the-command-line) and [searching](docs/manual.md#searching); the grammar itself is in [docs/grammar.md](docs/grammar.md)
- [Text in pictures](docs/manual.md#text-in-pictures)
- [WSL](docs/manual.md#wsl)
- [Linux](docs/manual.md#linux): what is different on KDE Plasma
- [macOS](docs/manual.md#macos): what is different on a Mac
- [AI teammates](docs/manual.md#ai-teammates), and the skill file to give them: [docs/ai/nclip/SKILL.md](docs/ai/nclip/SKILL.md)
- [Secrets](docs/manual.md#secrets)
- [Where it is kept](docs/manual.md#where-it-is-kept) and [the recovery words](docs/manual.md#the-recovery-words)

## Coming

A native **WSL bridge**, so WSL talks to nclipd directly. On Linux, nclip is for KDE Plasma 6 on Wayland today.

**nuts goes open source**, the translator behind nclip's translating, MIT like nclip.

## Building it yourself

`./build` cross-compiles both Windows programs into `builds/` from Linux, macOS or Windows; it needs Go and nothing else. `./build linux` builds the two for Linux, on Linux; `nclipd` there also needs a C compiler and the headers of Wayland, xkbcommon and EGL. `./build mac` builds the two for a Mac, on a Mac, with Apple's command line tools. `go test ./...` runs the tests. [AGENTS.md](AGENTS.md) has the notes for anyone, human or AI, who changes the code.

MIT licence.
