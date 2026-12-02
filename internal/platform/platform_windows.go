package platform

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")

	pOpenClipboard              = user32.NewProc("OpenClipboard")
	pCloseClipboard             = user32.NewProc("CloseClipboard")
	pEmptyClipboard             = user32.NewProc("EmptyClipboard")
	pGetClipboardData           = user32.NewProc("GetClipboardData")
	pSetClipboardData           = user32.NewProc("SetClipboardData")
	pIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	pRegisterClipboardFormatW   = user32.NewProc("RegisterClipboardFormatW")
	pGetClipboardOwner          = user32.NewProc("GetClipboardOwner")
	pAddClipboardFormatListener = user32.NewProc("AddClipboardFormatListener")
	pGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	pGetWindowTextW             = user32.NewProc("GetWindowTextW")
	pGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	pRegisterClassExW           = user32.NewProc("RegisterClassExW")
	pCreateWindowExW            = user32.NewProc("CreateWindowExW")
	pDefWindowProcW             = user32.NewProc("DefWindowProcW")
	pDestroyWindow              = user32.NewProc("DestroyWindow")
	pGetMessageW                = user32.NewProc("GetMessageW")
	pDispatchMessageW           = user32.NewProc("DispatchMessageW")
	pPostQuitMessage            = user32.NewProc("PostQuitMessage")
	pSetTimer                   = user32.NewProc("SetTimer")
	pKillTimer                  = user32.NewProc("KillTimer")

	pGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	pGlobalFree         = kernel32.NewProc("GlobalFree")
	pGlobalLock         = kernel32.NewProc("GlobalLock")
	pGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	pGlobalSize         = kernel32.NewProc("GlobalSize")
	pRtlMoveMemory      = kernel32.NewProc("RtlMoveMemory")
	pGetConsoleOutputCP = kernel32.NewProc("GetConsoleOutputCP")
	pGetACP             = kernel32.NewProc("GetACP")

	pDragQueryFileW = shell32.NewProc("DragQueryFileW")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDrop       = 15

	wmDestroy         = 0x0002
	wmTimer           = 0x0113
	wmClipboardUpdate = 0x031D
)

// Clipboard formats beyond the standard ones, by their registered names.
var (
	// nclip's own marker: what carries it was put on the clipboard by nclip
	// and is in the history already, or is not meant to go there.
	fmtOwn = format("nclip")
	// What password managers set to keep a copy out of clipboard histories.
	// nclip keeps such a copy and tags it #secret.
	fmtExclude      = format("ExcludeClipboardContentFromMonitorProcessing")
	fmtCanInclude   = format("CanIncludeInClipboardHistory")
	fmtCanUpload    = format("CanUploadToCloudClipboard")
	fmtViewerIgnore = format("Clipboard Viewer Ignore")
	fmtPNG          = format("PNG")
)

func format(name string) func() uintptr {
	var id uintptr
	return func() uintptr {
		if id == 0 {
			id, _, _ = pRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(name))))
		}
		return id
	}
}

// Protect encrypts data for the logged-in Windows user (DPAPI).
func Protect(data []byte) ([]byte, error) { return dpapi(data, windows.CryptProtectData) }

// Unprotect reverses Protect. It fails for any other user or machine.
func Unprotect(data []byte) ([]byte, error) {
	return dpapi(data, func(in *windows.DataBlob, _ *uint16, entropy *windows.DataBlob, reserved uintptr, prompt *windows.CryptProtectPromptStruct, flags uint32, out *windows.DataBlob) error {
		return windows.CryptUnprotectData(in, nil, entropy, reserved, prompt, flags, out)
	})
}

func dpapi(data []byte, call func(*windows.DataBlob, *uint16, *windows.DataBlob, uintptr, *windows.CryptProtectPromptStruct, uint32, *windows.DataBlob) error) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to protect")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	name, _ := windows.UTF16PtrFromString("nclip history key")
	if err := call(&in, name, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte{}, unsafe.Slice(out.Data, out.Size)...), nil
}

// UserName is the Windows login name, in lower case.
func UserName() string {
	name := os.Getenv("USERNAME")
	if name == "" {
		name = "me"
	}
	return strings.ToLower(strings.Join(strings.Fields(name), "-"))
}

// Single makes sure only one program with this name runs for this user.
// ok is false if another one is running already.
func Single(name string) (ok bool) {
	p, err := windows.UTF16PtrFromString(`Local\` + name)
	if err != nil {
		return false
	}
	_, err = windows.CreateMutex(nil, false, p) // held until the program ends
	return err == nil
}

// Start runs a program detached from this one.
func Start(path string) error {
	cmd := exec.Command(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// IsTerminal reports whether a stream is a console.
func IsTerminal(f *os.File) bool {
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}

// Width is the width of the console a stream writes to, or 0.
func Width(f *os.File) int {
	var info windows.ConsoleScreenBufferInfo
	if windows.GetConsoleScreenBufferInfo(windows.Handle(f.Fd()), &info) != nil {
		return 0
	}
	return int(info.Window.Right-info.Window.Left) + 1
}

// EnableColor switches a console to reading colour codes, and reports
// whether it does.
func EnableColor(f *os.File) bool {
	var mode uint32
	h := windows.Handle(f.Fd())
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}

// DecodeInput reads piped bytes as text. PowerShell 7 and most tools send
// UTF-8; cmd and older tools send the console's code page.
func DecodeInput(b []byte) string {
	if s, ok := decodeUnicode(b); ok || len(b) == 0 {
		return s
	}
	cp, _, _ := pGetConsoleOutputCP.Call()
	if cp == 0 {
		cp, _, _ = pGetACP.Call()
	}
	n, err := windows.MultiByteToWideChar(uint32(cp), 0, &b[0], int32(len(b)), nil, 0)
	if err != nil || n <= 0 {
		return strings.ToValidUTF8(string(b), "�")
	}
	u := make([]uint16, n)
	if _, err := windows.MultiByteToWideChar(uint32(cp), 0, &b[0], int32(len(b)), &u[0], n); err != nil {
		return strings.ToValidUTF8(string(b), "�")
	}
	return string(utf16.Decode(u))
}

// openClipboard waits for the clipboard, which one program holds at a time.
func openClipboard(hwnd uintptr) error {
	var err error
	for range 40 {
		var ok uintptr
		if ok, _, err = pOpenClipboard.Call(hwnd); ok != 0 {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("the clipboard is held by another program: " + err.Error())
}

// global copies bytes into memory the clipboard can take over.
func global(b []byte) (uintptr, error) {
	h, _, err := pGlobalAlloc.Call(0x0002 /* GMEM_MOVEABLE */, uintptr(len(b)))
	if h == 0 {
		return 0, err
	}
	p, _, err := pGlobalLock.Call(h)
	if p == 0 {
		pGlobalFree.Call(h)
		return 0, err
	}
	pRtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	pGlobalUnlock.Call(h)
	return h, nil
}

// SetClipboardText puts text on the clipboard with nclip's own marker, so
// the watcher doesn't record it a second time. private also sets the flags
// that keep it out of Windows' clipboard history and cloud clipboard and out
// of other clipboard managers.
func SetClipboardText(text string, private bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(0); err != nil {
		return err
	}
	defer pCloseClipboard.Call()
	if ok, _, err := pEmptyClipboard.Call(); ok == 0 {
		return err
	}
	u := utf16.Encode([]rune(text + "\x00"))
	raw := unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)
	set := func(format uintptr, b []byte) error {
		h, err := global(b)
		if err != nil {
			return err
		}
		if ok, _, err := pSetClipboardData.Call(format, h); ok == 0 {
			pGlobalFree.Call(h)
			return err
		}
		return nil
	}
	if err := set(cfUnicodeText, raw); err != nil {
		return err
	}
	if err := set(fmtOwn(), []byte{1}); err != nil {
		return err
	}
	if private {
		// What Windows' clipboard history and cloud clipboard look for, and
		// what other clipboard managers do.
		for _, f := range []uintptr{fmtExclude(), fmtCanInclude(), fmtCanUpload(), fmtViewerIgnore()} {
			if err := set(f, []byte{0, 0, 0, 0}); err != nil {
				return err
			}
		}
	}
	return nil
}

func available(format uintptr) bool {
	ok, _, _ := pIsClipboardFormatAvailable.Call(format)
	return ok != 0
}

// data returns the bytes of one clipboard format; the clipboard must be open.
func data(format uintptr) []byte {
	h, _, _ := pGetClipboardData.Call(format)
	if h == 0 {
		return nil
	}
	size, _, _ := pGlobalSize.Call(h)
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 || size == 0 {
		return nil
	}
	defer pGlobalUnlock.Call(h)
	b := make([]byte, size)
	pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&b[0])), p, size)
	return b
}

// read takes what is on the clipboard now. ok is false if there is nothing
// nclip keeps.
func read(hwnd uintptr) (c Copy, ok bool) {
	if err := openClipboard(hwnd); err != nil {
		return c, false
	}
	var dib []byte
	func() {
		defer pCloseClipboard.Call()
		c.Own = available(fmtOwn())
		if c.Own {
			return
		}
		c.Marked = available(fmtExclude()) || available(fmtViewerIgnore())
		if v := data(fmtCanInclude()); len(v) >= 4 && v[0]|v[1]|v[2]|v[3] == 0 {
			c.Marked = true
		}
		// Files first, then text, then a picture: a spreadsheet cell or a
		// paragraph often comes with a picture of itself, and is text.
		if h, _, _ := pGetClipboardData.Call(cfHDrop); h != 0 {
			n, _, _ := pDragQueryFileW.Call(h, 0xFFFFFFFF, 0, 0)
			for i := uintptr(0); i < n; i++ {
				size, _, _ := pDragQueryFileW.Call(h, i, 0, 0)
				buf := make([]uint16, size+1)
				pDragQueryFileW.Call(h, i, uintptr(unsafe.Pointer(&buf[0])), size+1)
				c.Files = append(c.Files, windows.UTF16ToString(buf))
			}
			if c.Files != nil {
				return
			}
		}
		if b := data(cfUnicodeText); b != nil {
			u := make([]uint16, len(b)/2)
			for i := range u {
				u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
			}
			c.Text = windows.UTF16ToString(u) // up to the terminating zero
			if strings.TrimSpace(c.Text) != "" {
				return
			}
			c.Text = ""
		}
		// Most programs offer a PNG; a plain bitmap is the fallback.
		if file := data(fmtPNG()); file != nil {
			if w, h, err := pngSize(file); err == nil {
				c.PNG, c.Width, c.Height = file, w, h
				return
			}
		}
		dib = data(cfDIB)
	}()
	if c.Own {
		return c, true
	}
	if dib != nil {
		// Converted after the clipboard is free again.
		var err error
		if c.PNG, c.Width, c.Height, err = dibToPNG(dib); err != nil {
			c.PNG = nil
		}
	}
	if c.Files == nil && c.Text == "" && c.PNG == nil {
		return c, false
	}
	front, _, _ := pGetForegroundWindow.Call()
	buf := make([]uint16, 1024)
	if n, _, _ := pGetWindowTextW.Call(front, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
		c.Title = windows.UTF16ToString(buf)
	}
	owner, _, _ := pGetClipboardOwner.Call()
	if c.App = program(owner); c.App == "" {
		c.App = program(front)
	}
	return c, true
}

// program names the program a window belongs to.
func program(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	var pid uint32
	pGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil {
		return ""
	}
	return appName(windows.UTF16ToString(buf[:size]))
}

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

// Watch calls onCopy for every copy until the program is told to close. It
// does not return while watching.
//
// Programs often set the clipboard in several steps, which Windows reports
// one by one; Watch waits until they have been quiet for a moment and then
// reads once.
func Watch(onCopy func(Copy)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const settle = 1 // timer id
	proc := func(hwnd, message, wParam, lParam uintptr) uintptr {
		switch message {
		case wmClipboardUpdate:
			pSetTimer.Call(hwnd, settle, 120, 0)
			return 0
		case wmTimer:
			pKillTimer.Call(hwnd, settle)
			if c, ok := read(hwnd); ok {
				onCopy(c)
			}
			return 0
		case wmDestroy:
			pPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, message, wParam, lParam)
		return r
	}
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return err
	}
	name, _ := windows.UTF16PtrFromString("nclipd")
	class := wndClassEx{wndProc: windows.NewCallback(proc), instance: instance, className: name}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return err
	}
	// A message-only window: it is never shown and only receives messages.
	const messageOnly = ^uintptr(2) // HWND_MESSAGE
	hwnd, _, err := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
		0, 0, 0, 0, 0, messageOnly, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return err
	}
	defer pDestroyWindow.Call(hwnd)
	if ok, _, err := pAddClipboardFormatListener.Call(hwnd); ok == 0 {
		return err
	}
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

// ForegroundTitle is the title of the window in front.
func ForegroundTitle() string {
	front, _, _ := pGetForegroundWindow.Call()
	buf := make([]uint16, 1024)
	if n, _, _ := pGetWindowTextW.Call(front, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
		return windows.UTF16ToString(buf)
	}
	return ""
}
