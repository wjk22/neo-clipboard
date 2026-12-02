// fixture fills a history with made-up entries, to see how nclip behaves
// when the history is large:
//
//	set NCLIP_HOME=C:\Temp\nclip-fixture
//	fixture 10000
//
// It only ever writes to the folder NCLIP_HOME names, never to the real
// history, and only into an empty one.
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/fixture"
	"github.com/wjk22/neo-clipboard/internal/store"
)

func main() {
	n := 10000
	if len(os.Args) > 1 {
		var err error
		if n, err = strconv.Atoi(os.Args[1]); err != nil || n < 1 {
			fmt.Fprintln(os.Stderr, "fixture: how many entries?")
			os.Exit(2)
		}
	}
	if os.Getenv("NCLIP_HOME") == "" {
		fmt.Fprintln(os.Stderr, "fixture: set NCLIP_HOME to an empty folder first; it never writes to the real history")
		os.Exit(2)
	}
	home, err := app.Home()
	if err == nil && store.Exists(home) {
		err = fmt.Errorf("there is a history in %s already", home)
	}
	var s *store.Store
	if err == nil {
		s, err = app.OpenStore(home)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture:", err)
		os.Exit(1)
	}
	defer s.Close()
	start := time.Now()
	err = fixture.Fill(s, n, time.Now(), func(done int) { fmt.Printf("%d\n", done) })
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture:", err)
		os.Exit(1)
	}
	fmt.Printf("%d entries in %s, in %v\n", n, home, time.Since(start).Round(time.Second))
}
