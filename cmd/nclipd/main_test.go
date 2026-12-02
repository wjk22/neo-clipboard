package main

import (
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/store"
)

func TestEcho(t *testing.T) {
	at := time.Date(2026, 12, 2, 19, 35, 40, 0, time.Local)
	snip := store.New{Kind: store.Picture, PNG: []byte("a snip")}
	text := store.New{Kind: store.Text, Content: "a snip"}
	var seen echo
	for i, c := range []struct {
		after time.Duration
		n     store.New
		again bool
	}{
		{0, snip, false},
		{180 * time.Millisecond, snip, true},  // the Snipping Tool's second write
		{300 * time.Millisecond, snip, true},  // and a third counts from the second
		{2 * time.Second, snip, false},        // the same picture copied again later
		{100 * time.Millisecond, text, false}, // something else, right away
		{100 * time.Millisecond, snip, false},
		{100 * time.Millisecond, text, false}, // only the copy just before counts
	} {
		at = at.Add(c.after)
		c.n.At = at
		if got := seen.again(c.n); got != c.again {
			t.Errorf("copy %d: again = %v", i, got)
		}
	}
}
