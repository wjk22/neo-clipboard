package store

import "testing"

func TestFormat(t *testing.T) {
	for _, c := range []struct{ want, text string }{
		{"json", `{"name": "nclip", "version": 3}`},
		{"json", "[\n  {\"id\": 1},\n  {\"id\": 2}\n]\n"},
		{"", `{"name": "nclip", "version": }`}, // broken
		{"", `[1, 2, 3]`},                      // a list of numbers is a list in many languages
		{"", `{}`},
		{"", `{name}`},

		{"diff", "diff --git a/x.go b/x.go\nindex 1..2 100644\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n"},
		{"diff", "--- old.txt\t2026-12-02\n+++ new.txt\t2026-12-03\n@@ -1,2 +1,2 @@\n one\n-two\n+three\n"},
		{"", "--- a note\n+++ with signs\n"},

		{"shell", "#!/bin/sh\necho hello\n"},
		{"shell", "#!/usr/bin/env bash\nset -e\n"},
		{"shell", "if [ -f build ]; then\n  ./build\nfi\n"},
		{"shell", "for f in *.go; do\n  gofmt -l \"$f\"\ndone\n"},
		{"", "#!/usr/bin/env python3\nprint('hello')\n"},
		{"", "git commit -m \"then fi\""},

		{"log", "2026-12-02 18:21:07 started\n2026-12-02 18:21:08 listening on :4223\n2026-12-02 18:21:09 stopped\n"},
		{"log", "2026/12/02 18:21:07 a\n2026/12/02 18:21:08 b\npanic: x\n\tmain.go:7\n2026/12/02 18:21:09 c\n"},
		{"log", "Dec  2 18:21:07 ryzen sshd[7]: a\nDec  2 18:21:08 ryzen sshd[7]: b\nDec  2 18:21:09 ryzen sshd[7]: c\n"},
		{"", "2026-12-02 18:21:07 one line is no log"},
		{"", "Meeting 2026-12-02 18:21:07\nnotes\nmore notes\nand more\n"},

		{"yaml", "name: build\non:\n  push:\n    branches: [main]\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n      - run: |\n          go vet ./...\n          go test ./...\n"},
		{"yaml", "---\nservices:\n  db:\n    image: postgres:16\n    ports:\n      - \"5432:5432\"\n"},
		{"", "Host: example.com\nAccept: */*\nUser-Agent: curl/8\n"}, // headers
		{"", "Shopping:\n- milk\n- eggs\n"},                                   // a note
		{"", "class Point:\n    x: int\n    y: int\n"},                        // Python
		{"", "Dear Anna,\n\nthe plan:\n  we meet at nine.\n\nBest\nWojtek\n"}, // a letter

		{"go", "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n"},
		{"go", "func (s *Store) Close() error {\n\tif err := s.db.Close(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}"},
		{"go", "\tdata, err := os.ReadFile(name)\n\tif err != nil {\n\t\treturn err\n\t}\n"},
		{"go", "func main() {\n\tfmt.Println(\"hello\")\n}"},
		{"go", "func Map[T any](in []T, f func(T) T) []T {\n\tout := make([]T, len(in))\n\treturn out\n}"},
		{"", "package main"},
		{"", "func greet(person: String) -> String {\n    return \"Hello, \" + person\n}"}, // Swift
		{"", "x := 5;\ny := x + 1;"}, // Pascal
		{"", "Here is Go:\n\n```go\npackage main\n\nfunc main() {\n\tx := 1\n}\n```\n"},

		{"sql", "SELECT id, name FROM users WHERE id = 7"},
		{"sql", "select id,\n       name\nfrom users\nwhere id = 7;"},
		{"sql", "-- the newest\nSELECT * FROM entries ORDER BY id DESC LIMIT 5;"},
		{"sql", "CREATE TABLE tags (tag TEXT NOT NULL, entry INTEGER NOT NULL)"},
		{"sql", "INSERT INTO tags(tag, entry) VALUES('a', 1)"},
		{"sql", "UPDATE entries SET file = 'x' WHERE id = 1"},
		{"sql", "WITH recent AS (SELECT * FROM entries) SELECT count(*) FROM recent"},
		{"", "select one from the list"},
		{"", "Select the best offer from the three, please."},
		{"", "Update me, set a date."},

		{"", ""},
		{"", "hello world"},
		{"", "https://github.com/wjk22/neo-clipboard"},
		{"", "The password is on the sticky note."},
	} {
		if got := Format(c.text); got != c.want {
			t.Errorf("Format(%q) = %q, want %q", c.text, got, c.want)
		}
	}
}
