package platform

import (
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
)

// The tray icon, as a StatusNotifierItem: an object on the session bus
// that says what the icon looks like, and that the panel calls when the
// icon is clicked. Its menu is another such object, a com.canonical.dbusmenu,
// which the panel draws itself.

const (
	itemPath  = dbus.ObjectPath("/StatusNotifierItem")
	itemFace  = "org.kde.StatusNotifierItem"
	menuPath  = dbus.ObjectPath("/MenuBar")
	menuFace  = "com.canonical.dbusmenu"
	watcher   = "org.kde.StatusNotifierWatcher"
	propsFace = "org.freedesktop.DBus.Properties"
)

// tray is nclipd's icon in the panel.
type tray struct {
	s       *session
	name    string
	clicked func()
	menu    func() []Item

	mu       sync.Mutex
	tip      string
	paused   bool
	items    []Item // the menu as it was last asked for
	revision uint32
}

// pixmap is a picture as the tray takes it: its size and its pixels, each
// as alpha, red, green, blue.
type pixmap struct {
	Width, Height int32
	Pixels        []byte
}

func pixmaps(paused bool) (out []pixmap) {
	for _, size := range []int{22, 32, 48, 64} {
		img := trayIcon(size, paused)
		pix := make([]byte, 0, len(img.Pix))
		for i := 0; i < len(img.Pix); i += 4 {
			pix = append(pix, img.Pix[i+3], img.Pix[i], img.Pix[i+1], img.Pix[i+2])
		}
		out = append(out, pixmap{int32(size), int32(size), pix})
	}
	return out
}

// tooltip is what the tray shows when the icon is pointed at.
type tooltip struct {
	Icon   string
	Pixmap []pixmap
	Title  string
	Text   string
}

// newTray puts the icon into the panel's tray.
func newTray(s *session, tip string, paused bool, clicked func(), menu func() []Item) (*tray, error) {
	t := &tray{s: s, name: itemFace + "-" + strconv.Itoa(os.Getpid()) + "-1", clicked: clicked, menu: menu, tip: tip, paused: paused}
	conn := s.conn
	click := func(x, y int32) *dbus.Error {
		go t.clicked()
		return nil
	}
	conn.ExportMethodTable(map[string]any{
		"Activate":          click,
		"SecondaryActivate": click,
		"ContextMenu":       func(x, y int32) *dbus.Error { return nil },
		"Scroll":            func(delta int32, orientation string) *dbus.Error { return nil },
	}, itemPath, itemFace)
	conn.ExportMethodTable(map[string]any{
		"Get": func(face, name string) (dbus.Variant, *dbus.Error) {
			if v, ok := t.properties()[name]; ok {
				return v, nil
			}
			return dbus.Variant{}, dbus.MakeFailedError(os.ErrNotExist)
		},
		"GetAll": func(face string) (map[string]dbus.Variant, *dbus.Error) { return t.properties(), nil },
	}, itemPath, propsFace)

	conn.ExportMethodTable(map[string]any{
		"GetLayout": func(parent, depth int32, names []string) (uint32, menuNode, *dbus.Error) {
			t.mu.Lock()
			if t.items == nil {
				t.items = t.menu()
			}
			revision, root := t.revision, t.layout()
			t.mu.Unlock()
			return revision, root, nil
		},
		"GetGroupProperties": func(ids []int32, names []string) ([]menuProps, *dbus.Error) {
			t.mu.Lock()
			defer t.mu.Unlock()
			var out []menuProps
			for _, id := range ids {
				if id >= 1 && int(id) <= len(t.items) {
					out = append(out, menuProps{id, itemProps(t.items[id-1])})
				}
			}
			return out, nil
		},
		"GetProperty": func(id int32, name string) (dbus.Variant, *dbus.Error) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if id >= 1 && int(id) <= len(t.items) {
				if v, ok := itemProps(t.items[id-1])[name]; ok {
					return v, nil
				}
			}
			return dbus.MakeVariant(""), nil
		},
		"Event": func(id int32, what string, data dbus.Variant, at uint32) *dbus.Error {
			t.event(id, what)
			return nil
		},
		"EventGroup": func(events []menuEvent) ([]int32, *dbus.Error) {
			for _, e := range events {
				t.event(e.ID, e.What)
			}
			return []int32{}, nil
		},
		// The menu is asked for anew every time it opens: the personas and
		// the check marks are as they are then.
		"AboutToShow": func(id int32) (bool, *dbus.Error) {
			if id == 0 {
				t.refresh()
			}
			return id == 0, nil
		},
		"AboutToShowGroup": func(ids []int32) ([]int32, []int32, *dbus.Error) {
			t.refresh()
			return []int32{0}, []int32{}, nil
		},
	}, menuPath, menuFace)
	conn.ExportMethodTable(map[string]any{
		"Get": func(face, name string) (dbus.Variant, *dbus.Error) {
			if v, ok := menuProperties[name]; ok {
				return v, nil
			}
			return dbus.Variant{}, dbus.MakeFailedError(os.ErrNotExist)
		},
		"GetAll": func(face string) (map[string]dbus.Variant, *dbus.Error) { return menuProperties, nil },
	}, menuPath, propsFace)

	if _, err := conn.RequestName(t.name, dbus.NameFlagDoNotQueue); err != nil {
		return nil, err
	}
	// The panel may come after nclipd, or anew: the icon is put into every
	// tray that appears.
	s.hear("org.freedesktop.DBus", "NameOwnerChanged", func(sig *dbus.Signal) {
		if len(sig.Body) == 3 && sig.Body[0] == watcher && sig.Body[2] != "" {
			t.register()
		}
	})
	return t, t.register()
}

func (t *tray) register() error {
	return t.s.conn.Object(watcher, "/StatusNotifierWatcher").Call(watcher+".RegisterStatusNotifierItem", 0, t.name).Err
}

var menuProperties = map[string]dbus.Variant{
	"Version":       dbus.MakeVariant(uint32(3)),
	"TextDirection": dbus.MakeVariant("ltr"),
	"Status":        dbus.MakeVariant("normal"),
	"IconThemePath": dbus.MakeVariant([]string{}),
}

func (t *tray) properties() map[string]dbus.Variant {
	t.mu.Lock()
	defer t.mu.Unlock()
	return map[string]dbus.Variant{
		"Category":   dbus.MakeVariant("ApplicationStatus"),
		"Id":         dbus.MakeVariant("nclip"),
		"Title":      dbus.MakeVariant("nclip"),
		"Status":     dbus.MakeVariant("Active"),
		"WindowId":   dbus.MakeVariant(int32(0)),
		"IconName":   dbus.MakeVariant(""),
		"IconPixmap": dbus.MakeVariant(pixmaps(t.paused)),
		"ToolTip":    dbus.MakeVariant(tooltip{Pixmap: []pixmap{}, Title: t.tip}),
		"ItemIsMenu": dbus.MakeVariant(false),
		"Menu":       dbus.MakeVariant(menuPath),
	}
}

// set changes what the icon says when pointed at, and whether it shows
// that recording is paused.
func (t *tray) set(tip string, paused bool) {
	t.mu.Lock()
	t.tip, t.paused = tip, paused
	t.mu.Unlock()
	t.s.conn.Emit(itemPath, itemFace+".NewIcon")
	t.s.conn.Emit(itemPath, itemFace+".NewToolTip")
}

// A menu as the panel reads it: every line has a number, what it shows,
// and the lines under it.
type menuNode struct {
	ID       int32
	Shows    map[string]dbus.Variant
	Children []dbus.Variant
}

type menuProps struct {
	ID    int32
	Shows map[string]dbus.Variant
}

type menuEvent struct {
	ID   int32
	What string
	Data dbus.Variant
	At   uint32
}

func itemProps(item Item) map[string]dbus.Variant {
	if item.Line {
		return map[string]dbus.Variant{"type": dbus.MakeVariant("separator")}
	}
	// An underscore marks the letter that chooses a line; a real one is two.
	shows := map[string]dbus.Variant{"label": dbus.MakeVariant(strings.ReplaceAll(item.Text, "_", "__"))}
	if item.Checked || item.Choice || item.Text == "Pause" {
		kind := "checkmark"
		if item.Choice {
			kind = "radio"
		}
		state := int32(0)
		if item.Checked {
			state = 1
		}
		shows["toggle-type"], shows["toggle-state"] = dbus.MakeVariant(kind), dbus.MakeVariant(state)
	}
	if item.Grey {
		shows["enabled"] = dbus.MakeVariant(false)
	}
	return shows
}

// layout is the menu's lines; t.mu is held.
func (t *tray) layout() menuNode {
	root := menuNode{Shows: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, Children: []dbus.Variant{}}
	for i, item := range t.items {
		root.Children = append(root.Children, dbus.MakeVariant(menuNode{int32(i + 1), itemProps(item), []dbus.Variant{}}))
	}
	return root
}

// refresh asks nclipd for the menu as it is now.
func (t *tray) refresh() {
	items := t.menu()
	t.mu.Lock()
	t.items = items
	t.revision++
	revision := t.revision
	t.mu.Unlock()
	t.s.conn.Emit(menuPath, menuFace+".LayoutUpdated", revision, int32(0))
}

// event is a line of the menu that was chosen.
func (t *tray) event(id int32, what string) {
	if what != "clicked" {
		return
	}
	t.mu.Lock()
	var do func()
	if id >= 1 && int(id) <= len(t.items) {
		do = t.items[id-1].Do
	}
	t.mu.Unlock()
	if do != nil {
		go do()
	}
}
