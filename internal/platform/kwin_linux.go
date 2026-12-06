package platform

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

// On Wayland a program does not know where its windows are, can't put them
// anywhere, and is not told which window is in front. KWin knows all of it,
// and runs scripts that are given to it over D-Bus: nclipd gives it a small
// one for as long as it runs. The script
//
//   - puts the popup's window where the mouse pointer is when it appears,
//     inward where it would stick out of the screen, takes its title bar
//     away, keeps it out of the task bar and the window switcher, and tells
//     nclipd where it put it;
//   - puts the window wherever its title asks for afterwards, which is how
//     nclipd makes room for the panel beside the popup: the title of a
//     window is the one thing of it a script sees change;
//   - tells nclipd which window is in front, and when its title changes:
//     the program a copy came from, and the window Enter pastes into.
//
// The script calls nclipd, never the other way: a script can't be called.

const kwinScript = `var pid = %d, bus = "%s";
function tell(what) {
    var a = [bus, "/nclip", "net.sn_s.nclip.KWin", what];
    for (var i = 1; i < arguments.length; i++) a.push(String(arguments[i]));
    callDBus.apply(null, a);
}
function ours(w) { return w && w.pid === pid; }

var front = null;
function titled() { if (front) say(front); }
var told = 0;
function say(w) {
    var kind = w.normalWindow || w.dialog || w.utility ? "window" : "desk";
    tell("Front", ++told, w.internalId, w.resourceClass, w.caption, w.pid, kind);
}
function activated(w) {
    if (front) front.captionChanged.disconnect(titled);
    front = null;
    if (!w) { tell("Front", ++told, "", "", "", 0, "desk"); return; }
    if (ours(w)) { tell("Front", ++told, w.internalId, "", "", pid, "nclip"); return; }
    front = w;
    front.captionChanged.connect(titled);
    say(w);
}
workspace.windowActivated.connect(activated);
activated(workspace.activeWindow);

function place(w) {
    // Without a title bar the window is as large as what the program draws.
    var f = w.frameGeometry, c = w.clientGeometry;
    var g = {x: f.x, y: f.y, width: c.width, height: c.height};
    var want = /(-?\d+),(-?\d+),(\d+),(\d+)/.exec(w.caption);
    if (want) {
        g.x = +want[1]; g.y = +want[2]; g.width = +want[3]; g.height = +want[4];
        w.frameGeometry = g;
        if (w.caption.indexOf("!") >= 0) workspace.activeWindow = w;
        return;
    }
    var at = workspace.cursorPos;
    var screen = workspace.screenAt(at);
    var area = workspace.clientArea(KWin.PlacementArea, screen, workspace.currentDesktop);
    // No larger than on a screen scaled to 1.25, and not all of a small screen.
    var ratio = screen.devicePixelRatio, most = Math.min(ratio, 1.25) / ratio;
    g.width = Math.min(Math.round(g.width * most), Math.floor(area.width * 0.92));
    g.height = Math.min(Math.round(g.height * most), Math.floor(area.height * 0.86));
    g.x = Math.max(area.x, Math.min(at.x, area.x + area.width - g.width));
    g.y = Math.max(area.y, Math.min(at.y, area.y + area.height - g.height));
    w.frameGeometry = g;
    tell("Placed", [g.x, g.y, g.width, g.height, area.x, area.y, area.width, area.height, ratio].join(","));
}
function added(w) {
    if (!ours(w)) return;
    w.noBorder = true; w.skipTaskbar = true; w.skipPager = true; w.skipSwitcher = true; w.keepAbove = true;
    place(w);
    w.captionChanged.connect(function () { place(w); });
    workspace.activeWindow = w;
}
workspace.windowAdded.connect(added);
workspace.windowList().forEach(added);
`

const (
	kwinName  = "org.kde.KWin"
	scripting = "org.kde.kwin.Scripting"
)

// Window is a window in front, as KWin tells of it.
type Window struct {
	ID    string // KWin's own name for it
	Class string // the program's name on the desktop: "org.kde.kate"
	Title string
	PID   int
	Kind  string // "window" for one to paste into, "nclip" for nclip's own, "desk" for the desktop, a panel and the like
}

// kwin gives KWin the script, under a name that is this watcher's: a script
// an earlier run left there is taken out first. front is called with every
// window that comes to the front, and when its title changes; placed when
// the popup's window was put somewhere, with where that is, with what the
// screen leaves to programs, and with the screen's scaling. The places are
// counted as KWin counts them, in pixels of a screen without scaling. It
// returns what takes the script out of KWin again.
func (s *session) kwin(plugin string, front func(Window), placed func(popup, work image.Rectangle, ratio float64)) (unload func(), err error) {
	var heard sync.Mutex
	last := 0
	err = s.conn.ExportMethodTable(map[string]any{
		// The calls are counted by the script: two that come close together
		// may be heard in the wrong order, and the older one is dropped.
		"Front": func(count, id, class, title, pid, kind string) *dbus.Error {
			heard.Lock()
			defer heard.Unlock()
			if n, _ := strconv.Atoi(count); n > last {
				last = n
				p, _ := strconv.Atoi(pid)
				front(Window{id, class, title, p, kind})
			}
			return nil
		},
		"Placed": func(where string) *dbus.Error {
			var n [9]float64
			parts := strings.Split(where, ",")
			if len(parts) != len(n) {
				return nil
			}
			for i, p := range parts {
				f, err := strconv.ParseFloat(p, 64)
				if err != nil {
					return nil
				}
				n[i] = f
			}
			at := func(x, y, w, h float64) image.Rectangle {
				return image.Rect(int(x), int(y), int(x)+int(w), int(y)+int(h))
			}
			placed(at(n[0], n[1], n[2], n[3]), at(n[4], n[5], n[6], n[7]), max(1, n[8]))
			return nil
		},
	}, "/nclip", "net.sn_s.nclip.KWin")
	if err != nil {
		return nil, err
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	// The script holds nothing that was copied: it is the text above with
	// this process's number and name on the bus.
	file := filepath.Join(dir, plugin+".js")
	if err := os.WriteFile(file, fmt.Appendf(nil, kwinScript, os.Getpid(), s.conn.Names()[0]), 0o600); err != nil {
		return nil, err
	}
	scripts := s.conn.Object(kwinName, "/Scripting")
	scripts.Call(scripting+".unloadScript", 0, plugin)
	var id int32
	if err := scripts.Call(scripting+".loadScript", 0, file, plugin).Store(&id); err != nil {
		os.Remove(file)
		return nil, err
	}
	if id < 0 {
		os.Remove(file)
		return nil, fmt.Errorf("KWin did not take nclip's script")
	}
	// The file stays while the script is loaded: KWin reads it after it was
	// told to run it.
	unload = func() {
		scripts.Call(scripting+".unloadScript", 0, plugin)
		os.Remove(file)
	}
	// KWin numbers a script by how many it holds, so after any script was
	// taken out a new one can get the number of one that runs, and a run
	// on /Scripting/Script<number> would go to that one. Scripting.start
	// runs every loaded script that isn't running, this one too.
	if err := scripts.Call(scripting+".start", 0).Err; err != nil {
		unload()
		return nil, err
	}
	return unload, nil
}
