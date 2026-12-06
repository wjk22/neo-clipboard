package platform

import (
	"errors"
	"image"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")

	pRegisterHotKey               = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey             = user32.NewProc("UnregisterHotKey")
	pMapVirtualKeyW               = user32.NewProc("MapVirtualKeyW")
	pRegisterWindowMessageW       = user32.NewProc("RegisterWindowMessageW")
	pPostMessageW                 = user32.NewProc("PostMessageW")
	pSetWinEventHook              = user32.NewProc("SetWinEventHook")
	pUnhookWinEvent               = user32.NewProc("UnhookWinEvent")
	pGetClassNameW                = user32.NewProc("GetClassNameW")
	pIsWindow                     = user32.NewProc("IsWindow")
	pSetForegroundWindow          = user32.NewProc("SetForegroundWindow")
	pShowWindow                   = user32.NewProc("ShowWindow")
	pSetWindowPos                 = user32.NewProc("SetWindowPos")
	pGetWindowLongPtrW            = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLongPtrW            = user32.NewProc("SetWindowLongPtrW")
	pMonitorFromWindow            = user32.NewProc("MonitorFromWindow")
	pMonitorFromRect              = user32.NewProc("MonitorFromRect")
	pGetMonitorInfoW              = user32.NewProc("GetMonitorInfoW")
	pSetThreadDpiAwarenessContext = user32.NewProc("SetThreadDpiAwarenessContext")
	pGetSystemMetricsForDpi       = user32.NewProc("GetSystemMetricsForDpi")
	pGetDpiForSystem              = user32.NewProc("GetDpiForSystem")
	pCreateIcon                   = user32.NewProc("CreateIcon")
	pDestroyIcon                  = user32.NewProc("DestroyIcon")
	pCreatePopupMenu              = user32.NewProc("CreatePopupMenu")
	pAppendMenuW                  = user32.NewProc("AppendMenuW")
	pCheckMenuRadioItem           = user32.NewProc("CheckMenuRadioItem")
	pTrackPopupMenu               = user32.NewProc("TrackPopupMenu")
	pDestroyMenu                  = user32.NewProc("DestroyMenu")
	pGetCursorPos                 = user32.NewProc("GetCursorPos")
	pSendInput                    = user32.NewProc("SendInput")
	pGetWindowRect                = user32.NewProc("GetWindowRect")
	pEnumDisplayMonitors          = user32.NewProc("EnumDisplayMonitors")
	pGetClipboardSequenceNumber   = user32.NewProc("GetClipboardSequenceNumber")
	pGetAsyncKeyState             = user32.NewProc("GetAsyncKeyState")
	pCallWindowProcW              = user32.NewProc("CallWindowProcW")
	pShellNotifyIconW             = shell32.NewProc("Shell_NotifyIconW")
	pDwmSetWindowAttribute        = dwmapi.NewProc("DwmSetWindowAttribute")
	pGetDpiForMonitor             = shcore.NewProc("GetDpiForMonitor")
)

const (
	wmNull        = 0x0000
	wmContextMenu = 0x007B
	wmHotkey      = 0x0312
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmApp         = 0x8000

	wmTray    = wmApp + 1 // the tray icon was clicked
	wmRefresh = wmApp + 2 // the tray icon is to show something else
	wmQuit    = wmApp + 3 // Quit was called
	wmRehot   = wmApp + 4 // another hotkey is to open the popup

	timerSettle = 1 // the clipboard has been quiet for a moment
	timerTray   = 2 // try again to put the icon into the tray
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// notifyIconData is NOTIFYICONDATAW.
type notifyIconData struct {
	size            uint32
	hwnd            uintptr
	id              uint32
	flags           uint32
	callbackMessage uint32
	icon            uintptr
	tip             [128]uint16
	state           uint32
	stateMask       uint32
	info            [256]uint16
	version         uint32
	infoTitle       [64]uint16
	infoFlags       uint32
	guid            windows.GUID
	balloonIcon     uintptr
}

// Desk is nclipd's place on the desktop: it hears every copy and the
// hotkey, and it has the icon in the tray. Set the fields, then call Run;
// everything Desk calls, it calls on the one thread Run runs on.
type Desk struct {
	Hotkey  Hotkey        // opens the popup; none if Key is empty
	MaxText int           // a copied text of more bytes than this is not taken; 0 for any
	Copied  func(Copy)    // something was copied
	Open    func()        // the hotkey was pressed or the icon clicked
	Menu    func() []Item // the icon was right-clicked: what its menu offers
	Trouble func(string)  // something that is worth a line in the log

	hwnd  atomic.Uintptr
	front atomic.Uintptr // the last window in front that is neither nclip's nor the taskbar's

	mu      sync.Mutex
	tip     string
	paused  bool
	title   string // of a message the icon is to show once it is in the tray
	message string
	inTray  bool
	icons   [2]uintptr // recording, paused
	created uint32     // the message that says the taskbar is new
	next    Hotkey     // the hotkey SetHotkey asked for
	changed func(error)
}

// SetHotkey makes another hotkey open the popup. It may be called from
// anywhere; the hotkey is changed on Run's thread a moment later, and then
// changed is called with how that went. If the new hotkey is not free, the
// one before stays.
func (d *Desk) SetHotkey(h Hotkey, changed func(error)) {
	d.mu.Lock()
	d.next, d.changed = h, changed
	d.mu.Unlock()
	if hwnd := d.hwnd.Load(); hwnd != 0 {
		pPostMessageW.Call(hwnd, wmRehot, 0, 0)
	}
}

// rehot is SetHotkey on Run's thread.
func (d *Desk) rehot(hwnd uintptr) {
	d.mu.Lock()
	next, changed := d.next, d.changed
	d.changed = nil
	d.mu.Unlock()
	if changed == nil {
		return
	}
	before := d.Hotkey
	pUnregisterHotKey.Call(hwnd, 1)
	d.Hotkey = next
	err := d.register(hwnd)
	if err != nil {
		if d.Hotkey = before; before.Key != "" {
			d.register(hwnd)
		}
	}
	changed(err)
}

// SetTray sets what the tray icon says when pointed at, and whether it
// shows that recording is paused. It may be called from anywhere.
func (d *Desk) SetTray(tip string, paused bool) {
	d.mu.Lock()
	d.tip, d.paused = tip, paused
	d.mu.Unlock()
	if hwnd := d.hwnd.Load(); hwnd != 0 {
		pPostMessageW.Call(hwnd, wmRefresh, 0, 0)
	}
}

// Quit ends Run. It may be called from anywhere.
func (d *Desk) Quit() {
	if hwnd := d.hwnd.Load(); hwnd != 0 {
		pPostMessageW.Call(hwnd, wmQuit, 0, 0)
	}
}

// Target is the window a paste is meant for: the one in front, or, when
// that is the taskbar or nclip itself, the one that was in front before.
func (d *Desk) Target() uintptr {
	if front, _, _ := pGetForegroundWindow.Call(); pasteTarget(front) {
		return front
	}
	front := d.front.Load()
	if ok, _, _ := pIsWindow.Call(front); ok == 0 {
		return 0
	}
	return front
}

// pasteTarget reports whether a window is one to paste into: not one of
// nclip's own, and not the taskbar and what belongs to it.
func pasteTarget(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var pid uint32
	pGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == uint32(os.Getpid()) {
		return false
	}
	buf := make([]uint16, 128)
	pGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	switch windows.UTF16ToString(buf) {
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "NotifyIconOverflowWindow",
		"TopLevelWindowForOverflowXamlIsland", "XamlExplorerHostIslandWindow":
		return false
	}
	return true
}

// Run hears copies, the hotkey and the tray icon until Quit is called. It
// does not return before.
//
// Programs often set the clipboard in several steps, which Windows reports
// one by one; Run waits until they have been quiet for a moment and then
// reads once.
func (d *Desk) Run() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Sizes and places in real pixels on every screen.
	pSetThreadDpiAwarenessContext.Call(^uintptr(3)) // per monitor, version 2

	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	created, _, _ := pRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(name)))
	d.created = uint32(created)

	proc := func(hwnd, message, wParam, lParam uintptr) uintptr {
		switch uint32(message) {
		case wmClipboardUpdate:
			pSetTimer.Call(hwnd, timerSettle, 120, 0)
			return 0
		case wmTimer:
			pKillTimer.Call(hwnd, wParam)
			switch wParam {
			case timerSettle:
				if c, ok := read(hwnd, d.MaxText); ok && d.Copied != nil {
					d.Copied(c)
				}
			case timerTray:
				d.tray(hwnd)
			}
			return 0
		case wmHotkey:
			if d.Open != nil {
				d.Open()
			}
			return 0
		case wmTray:
			switch uint32(lParam) & 0xFFFF {
			case wmLButtonUp:
				if d.Open != nil {
					d.Open()
				}
			case wmRButtonUp, wmContextMenu:
				d.menu(hwnd)
			}
			return 0
		case wmRefresh:
			d.tray(hwnd)
			return 0
		case wmRehot:
			d.rehot(hwnd)
			return 0
		case wmQuit:
			pDestroyWindow.Call(hwnd)
			return 0
		case wmDestroy:
			d.mu.Lock()
			if d.inTray {
				n := notifyIconData{hwnd: hwnd, id: 1}
				n.size = uint32(unsafe.Sizeof(n))
				pShellNotifyIconW.Call(2 /* NIM_DELETE */, uintptr(unsafe.Pointer(&n)))
				d.inTray = false
			}
			d.mu.Unlock()
			pPostQuitMessage.Call(0)
			return 0
		case d.created:
			// Explorer started anew and has forgotten the icon.
			d.mu.Lock()
			d.inTray = false
			d.mu.Unlock()
			d.tray(hwnd)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, message, wParam, lParam)
		return r
	}
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return err
	}
	class, _ := windows.UTF16PtrFromString("nclipd")
	wc := wndClassEx{wndProc: windows.NewCallback(proc), instance: instance, className: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	if atom, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return err
	}
	// A window that is never shown. It takes the messages, and the tray
	// icon's menu needs a window that can be in front for it to close when
	// one clicks elsewhere.
	hwnd, _, err := pCreateWindowExW.Call(0x00000080 /* WS_EX_TOOLWINDOW */, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(class)),
		0x80000000 /* WS_POPUP */, 0, 0, 0, 0, 0, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return err
	}
	d.hwnd.Store(hwnd)
	defer d.hwnd.Store(0)
	if ok, _, err := pAddClipboardFormatListener.Call(hwnd); ok == 0 {
		pDestroyWindow.Call(hwnd)
		return err
	}
	if d.Hotkey.Key != "" {
		if err := d.register(hwnd); err != nil {
			d.Hotkey = Hotkey{} // none is this program's
			if d.Trouble != nil {
				d.Trouble(err.Error())
			}
		}
	}
	defer pUnregisterHotKey.Call(hwnd, 1)
	// Remember which window is in front, to know where to paste when the
	// popup is opened from the tray: by then the taskbar is in front.
	if front, _, _ := pGetForegroundWindow.Call(); pasteTarget(front) {
		d.front.Store(front)
	}
	hook, _, _ := pSetWinEventHook.Call(3, 3 /* EVENT_SYSTEM_FOREGROUND */, 0,
		windows.NewCallback(func(hook, event, hwnd, object, child, thread, at uintptr) uintptr {
			if pasteTarget(hwnd) {
				d.front.Store(hwnd)
			}
			return 0
		}), 0, 0, 0 /* WINEVENT_OUTOFCONTEXT */)
	if hook != 0 {
		defer pUnhookWinEvent.Call(hook)
	}
	d.tray(hwnd)

	var m msg
	for {
		r, _, err := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		switch int32(r) {
		case 0:
			return nil
		case -1:
			return err
		}
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// register claims the hotkey.
func (d *Desk) register(hwnd uintptr) error {
	h := d.Hotkey
	var mods uintptr = 0x4000 // MOD_NOREPEAT: holding the keys down opens the popup once
	for _, m := range []struct {
		held bool
		bit  uintptr
	}{{h.Alt, 1}, {h.Ctrl, 2}, {h.Shift, 4}, {h.Win, 8}} {
		if m.held {
			mods |= m.bit
		}
	}
	var vk uintptr
	switch {
	case h.Key == "`":
		// The key left of the 1, by its place on the keyboard.
		vk, _, _ = pMapVirtualKeyW.Call(0x29, 1 /* MAPVK_VSC_TO_VK */)
	case h.Key == "SPACE":
		vk = 0x20
	case len(h.Key) == 1:
		vk = uintptr(h.Key[0])
	default:
		vk = 0x70 + uintptr(functionKey(h.Key[1:])) - 1
	}
	if ok, _, err := pRegisterHotKey.Call(hwnd, 1, mods, vk); ok == 0 {
		return errors.New("the hotkey is not free, another program has it (" + err.Error() + "); the icon in the tray opens the popup, and Settings there sets another")
	}
	return nil
}

// Notify has Windows show a message of nclip's at the tray icon, once. It
// may be called from anywhere, and before the icon is there: the message
// waits for it.
func (d *Desk) Notify(title, message string) {
	d.mu.Lock()
	d.title, d.message = title, message
	d.mu.Unlock()
	if hwnd := d.hwnd.Load(); hwnd != 0 {
		pPostMessageW.Call(hwnd, wmRefresh, 0, 0)
	}
}

// tray puts the icon into the tray, or brings it up to date.
func (d *Desk) tray(hwnd uintptr) {
	d.mu.Lock()
	defer d.mu.Unlock()
	which := 0
	if d.paused {
		which = 1
	}
	if d.icons[which] == 0 {
		dpi, _, _ := pGetDpiForSystem.Call()
		size, _, _ := pGetSystemMetricsForDpi.Call(49 /* SM_CXSMICON */, dpi)
		if size < 16 || size > 256 {
			size = 16
		}
		d.icons[which] = icon(trayIcon(int(size), d.paused).Pix, int(size))
	}
	n := notifyIconData{hwnd: hwnd, id: 1, flags: 1 | 2 | 4 /* NIF_MESSAGE, NIF_ICON, NIF_TIP */, callbackMessage: wmTray, icon: d.icons[which]}
	n.size = uint32(unsafe.Sizeof(n))
	tip, _ := windows.UTF16FromString(d.tip)
	if len(tip) > len(n.tip) {
		tip = append(tip[:len(n.tip)-1], 0)
	}
	copy(n.tip[:], tip)
	if d.message != "" {
		n.flags |= 0x10 // NIF_INFO
		n.infoFlags = 1 // NIIF_INFO
		copy(n.infoTitle[:len(n.infoTitle)-1], utf16.Encode([]rune(d.title)))
		copy(n.info[:len(n.info)-1], utf16.Encode([]rune(d.message)))
	}
	action := uintptr(1) // NIM_MODIFY
	if !d.inTray {
		action = 0 // NIM_ADD
	}
	if ok, _, _ := pShellNotifyIconW.Call(action, uintptr(unsafe.Pointer(&n))); ok != 0 {
		d.inTray = true
		d.title, d.message = "", ""
		return
	}
	// Right after login the taskbar may not be there yet.
	d.inTray = false
	pSetTimer.Call(hwnd, timerTray, 3000, 0)
}

// icon makes an icon of pixels in red, green, blue and transparency.
func icon(rgba []byte, size int) uintptr {
	bgra := make([]byte, len(rgba))
	for i := 0; i+3 < len(rgba); i += 4 {
		bgra[i], bgra[i+1], bgra[i+2], bgra[i+3] = rgba[i+2], rgba[i+1], rgba[i], rgba[i+3]
	}
	mask := make([]byte, ((size+15)/16*2)*size) // all zero: the transparency says what shows
	h, _, _ := pCreateIcon.Call(0, uintptr(size), uintptr(size), 1, 32, uintptr(unsafe.Pointer(&mask[0])), uintptr(unsafe.Pointer(&bgra[0])))
	return h
}

// menu shows the tray icon's menu at the mouse and does what is chosen.
func (d *Desk) menu(hwnd uintptr) {
	if d.Menu == nil {
		return
	}
	items := d.Menu()
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	for i, item := range items {
		if item.Line {
			pAppendMenuW.Call(menu, 0x800 /* MF_SEPARATOR */, 0, 0)
			continue
		}
		flags := uintptr(0) // MF_STRING
		if item.Checked {
			flags |= 0x8 // MF_CHECKED
		}
		if item.Grey {
			flags |= 0x1 // MF_GRAYED
		}
		text, _ := windows.UTF16PtrFromString(item.Text)
		pAppendMenuW.Call(menu, flags, uintptr(i+1), uintptr(unsafe.Pointer(text)))
		if item.Choice && item.Checked {
			pCheckMenuRadioItem.Call(menu, uintptr(i+1), uintptr(i+1), uintptr(i+1), 0 /* MF_BYCOMMAND */)
		}
	}
	var at struct{ x, y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	// Without being in front the menu would stay open when one clicks elsewhere.
	pSetForegroundWindow.Call(hwnd)
	chosen, _, _ := pTrackPopupMenu.Call(menu, 0x0100|0x0080|0x0002|0x0020, /* TPM_RETURNCMD, TPM_NONOTIFY, TPM_RIGHTBUTTON, TPM_BOTTOMALIGN */
		uintptr(at.x), uintptr(at.y), 0, hwnd, 0)
	pPostMessageW.Call(hwnd, wmNull, 0, 0)
	if chosen > 0 && int(chosen) <= len(items) && items[chosen-1].Do != nil {
		items[chosen-1].Do()
	}
}

// DarkMode reports whether Windows is set to dark for programs.
func DarkMode() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && light == 0
}

// The popup's size in the units of a screen at 100%: wide enough for the two
// columns, and as high as twenty plain lines or twelve of two. A unit is as
// many pixels as the screen's scaling says, up to MostDPI.
const (
	popupWidth  = 960
	popupHeight = 678
)

// PreparePopup makes a new window the popup: no button in the taskbar, and
// hidden until it is asked for.
func PreparePopup(hwnd uintptr) {
	pShowWindow.Call(hwnd, 0 /* SW_HIDE */)
	const exStyle = ^uintptr(19) // GWL_EXSTYLE, -20
	ex, _, _ := pGetWindowLongPtrW.Call(hwnd, exStyle)
	pSetWindowLongPtrW.Call(hwnd, exStyle, ex&^0x00040000|0x00000080 /* not WS_EX_APPWINDOW, WS_EX_TOOLWINDOW */)
	// No maximize box, which is not seen anyway: with one, a double click on
	// the row the preview is moved by, or moving it to the screen's upper
	// edge, makes Windows fill the screen with it.
	const style = ^uintptr(15) // GWL_STYLE, -16
	st, _, _ := pGetWindowLongPtrW.Call(hwnd, style)
	pSetWindowLongPtrW.Call(hwnd, style, st&^0x00030000 /* not WS_MAXIMIZEBOX, not WS_MINIMIZEBOX */)
	round := uint32(2) // DWMWCP_ROUND
	pDwmSetWindowAttribute.Call(hwnd, 33 /* DWMWA_WINDOW_CORNER_PREFERENCE */, uintptr(unsafe.Pointer(&round)), 4)
}

// OnInsert has do called when the Insert key is pressed in a window, alone,
// without Shift, Ctrl or Alt. Gio hands its windows' keys on, but not this
// one. It is called on the window's thread, as do is, which therefore must
// not wait for anything.
func OnInsert(hwnd uintptr, do func()) {
	const wndProc = ^uintptr(3) // GWLP_WNDPROC, -4
	var before uintptr
	proc := windows.NewCallback(func(hwnd, message, wParam, lParam uintptr) uintptr {
		if message == 0x0100 /* WM_KEYDOWN */ && wParam == 0x2D /* VK_INSERT */ {
			held := false
			for _, vk := range []uintptr{0x10, 0x11, 0x12} { // Shift, Ctrl, Alt
				state, _, _ := pGetAsyncKeyState.Call(vk)
				held = held || state&0x8000 != 0
			}
			if !held {
				do()
				return 0
			}
		}
		r, _, _ := pCallWindowProcW.Call(before, hwnd, message, wParam, lParam)
		return r
	})
	before, _, _ = pGetWindowLongPtrW.Call(hwnd, wndProc)
	pSetWindowLongPtrW.Call(hwnd, wndProc, proc)
}

// pixels runs f on a thread that counts in real pixels on every screen,
// whatever thread asks.
func pixels(f func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	before, _, _ := pSetThreadDpiAwarenessContext.Call(^uintptr(3)) // per monitor, version 2
	if before != 0 {
		defer pSetThreadDpiAwarenessContext.Call(before)
	}
	f()
}

// Screen is a monitor.
type Screen struct {
	Name string          // Windows' name for it, as in \\.\DISPLAY1
	Work image.Rectangle // the part programs may use, without the taskbar, in real pixels
	DPI  int             // what nclip's windows go by there: 96 at 100 %, and MostDPI at most
}

type rect struct{ left, top, right, bottom int32 }

func (r rect) image() image.Rectangle {
	return image.Rect(int(r.left), int(r.top), int(r.right), int(r.bottom))
}

// screen reads a monitor by its handle.
func screen(monitor uintptr) (Screen, bool) {
	var info struct {
		size          uint32
		monitor, work rect
		flags         uint32
		device        [32]uint16
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := pGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return Screen{}, false
	}
	var dpi, dpiY uint32 = 96, 96
	pGetDpiForMonitor.Call(monitor, 0 /* MDT_EFFECTIVE_DPI */, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&dpiY)))
	return Screen{Name: windows.UTF16ToString(info.device[:]), Work: info.work.image(), DPI: scaling(int(dpi))}, true
}

// Screens are the monitors that are there now.
func Screens() (all []Screen) {
	pixels(func() {
		each := windows.NewCallback(func(monitor, dc, r, data uintptr) uintptr {
			if s, ok := screen(monitor); ok {
				all = append(all, s)
			}
			return 1
		})
		pEnumDisplayMonitors.Call(0, 0, each, 0)
	})
	return all
}

// ScreenOf is the monitor a window is on, or most of it; for no window, the
// one of the window in front.
func ScreenOf(hwnd uintptr) (s Screen) {
	pixels(func() {
		if hwnd == 0 {
			hwnd, _, _ = pGetForegroundWindow.Call()
		}
		monitor, _, _ := pMonitorFromWindow.Call(hwnd, 2 /* MONITOR_DEFAULTTONEAREST */)
		s, _ = screen(monitor)
	})
	return s
}

// WindowRect is where a window is, in real pixels.
func WindowRect(hwnd uintptr) (r image.Rectangle) {
	pixels(func() {
		var at rect
		if ok, _, _ := pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&at))); ok != 0 {
			r = at.image()
		}
	})
	return r
}

// MoveWindow puts the popup's window somewhere, in real pixels, above the
// other windows and without giving it the keyboard. It waits for the window
// to have moved: don't call it from the goroutine that draws the window.
func MoveWindow(hwnd uintptr, r image.Rectangle) { put(hwnd, r, 0) }

// put gives a window its place, above the other windows and without giving
// it the keyboard. A window that comes onto a screen with another scaling
// is given another size right then: Windows proposes one, for a window that
// counts in the units of its screen, and Gio takes it. Then the place is
// given a second time, and stays.
func put(hwnd uintptr, r image.Rectangle, flags uintptr) {
	pixels(func() {
		for range 2 {
			pSetWindowPos.Call(hwnd, ^uintptr(0) /* HWND_TOPMOST */, uintptr(r.Min.X), uintptr(r.Min.Y), uintptr(r.Dx()), uintptr(r.Dy()), 0x0010 /* SWP_NOACTIVATE */ |flags)
			var at rect
			if ok, _, _ := pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&at))); ok == 0 || at.image() == r {
				return
			}
		}
	})
}

// Pointer is where the mouse pointer is, in real pixels, and the monitor it
// is on.
func Pointer() (at image.Point, on Screen) {
	pixels(func() {
		var p struct{ x, y int32 }
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
		at = image.Pt(int(p.x), int(p.y))
		spot := rect{p.x, p.y, p.x + 1, p.y + 1}
		monitor, _, _ := pMonitorFromRect.Call(uintptr(unsafe.Pointer(&spot)), 2 /* MONITOR_DEFAULTTONEAREST */)
		on, _ = screen(monitor)
	})
	return at, on
}

// PopupRect is where the popup goes that is called at a point of a screen:
// in its ordinary size, with its upper left corner there, moved inward
// where it would stick out of that screen.
func PopupRect(on Screen, at image.Point) image.Rectangle {
	size := image.Pt(min(popupWidth*on.DPI/96, on.Work.Dx()*92/100), min(popupHeight*on.DPI/96, on.Work.Dy()*86/100))
	return inward(at, size, on.Work)
}

// PlacePopup puts the popup where PopupRect says, and gives its frame
// Windows' dark or light look. It does not show it.
func PlacePopup(hwnd uintptr, on Screen, at image.Point, dark bool) {
	flag := uint32(0)
	if dark {
		flag = 1
	}
	pDwmSetWindowAttribute.Call(hwnd, 20 /* DWMWA_USE_IMMERSIVE_DARK_MODE */, uintptr(unsafe.Pointer(&flag)), 4)
	MoveWindow(hwnd, PopupRect(on, at))
}

// ShowPopup shows the popup and gives it the keyboard.
func ShowPopup(hwnd uintptr) {
	pShowWindow.Call(hwnd, 5 /* SW_SHOW */)
	pSetForegroundWindow.Call(hwnd)
}

// InFront reports whether a window is the one in front, which has the
// keyboard.
func InFront(hwnd uintptr) bool {
	front, _, _ := pGetForegroundWindow.Call()
	return hwnd != 0 && front == hwnd
}

// HidePopup hides the popup.
func HidePopup(hwnd uintptr) { pShowWindow.Call(hwnd, 0 /* SW_HIDE */) }

// OursInFront reports whether the window in front, which has the keyboard,
// is one of this program's: the popup's or the preview's.
//
// While the keyboard goes from one window to another, Windows has none in
// front for a moment; that moment is waited out.
func OursInFront() bool {
	var front uintptr
	for range 40 {
		if front, _, _ = pGetForegroundWindow.Call(); front != 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var process uint32
	pGetWindowThreadProcessId.Call(front, uintptr(unsafe.Pointer(&process)))
	return front != 0 && process == windows.GetCurrentProcessId()
}

// ShowBeside puts the preview's window somewhere, in real pixels, above the
// other windows, with Windows' dark or light look, and shows it. It does
// not give it the keyboard, which stays the popup's. It waits for the window
// to have moved: don't call it from the goroutine that draws the window.
func ShowBeside(hwnd uintptr, r image.Rectangle, dark bool) {
	flag := uint32(0)
	if dark {
		flag = 1
	}
	pDwmSetWindowAttribute.Call(hwnd, 20 /* DWMWA_USE_IMMERSIVE_DARK_MODE */, uintptr(unsafe.Pointer(&flag)), 4)
	put(hwnd, r, 0x0040 /* SWP_SHOWWINDOW */)
}

// Above puts a window above the others again, without giving it the
// keyboard: the preview's, after the popup it may lie over was given the
// keyboard and came above it with that.
func Above(hwnd uintptr) {
	pSetWindowPos.Call(hwnd, ^uintptr(0) /* HWND_TOPMOST */, 0, 0, 0, 0, 0x0001|0x0002|0x0010 /* SWP_NOSIZE, SWP_NOMOVE, SWP_NOACTIVATE */)
}

// ScreenAt is the monitor a place on the desktop is on, or most of it.
func ScreenAt(r image.Rectangle) (s Screen) {
	pixels(func() {
		at := rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)}
		monitor, _, _ := pMonitorFromRect.Call(uintptr(unsafe.Pointer(&at)), 2 /* MONITOR_DEFAULTTONEAREST */)
		s, _ = screen(monitor)
	})
	return s
}

// MouseHeld reports whether a button of the mouse is down: something is
// being clicked, or a window moved or resized.
func MouseHeld() bool {
	for _, button := range []uintptr{0x01 /* VK_LBUTTON */, 0x02 /* VK_RBUTTON */} {
		if state, _, _ := pGetAsyncKeyState.Call(button); state&0x8000 != 0 {
			return true
		}
	}
	return false
}

// Activate brings a window to the front and gives it the keyboard, and
// reports whether it got there.
func Activate(hwnd uintptr) bool {
	if ok, _, _ := pIsWindow.Call(hwnd); hwnd == 0 || ok == 0 {
		return false
	}
	pSetForegroundWindow.Call(hwnd)
	for range 100 {
		if front, _, _ := pGetForegroundWindow.Call(); front == hwnd {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// keyInput is INPUT for a key.
type keyInput struct {
	kind  uint32
	_     uint32
	vk    uint16
	scan  uint16
	flags uint32
	time  uint32
	extra uintptr
	_     [8]byte
}

// ClipboardSequence is Windows' count of the clipboard's changes.
func ClipboardSequence() uint32 {
	n, _, _ := pGetClipboardSequenceNumber.Call()
	return uint32(n)
}

// PasteInto types Ctrl+V into a window, if that window is in front and the
// clipboard still holds the write with the given mark, unchanged since the
// given sequence number was read; see typing.paste. It reports a key that
// was still held down and was let go to type it.
func PasteInto(target uintptr, sequence uint32, mark Mark) (held string, err error) {
	return desktop.paste(target, sequence, mark)
}

// modifier is a key held for another, as Windows tells it apart by side.
type modifier struct {
	vk       uint16
	name     string
	extended bool // sent with KEYEVENTF_EXTENDEDKEY
}

// modifiers are the keys that would make another shortcut of Ctrl+V. Ctrl
// is among them only for being down: send types Ctrl itself, and lets go
// of it at the end.
var modifiers = []modifier{
	{0xA0, "Shift", false}, {0xA1, "Shift", false},
	{0xA2, "Ctrl", false}, {0xA3, "Ctrl", true},
	{0xA4, "Alt", false}, {0xA5, "Alt", true},
	{0x5B, "the Windows key", true}, {0x5C, "the Windows key", true},
}

func down(vk uint16) bool {
	state, _, _ := pGetAsyncKeyState.Call(uintptr(vk))
	return state&0x8000 != 0
}

// desktop is Windows as pasting sees it.
var desktop = typing{
	held: func() string {
		for _, m := range modifiers {
			if down(m.vk) {
				return m.name
			}
		}
		return ""
	},
	front: func() uintptr {
		front, _, _ := pGetForegroundWindow.Call()
		return front
	},
	sequence: ClipboardSequence,
	mine:     mine,
	// send presses Ctrl first and only then lets go of Shift, Alt or a
	// Windows key that is still down: let go alone, Alt would hand the
	// window's menu bar the keyboard and the Windows key would open Start.
	// A key let go here is up for Windows from then on, also while the
	// person still holds it.
	send: func() error {
		const control, keyUp, extendedKey = 0x11, 2, 1
		keys := []keyInput{{kind: 1, vk: control}}
		for _, m := range modifiers {
			if m.name == "Ctrl" || !down(m.vk) {
				continue
			}
			k := keyInput{kind: 1, vk: m.vk, flags: keyUp}
			if m.extended {
				k.flags |= extendedKey
			}
			keys = append(keys, k)
		}
		keys = append(keys, keyInput{kind: 1, vk: 'V'}, keyInput{kind: 1, vk: 'V', flags: keyUp}, keyInput{kind: 1, vk: control, flags: keyUp})
		if n, _, err := pSendInput.Call(uintptr(len(keys)), uintptr(unsafe.Pointer(&keys[0])), unsafe.Sizeof(keys[0])); int(n) != len(keys) {
			return errors.New("Windows did not let nclip paste (" + err.Error() + "); the entry is on the clipboard")
		}
		return nil
	},
	wait: time.Sleep,
}
