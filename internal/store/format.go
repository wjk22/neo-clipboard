package store

import (
	"encoding/json"
	"regexp"
	"strings"
)

// formatMost is how much of a long text is looked at to tell its format.
// JSON alone is read whole: it is JSON only if all of it is.
const formatMost = 64 << 10

var (
	diffHunk  = regexp.MustCompile(`(?m)^--- .+\n\+\+\+ .+\n@@ -\d+(,\d+)? \+\d+(,\d+)? @@`)
	shebang   = regexp.MustCompile(`^#! ?/(usr/)?(local/)?bin/(env +)?(ba|z|da|k)?sh\b`)
	shellIf   = regexp.MustCompile(`(?m)^\s*(el)?if .*; *then *$`)
	shellFi   = regexp.MustCompile(`(?m)^\s*fi *$`)
	shellDo   = regexp.MustCompile(`(?m)^\s*(for|while|until) .*; *do *$`)
	shellDone = regexp.MustCompile(`(?m)^\s*done\b`)
	stamp     = regexp.MustCompile(`^\[?(\d{4}[-/]\d\d[-/]\d\d[ T]\d\d:\d\d:\d\d|(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) [ \d]\d \d\d:\d\d:\d\d |\d\d:\d\d:\d\d[.,]\d{3})`)
	yamlKey   = regexp.MustCompile(`^ *(- +)*[A-Za-z_"'][\w.\-/"']*:( +(.*))?$`)
	yamlItem  = regexp.MustCompile(`^ *- +\S`)
	sqlStart  = regexp.MustCompile(`(?is)^(select\s.+?\sfrom\s|insert\s+into\s|update\s+\S+\s+set\s|delete\s+from\s|create\s+(or\s+replace\s+)?(temp(orary)?\s+)?(unique\s+)?(table|index|view|trigger)\s|alter\s+table\s|drop\s+(table|index|view)\s|with\s+\w+\s+as\s*\()`)
	sqlNote   = regexp.MustCompile(`^(--[^\n]*\n\s*)+`)
	// What Go looks like. One of them alone is found in other languages too.
	goSigns = []*regexp.Regexp{
		regexp.MustCompile(`(?m)^package [a-z_][a-z0-9_]*$`),
		regexp.MustCompile(`(?m)^import (\(|"[\w./-]+")$`),
		regexp.MustCompile(`(?m)^func (\([^():]*\) )?[A-Za-z_]\w*(\[[^\]]+\])?\([^():]*(\([^():]*\)[^():]*)*\)[^{;:>]*\{$`),
		regexp.MustCompile(`(?m)^type [A-Za-z_]\w* (struct|interface) \{$`),
		regexp.MustCompile(`(?m)^\s*[a-z_]\w*(, [a-z_]\w*)* := \S`),
		regexp.MustCompile(`(?m)^\s*if (.*; )?err != nil \{$`),
		regexp.MustCompile(`\bfmt\.(Print|Sprint|Fprint|Errorf|Sscan)\w*\(`),
	}
)

// Format names what a text is written in, when that is plain to see: json,
// yaml, diff, log, go, sql or shell, and "" for everything else. An entry
// carries it as its #format: tag. Only what is sure gets a name: a text
// without the tag is found as before, and a wrong tag would be noise.
func Format(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	head := trimmed
	if len(head) > formatMost {
		head = head[:strings.LastIndexByte(head[:formatMost], '\n')+1]
	}
	head = strings.ReplaceAll(head, "\r\n", "\n")
	lines := strings.Split(head, "\n")
	switch {
	case head == "":
		return "" // one endless line
	case (trimmed[0] == '{' || trimmed[0] == '[') && strings.Contains(head, "{") && strings.Contains(head, `"`):
		// An object with something in it, or a list of such.
		if json.Valid([]byte(trimmed)) {
			return "json"
		}
		return ""
	case strings.HasPrefix(head, "diff --git ") || diffHunk.MatchString(head):
		return "diff"
	case shebang.MatchString(head):
		return "shell"
	case strings.HasPrefix(head, "```") || strings.Contains(head, "\n```"):
		return "" // writing with code in it
	case logLike(lines):
		return "log"
	case yamlLike(lines):
		return "yaml"
	}
	signs := 0
	for _, sign := range goSigns {
		if sign.MatchString(head) {
			signs++
		}
	}
	if signs >= 2 {
		return "go"
	}
	// SQL is taken for sure when its first word is in capitals, as SQL is
	// mostly written, or when it ends as a statement does: "select one from
	// the list" is English.
	if statement := sqlNote.ReplaceAllString(head, ""); sqlStart.MatchString(statement) {
		word, _, _ := strings.Cut(statement, " ")
		if word == strings.ToUpper(word) || strings.HasSuffix(trimmed, ";") {
			return "sql"
		}
	}
	if shellIf.MatchString(head) && shellFi.MatchString(head) || shellDo.MatchString(head) && shellDone.MatchString(head) {
		return "shell"
	}
	return ""
}

// logLike: three lines or more begin with a date and a time, or a time with
// its thousandths, and those are at least half of the lines; the others are
// what a log line drags along, like a stack trace.
func logLike(lines []string) bool {
	stamped, all := 0, 0
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		all++
		if stamp.MatchString(l) {
			stamped++
		}
	}
	return stamped >= 3 && stamped*2 >= all
}

// yamlLike: every line is "key: value", "key:" or "- item", there are at
// least three lines and two keys, and one key has its value on the lines
// below it, indented. That last part is what a list of "Name: value" lines,
// such as the headers of a mail, does not have. The lines of a text block
// (key: |) are not looked at.
func yamlLike(lines []string) bool {
	count, keys, nested := 0, 0, false
	block, open := -1, -1 // the indentation of a key with a text block, and of a key with nothing behind it
	for i, l := range lines {
		bare := strings.TrimSpace(l)
		indent := len(l) - len(strings.TrimLeft(l, " "))
		switch {
		case bare == "" || strings.HasPrefix(bare, "#") || i == 0 && bare == "---":
			continue
		case block >= 0 && indent > block:
			continue
		case strings.Contains(l, "\t"):
			return false
		}
		block = -1
		key := yamlKey.FindStringSubmatch(l)
		if key == nil && !yamlItem.MatchString(l) {
			return false
		}
		if open >= 0 && (indent > open || indent == open && yamlItem.MatchString(l)) {
			nested = true
		}
		open = -1
		count++
		if key != nil {
			keys++
			switch value := strings.TrimSpace(key[3]); {
			case value == "":
				open = indent
			case value == "|" || value == ">" || value == "|-" || value == ">-" || value == "|+" || value == ">+":
				block = indent
			}
		}
	}
	return count >= 3 && keys >= 2 && nested
}
