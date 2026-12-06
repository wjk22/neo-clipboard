package main

import (
	"bytes"
	"errors"
	"os/exec"
	"regexp"
	"strings"

	"github.com/wjk22/neo-clipboard/internal/popup"
)

// nuts is the translator of the n suite, a program of its own: a text goes
// in on stdin, its translation comes out on stdout, and on stderr one line
// says which way it went, as "nuts: pl → en"; or why there is none, with an
// exit code that is not 0. nclip uses it where it is installed, and where it
// is not, nclip has no translation and says nothing of it.

// nutsProgram is nuts' program, where it is on the PATH; "" where it isn't.
func nutsProgram() string {
	path, err := exec.LookPath("nuts")
	if err != nil {
		return ""
	}
	return path
}

// way is the line in which nuts says which way it translated.
var way = regexp.MustCompile(`(\S+) → (\S+)`)

// translator runs a program as nuts: how is what it is given to know the
// languages by, a pair both ways as "en:pl", one way as "pl-en", or one
// language to translate everything into, as "en".
func translator(program string) popup.Translator {
	return func(how, text string) (string, popup.Way, error) {
		run := exec.Command(program, how)
		hidden(run)
		var out, said bytes.Buffer
		run.Stdin, run.Stdout, run.Stderr = strings.NewReader(text), &out, &said
		err := run.Run()
		last := ""
		for _, line := range strings.Split(said.String(), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				last = strings.TrimSpace(strings.TrimPrefix(line, "nuts:"))
			}
		}
		if err != nil {
			// nuts' own reason; what it was given stays out of it.
			var exit *exec.ExitError
			if errors.As(err, &exit) && last != "" {
				return "", popup.Way{}, errors.New(last)
			}
			return "", popup.Way{}, err
		}
		got := popup.Way{}
		if m := way.FindStringSubmatch(last); m != nil {
			got = popup.Way{From: m[1], To: m[2]}
		}
		return strings.TrimRight(out.String(), "\r\n"), got, nil
	}
}
