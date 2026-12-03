package platform

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// What nclipd asks of the desktop over D-Bus: the portals for the hotkey
// and for typing Ctrl+V, the notifications, and whether the desktop is
// dark. The tray icon and what KWin tells are in files of their own.

// AppID is nclip's name on the desktop: that of its desktop file, which
// ./install puts there, of its windows, and of its shortcut in KDE's
// settings.
const AppID = "net.sn-s.nclip"

const (
	portalName = "org.freedesktop.portal.Desktop"
	portalPath = "/org/freedesktop/portal/desktop"
	shortcuts  = "org.freedesktop.portal.GlobalShortcuts"
	remote     = "org.freedesktop.portal.RemoteDesktop"
)

// ErrRefused: the person said no when the desktop asked whether nclip may
// type.
var ErrRefused = errors.New("the desktop was told not to let nclip type")

// session is nclipd's connection to the session bus.
type session struct {
	conn   *dbus.Conn
	portal dbus.BusObject

	mu     sync.Mutex
	asked  int                                 // counts the requests to the portal
	waits  map[dbus.ObjectPath]chan []any      // the requests that wait for their answer
	hears  map[string][]func(sig *dbus.Signal) // what is done with a signal, by its name
	closed map[dbus.ObjectPath]func()          // what is done when a portal session ends
}

// openSession connects to the session bus, under nclip's name where the
// portal takes one: KDE keeps the hotkey and the leave to type by it.
func openSession() (*session, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	s := &session{conn: conn, portal: conn.Object(portalName, portalPath),
		waits: map[dbus.ObjectPath]chan []any{}, hears: map[string][]func(*dbus.Signal){}, closed: map[dbus.ObjectPath]func(){}}
	// Without the desktop file, or with an older portal, this is refused,
	// and the portal goes by what it finds out about the program itself.
	s.portal.Call("org.freedesktop.host.portal.Registry.Register", 0, AppID, map[string]dbus.Variant{})
	signals := make(chan *dbus.Signal, 64)
	conn.Signal(signals)
	go func() {
		for sig := range signals {
			s.mu.Lock()
			var wait chan []any
			if sig.Name == "org.freedesktop.portal.Request.Response" {
				wait = s.waits[sig.Path]
			}
			var ended func()
			if sig.Name == "org.freedesktop.portal.Session.Closed" {
				ended = s.closed[sig.Path]
				delete(s.closed, sig.Path)
			}
			hears := s.hears[sig.Name]
			s.mu.Unlock()
			if wait != nil {
				select {
				case wait <- sig.Body:
				default:
				}
			}
			if ended != nil {
				ended()
			}
			for _, hear := range hears {
				hear(sig)
			}
		}
	}()
	return s, nil
}

// hear has something done with every signal of a name.
func (s *session) hear(iface, member string, do func(*dbus.Signal)) error {
	s.mu.Lock()
	s.hears[iface+"."+member] = append(s.hears[iface+"."+member], do)
	s.mu.Unlock()
	return s.conn.AddMatchSignal(dbus.WithMatchInterface(iface), dbus.WithMatchMember(member))
}

// ask makes one request to a portal and waits for its answer, which can be
// a person's: the portal answers with a handle at once, and with a signal
// on that handle when it is done. args gets the token the handle is to be
// made of. A person's no is ErrRefused.
func (s *session) ask(iface, method string, patience time.Duration, args func(token dbus.Variant) []any) (map[string]dbus.Variant, error) {
	s.mu.Lock()
	s.asked++
	token := "nclip" + strconv.Itoa(s.asked)
	sender := strings.ReplaceAll(strings.TrimPrefix(s.conn.Names()[0], ":"), ".", "_")
	path := dbus.ObjectPath(portalPath + "/request/" + sender + "/" + token)
	wait := make(chan []any, 1)
	s.waits[path] = wait
	s.mu.Unlock()
	match := []dbus.MatchOption{dbus.WithMatchObjectPath(path), dbus.WithMatchInterface("org.freedesktop.portal.Request"), dbus.WithMatchMember("Response")}
	s.conn.AddMatchSignal(match...)
	defer func() {
		s.conn.RemoveMatchSignal(match...)
		s.mu.Lock()
		delete(s.waits, path)
		s.mu.Unlock()
	}()
	if err := s.portal.Call(iface+"."+method, 0, args(dbus.MakeVariant(token))...).Err; err != nil {
		return nil, err
	}
	select {
	case body := <-wait:
		if len(body) < 2 {
			return nil, errors.New("the portal's answer is none")
		}
		results, _ := body[1].(map[string]dbus.Variant)
		switch code, _ := body[0].(uint32); code {
		case 0:
			return results, nil
		case 1:
			return nil, ErrRefused
		}
		return nil, fmt.Errorf("the portal could not do %s", method)
	case <-time.After(patience):
		return nil, fmt.Errorf("the portal did not answer %s", method)
	}
}

// begin opens a session of a portal.
func (s *session) begin(iface string) (dbus.ObjectPath, error) {
	got, err := s.ask(iface, "CreateSession", 10*time.Second, func(token dbus.Variant) []any {
		return []any{map[string]dbus.Variant{"handle_token": token, "session_handle_token": token}}
	})
	if err != nil {
		return "", err
	}
	handle, _ := got["session_handle"].Value().(string)
	if handle == "" {
		return "", errors.New("the portal opened no session")
	}
	return dbus.ObjectPath(handle), nil
}

// trigger is a hotkey as the portal reads it: "CTRL+grave".
func trigger(h Hotkey) string {
	s := ""
	for _, held := range []struct {
		is   bool
		name string
	}{{h.Ctrl, "CTRL"}, {h.Alt, "ALT"}, {h.Shift, "SHIFT"}, {h.Win, "LOGO"}} {
		if held.is {
			s += held.name + "+"
		}
	}
	switch {
	case h.Key == "`":
		return s + "grave"
	case h.Key == "SPACE":
		return s + "space"
	case len(h.Key) == 1:
		return s + strings.ToLower(h.Key)
	}
	return s + h.Key // F1 to F24
}

// bound is a portal's list of shortcuts: each with what it is called and,
// from the portal, the keys it has.
type bound []struct {
	ID   string
	Told map[string]dbus.Variant
}

// keys is how the portal words the keys the shortcut has, or "".
func (b bound) keys() string {
	for _, one := range b {
		if text, ok := one.Told["trigger_description"].Value().(string); ok && one.ID == "open" {
			return text
		}
	}
	return ""
}

// hotkey has the desktop call pressed for a hotkey, through the
// GlobalShortcuts portal: the shortcut is the desktop's from then on, shown
// and changed in its own settings, and the hotkey given here is only what
// nclip would like it to be the first time. KDE asks the person once
// whether nclip may have it. now is called with the keys it has, whenever
// they change.
func (s *session) hotkey(h Hotkey, pressed func(), now func(keys string)) (dbus.ObjectPath, error) {
	handle, err := s.begin(shortcuts)
	if err != nil {
		return "", err
	}
	want := bound{{"open", map[string]dbus.Variant{
		"description":       dbus.MakeVariant("Open nclip"),
		"preferred_trigger": dbus.MakeVariant(trigger(h)),
	}}}
	got, err := s.ask(shortcuts, "BindShortcuts", 10*time.Minute, func(token dbus.Variant) []any {
		return []any{handle, want, "", map[string]dbus.Variant{"handle_token": token}}
	})
	if err != nil {
		return "", err
	}
	told := func(v dbus.Variant) {
		var has bound
		if dbus.Store([]any{v.Value()}, &has) == nil {
			now(has.keys())
		}
	}
	told(got["shortcuts"])
	s.hear(shortcuts, "Activated", func(sig *dbus.Signal) {
		if len(sig.Body) >= 2 && sig.Body[0] == handle && sig.Body[1] == "open" {
			pressed()
		}
	})
	s.hear(shortcuts, "ShortcutsChanged", func(sig *dbus.Signal) {
		if len(sig.Body) >= 2 && sig.Body[0] == handle {
			told(dbus.MakeVariant(sig.Body[1]))
		}
	})
	return handle, nil
}

// typist opens a session of the RemoteDesktop portal for a keyboard: the
// leave to type into whatever window is in front. The first time, KDE asks
// the person; with the token of an earlier session it does not ask again.
// It returns the session and the token for the next one. ended is called
// when the desktop ends the session.
func (s *session) typist(restore string, ended func()) (dbus.ObjectPath, string, error) {
	handle, err := s.begin(remote)
	if err != nil {
		return "", "", err
	}
	_, err = s.ask(remote, "SelectDevices", 10*time.Second, func(token dbus.Variant) []any {
		options := map[string]dbus.Variant{
			"handle_token": token,
			"types":        dbus.MakeVariant(uint32(1)), // a keyboard
			"persist_mode": dbus.MakeVariant(uint32(2)), // until it is taken back
		}
		if restore != "" {
			options["restore_token"] = dbus.MakeVariant(restore)
		}
		return []any{handle, options}
	})
	var got map[string]dbus.Variant
	if err == nil {
		got, err = s.ask(remote, "Start", 10*time.Minute, func(token dbus.Variant) []any {
			return []any{handle, "", map[string]dbus.Variant{"handle_token": token}}
		})
	}
	if err != nil {
		s.conn.Object(portalName, handle).Call("org.freedesktop.portal.Session.Close", 0)
		return "", "", err
	}
	if devices, _ := got["devices"].Value().(uint32); devices&1 == 0 {
		s.conn.Object(portalName, handle).Call("org.freedesktop.portal.Session.Close", 0)
		return "", "", ErrRefused
	}
	s.mu.Lock()
	s.closed[handle] = ended
	s.mu.Unlock()
	s.conn.AddMatchSignal(dbus.WithMatchObjectPath(handle), dbus.WithMatchInterface("org.freedesktop.portal.Session"), dbus.WithMatchMember("Closed"))
	token, _ := got["restore_token"].Value().(string)
	return handle, token, nil
}

// ctrlV types Ctrl+V with the keyboard of a typist's session: by the
// letter, not by the key's place, so it is a V on every keyboard layout
// that has one.
func (s *session) ctrlV(handle dbus.ObjectPath) error {
	const control, v = 0xffe3, 0x76 // the keysyms Control_L and v
	for _, k := range []struct {
		sym  int32
		down uint32
	}{{control, 1}, {v, 1}, {v, 0}, {control, 0}} {
		if err := s.portal.Call(remote+".NotifyKeyboardKeysym", 0, handle, map[string]dbus.Variant{}, k.sym, k.down).Err; err != nil {
			return err
		}
		time.Sleep(8 * time.Millisecond)
	}
	return nil
}

// notify shows a notification; a quiet one comes and goes by itself and is
// not kept among the ones that were missed.
func (s *session) notify(title, message string, quiet bool) {
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant(AppID)}
	timeout := int32(-1)
	if quiet {
		hints["urgency"] = dbus.MakeVariant(byte(0))
		hints["transient"] = dbus.MakeVariant(true)
		timeout = 4000
	}
	s.conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").Call(
		"org.freedesktop.Notifications.Notify", 0, "nclip", uint32(0), AppID, title, message, []string{}, hints, timeout)
}

// dark reports whether the desktop is set to its dark look.
func (s *session) dark() bool {
	var v dbus.Variant
	if err := s.portal.Call("org.freedesktop.portal.Settings.ReadOne", 0, "org.freedesktop.appearance", "color-scheme").Store(&v); err != nil {
		return false
	}
	scheme, _ := v.Value().(uint32)
	return scheme == 1
}
