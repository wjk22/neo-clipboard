package ui

import (
	"strings"
	"testing"
)

func TestLanguage(t *testing.T) {
	for name, c := range map[string]struct{ text, want string }{
		"go":            {"package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n", "go"},
		"go fragment":   {"func (m *Model) Move(by int) {\n\tm.Selected = max(0, min(len(m.Entries)-1, m.Selected+by))\n}\n", "go"},
		"go lines":      {"\tkey, err := Key(dir)\n\tif err != nil {\n\t\treturn nil, err\n\t}", "go"},
		"python":        {"import os\n\ndef main():\n    print('hi')\n\nif __name__ == '__main__':\n    main()\n", "python"},
		"shell script":  {"#!/bin/sh\nset -eu\ncd \"$(dirname \"$0\")\"\n", "bash"},
		"python script": {"#!/usr/bin/env python3\nprint(1)\n", "python"},
		"shell line":    {"git add -A && git commit -m \"x\" && git push", "bash"},
		"pipe":          {"dmesg | grep error", "bash"},
		"json":          {"{\"personas\": [\"a\", \"b\"], \"active\": \"a\"}", "json"},
		"not json":      {"{this is not json}", ""},
		"sql":           {"SELECT e.id, e.at FROM entries e WHERE e.kind = 'text' ORDER BY e.id DESC LIMIT 20;", "sql"},
		"html":          {"<!DOCTYPE html>\n<html><head><title>x</title></head><body><p>hi</p></body></html>", "html"},
		"html part":     {"<div class=\"a\"><span>hi</span></div>", "html"},
		"xml":           {"<?xml version=\"1.0\"?>\n<a><b>c</b></a>", "xml"},
		"powershell":    {"Get-Process nclipd | Where-Object { $_.Path -eq $Watcher } | Stop-Process -Force", "powershell"},
		"c":             {"#include <stdio.h>\nint main(void) {\n    printf(\"hi\\n\");\n    return 0;\n}\n", "c"},
		"javascript":    {"const x = () => {\n  console.log('hi');\n};\nexport default x;\n", "javascript"},
		"typescript":    {"export interface Entry {\n  id: number;\n  text: string;\n}\n", "typescript"},
		"rust":          {"fn main() {\n    let mut x = 1;\n    println!(\"{}\", x);\n}\n", "rust"},
		"yaml":          {"services:\n  web:\n    image: nginx\n    ports:\n      - \"80:80\"\n", "yaml"},
		"ini":           {"[core]\n\trepositoryformatversion = 0\n\tbare = false\n", "ini"},
		"diff":          {"diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n", "diff"},
		"dockerfile":    {"FROM golang:1.27 AS build\nWORKDIR /src\nCOPY . .\nRUN go build ./...\n", "docker"},
		"prose":         {"Hi Private, Doc here. This is the first of three steps for nclip, the clipboard manager.\nPlease start when you're free.", ""},
		"german":        {"Rechnung Müller GmbH\nBetrag 120 EUR\nfällig 2026-12-15", ""},
		"a list":        {"Shopping:\n- milk\n- bread", ""},
		"a log":         {"2026/12/02 19:34:39 nclipd 0.1.4 (70be9ef) watches the clipboard", ""},
		"a path":        {`C:\Users\wjk\AppData\Local\Programs\nclip`, ""},
		"a mail":        {"Dear Ms Smith,\n\nplease find the offer attached. Type: fixed price; valid until Friday.\n\nKind regards", ""},
		"a link":        {"https://github.com/wjk22/neo-clipboard", ""},
		"blank":         {"  \n", ""},
	} {
		if got := Language(c.text); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func plain(lines []Line) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		for _, s := range l {
			b.WriteString(s.Text)
		}
	}
	return b.String()
}

func TestHighlight(t *testing.T) {
	src := "package main\r\n\r\nfunc main() {\r\n\tprintln(\"hi\") // greet\r\n}"
	lines, code := Highlight(src, true)
	if !code || len(lines) != 5 {
		t.Fatalf("code %v, %d lines", code, len(lines))
	}
	// Nothing of the text is lost; tabs become four spaces.
	if got, want := plain(lines), "package main\n\nfunc main() {\n    println(\"hi\") // greet\n}"; got != want {
		t.Errorf("text:\n%q", got)
	}
	colours := map[[4]uint8]bool{}
	for _, s := range lines[3] {
		colours[[4]uint8{s.Color.R, s.Color.G, s.Color.B, s.Color.A}] = true
	}
	if len(colours) < 3 {
		t.Errorf("line 4 has %d colours: %v", len(colours), lines[3])
	}
	light, _ := Highlight(src, false)
	if light[0][0].Color == lines[0][0].Color {
		t.Error("dark and light use the same colours")
	}

	lines, code = Highlight("Dear Ms Smith,\n\nplease find the offer attached.\n", false)
	if code || len(lines) != 4 || len(lines[0]) != 1 || lines[0][0].Color.A != 0 {
		t.Errorf("writing: code %v, %v", code, lines)
	}

	// A huge copy: coloured at its start, whole to its end.
	big := "package main\n" + strings.Repeat("var x = 1 // "+strings.Repeat("y", 80)+"\n", 5000)
	lines, code = Highlight(big, true)
	if !code || plain(lines) != strings.TrimSuffix(big, "\n") && plain(lines) != big {
		t.Errorf("big: code %v, %d lines, %d of %d bytes", code, len(lines), len(plain(lines)), len(big))
	}
	if last := lines[len(lines)-2]; len(last) != 1 {
		t.Errorf("the end of a huge copy is coloured: %v", last)
	}
}

func TestWrap(t *testing.T) {
	red := Span{Text: "0123456789"}
	red.Color.R = 255
	lines := Wrap([]Line{{red, {Text: "abcdefghijkl"}}, {}, {{Text: "short"}}}, 8)
	var got []string
	for _, l := range lines {
		row := ""
		for _, s := range l {
			if s.Color.R == 255 {
				row += "[" + s.Text + "]"
			} else {
				row += s.Text
			}
		}
		got = append(got, row)
	}
	if want := "[01234567]|[89]abcdef|ghijkl||short"; strings.Join(got, "|") != want {
		t.Errorf("wrapped to %q", strings.Join(got, "|"))
	}
}
