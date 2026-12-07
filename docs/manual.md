# nclip: the manual

Everything nclip does, in one place: every key of the popup, every term of the search, the command line, the settings, secrets, the trash, the recovery words, and what AIs get. The [README](../README.md) is the short version.

- [Install](#install)
- [The popup](#the-popup): [the keys](#the-keys), [the panel](#the-panel), [marks](#marks), [pins and kept entries](#pins-and-kept-entries), [Memories](#memories), [the trash](#the-trash), [pasting](#pasting), [translating](#translating), [Settings](#settings), [the tray icon](#the-tray-icon)
- [The command line](#the-command-line): [searching](#searching)
- [Text in pictures](#text-in-pictures)
- [WSL](#wsl)
- [Linux](#linux): what is different on KDE Plasma
- [macOS](#macos): what is different on a Mac
- [AI teammates](#ai-teammates)
- [Who copied](#who-copied)
- [Secrets](#secrets)
- [Where it is kept](#where-it-is-kept): [the recovery words](#the-recovery-words)

## Install

nclip runs on Windows 10 and 11, on Linux with KDE Plasma 6 on Wayland, and on a Mac.

### On Windows

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
install
```

That builds `nclip.exe` and `nclipd.exe`, copies them to `%LOCALAPPDATA%\Programs\nclip`, puts that folder on your PATH, adds **Neo Clipboard** to the Start menu, and starts `nclipd` now and at every login. `nclipd` is the part that records what you copy; it owns the popup and the tray icon. The installer asks nothing and needs no administrator rights. If Go is not installed, it fetches Go from go.dev into the clone for the build.

From bash or zsh (Git Bash, MSYS), run `./install.cmd` or `cmd //c install`: a plain `install` there is the Unix tool of the same name.

To update: `git pull`, then `install` again; if you switched Start with Windows off in the [settings](#settings), it stays off. To remove: `install -Uninstall`; your history stays.

On a computer with WSL, install ends with a note: the lines for your shell there that are described under [WSL](#wsl), with the place of your `nclip.exe` filled in. It asks your shell in WSL whether it has an `nclip` function already, and then says nothing. It writes nothing into WSL itself.

### On Linux

KDE Plasma 6 in a Wayland session; tried on Debian with Plasma 6.7. Other desktops and X11 sessions are not supported.

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
./install
```

The installer is a guided one. It asks a few things, each with a suggestion that Enter takes: the folder for the two programs (`~/.local/bin`), whether nclip starts when you log in, whether that folder goes onto your PATH if it is not there, and the languages Tesseract reads pictures in (see [Text in pictures](#text-in-pictures)). Then it shows what it is going to do, and does it after one last Enter, **Deploy**. `./install --yes` takes every suggestion and asks nothing.

It builds `nclip` and `nclipd`, copies them to that folder, tells the desktop about nclip (a desktop file and an icon in your own `~/.local/share`: **Neo Clipboard** in the application menu, found by `nclip` too), has KDE start `nclipd` at login, and starts it now. If Go is not installed, it fetches Go from go.dev into the clone for the build.

Everything goes into your own account. The one exception are packages, through apt and only after you said yes: what the build needs where it is missing (a C compiler and the headers of Wayland, xkbcommon and EGL, for nclipd's window), and Tesseract with the languages you named. apt asks for a password, yours through sudo, or root's through su where sudo is not set up for you. On a system without apt, install those yourself first; the installer names them.

To update: `git pull`, then `./install` again; it suggests what you chose the last time. To remove: `./install --uninstall`, which stops nclipd and takes the programs away; it asks whether your history goes too, and keeps it unless you say yes.

Right after the install KDE asks you one thing, and at your first paste a second; both are described under [Linux](#linux).

### On a Mac

Tried on macOS 27.2 on a Mac with Apple silicon.

```
git clone https://github.com/wjk22/neo-clipboard
cd neo-clipboard
./install
```

The same guided installer as on Linux: the folder for the two programs (`~/.local/bin`), whether nclip starts when you log in, whether that folder goes onto your PATH, in `~/.zshrc`, if it is not there. Then it shows what it is going to do, and does it after one last Enter, **Deploy**. `./install --yes` takes every suggestion and asks nothing.

It builds `nclip` and `nclipd` on your Mac, copies them to that folder, writes the launch agent by which macOS starts `nclipd`, and starts it now. It says that nclipd is running only once it is; if nclipd did not start or did not stay, it says that instead, with the last lines of `nclipd.log`. The build takes Apple's command line tools, for their C compiler; where they are missing, macOS installs them in a window of its own once you agreed, and the installer goes on when that is done. If Go is not installed, it fetches Go from go.dev into the clone for the build. Everything goes into your own account, and nothing asks for a password.

macOS says in a notification of its own that "nclipd" can run in the background, and lists it under Login Items & Extensions in its settings.

To update: `git pull`, then `./install` again; it suggests what you chose the last time. After an update macOS asks once more whether nclipd may type; see [macOS](#macos). To remove: `./install --uninstall`, which stops nclipd and takes the programs and the launch agent away; it asks whether your history goes too, and keeps it unless you say yes.

The first time you press Enter in the popup, macOS asks you one thing; it is described under [macOS](#macos).

## The popup

Press **Ctrl+`** in any program. The history opens at the mouse pointer, on the screen the pointer is on, moved inward near an edge so all of it is visible. The cursor is in the search field and the newest entry is selected.

Type to search, **↑ ↓** to choose, **Enter** to paste into the program you came from, at its cursor. **Shift+Enter** pastes the text of it: of a picture what is written in it (see [Text in pictures](#text-in-pictures)), of a piece of a table or a document its plain text, and while [translating](#translating) a text's translation. **Ctrl+Enter** pastes the text of it on one line: every line break, with the spaces around it, becomes one space, and the ends are trimmed. The entry itself stays as it is. **Esc** closes the popup and you are back where you were.

### The keys

What you type in lower case is the search, with the same words, `#tags`, `@copiers`, `@!dates`, `0xnumbers` and type words (`/p` for pictures) as on the command line, and no backslashes needed; see [Searching](#searching). Capitals are commands, and so are the keys that type nothing:

| | |
| --- | --- |
| **← →** | the panel beside the popup, which shows the selected entry. **←** opens the details and **→** closes them; **→** opens the preview and **←** closes it. So from the preview **← ←** lands in the details, and from the details **→ →** in the preview, at once. ↑ ↓ flip through the entries in the list, the details and the preview alike. |
| **Shift+P** | the preview, on and off: the whole entry, text with syntax colouring, a picture at full size or as large as fits beside the popup. PgUp PgDn scroll it. |
| **Shift+D** | the details, on and off: the exact time, the program, the window, the size, a picture's file and the text in it, who copied it, its number and tags. Of a secret that is hidden they don't tell the size. |
| **Space**, **Insert** | mark the entry and go on to the next; once more takes the mark off. With marks set, Enter pastes the marked entries in the order you marked them, Shift+T tags them together and Del moves them all to the trash. Right behind a word of your search, Space is the space before the next word; in an empty search field, behind a space and after ↑ ↓ it marks, and Insert always marks. |
| **Shift+T** | its tags: the line that opens has the entry's tags in it. Type more behind them (Tab completes tags you used before), delete the ones that should go, and Enter saves your changes. `#secret` comes off this way too, when you delete it; `#app:` and `#type:` are not in the line and stay. Esc changes nothing. With marks set, the line has the tags of all marked entries: what you add goes onto every one of them, what you delete comes off those that have it, and the rest stays as it is. |
| **Del** | move the entry, or the marked ones, to the trash. No question asked; see [The trash](#the-trash). |
| **Shift+V** | view a secret: it is shown for real in the list and in the panel, with its size, until you move to another entry or the popup closes. Shift+V again hides it. |
| **Shift+S** | [Settings](#settings) |
| **Tab** | switch between one plain line per entry and two columns: the content on two lines (for a picture, its window and size, and below how its text starts), beside it the number in bold, the type, date and time, and the tags. The type word has its colour: picture magenta, link cyan, file blue, secret red. nclip remembers your choice. |
| **Shift+Tab** | whose copies: all, then each of your personas (see [Who copied](#who-copied)) |
| **Ctrl+Tab** | with nuts installed and translation on: translate the selected text the other way; see [Translating](#translating) |
| **PgUp PgDn, Ctrl+Home, Ctrl+End** | move further |
| **/t /p /l /f /s** | typed in the search: only texts, pictures, links, files or secrets. Each is short for its type tag, `/p` for `#type:picture`, and goes with everything else you type: `/p invoice`, `/l github @!today`. |
| **/trash** | typed in the search: [the trash](#the-trash) instead of the history |
| **/nuts en-pl**, **/nuts en**, **/nuts off** | typed in the search, then Enter, with nuts installed: [translating](#translating) between two languages, into one, and off |
| **/?** | typed in the search: help, with these keys and the search, over the list. Esc or any other key goes back. |

Because capitals are commands, the search field never holds one: a date with a time is typed with a small t, `@!2026-12-02t18:00`. And because ← → are the panel's, the cursor of the search field stays at its end: Backspace corrects. While the search can't be read yet, for example a date half typed, the list stays as it was, the last row says what is missing, and Enter pastes nothing.

### The panel

Details and preview share one window beside the popup, their top edges in line, on the side that has more room. It swaps what it shows in place and stays on that side for as long as the popup is up. It never lies over the popup: the list stays in view, typing still searches, and the keys stay the popup's. The panel is as large as what it shows, and no larger than the room beside the popup: a short line gives a small window, a long text wraps, and a big picture is made smaller to fit, its proportions kept. That is the one rule, on every screen. Where the popup comes up in the middle of a small screen, the room beside it is narrow and the panel is small; call the popup with the pointer near a side of the screen and the panel has the rest of it.

Move the panel by its top row and resize it by its edges: from then on it opens at that place, counted from the popup's corner, wherever the popup comes up (pulled inward at the edge of a screen), and it is never larger than you made it. A panel you moved is where you put it, over the popup too. To have it beside the popup again, quit nclipd and take the `preview` part out of `state.json`.

### Marks

Marked entries have a bar at their left edge, and the last row counts them. Marks stay while you search for more, and go when the popup closes. Pasting several gives them in the order you marked them: texts as one text, a line each (with Ctrl+Enter all on one line, a space between), copied files as one set of files, and pictures one after the other.

### Pins and kept entries

`#pin` is a tag like any other: Shift+T, type `pin`, Enter. A pinned entry stays at the top of the list, the most recently pinned first, with a line under the last one; then comes the rest of the history. In a search, the pinned entries that match come first. Delete `#pin` from the tag line and the entry is back in its place. On the command line `nclip \#pin` finds them; the list there stays in the order of time.

`#keep` is about time alone. If you let nclip delete what is older than a number of days ([Keep history](#settings)), an entry tagged `#keep` is passed over and stays, at the place in the list its time gives it. A pinned entry is kept as well: `#pin` does both, on top and never too old.

Neither is a lock. Del moves a kept or pinned entry to the trash like any other, and `nclip -gc` and `nclip delete` delete it. And both belong to the one entry you gave them to: when you copy the same thing again, the new entry takes the other tags of the earlier one, not `#pin` and not `#keep`. Copy a kept address fifty times and you have one kept entry, and forty-nine copies that go when their time is up.

### Memories

Some things you paste again and again: your address, your IBAN, a signature, a long command. Give each a tag you will remember and `#keep`, and it is one tag away for good:

1. Select the entry in the popup and press **Shift+T**.
2. Type `mem-home keep` and press **Enter**. (The `#` is optional in the tag line.)
3. From then on, anywhere: **Ctrl+`**, type `#mem-home`, **Enter**. It is pasted.

There is nothing more to it, and nothing to set up: Memories are plain tags. `#mem-` in front is a habit that keeps them together and apart from your other tags; any tag does. Without `#keep` it works the same, until the entry is older than Keep history allows. Add `#pin` if you want it at the top of the list as well. `nclip \#mem-home -l` prints it on the command line, and since Tab in the tag line completes tags you used before, `mem-` Tab offers your memories.

### The trash

**Del** moves an entry to the trash, without asking. It is then in no list and no search, in the popup and on the command line, and no AI sees it. Type **/trash** in the search to see the trash, alone or with words: `/trash invoice`. There **Shift+R** restores the selected entry, or the marked ones, to where it was in the history, and **Del** deletes for good, a picture's file included, also without asking.

On the command line, `nclip --trash` lists the trash, also with something piped into it, and looks there instead of the history with everything else: `nclip --trash invoice`, `nclip --trash 0xa3f2`, `nclip --trash delete a3f2`. The popup's word is taken too: `nclip /trash`. `nclip -gc` empties the trash, and `nclip -gc 7` deletes only what has been in it for more than 7 days. nclipd never empties the trash by itself: put `nclip -gc 30` into a scheduled task if you want that.

### Pasting

Pasting gives the original: a text as it was copied, a picture as a picture, copied files as files (or as their paths, in a program that takes text). A text that was copied with its HTML or rich text, as Excel, Word and browsers copy, goes back with them: a range of cells pasted into Word is a table again, a formatted paragraph keeps its fonts. Only these two forms are kept beside the plain text, not Excel's own formats or embedded objects, and the list, the search and the command line go by the plain text. Shift+Enter pastes the plain text alone, or while [translating](#translating) the translation. nclip types the paste only into the window you came from. If another window has come to the front meanwhile, or something else was copied, it types nothing: the entry is on the clipboard and Ctrl+V pastes it, and `nclipd.log` says why. A key you still hold is no reason to type nothing: you may keep Shift down after Shift+Enter while you wait for the paste. nclip waits a moment for Shift, Ctrl, Alt or Win to come up, then lets go of them itself and pastes. Into a window that runs as administrator, Windows lets nclip type nothing and doesn't say so; there too, the entry is on the clipboard. (Plasma and a Mac keep to their own rules for held keys; see below.)

The popup follows the system's dark or light setting, and the screen's scaling up to 125 %: on a screen scaled to 150 % or more it stays as at 125 %, so that it does not fill the screen.

### Translating

With nuts installed, the translator of the n suite, the popup translates. Type `/nuts en-pl` in the search and press Enter. From then on every text you copy is translated as you copy it, in the background, and the preview (→) shows a text with its translation under it, and between the two the way nuts took: `pl → en · Ctrl+Tab the other way`. The settings have the other layout, **Translation: side by side**: the original on the left, the translation on the right under that line, each side wrapping on its own, a paragraph beside its translation; the preview then takes the width of two sides where the screen has room. Stacked is how it comes out of the box. It goes both ways: a Polish text comes out in English, anything else in Polish. nuts decides which; nclip detects no language itself. Any two languages nuts knows go, written as BCP-47 codes: `/nuts de-pl`. A language with a region or a script takes a colon between the two: `/nuts en:pt-br`. While translation is on, the popup's corner shows the pair, `en⇄pl`, and the tray icon says `Translate: en⇄pl`.

**Into one language**, `/nuts en` translates every text into English, whatever language it is in, and any other language nuts knows works the same: `/nuts de`. `/nuts` takes one base language code, `/nuts en`, or a pair, `/nuts en-pl`; a region or a script, as `pt-BR`, works in a pair but not yet into one language. The corner then shows `→en`, the tray icon `Translate: →en`, and the preview the way nuts found, `pl → en`. A text nuts finds in English already shows `already en` where the translation would go; nuts is asked once, and Shift+Enter pastes the text as it is. `/nuts en` and `/nuts en-pl` replace each other.

- **Enter** pastes the original, as always. **Shift+Enter** pastes the other version: of a text its translation, the way the preview shows it, and of a picture what is written in it, as without translation. If nuts is still at it, the paste follows once it is done, as long as you are still on that entry and translation is as it was: turned off, switched to another pair or language, or Ctrl+Tab meanwhile, and nothing is pasted.
- **Ctrl+Tab** translates the selected text the other way, for a word that is the same in both languages, `hotel` or `ok`, where nuts took the wrong one. Once more turns it back. The pair stays as it is. Into one language there is no other way, and Ctrl+Tab does nothing.
- What goes to nuts is a text you copy while translation is on, so that its translation is there when the popup comes up, and the text the preview shows or Shift+Enter pastes, if it has none yet; never the whole list. Copying does not wait for nuts: the texts go one after the other, in the background. nuts sends them to the server it is set up for. A secret never goes: the preview says that it is not translated, Shift+Enter pastes nothing then, and Enter pastes it as it is. Right before a text goes, nclip looks it up in the history again: one that was deleted meanwhile, or got `#secret`, does not go. Pictures, files and links are not translated.
- Translations are kept in memory while translation is on, never in the history, and only for the pair or language they were made in: turned off or switched, they are forgotten, and no text that waited to go to nuts goes.
- If nuts can't answer, because its server can't be reached or it found no translation, the preview says why in nuts' own words, where the translation would go. Enter works as always. A text nuts failed on when it was copied is translated again when the preview shows it.
- **/nuts off** turns translation off. So does a click on the tray icon's line **Translate: en⇄pl**, which then reads **Translate: off (en⇄pl)**; a click on that turns the same pair on again, as `/nuts en-pl` would; into one language the line reads **Translate: →en** and **Translate: off (→en)**. Before you ever turned it on, the line is **Translate: off**, greyed out. Esc does not turn it off, and it stays on when the popup closes and when nclipd starts again: `state.json` remembers it, and the pair or language it was last on for.

Without nuts there is no `/nuts`: the word is searched for like any other, and neither the help, the corner nor the tray icon says anything about translation. nclipd looks for nuts whenever the popup opens: on its PATH, and then in its own folder, where nuts' installer puts it too (`~/.local/bin` on Linux), since a desktop starts nclipd at login without the PATH a terminal has. Installed anywhere else, nuts has to be on the PATH nclipd was started with. On a Mac nclip doesn't translate yet; with nuts there, the menu bar icon's menu says so.

### Settings

**Shift+S** in the popup, or **Settings…** in the tray icon's menu. One page, used like the popup: ↑ ↓ choose a row, Enter changes it, Esc goes back.

| | |
| --- | --- |
| **Personas** | Enter makes one the default: what you copy is recorded for it. **Shift+R** renames it, and its copies go along. **Del** takes it out of the switch; its copies keep their label and `@name` still finds them. **Ctrl+↑ Ctrl+↓** set the order Shift+Tab goes through. "+ New persona" makes one. One persona always stays. |
| **Hotkey** | **Ctrl+`** by default. `Ctrl`, `Alt`, `Shift` and `Win` with a letter, a digit, `F1`–`F24` or `Space`, typed as `ctrl+alt+v`. The `` ` `` is the key left of the 1, whatever your keyboard prints on it. A plain key, or one with Shift only, is a key you type and is refused (function keys are the exception). The new hotkey counts at once; if another program holds it already, the page says so and the old one stays. Ctrl+` is also the terminal key in VS Code and Windows Terminal; while nclipd runs, it is nclip's. |
| **Start with Windows** | on or off; on Linux and on a Mac the row is **Start at login** |
| **Apps to ignore** | programs whose copies are not recorded, by the name in their `#app:` tag, with commas between: `keepassxc, 1password` |
| **Translation** | with nuts installed: how the preview shows a text with its translation, **stacked**, the translation under the text, as out of the box, or **side by side**; see [Translating](#translating) |
| **Theme** | **system**, as out of the box: dark or light as Windows, the desktop or macOS is; or **light** or **dark**, whatever the system is. Enter goes from one to the next, and the popup changes at once. |
| **Keep history** | forever by default, or a number of days. Entries older than that are deleted for good, within the hour. What is tagged `#keep` or `#pin` stays (see [Pins and kept entries](#pins-and-kept-entries)), and so does what is in the trash. |
| **Recovery words** | Enter shows the 24 words on the page, Enter again hides them; see [The recovery words](#the-recovery-words) |
| **Pictures folder** | Enter opens it in Explorer, on Linux in your file manager, on a Mac in the Finder |
| **Config file** | Enter opens it in Notepad, on Linux in the program you have for such files, on a Mac in the one for text |

Underneath is a plain file, `%LOCALAPPDATA%\nclip\config.json`, which you can edit by hand. `nclip config` says where it is and opens it:

```json
{
  "personas": ["wojtek-work", "wojtek-private"],
  "active": "wojtek-work",
  "hotkey": "Ctrl+`",
  "ignore": ["keepassxc"],
  "keep_days": 0
}
```

`active` is the default persona, and `keep_days` 0 is forever. With nuts installed, `"translation": "side by side"` puts a translation beside its text instead of under it. `"theme": "light"` or `"theme": "dark"` keeps the popup in that look; without it, the popup is dark or light as the system is. What you change in the file counts the next time it is needed; a hotkey written there counts from the next start of `nclipd`. If the hotkey is taken when nclipd starts, `nclipd.log` says so and the tray icon still opens the popup. Start with Windows is not in the file: it is the entry `nclip` among Windows' own startup programs.

### The tray icon

A click opens the popup; pointing at it shows the persona your copies are recorded for, and with nuts installed whether the popup [translates](#translating): `Translate: en⇄pl`, `Translate: off (en⇄pl)` or, before it ever translated, `Translate: off`. A right click offers your personas, that line about translation, which a click switches off and on again for its pair, **Settings…**, **Pause** and **Quit**. While paused, nothing you copy is recorded and the icon turns grey with a pause sign; what you pipe into `nclip` yourself is still stored. nclipd always starts recording. Windows tucks new tray icons behind the **^**; drag it out to keep it in view.

## The command line

| | |
| --- | --- |
| `nclip` | what you copied, newest first, one line each |
| `nclip -v` | the same with each entry's number, type, date and time |
| `nclip invoice müller` | search for words |
| `nclip \#app:firefox \@!yesterday` | what you copied from Firefox yesterday |
| `nclip /p` | the pictures; `/t` texts, `/l` links, `/f` files, `/s` secrets |
| `nclip /l github \@!today` | today's links with *github* in them |
| `nclip -l` | the newest entry, whole |
| `nclip -l 2` | the one before it |
| `nclip -l invoice` | the newest entry the search finds, whole |
| `nclip 0xa3f2` | entry 0a3f2, whole (`nclip get a3f2` is the same) |
| `nclip 0xa3f4 > error.png` | a picture, as a PNG file |
| `nclip -l --image -o error.png` | the newest picture (use `-o` in Windows PowerShell 5, whose `>` damages pictures) |
| `nclip -l --text` | what is written in the newest picture |
| `nclip -b 0xa3f4 > error.png` | an entry's bytes exactly as they are |
| `nclip tag a3f2 \#invoice` | add a tag |
| `nclip untag a3f2 \#invoice` | take a tag off |
| `nclip delete a3f2` | delete an entry for good, with its picture file |
| `nclip --trash` | what is in the trash; with a search, a number or a command it looks there |
| `nclip -gc` | empty the trash; `nclip -gc 7` only what has been in it for more than 7 days |
| `nclip config` | open the settings file |
| `dmesg \| grep error \| nclip \#error` | store what comes through the pipe, tagged, and put it on the clipboard |

**The list.** `nclip` alone shows the clips and nothing else: one line each, how the entry starts, so it reads as what you copied and goes well into `grep`. On a terminal a line has the colour of its type: a picture magenta, a link blue, a file yellow, a secret red. `-v` puts the entry's number, its type and when it was copied in front; a text of three lines or more shows its line count there, `text:148`, unless it is a secret. `-vv` adds a second line with who copied it, its tags and the window title. `-n 50` shows more than the usual twenty. Output into a pipe or a file is plain text without colour codes.

**One entry, whole.** `-l` prints the newest entry instead of listing: `nclip -l 2` the one before it, `nclip -l invoice` the newest that the search finds. To search for a number with `-l`, write `nclip -l -- 2`. A query that is one entry number and nothing else prints that entry: `nclip 0xa3f2`. With anything beside it, `nclip 0xa3f2 invoice`, it is a search and lists. `nclip last` searches for the word.

A text is printed exactly as it was copied. A picture depends on where it goes: into a file or a pipe it is the PNG, and on the terminal, which can't show one, it is what is written in the picture, or its line of the list if nothing is. `--text` gives the text into a pipe too, and `--image` with `-l` means the newest picture. A `#secret` is printed masked, as `s^2********3t`; `--reveal` shows it.

`-b` gives the bytes as they are, with nothing added, masked or converted, for a file or a pipe: `nclip -b 0xa3f4 > error.png`, `nclip -l -b > shot.png`. Straight to the terminal it prints one line that says to send them into a file, and nothing else. A secret needs `--reveal` with it.

**Tags.** `nclip tag` adds tags to an entry and `nclip untag` takes them off. `#secret` comes off like any other tag, and so does a `#format:` tag that is wrong. `#app:` and `#type:` say where an entry came from and what it is; they stay.

Numbers are five hex digits, count up and are never reused. Every copy is its own entry; only a program that puts the same copy on the clipboard twice within a second (the Snipping Tool does) is recorded once. When you copy something you tagged before, the new entry gets the same tags. A text over 1 MB is not recorded, whether it is copied or piped in, and `nclipd.log` notes that one was left out, without its content. Pictures have no such limit.

### Searching

A query is words, tags, copiers, dates, numbers and type words, in any order, and all of them must hold. It is the same in the popup and on the command line.

| | |
| --- | --- |
| `invoice` | a word in the content, in what is written in a picture, in the window title or in a tag starts with *invoice* |
| `#invoice` | tagged *invoice*; nclip itself sets `#type:…`, `#app:…` and `#format:…` |
| `@wojtek` | copied by wojtek, or by a persona such as wojtek-work |
| `@!today` `@!yesterday` `@!now-7d` `@!now-2h` `@!2026-12-02` `@!2026-11` | when it was copied |
| `0xa3f2` | entry 0a3f2 |
| `/t` `/p` `/l` `/f` `/s` | only texts, pictures, links, files or secrets: short for `#type:text`, `#type:picture`, `#type:link`, `#type:file` and `#type:secret` |

The type is what the list shows in its type column, and every entry has one. So `/s` finds the texts nclip took for a password, a key or a token. A picture with a secret written in it is a picture, `/p`; `#secret` finds everything that is shown masked, pictures included.

Shells have their own use for `#`, `@` and `!`, so put a backslash in front: `nclip \#invoice \@wojtek \@!now-7d`. nclip takes the backslash off, and this works the same in cmd, PowerShell, bash and zsh (where `!` wants one too: `\@\!now-7d`). The type words need nothing in front: `nclip /p`, `nclip /l github \@!today`. Only Git Bash and MSYS make a path of an argument that starts with a slash; write two there, `nclip //p`, or the tag, `nclip '#type:picture'`. The whole grammar is in [grammar.md](grammar.md); it is a subset of Neo's.

A text that nclip recognises as one of a short list gets a format tag when it is copied: `#format:json`, `#format:yaml`, `#format:diff`, `#format:log`, `#format:go`, `#format:sql` or `#format:shell`. Only when it is sure: most texts get none, and `nclip \#format:json` finds the ones that did.

Two shell notes. Windows PowerShell 5 turns every non-ASCII character into `?` before handing text to another program, so `Müller` arrives as `M?ller`; put `$OutputEncoding = [Text.UTF8Encoding]::new($false)` into your profile. PowerShell 7 and cmd need nothing. And since nclip stores whatever is piped into it, a script that starts `nclip` with an input that stays open makes it wait; close the input for a list: `nclip < NUL` in cmd, `nclip < /dev/null` in bash and zsh. A call with a word, a number, `-l`, `-b` or `--trash` never waits.

## Text in pictures

nclip reads what is written in every picture you copy, with the text recognition that is part of Windows, in the languages Windows has it for on your computer; on Linux with Tesseract, see [Linux](#linux), and on a Mac with the recognition of macOS, see [macOS](#macos). Nothing is downloaded and nothing leaves the computer. It happens in the background a moment after the copy and never slows a copy down; the pictures that were in your history before are read once, newest first.

- **Search finds it.** A word that is written in a picture finds the picture, in the popup and on the command line. The details (Shift+D) show the whole text with the found words in yellow, and the Tab view shows how it starts.
- **Shift+Enter pastes it**, the text instead of the picture, into the window you came from and with the same care as Enter. On a picture that has not been read yet, it reads it first and pastes then. On a picture without text it pastes nothing, and the last row says so. On a text entry it pastes the plain text, or while [translating](#translating) the translation.
- **`nclip 0x3f` prints it** on the terminal, and `nclip --text 0x3f` into a pipe or a file too. `nclip -l --text` is the text of the newest picture. With `--text`, a picture without text prints nothing.
- **A secret stays one.** A screenshot of a password or a key is tagged `#secret` like a copied one (see [Secrets](#secrets)).

The text is kept in the encrypted history with everything else. It is as good as Windows' recognition: text on the screen reads well and small text is enlarged first, while a line cut in half, handwriting or a photo may come out wrong. A picture Windows fails on stays unread and is tried again when the next picture is copied and when nclipd starts.

Windows brings the recognition for the language it was installed in, and each language you add brings its own; nclip reads in all of them and starts with yours. Should Windows have none at all, no picture can be read. Your pictures are kept all the same and stay unread, which also keeps them private: no AI gets one, and a pasted one stays out of other clipboard histories. nclip tells you so once, in a notification, and `nclipd.log` says why. Add a language (Settings, Time & language, Language & region) and the pictures are read: with the next picture you copy, the next time the popup opens, or when nclipd starts.

## WSL

nclip works from WSL today, through Windows interop. WSL adds the Windows PATH by default, so the command is there as `nclip.exe`. To have it as `nclip`, put this function into your `~/.zshrc` or `~/.bashrc`, with your own Windows user name in the path; install prints it with the path filled in:

```sh
unalias nclip 2>/dev/null
function nclip {
  local exe=/mnt/c/Users/<user>/AppData/Local/Programs/nclip/nclip.exe
  if [[ -t 0 && ! -t 1 ]]; then "$exe" "$@" </dev/null; else "$exe" "$@"; fi
}
```

A function and not an alias, because of pipes: when you pipe nclip's output from WSL, as in `nclip | tail -n 2`, Windows hands nclip a piped input as well, and nclip would wait for something to store. The function gives it an empty input in just that case, when your input is the terminal and your output is not. `nclip` alone keeps its colours, and `make | nclip \#build` still stores. The word `function` matters in zsh, which would otherwise expand an older `nclip` alias inside the definition.

```sh
nclip                                    # what you copied
nclip build log                          # search
nclip | tail -n 2                        # the two oldest of the list
nclip -l                                 # the newest entry, whole
nclip 0x3f                               # entry 0003f, whole
nclip -l --image > shot.png              # the newest screenshot, into your Linux folder
make 2>&1 | nclip \#build                # store a build log, tagged, and put it on the clipboard
```

What you pipe in from WSL lands on the Windows clipboard, ready to paste in any Windows program, and everything you copied in Windows is searchable from your Linux shell. `>` in bash and zsh writes pictures byte for byte, so it is the easy way to get a screenshot into a Linux folder.

Windows programs don't see WSL's environment. For `NCLIP_AS` (see [AI teammates](#ai-teammates)), pass it across once:

```sh
export WSLENV=NCLIP_AS:$WSLENV
```

## Linux

On KDE Plasma 6 on Wayland nclip is the same program: the same popup with the same keys, the same command line in bash and zsh, the same history file. Everything in this manual holds there. This section is what differs, and why: on Wayland a program can't register a hotkey, type into another window, or place its own window, without the desktop's leave.

**KDE asks you two things, once each.**

- *The hotkey.* When nclipd starts for the first time, KDE asks whether nclip may have the shortcut **Ctrl+`**. Say OK. From then on the shortcut is KDE's: it is listed under System Settings, Keyboard, Shortcuts, as "nclip", and that is where you change it. The **Hotkey** row of nclip's [settings](#settings) shows the keys it has, and Enter there opens that page. `hotkey` in `config.json` is only what nclip asks for the first time.
- *Typing the paste.* The first time you press Enter in the popup, KDE asks whether nclip may control input devices ("Remote control"). Approve, with "Allow restoring on future sessions" ticked as it comes, and nclip is not asked again, also not after nclipd was started anew. All nclip ever types through it is Ctrl+V, into the window you came from. KDE shows a notice of its own, "Remote control session started", at the first paste after each start of nclipd.

**If you say no to typing**, Enter copies: the entry is on the clipboard, a short notification says "nclip copied it. Press Ctrl+V to paste.", and KDE is not asked again. The row **Enter** in the settings says which of the two it is, "types Ctrl+V into the window" or "copies only: you press Ctrl+V", and Enter on it switches; switched back to typing, KDE asks again at the next paste. In `config.json` it is `"paste": "copy"`. Enter also only copies, with the same notification, when the window you came from is no longer in front, when nclip can't tell which window is in front (you called the popup from the bare desktop, or KWin did not take nclip's script), or when you keep Shift or Ctrl held down for more than a moment after Enter. nclip never types into a window it is not sure of, and where it can't be sure it does not ask KDE for the leave to type either.

**The popup and its panel are one window.** The panel is the part of it that grows out to the side with more room, and goes again; the list does not move. So the panel can't be dragged or resized there, and the window has square corners and no shadow. While nclipd runs, KWin has a small script from it: it puts the window at the mouse pointer, keeps it out of the task bar, and tells nclip which window is in front. The popup follows Plasma's light or dark look.

**`#app:` is the window in front.** Wayland does not tell which program made a copy. nclip takes the program whose window is in front at that moment, and its title. For what you copy yourself that is the right one; a copy made by a program in the background, a screenshot tool or a script, is tagged with the window you were in.

**A copy outlives its program.** On Wayland, what you copied is gone from the clipboard when the program you copied it in closes. nclipd puts it back, as it was copied, so Ctrl+V still pastes it. It puts back only what it recorded and what is no secret: a copy a password manager marked as confidential stays gone, and so does one nclip itself took for a secret, one of something you tagged `#secret` before, one made while nclip is paused, and one of a program on the ignore list. A password manager takes its copy off the clipboard on purpose. KDE's own clipboard history, Klipper, does the same, and can run beside nclip or be switched off: what Klipper puts back is no new copy for nclip, and a secret that nclip puts on the clipboard is marked so that Klipper does not keep it.

**Text in pictures is read by Tesseract**, with every language it is installed with, all at once. The installer offers to install it. Another language later is one package, `sudo apt install tesseract-ocr-deu` for German. Without Tesseract no picture is read, and what the section [Text in pictures](#text-in-pictures) says about a Windows without a language holds: the pictures are kept, stay unread and private, and nclip tells you once.

**The command line** needs nothing in front or around it: `nclip`, `nclip /p`, `make 2>&1 | nclip \#build`. What you pipe in is on the clipboard as on Windows; on Wayland the clipboard is served by the program that copied, so a small `nclip` stays in the background for that until you copy something else. In a shell without the desktop, over ssh, the text is stored and nclip says that it did not get onto the clipboard.

**Where it is kept:** `~/.local/share/nclip`, or `$XDG_DATA_HOME/nclip`, with the same files as on Windows. The `key` is a file that only you can read. Linux has no lock like the one Windows puts on it: a program that runs as you can read it, as it can read your other files. Start at login is the file `~/.config/autostart/net.sn-s.nclip.desktop`, which the row **Start at login** of the settings writes and removes.

**The same history on both systems.** A history made on Windows opens on Linux and the other way round: copy `history.db` and the `images` folder into nclip's folder there, without the `key`, and run `nclip restore` with your [recovery words](#the-recovery-words).

## macOS

On a Mac nclip is the same program: the same popup with the same keys, the same command line in zsh and bash, the same history file. Everything in this manual holds there. This section is what differs, and why.

**The keys are the same ones, Ctrl included.** The hotkey is **Ctrl+`**, Ctrl+Enter pastes on one line, Ctrl+↑ and Ctrl+↓ order the personas: Ctrl, not Cmd. In the **Hotkey** row of the [settings](#settings), `Cmd` and `Option` are written as that, `ctrl+option+v`. A Mac's keyboard has no Insert key, so Space marks; on one without Del, Del is **Fn+Delete**, and PgUp, PgDn, Home and End are Fn with the arrows.

**macOS asks you one thing, once: whether nclipd may type.** The first time you press Enter in the popup, macOS says that "nclipd" would like to control this Mac. Choose **Open System Settings** there and switch nclipd on in the list it shows, which is in Privacy & Security and is called Accessibility (Device Control and Data Access on macOS 27); macOS asks for your password for that. From then on Enter types Cmd+V into the program you came from, also after nclipd was started anew. Cmd+V is all nclip ever types.

**Until then, and if you say Deny, Enter copies**: the entry is on the clipboard, and a short note at the top of the screen says "nclip copied it. Press Cmd+V to paste." The row **Enter** in the settings says which of the two it is, "types Cmd+V into the window" or "copies only: you press Cmd+V", and Enter on it switches; in `config.json` it is `"paste": "copy"`. While it says "copies only", macOS is not asked. Enter also only copies, with the same note, when the program you came from is no longer in front, when no program was in front as you called the popup, when something else was copied meanwhile, or when you keep Shift, Ctrl, Option or Cmd held down for more than a moment after Enter. macOS gives what is typed to the program in front, so that is what nclip looks at; it never types into another one.

**After an update macOS asks again.** nclip is built on your Mac and signed by nobody, and macOS knows such a program by its very bytes: an updated nclipd is another program to it. The entry of the old one stays in that list, switched on, and counts for nothing; switching it off and on does not help. Select it and remove it with the **−** button under the list. The next Enter in the popup then has macOS ask as the first time, and you switch the new nclipd on. nclip has macOS ask once for each build of nclipd, which it knows by its bytes as macOS does; if it has asked already, before you removed the old entry, switch the row **Enter** of nclip's settings to "copies only" and back, and the next Enter asks again.

**The note is nclip's own.** macOS shows notifications only for an app it knows by a name, which two bare programs are not. What nclip has to tell you, it shows in a small dark note at the top of the screen that goes by itself.

**The popup and its panel are one window.** As on Plasma, the panel is the part of it that grows out to the side with more room, and goes again; the list does not move, and the panel can't be dragged or resized. The window comes up at the mouse pointer, moved inward as far as it takes to be on the screen, and follows the light or dark look of macOS.

**The icon is in the menu bar**, and nclipd has none in the Dock. A click opens the popup; a right click, or a click with Ctrl held, offers your personas, **Settings…**, **Pause** and **Quit**.

**A copy is noticed within a fifth of a second.** macOS tells no program that something was copied; nclipd looks five times a second whether the clipboard has changed. Two copies within that time are one to it, the later one.

**`#app:` is there only when the program names itself.** macOS does not tell which program made a copy, and nclip does not guess from the one in front. A copy has an `#app:` tag when the copying program put its own name beside it, as some tools do; most copies have none, and App and Window in the details are empty. So **Apps to ignore** in the settings can only leave out programs that name themselves.

**Password managers.** A copy that is marked the way password managers on a Mac mark theirs, as concealed or as transient, is recorded as a `#secret` and shown masked. What nclip itself puts on the clipboard for a secret carries the same mark, so that other clipboard histories that go by it leave it out.

**Text in pictures is read by macOS itself**, on your Mac, in the languages macOS recognises, which it tells apart by itself. There is nothing to install, so what the section [Text in pictures](#text-in-pictures) says about a computer that can read none does not come up. The text is taken as it is written, without a correction of spelling, which would make other words of names and code.

**The command line** needs nothing in front or around it: `nclip`, `nclip /p`, `make 2>&1 | nclip \#build`. What you pipe in is on the clipboard, and stays there when nclip has ended. In a session from another computer, over ssh, the history is locked: its key opens with your login keychain, which is closed there. `security unlock-keychain` opens it for that session, with your password.

**Where it is kept:** `~/Library/Application Support/nclip`, with the same files as on Windows. The `key` is locked to your login as it is on Windows: it is encrypted with a secret that is in your login keychain, as the item "nclip", and nowhere else. macOS opens that keychain when you log in. A program that runs as you, in your session, can ask for it, as it can ask Windows for the key there. Start at login is the launch agent `~/Library/LaunchAgents/net.sn-s.nclip.plist`. The file is there whether the row **Start at login** says on or off; the row changes one line in it. Through it nclipd is started in its own name, which is the name macOS asks you about.

**The same history on all three systems.** A history made on Windows or Linux opens on a Mac and the other way round: copy `history.db` and the `images` folder into nclip's folder there, without the `key`, and run `nclip restore` with your [recovery words](#the-recovery-words).

## AI teammates

nclip is made to share with the AIs you work with. You say "look at nclip 3f" or "search nclip for the invoice", and they run `nclip 0x3f` or `nclip invoice`. You copy an error in a browser, and your coding agent reads it without you pasting it into the chat. They copy a result for you, and it is on your clipboard and in your history, under their name.

**Give them the skill.** [ai/nclip/SKILL.md](ai/nclip/SKILL.md) is everything an AI needs, in Claude's skill format. For Claude Code, copy the folder to `~/.claude/skills/nclip/`. For other agents, put the file where they read their instructions, or point them to it from their AGENTS.md.

**They say who they are.** An AI sets `NCLIP_AS` to its own name (`export NCLIP_AS=kowalski`) or adds `--as kowalski` to a call. What it stores is then its own, `@kowalski`, so you always see who put what on your clipboard, and `\@kowalski` finds all of it.

| You say | The AI runs |
| --- | --- |
| "look at nclip 3f" | `nclip 0x3f` |
| "search nclip for invoice" | `nclip invoice` |
| "what did I copy last?" | `nclip -l` |
| "the screenshot I just took" | `nclip -l --image -o shot.png`, then reads the picture |
| "what does my screenshot say?" | `nclip -l --text` |
| "what did I copy from Firefox yesterday?" | `nclip '#app:firefox' '@!yesterday'` |
| "put that on my clipboard" | `printf '%s' "$text" \| nclip '#fromkowalski'` |

**They never see your secrets.** For a caller with `NCLIP_AS` or `--as`, a `#secret` entry does not exist: it is in no list and no search, asked for by its number nclip answers only that the entry is secret, `-l` passes over it, and the recovery words are not theirs to ask for. What you moved to the trash does not exist for them either, and the trash is not theirs to look into or to empty. The skill tells them to stop there.

A picture can be a secret without anyone knowing it yet: what makes it one is written in it. So a picture that has not been read is kept from them too. It is in none of their lists and searches, and when one of them asks for it by its number or with `-l`, nclip reads it first and decides then. A picture Windows fails to read is not given to them. That goes for a computer where Windows can read no text at all, too: there no picture reaches an AI until Windows has a language to read it in.

To be clear about what that is: an agreement with the AI, not a wall. No system enforces it. A program running as you can call nclip without `NCLIP_AS`, and can read the key and the picture files, which are plain PNG files in `images\`, just as you can. And it is as good as the recognition: a password that nclip does not take for one, or that Windows misreads in a picture, is not tagged, and an AI can get it. For AIs that follow their instructions, it keeps the passwords nclip recognises out of their context.

## Who copied

Out of the box, everything you copy belongs to your user name on the computer. To keep work and private apart, make yourself personas in [Settings](#settings), `wojtek-work` and `wojtek-private`, and pick the default.

`@wojtek` then finds both, `@wojtek-work` one. Switch with **Shift+Tab** in the popup or from the tray menu. The chosen persona filters the list and records what you copy from then on; the corner of the popup names it. "all" lists everyone's copies, AIs' included, and keeps recording for the persona you had: `all · copying as wojtek-work`.

## Secrets

What looks like a password, a key or a token is tagged `#secret`, and so is whatever a password manager marks as confidential when it copies. A picture is tagged too, when the text in it looks like one: a screenshot of a login, a key in a terminal. Recognition is a best effort: it knows the common token formats, a Neo Remote relay address with its key, and what a password usually looks like. A link is a secret only when it carries one: a name and password before the `@`, a token of a known format, or a parameter named like one, `?token=…`, `&api_key=…`. In a picture it sees only what Windows read there, which can be wrong for a line cut in half or small type. Anything it misses you tag yourself, `nclip tag a3f2 \#secret` or Shift+T. Something it took for a secret that is none, you untag the same way: `nclip untag a3f2 \#secret`, or delete `#secret` from the line Shift+T opens. From then on it is shown in full and AIs can read it.

You see a secret masked: its first three characters, eight stars and its last two, as `s^2********3t`, in the list, the details, the preview and on the command line. The stars are always eight, and nothing else tells how large it is either: no count of characters, lines or files. A secret of fewer than ten characters is the stars alone, `********`. Shift+V in the popup shows the selected one for real until you move on, and `nclip --reveal 0xa3f1` prints it whole. A picture tagged `#secret` is shown only while Shift+V has it up, its text is masked like any other secret, and the command line gives the picture, or its text in full, only with `--reveal`. A secret you pipe into nclip or paste from the popup goes onto the clipboard the way a password manager puts it there: kept out of Windows' clipboard history, its cloud clipboard and other clipboard managers, KDE's Klipper among them, and on a Mac those that go by the mark password managers set. So does a picture you paste before it has been read. The popup goes by what the history says at the moment you press Enter, not by what it listed when it came up.

## Where it is kept

Everything is in `%LOCALAPPDATA%\nclip`, on Linux in `~/.local/share/nclip`, on a Mac in `~/Library/Application Support/nclip`:

| | |
| --- | --- |
| `history.db` | the history, with the HTML and rich text of what was copied with them, the text read from pictures and the search index, the whole file encrypted |
| `key` | the key to it, locked by Windows (DPAPI) to your login; on a Mac locked to it through your login keychain; on Linux a file that only you can read |
| `images\2026\12\2026-12-02 18-21-07 0a3f4.png` | pictures, one PNG each, a folder per month, **not encrypted**, so you can open them like any other picture |
| `config.json` | the [settings](#settings): your personas, the hotkey, apps to ignore, how long to keep |
| `state.json` | the popup's view and persona as you left them, the place and size you gave the panel, and the pair or language it [translates](#translating) in, with the one it was last on for |
| `nclipd.log` | what went wrong, never what was copied |

Copied files are not kept, only their paths.

### The recovery words

The key exists once: on this computer, for this login. After a new installation of the system, or on a new computer, only the key's 24 recovery words open the history again.

```
nclip recovery                                 shows the 24 words
nclip recovery > neo-clipboard-recovery.txt    saves them to a file
nclip recovery --copy                          puts them on the clipboard instead, kept out of
                                               nclip's history and Windows' clipboard history
nclip restore < neo-clipboard-recovery.txt     opens the history again with the words in the file
nclip restore                                  asks for the 24 words
```

PowerShell has no `<`. There it is `nclip restore -i neo-clipboard-recovery.txt`, or `Get-Content neo-clipboard-recovery.txt | nclip restore`; and in Windows PowerShell 5 save with `nclip recovery -o neo-clipboard-recovery.txt`, as for other output.

**Keep them in your password manager.** With Bitwarden or Vaultwarden:

1. `nclip recovery > neo-clipboard-recovery.txt`
2. Attach the file to an item in your vault.
3. Delete the file. It is the key in plain text: whoever has it can open your history.

To bring the history back, download the attachment and run `nclip restore < neo-clipboard-recovery.txt`, then delete the file again. Without a file at all: `nclip recovery --copy`, and paste the words straight into a Secure Note.

Restore reads the words forgivingly: any mix of spaces and line breaks, capitals or not, Windows line ends, and a file in UTF-16 as PowerShell 5 writes it with `>`. If the words are wrong, be it one of them, it says so in one line and changes nothing. nclip will never remind you of the words. To move to a new computer, copy `history.db` and `images\` into `%LOCALAPPDATA%\nclip` there, or into `~/.local/share/nclip` on Linux or `~/Library/Application Support/nclip` on a Mac, and restore. The key file stays behind: it opens nothing on another computer.
