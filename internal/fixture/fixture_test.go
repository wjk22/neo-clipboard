package fixture

import (
	"crypto/rand"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/query"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// A search over 10,000 entries answers without a noticeable wait. The bound
// is a tenth of a second per search, far above what it takes, so that only a
// search that starts reading the whole history trips it.
func TestSearchStaysFastAtTenThousand(t *testing.T) {
	key := make([]byte, 32)
	rand.Read(key)
	dir := t.TempDir()
	s, err := store.Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 18, 21, 30, 0, time.Local)
	start := time.Now()
	if err := Fill(s, 10000, now, nil); err != nil {
		t.Fatal(err)
	}
	t.Logf("10,000 entries stored in %v", time.Since(start).Round(time.Millisecond))
	// A new program each time, as the command line is: open, search, close.
	s.Close()
	for _, q := range []string{
		"", "invoice", "rechn", "müller frist", "connection refused timeout", "#invoice", "#type:picture", "#app:firefox error",
		"@wojtek", "@kowalski #error", "@!yesterday", "@!now-7d invoice", "@!2026-06", "0x1f4", "0x2710", "#secret",
		"/p", "/l", "/t invoice @!now-30d",
		"nothinglikethis", "@wojtek #app:code git @!now-30d",
	} {
		parsed, err := query.Parse(query.Expand([]string{q}), now)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		s, err := store.Open(dir, key)
		if err != nil {
			t.Fatal(err)
		}
		found, err := s.Find(store.Filter{Query: parsed})
		s.Close()
		took := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if took > 100*time.Millisecond {
			t.Errorf("%q took %v", q, took)
		}
		if len(found) == 0 && q != "nothinglikethis" {
			t.Errorf("%q found nothing in the fixture", q)
		}
		t.Logf("%-36q %2d shown in %v", q, len(found), took.Round(10*time.Microsecond))
	}
}
