package popup

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Mark is a stretch of a text, counted in runes, that the search found.
type Mark struct{ From, To int }

// Marks are the places in a text that the words of the search found: where
// one of them starts a word, as in the history's search, to which capitals
// and accents make no difference.
func (m *Model) Marks(text string) []Mark {
	if len(m.words) == 0 {
		return nil
	}
	var marks []Mark
	runes := []rune(text)
	inWord := false
	for i, r := range runes {
		starts := wordRune(r) && !inWord
		inWord = wordRune(r)
		if !starts {
			continue
		}
		end := i
		for _, w := range m.words {
			end = max(end, startsWith(runes, i, w))
		}
		if end > i {
			marks = append(marks, Mark{i, end})
		}
	}
	return marks
}

// TagMarks are Marks for a line of tags, in which a tag the search names
// with its # is marked whole.
func (m *Model) TagMarks(line string) []Mark {
	marks := m.Marks(line)
	at := 0
	for _, tag := range strings.Split(line, " ") {
		n := utf8.RuneCountInString(tag)
		if name, ok := strings.CutPrefix(tag, "#"); ok && slices.Contains(m.asked, name) {
			marks = join(marks, Mark{at, at + n})
		}
		at += n + 1
	}
	return marks
}

// join puts a mark among marks that are in order, as one with those it
// touches.
func join(marks []Mark, n Mark) []Mark {
	var out []Mark
	placed := false
	for _, m := range marks {
		switch {
		case m.To < n.From:
			out = append(out, m)
		case n.To < m.From:
			if !placed {
				out, placed = append(out, n), true
			}
			out = append(out, m)
		default:
			n = Mark{min(m.From, n.From), max(m.To, n.To)}
		}
	}
	if !placed {
		out = append(out, n)
	}
	return out
}

// needles are the words of a search as they are looked for: each word's
// runs of letters and digits, without capitals and accents.
func needles(words []string) (out [][]rune) {
	for _, w := range words {
		for _, part := range strings.FieldsFunc(w, func(r rune) bool { return !wordRune(r) }) {
			var n []rune
			for _, r := range part {
				if f := fold(r); f != 0 {
					n = append(n, f)
				}
			}
			if len(n) > 0 {
				out = append(out, n)
			}
		}
	}
	return out
}

// startsWith reports where a needle ends if the text has it at a place, and
// the place itself if not.
func startsWith(text []rune, at int, needle []rune) int {
	i := at
	for _, n := range needle {
		for i < len(text) && unicode.Is(unicode.Mn, text[i]) {
			i++
		}
		if i == len(text) || fold(text[i]) != n {
			return at
		}
		i++
	}
	for i < len(text) && unicode.Is(unicode.Mn, text[i]) {
		i++ // an accent written after its letter belongs to it
	}
	return i
}

// wordRune reports whether a rune is part of a word for the search:
// letters, digits, and the accents written after a letter.
func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Mn, r)
}

// fold is a rune as the search compares it: lower case and without its
// accent. An accent on its own is 0.
func fold(r rune) rune {
	if r < utf8.RuneSelf {
		return unicode.ToLower(r)
	}
	if unicode.Is(unicode.Mn, r) {
		return 0
	}
	parts := []rune(norm.NFD.String(string(r)))
	for _, p := range parts[1:] {
		if !unicode.Is(unicode.Mn, p) {
			return unicode.ToLower(r) // not a letter with accents: Korean, for one
		}
	}
	return unicode.ToLower(parts[0])
}
