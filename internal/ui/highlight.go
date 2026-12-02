package ui

import (
	"encoding/json"
	"image/color"
	"regexp"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// Span is a stretch of text in one colour; no colour set means the text's
// ordinary colour.
type Span struct {
	Text  string
	Color color.NRGBA
}

// A Line of the preview.
type Line []Span

// highlightMost is how much of a text is coloured; what follows is shown
// plain, so that a huge copy still opens at once.
const highlightMost = 200 << 10

// Language guesses what a text is written in and names Chroma's lexer for
// it; "" is ordinary writing. Chroma's own guess knows too few languages
// and takes Go for GDScript, so the usual things that get copied are
// recognised here by what they plainly look like.
func Language(text string) string {
	head := text
	if len(head) > 8<<10 {
		head = head[:8<<10]
	}
	trimmed := strings.TrimSpace(head)
	if trimmed == "" {
		return ""
	}
	first, _, _ := strings.Cut(trimmed, "\n")
	switch {
	case strings.HasPrefix(first, "#!"):
		for word, lang := range map[string]string{"python": "python", "node": "javascript", "pwsh": "powershell", "perl": "perl", "ruby": "ruby"} {
			if strings.Contains(first, word) {
				return lang
			}
		}
		return "bash"
	case (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid([]byte(strings.TrimSpace(text))):
		return "json"
	case strings.HasPrefix(trimmed, "<?xml"):
		return "xml"
	case regexp.MustCompile(`(?i)^<!doctype html|^<html[\s>]`).MatchString(trimmed):
		return "html"
	case strings.HasPrefix(trimmed, "diff --git ") || (strings.Contains(head, "\n+++ ") && strings.Contains(head, "\n@@ ")):
		return "diff"
	}
	for _, l := range looks {
		if l.like.MatchString(head) {
			return l.lang
		}
	}
	return ""
}

// looks are tried in this order; the first that fits names the language.
var looks = []struct {
	lang string
	like *regexp.Regexp
}{
	{"go", regexp.MustCompile(`(?m)^package \w+\s*$|^func (\(\w+ \*?\w+(\[.*\])?\) )?\w+\(.*\).*\{\s*$|^\s*\w+(, \w+)* := .+|^\s*if err != nil \{`)},
	{"c", regexp.MustCompile(`(?m)^\s*#\s*include\s*[<"]`)},
	{"rust", regexp.MustCompile(`(?m)^\s*(pub )?fn \w+.*\{\s*$|^\s*let mut \w+|^use \w+(::\w+)+;`)},
	{"python", regexp.MustCompile(`(?m)^\s*def \w+\(.*\).*:\s*$|^\s*class \w+.*:\s*$|^from [\w.]+ import |^import \w+(\.\w+)*\s*$|^\s*if __name__ ==`)},
	{"java", regexp.MustCompile(`(?m)^\s*(public|private|protected) (static )?(final )?(class|interface|void|int|String)\b`)},
	{"typescript", regexp.MustCompile(`(?m)^\s*(export )?(interface|type) \w+.*[{=]\s*$|:\s*(string|number|boolean)(\[\])?\s*[;,)=]`)},
	{"javascript", regexp.MustCompile(`(?m)^\s*(export |async )*(const|let|var) \w+ = |=>\s*\{?\s*$|^\s*(export |async )*function\s*\w*\(|console\.log\(|^import .+ from ['"]`)},
	{"sql", regexp.MustCompile(`(?im)^\s*(select\s.+\sfrom\s|insert into\s|update\s+\w+\s+set\s|delete from\s|create (table|index|view)\s|alter table\s)`)},
	{"powershell", regexp.MustCompile(`(?m)\b(Get|Set|New|Remove|Start|Stop|Where|ForEach|Select|Write|Test|Invoke|Add|Copy|Join)-[A-Z]\w+|\$env:\w+|\$_\.|\$PSScriptRoot`)},
	{"docker", regexp.MustCompile(`(?m)^FROM \S+(\s+AS \w+)?\s*$`)},
	{"css", regexp.MustCompile(`(?m)^[.#]?[\w-]+(\s*[,>]\s*[.#]?[\w-]+)*\s*\{\s*$[\s\S]*?^\s*[\w-]+:\s*[^;]+;`)},
	{"html", regexp.MustCompile(`(?i)<(div|span|p|a|table|ul|li|script|style|body|head)[\s>][\s\S]*</\w+>`)},
	{"xml", regexp.MustCompile(`^\s*<\w[\w:.-]*(\s[^>]*)?>[\s\S]*</\w[\w:.-]*>\s*$`)},
	{"ini", regexp.MustCompile(`(?m)^\[[\w .:-]+\]\s*$[\s\S]*?^\s*[\w.-]+\s*=`)},
	{"yaml", regexp.MustCompile(`(?m)^[\w-]+:\s*$\n(\s+[\w-]+:.*\n?|\s+- .*\n?)+`)},
	{"bash", regexp.MustCompile(`(?m)^\s*(\$ |sudo |git (add|commit|push|pull|clone|checkout|status|log|rebase) |cd \S+\s*(&&|$)|docker (run|compose|build|exec) |apt(-get)? install |curl -|export \w+=|chmod |mkdir -p |grep -|ssh \S+@)|\s&&\s\w+ |\| (grep|sed|awk|sort|head|tail|wc|tr) `)},
}

// Highlight turns a text into lines of coloured spans for the preview, with
// Chroma, and reports whether it took it for code. Ordinary writing comes
// back as one uncoloured span per line.
func Highlight(text string, dark bool) (lines []Line, code bool) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\t", "    ")
	text = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' {
			return ' '
		}
		return r
	}, text)
	plain := func(t string) {
		for _, l := range strings.Split(t, "\n") {
			lines = append(lines, Line{{Text: l}})
		}
	}
	lang := Language(text)
	lexer := lexers.Get(lang)
	if lang == "" || lexer == nil {
		plain(text)
		return lines, false
	}
	rest := ""
	if len(text) > highlightMost {
		cut := strings.LastIndexByte(text[:highlightMost], '\n') + 1
		if cut == 0 {
			cut = highlightMost
		}
		text, rest = text[:cut], text[cut:]
	}
	tokens, err := chroma.Tokenise(chroma.Coalesce(lexer), nil, text)
	if err != nil {
		plain(text + rest)
		return lines, false
	}
	style := styles.Get("github")
	if dark {
		style = styles.Get("github-dark")
	}
	for _, l := range chroma.SplitTokensIntoLines(tokens) {
		var line Line
		for _, t := range l {
			s := Span{Text: strings.TrimSuffix(t.Value, "\n")}
			if c := style.Get(t.Type).Colour; c.IsSet() {
				s.Color = color.NRGBA{c.Red(), c.Green(), c.Blue(), 255}
			}
			if s.Text != "" {
				line = append(line, s)
			}
		}
		lines = append(lines, line)
	}
	if rest != "" {
		plain(strings.TrimSuffix(rest, "\n"))
	}
	return lines, true
}

// Wrap breaks lines that are longer than a number of characters, for text in
// a font where every character is as wide as the next.
func Wrap(lines []Line, columns int) []Line {
	if columns < 8 {
		columns = 8
	}
	var out []Line
	for _, line := range lines {
		var row Line
		room := columns
		for _, s := range line {
			r := []rune(s.Text)
			for len(r) > room {
				if room > 0 {
					row = append(row, Span{string(r[:room]), s.Color})
				}
				out, row, r, room = append(out, row), nil, r[room:], columns
			}
			if len(r) > 0 {
				row = append(row, Span{string(r), s.Color})
				room -= len(r)
			}
		}
		out = append(out, row)
	}
	return out
}
