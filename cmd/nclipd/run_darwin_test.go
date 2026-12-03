//go:build darwin && cgo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjk22/neo-clipboard/internal/app"
)

// macOS knows an unsigned nclipd by its bytes, so that it was had to ask
// whether nclipd may type is remembered for those bytes: another build of
// the same version is asked for again, the same build is not.
func TestTheQuestionIsRememberedForTheBytes(t *testing.T) {
	dir := t.TempDir()
	write := func(name, bytes string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(bytes), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	one, same, other := askedFor(write("one", "a build")), askedFor(write("same", "a build")), askedFor(write("other", "another build"))
	if one != same {
		t.Errorf("the same bytes in two files: %q and %q", one, same)
	}
	if one == other {
		t.Errorf("other bytes are remembered as the same: %q", one)
	}
	if strings.Contains(one, app.Version) || !strings.HasPrefix(one, "asked for ") {
		t.Errorf("a file that can be read is remembered as %q", one)
	}
	if got, want := askedFor(filepath.Join(dir, "none")), "asked for "+app.Version; got != want {
		t.Errorf("a file that can't be read is remembered as %q, not %q", got, want)
	}
}
