# nclip's search grammar

A query is a line of terms separated by spaces. Every term narrows the search: an entry is found when all of them hold. An empty query finds everything, newest first.

The grammar is a strict subset of Neo's: every term here means in Neo what it means in nclip. [grammar-examples.json](grammar-examples.json) holds example queries with their meaning; nclip's tests check each one, and Neo can check the same file.

## Terms

| Term | Form | Finds entries |
| --- | --- | --- |
| word | anything else that has a letter or a digit | where a word in the content, the window title or a tag starts with it |
| tag | `#` and a name | that carry exactly this tag |
| copier | `@` and a name | copied by this name, or by a persona of it |
| date | `@!` and a date | copied in that time |
| number | `0x` and hex digits | with this entry number |

Upper and lower case make no difference, with one exception: the `T` between a date and its time is a capital, as in Neo's When values. `@!TODAY` is `@!today`; `@!2026-12-02t18:21` is not a date.

**Words.** `invoice` finds *invoice* and *invoices*; `müll` finds *Müller*, and so does `mull`. Several words must all be there, in any order. The content of a `#secret` entry is not searched: such an entry is found by its tags, its window title, its copier, its date or its number.

**Tags.** `#invoice` finds what was tagged *invoice*. nclip sets two tags itself on every entry: `#type:text`, `#type:picture`, `#type:link`, `#type:file` or `#type:secret`, and `#app:` with the program it was copied from, as in `#app:firefox`. A tag is one word; it is matched whole, so `#inv` does not find `#invoice`. `#pin`, which keeps an entry at the top of the popup's list, is a tag like any other. `#trash` is no tag anyone can set, and finds nothing: what was moved to the trash is in no search of the history.

**Copiers.** `@kowalski` finds what kowalski copied. A name also stands for its personas: `@wojtek` finds *wojtek*, *wojtek-work* and *wojtek-private*, but not *wojtekk*.

**Numbers.** `0xa3f2`, `0x0a3f2` and `0XA3F2` are all entry 0a3f2. Several numbers find each of those entries. Without `0x` it is a word: `a3f2` searches the text.

**Dates.** Several dates in one query must all hold, like every other term.

## Dates

The date words are Neo's:

| Date | Copied |
| --- | --- |
| `@!today`, `@!yesterday`, `@!tomorrow` | on that day |
| `@!today-3d`, `@!yesterday-1w`, `@!today+2d` | on the one day that many days or weeks away |
| `@!now` | in this minute |
| `@!now-30m`, `@!now-2h` | from that minute until now: the last half hour, the last two hours |
| `@!now-7d`, `@!now-2w` | from the start of that day until now: the last seven days, the last two weeks |

After the word comes `+` or `-`, one to four digits, and a unit: `m` minutes, `h` hours, `d` days, `w` weeks. Minutes and hours count from `now` only. Days and weeks are calendar days in the computer's time zone, so a day that has 23 or 25 hours is still one day; minutes and hours are elapsed time.

A date that starts from `now` reaches up to now. Every other date is exactly the day it names: `@!today-7d` is the one day a week ago, `@!now-7d` the whole week up to this minute.

Absolute dates are Neo's When values:

| Date | Copied |
| --- | --- |
| `@!2026` | in that year |
| `@!2026-12` | in that month |
| `@!2026-12-02` | on that day |
| `@!2026-12-02T18:21` | in that minute |
| `@!2026-11-28/2026-12-02` | from the start of the first to the end of the second |

Both ends of a range can be any of the four forms. The second must end after the first begins.

## Refused

A query with a term that can't be read is refused as a whole, with a message that names the term; nclip never guesses and never drops a term. That is: `@!` with something that is not a date (`@!nowhere`, `@!2026-13`, `@!now+3x`, `@!tomorrow+2h`, a range that runs backwards), a lone `#` or `@`, and a term without any letter or digit (`!!!`).

## On the command line

Shells have their own use for `#`, `@` and `!`. nclip therefore drops one backslash from the start of every term, and one before the `!` of a date:

```
nclip \#invoice \@kowalski \@!now-7d       cmd, PowerShell
nclip \#invoice \@kowalski \@\!now-7d      bash, zsh
nclip '#invoice' '@kowalski' '@!now-7d'    bash, zsh: quotes do the same
```

The backslash forms mean the same in all four shells. A term can be given as an argument of its own or several in one quoted argument; `nclip "invoice #paid"` and `nclip invoice \#paid` are the same query. To search for a word that is also a command of nclip, put `--` first: `nclip -- get`.

The command line answers one query differently from the popup, without reading it differently: a query that is one entry number and nothing else, `nclip 0xa3f2`, finds that one entry, and nclip prints it whole instead of its line. With `-l` nclip prints the newest entry a query finds, whole; a count in front, `nclip -l 2 invoice`, is the option's and not a term of the query.

## Words with a slash

nclip has a few words of its own, each a slash and a letter or a word. They are no terms of the grammar: nclip takes them out of what was typed, or writes them out, before it reads the rest as a query. In the grammar, as in Neo, `/p` is a word like any other.

| Word | Is |
| --- | --- |
| `/t` | `#type:text` |
| `/p` | `#type:picture` |
| `/l` | `#type:link` |
| `/f` | `#type:file` |
| `/s` | `#type:secret` |
| `/trash` | the query is one over the trash instead of the history |
| `/?` | the help |

The five type words are short for their tags and nothing else: they stand wherever a term stands, in the popup and on the command line, in any case, and go with every other term, as in `/p invoice` and `/l github @!today`. Two of them never hold together, since an entry has one type. `/trash` and `/?` are the popup's; the command line has the options `--trash` and `--help` for them, and takes the two words as those options. Any other word that starts with a slash is a word to search for, as `/home/wjk` is.

The type words need no backslash in a shell. Git Bash and MSYS turn an argument that starts with one slash into a path, so there it is two, `nclip //p`, or the tag itself.

## In the popup

A `T` between a date and its time can be typed small in the popup, where capitals are commands; it is made a capital before the query is read. While `/trash` is being typed, what is there of it is not searched for.

## Not in nclip

Neo's grammar has more: quoted phrases, `-` for "not", `OR`, properties with values. nclip reads none of them as operators; a query that only uses the terms above means the same in both.
