//go:build windows && live

package platform

import (
	"os"
	"testing"
	"time"
)

// TestLiveNotify puts an icon of its own into the tray and has it show one
// message, as nclipd does where Windows can read no text in pictures, for
// someone to look at: it stays until the file NCLIP_NOTIFIED names is there,
// or twenty seconds. It writes nothing to the clipboard.
func TestLiveNotify(t *testing.T) {
	d := &Desk{Copied: func(Copy) {}, Trouble: func(what string) { t.Log(what) }}
	d.SetTray("nclip: a test of its one message", false)
	d.Notify("nclip keeps your pictures private", "This is a test of the one message nclip shows. Windows has no language for reading text in pictures yet, so nclip can't tell whether one shows a password.")
	done := make(chan error, 1)
	go func() { done <- d.Run() }()
	for begun := time.Now(); time.Since(begun) < 20*time.Second; time.Sleep(200 * time.Millisecond) {
		if _, err := os.Stat(os.Getenv("NCLIP_NOTIFIED")); err == nil {
			break
		}
	}
	d.Quit()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
