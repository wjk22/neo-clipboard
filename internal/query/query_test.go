package query

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"
)

type example struct {
	Query   string                      `json:"query"`
	Args    []string                    `json:"args"`
	Now     string                      `json:"now"`
	Means   string                      `json:"means"`
	Words   []string                    `json:"words"`
	Tags    []string                    `json:"tags"`
	Copiers []string                    `json:"copiers"`
	Numbers []int64                     `json:"numbers"`
	When    []struct{ From, To string } `json:"when"`
	Error   bool                        `json:"error"`
}

// Every case in docs/grammar-examples.json reads as the file says.
func TestGrammarExamples(t *testing.T) {
	raw, err := os.ReadFile("../../docs/grammar-examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Zone, Now string
		Cases     []example
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(file.Zone)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 60 {
		t.Fatalf("only %d cases read", len(file.Cases))
	}
	for _, c := range file.Cases {
		args, name := c.Args, c.Query
		if args == nil {
			args = []string{c.Query}
		} else {
			name = "args " + reflect.ValueOf(c.Args).String()
			if c.Query != "" {
				t.Errorf("%v: a case has query or args, not both", c.Args)
			}
		}
		if c.Means == "" {
			t.Errorf("%s %v: no meaning given", c.Query, c.Args)
		}
		at := c.Now
		if at == "" {
			at = file.Now
		}
		now, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Parse(args, now.In(loc))
		if c.Error {
			if err == nil {
				t.Errorf("%s %v: read as %+v, want it refused", name, c.Args, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s %v: %v", name, c.Args, err)
			continue
		}
		want := Query{Words: c.Words, Tags: c.Tags, Copiers: c.Copiers, Numbers: c.Numbers}
		for _, w := range c.When {
			from, err1 := time.Parse(time.RFC3339, w.From)
			to, err2 := time.Parse(time.RFC3339, w.To)
			if err1 != nil || err2 != nil {
				t.Fatalf("%s: when %v", name, w)
			}
			want.Spans = append(want.Spans, Span{from, to})
		}
		if !reflect.DeepEqual(got.Words, want.Words) || !reflect.DeepEqual(got.Tags, want.Tags) ||
			!reflect.DeepEqual(got.Copiers, want.Copiers) || !reflect.DeepEqual(got.Numbers, want.Numbers) {
			t.Errorf("%s %v: got %+v, want %+v", name, c.Args, got, want)
		}
		if len(got.Spans) != len(want.Spans) {
			t.Errorf("%s %v: %d spans, want %d", name, c.Args, len(got.Spans), len(want.Spans))
			continue
		}
		for i := range want.Spans {
			if !got.Spans[i].From.Equal(want.Spans[i].From) || !got.Spans[i].To.Equal(want.Spans[i].To) {
				t.Errorf("%s %v: span %s – %s, want %s – %s", name, c.Args,
					got.Spans[i].From.Format(time.RFC3339), got.Spans[i].To.Format(time.RFC3339),
					want.Spans[i].From.In(loc).Format(time.RFC3339), want.Spans[i].To.In(loc).Format(time.RFC3339))
			}
		}
	}
}

func TestIsTag(t *testing.T) {
	for in, want := range map[string]string{`#error`: "error", `\#Error`: "error", `#app:firefox`: "app:firefox"} {
		if got, ok := IsTag(in); !ok || got != want {
			t.Errorf("IsTag(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"error", "#", `\\#error`, "@name", "#two words", ""} {
		if got, ok := IsTag(in); ok {
			t.Errorf("IsTag(%q) = %q, want no tag", in, got)
		}
	}
}
