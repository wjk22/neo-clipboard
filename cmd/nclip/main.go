// nclip is the command line of the clipboard history.
package main

import (
	"fmt"
	"os"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/cli"
	"github.com/wjk22/neo-clipboard/internal/platform"
)

func main() {
	if platform.Hold() {
		return // this run was started to keep a text on the clipboard, and has
	}
	home, err := app.Home()
	if err != nil {
		fmt.Fprintln(os.Stderr, "nclip:", err)
		os.Exit(1)
	}
	terminal := platform.IsTerminal(os.Stdout)
	os.Exit(cli.Run(cli.Env{
		Args:   os.Args[1:],
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,

		StdinPiped:  platform.IsPiped(os.Stdin),
		OutTerminal: terminal,
		Width:       platform.Width(os.Stdout),
		// Colour only on a terminal, and not if NO_COLOR asks for none.
		Color: terminal && os.Getenv("NO_COLOR") == "" && platform.EnableColor(os.Stdout),

		Home:   home,
		Getenv: os.Getenv,
		Now:    time.Now,

		SetClipboard:    platform.SetClipboardText,
		Decode:          platform.DecodeInput,
		ForegroundTitle: platform.ForegroundTitle,
		ReadText:        platform.ReadText,
		Edit:            platform.EditFile,
		StartWatcher: func() {
			if path := cli.WatcherBeside(); path != "" {
				platform.Start(path)
			}
		},
	}))
}
