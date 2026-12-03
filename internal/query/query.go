// Package query reads nclip's search language: plain words, #tag, @copier,
// @!date and 0x entry numbers. It is a strict subset of Neo's grammar;
// docs/grammar.md is the written form and docs/grammar-examples.json the
// examples that the tests of this package check. The short words for the
// type tags, as /p for #type:picture, are written out before that: Expand.
package query

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Query is what a search asks for. Every part must hold for an entry to be
// found, except Numbers: an entry needs to be one of them.
type Query struct {
	Words   []string // each starts a word in the content, the window title or a tag
	Tags    []string // exact tags, lower case, without the #
	Copiers []string // who copied it; "wojtek" also finds "wojtek-work"
	Numbers []int64  // entry numbers
	Spans   []Span   // when it was copied
}

// Span is a stretch of time, To not included.
type Span struct{ From, To time.Time }

// Empty reports whether the query asks for nothing, which lists everything.
func (q Query) Empty() bool {
	return len(q.Words)+len(q.Tags)+len(q.Copiers)+len(q.Numbers)+len(q.Spans) == 0
}

// Parse reads a query from command-line arguments or from one typed line.
// Arguments are split at spaces, and one leading backslash is dropped from
// each term, as is one before the ! of a date, so \#tag, \@name and
// \@\!today mean #tag, @name and @!today in every shell. Dates are read in
// now's time zone.
func Parse(args []string, now time.Time) (Query, error) {
	var q Query
	for _, arg := range args {
		for _, term := range strings.Fields(arg) {
			term = unescape(term)
			switch {
			case strings.HasPrefix(term, "@!"):
				span, err := ParseDate(term[2:], now)
				if err != nil {
					return Query{}, err
				}
				q.Spans = append(q.Spans, span)
			case len(term) > 1 && term[0] == '#':
				q.Tags = append(q.Tags, strings.ToLower(term[1:]))
			case len(term) > 1 && term[0] == '@':
				q.Copiers = append(q.Copiers, strings.ToLower(term[1:]))
			case isNumber(term):
				n, err := strconv.ParseInt(term[2:], 16, 64)
				if err != nil {
					return Query{}, fmt.Errorf("%s is too large for an entry number", term)
				}
				q.Numbers = append(q.Numbers, n)
			case !Searchable(term):
				return Query{}, fmt.Errorf("%q has no letters or digits to search for", term)
			default:
				q.Words = append(q.Words, term)
			}
		}
	}
	return q, nil
}

// short are the words nclip has for its type tags.
var short = map[string]string{
	"/t": "#type:text", "/p": "#type:picture", "/l": "#type:link", "/f": "#type:file", "/s": "#type:secret",
}

// Expand writes out the short words for the type tags in a query, given as
// Parse takes it: /t is #type:text, /p #type:picture, /l #type:link, /f
// #type:file and /s #type:secret, in any case. It returns the query's terms,
// one each. The short words are nclip's own, of its search field and its
// command line, and no part of the grammar: Parse reads /p as a word, as
// Neo does.
func Expand(args []string) []string {
	var terms []string
	for _, arg := range args {
		for _, term := range strings.Fields(arg) {
			if tag, ok := short[strings.ToLower(strings.TrimPrefix(term, `\`))]; ok {
				term = tag
			}
			terms = append(terms, term)
		}
	}
	return terms
}

// unescape drops the backslashes that keep a shell's hands off the signs:
// one at the start of a term, and one before the ! of a date.
func unescape(term string) string {
	term = strings.TrimPrefix(term, `\`)
	if strings.HasPrefix(term, `@\!`) {
		term = "@!" + term[3:]
	}
	return term
}

// IsTag reports whether a command-line term is a tag (#tag or \#tag), and
// returns the tag in lower case without its sign.
func IsTag(term string) (string, bool) {
	term = strings.TrimPrefix(term, `\`)
	if len(term) > 1 && term[0] == '#' && !strings.ContainsFunc(term, unicode.IsSpace) {
		return strings.ToLower(term[1:]), true
	}
	return "", false
}

// isNumber: 0x followed by hex digits only, in any case.
func isNumber(term string) bool {
	if len(term) < 3 || term[0] != '0' || (term[1] != 'x' && term[1] != 'X') {
		return false
	}
	for _, c := range term[2:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// Searchable reports whether a word has anything the full-text index keeps.
func Searchable(word string) bool {
	return strings.ContainsFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// DateError is a @! term that can't be read.
type DateError struct{ Term, Reason string }

func (e *DateError) Error() string { return "@!" + e.Term + ": " + e.Reason }

// dateWords are Neo's, the longer before a shorter one it starts with.
var dateWords = []string{"yesterday", "tomorrow", "today", "now"}

// ParseDate reads what follows @! and returns the time it stands for.
//
// Date words are Neo's: now, today, yesterday and tomorrow, each with an
// optional +N or -N (one to four digits) and a unit: m minutes and h hours
// only after now, d days and w weeks after every word, in any case. They
// resolve as in Neo: now alone or with minutes or hours is a minute, counted
// in elapsed time; every other form is a day, counted in calendar days.
//
// Absolute values are Neo's When values: 2026, 2026-12, 2026-12-02,
// 2026-12-02T18:21, and a range of two of them joined by a slash.
//
// A search finds what was copied inside that time. A span that starts from
// now is stretched to reach now: @!now-7d is the last seven days, @!now-2h
// the last two hours. Every other date is exactly what it names.
func ParseDate(expr string, now time.Time) (Span, error) {
	if span, ok, err := dateWord(expr, now); ok || err != nil {
		return span, err
	}
	bad := &DateError{expr, "not a date; write a date word such as today, yesterday or now-7d, or a date such as 2026-12-02"}
	first, last, ranged := strings.Cut(expr, "/")
	from, to, ok := absolute(first, now.Location())
	if !ok {
		return Span{}, bad
	}
	if ranged {
		_, end, ok := absolute(last, now.Location())
		if !ok || !end.After(from) {
			return Span{}, bad
		}
		to = end
	}
	return Span{from, to}, nil
}

func dateWord(expr string, now time.Time) (Span, bool, error) {
	// Only ASCII letters fold, as in Neo.
	rest := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, expr)
	base := ""
	for _, w := range dateWords {
		if strings.HasPrefix(rest, w) {
			base = w
			break
		}
	}
	if base == "" {
		return Span{}, false, nil
	}
	after := rest[len(base):]
	offset, unit := 0, byte(0)
	if after != "" {
		if after[0] != '+' && after[0] != '-' {
			return Span{}, false, nil // "nowhere", "todays": not a date word
		}
		unreadable := &DateError{expr, "the offset doesn't read; write + or -, up to four digits, and m, h, d or w"}
		if len(after) < 3 || len(after) > 6 || !strings.ContainsRune("mhdw", rune(after[len(after)-1])) {
			return Span{}, false, unreadable
		}
		for _, c := range after[1 : len(after)-1] {
			if c < '0' || c > '9' {
				return Span{}, false, unreadable
			}
			offset = offset*10 + int(c-'0')
		}
		if after[0] == '-' {
			offset = -offset
		}
		unit = after[len(after)-1]
		if base != "now" && (unit == 'm' || unit == 'h') {
			return Span{}, false, &DateError{expr, "minutes and hours count from now only; " + base + " takes d or w"}
		}
	}

	var span Span
	minute := func(d time.Duration) Span {
		from := now.Add(d).Truncate(time.Minute)
		return Span{from, from.Add(time.Minute)}
	}
	switch {
	case base == "now" && unit == 0:
		span = minute(0)
	case unit == 'm':
		span = minute(time.Duration(offset) * time.Minute)
	case unit == 'h':
		span = minute(time.Duration(offset) * time.Hour)
	default:
		if unit == 'w' {
			offset *= 7
		}
		switch base {
		case "yesterday":
			offset--
		case "tomorrow":
			offset++
		}
		y, m, d := now.Date()
		span = Span{
			time.Date(y, m, d+offset, 0, 0, 0, 0, now.Location()),
			time.Date(y, m, d+offset+1, 0, 0, 0, 0, now.Location()),
		}
	}
	if reach := now.Truncate(time.Minute).Add(time.Minute); base == "now" && span.To.Before(reach) {
		span.To = reach
	}
	return span, true, nil
}

// absolute reads one When value: a year, a month, a day or a minute.
func absolute(s string, loc *time.Location) (from, to time.Time, ok bool) {
	layout := map[int]string{4: "2006", 7: "2006-01", 10: "2006-01-02", 16: "2006-01-02T15:04"}[len(s)]
	if layout == "" {
		return
	}
	from, err := time.ParseInLocation(layout, s, loc)
	if err != nil || from.Year() < 1 || from.Format(layout) != s {
		return
	}
	y, m, d := from.Date()
	switch len(s) {
	case 4:
		to = time.Date(y+1, 1, 1, 0, 0, 0, 0, loc)
	case 7:
		to = time.Date(y, m+1, 1, 0, 0, 0, 0, loc)
	case 10:
		to = time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	default:
		to = from.Add(time.Minute)
	}
	return from, to, true
}
