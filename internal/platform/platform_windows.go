package platform

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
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
	// What Excel, Word and browsers offer beside the plain text: the same
	// piece with its table, its fonts and its links.
	fmtHTML = format("HTML Format")
	fmtRTF  = format("Rich Text Format")
)

// format is a clipboard format by its name. Windows is asked for its number
// once; the watcher's thread and a paste may both be the first to ask.
func format(name string) func() uintptr {
	return sync.OnceValue(func() uintptr {
		id, _, _ := pRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(name))))
		return id
	})
}

// Setup is what install.ps1 asks of nclipd, which knows its own icon:
// "nclipd --desktop" writes nclip.ico beside nclipd.exe, for the Start menu's
// entry, and "nclipd --desktop remove" takes it away again. It reports
// whether the arguments were such a call.
func Setup(args []string) (bool, error) {
	if len(args) == 0 || args[0] != "--desktop" {
		return false, nil
	}
	self, err := os.Executable()
	if err != nil {
		return true, err
	}
	file := filepath.Join(filepath.Dir(self), "nclip.ico")
	if len(args) > 1 && args[1] == "remove" {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, err
		}
		return true, nil
	}
	icon, err := iconFile()
	if err != nil {
		return true, err
	}
	return true, os.WriteFile(file, icon, 0o644)
}

// iconFile is nclip's icon as a .ico file, in the sizes Windows shows: each
// a PNG inside, which Windows reads since Vista.
func iconFile() ([]byte, error) {
	sizes := []int{16, 24, 32, 48, 64, 256}
	var pictures [][]byte
	for _, size := range sizes {
		var picture bytes.Buffer
		if err := png.Encode(&picture, trayIcon(size, false)); err != nil {
			return nil, err
		}
		pictures = append(pictures, picture.Bytes())
	}
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for i, size := range sizes {
		side := uint8(size) // 256 is written as 0
		binary.Write(&out, binary.LittleEndian, struct {
			Width, Height, Colors, Reserved uint8
			Planes, Bits                    uint16
			Size, Offset                    uint32
		}{side, side, 0, 0, 1, 32, uint32(len(pictures[i])), uint32(offset)})
		offset += len(pictures[i])
	}
	for _, picture := range pictures {
		out.Write(picture)
	}
	return out.Bytes(), nil
}

// Hold is for systems where a program has to stay for what it copied to
// stay; Windows keeps a copy itself.
func Hold() bool { return false }

// LineEnd is what ends a line of a text nclip puts on the clipboard: the
// line end of Windows, which every program there takes.
const LineEnd = "\r\n"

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

// SetClipboardText puts text on the clipboard; see SetClipboard.
func SetClipboardText(text string, private bool) error {
	_, err := SetClipboard(Clip{Text: text, Private: private})
	return err
}

// SetClipboard puts a text, files or a picture on the clipboard with nclip's
// own marker, so the watcher doesn't record it a second time. Private also
// sets the flags that keep it out of Windows' clipboard history and cloud
// clipboard and out of other clipboard managers. It returns the mark this
// write has on the clipboard.
func SetClipboard(c Clip) (Mark, error) {
	var mark Mark
	if _, err := rand.Read(mark[:]); err != nil {
		return mark, err
	}
	forms := clipForms(c, mark)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(0); err != nil {
		return mark, err
	}
	defer pCloseClipboard.Call()
	if ok, _, err := pEmptyClipboard.Call(); ok == 0 {
		return mark, err
	}
	return mark, publish(forms, func(f form) error {
		h, err := global(f.bytes)
		if err != nil {
			return err
		}
		if ok, _, err := pSetClipboardData.Call(f.format, h); ok == 0 {
			pGlobalFree.Call(h)
			return err
		}
		return nil
	}, func() { pEmptyClipboard.Call() })
}

// mine reports whether what is on the clipboard is nclip's write with a
// mark: nil if it is. Right after a write, those who watch the clipboard
// open it for a moment each: Windows' own history, other clipboard managers,
// nclipd's watcher. That moment is waited out, and not much more: after a
// sixth of a second the answer is no.
func mine(mark Mark) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for tries := 0; ; tries++ {
		if ok, _, _ := pOpenClipboard.Call(0); ok != 0 {
			break
		}
		if tries == 15 {
			return errors.New("another program held the clipboard, so nothing was typed; the entry is on the clipboard")
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer pCloseClipboard.Call()
	if !available(fmtOwn()) {
		return errChanged
	}
	// Windows may hand out more bytes than were put in, never fewer.
	if b := data(fmtOwn()); len(b) < len(mark) || Mark(b[:len(mark)]) != mark {
		return errChanged
	}
	return nil
}

// clipForms are the forms a Clip goes onto the clipboard in. nclip's marker,
// which holds the write's mark, and what keeps a private copy out of other
// histories come first, the content last: nothing readable is there before
// them.
func clipForms(c Clip, mark Mark) []form {
	text := func(s string) form {
		u := utf16.Encode([]rune(s + "\x00"))
		return form{cfUnicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)}
	}
	forms := []form{{fmtOwn(), mark[:]}}
	if c.Private {
		// What Windows' clipboard history and cloud clipboard look for, and
		// what other clipboard managers do.
		for _, f := range []uintptr{fmtExclude(), fmtCanInclude(), fmtCanUpload(), fmtViewerIgnore()} {
			forms = append(forms, form{f, []byte{0, 0, 0, 0}})
		}
	}
	switch {
	case len(c.Files) > 0:
		// The files for programs that take files, their paths for the rest.
		forms = append(forms, form{cfHDrop, dropFiles(c.Files)}, text(strings.Join(c.Files, "\r\n")))
	case c.PNG != nil:
		// The picture as it is, and as a bitmap for programs that know no PNG.
		forms = append(forms, form{fmtPNG(), c.PNG})
		if dib, err := pngToDIB(c.PNG); err == nil {
			forms = append(forms, form{cfDIB, dib})
		}
	default:
		// The forms that say most first, as programs put them there; each
		// ends with a zero, as a text on the clipboard does.
		if len(c.HTML) > 0 {
			forms = append(forms, form{fmtHTML(), append(bytes.Clone(c.HTML), 0)})
		}
		if len(c.RTF) > 0 {
			forms = append(forms, form{fmtRTF(), append(bytes.Clone(c.RTF), 0)})
		}
		forms = append(forms, text(c.Text))
	}
	return forms
}

func available(format uintptr) bool {
	ok, _, _ := pIsClipboardFormatAvailable.Call(format)
	return ok != 0
}

// data returns the bytes of one clipboard format; the clipboard must be open.
func data(format uintptr) []byte {
	b, _ := dataUpTo(format, 0)
	return b
}

// dataUpTo returns the bytes of one clipboard format, and with a limit above
// zero no more than that many: more is true if the format holds more. Asking
// makes the program that copied produce the format, if it has not yet.
func dataUpTo(format uintptr, limit int) (b []byte, more bool) {
	h, _, _ := pGetClipboardData.Call(format)
	if h == 0 {
		return nil, false
	}
	size, _, _ := pGlobalSize.Call(h)
	if size == 0 {
		return nil, false
	}
	if limit > 0 && size > uintptr(limit) {
		size, more = uintptr(limit), true
	}
	p, _, _ := pGlobalLock.Call(h)
	if p == 0 {
		return nil, false
	}
	defer pGlobalUnlock.Call(h)
	b = make([]byte, size)
	pRtlMoveMemory.Call(uintptr(unsafe.Pointer(&b[0])), p, size)
	return b, more
}

// rich returns a text's HTML or RTF form without the zero at its end, or
// nil if the copy has none; tooLong if it is over the limit, and then it is
// left out: half a table is no table.
func rich(format uintptr, limit int) (b []byte, tooLong bool) {
	if !available(format) {
		return nil, false
	}
	// One byte more than may be kept tells a form at the limit from one over it.
	most := 0
	if limit > 0 {
		most = limit + 1
	}
	b, _ = dataUpTo(format, most)
	if b = upToZero(b); limit > 0 && len(b) > limit {
		return nil, true
	}
	if len(b) == 0 {
		return nil, false
	}
	return b, false
}

// read takes what is on the clipboard now. ok is false if there is nothing
// nclip keeps. With a limit above zero, a text of more bytes of UTF-8 than
// that is not taken: TooLong says so, and nothing else of the copy is asked
// for. Only when the text is taken are its HTML and RTF asked for: a program
// like Excel makes them when they are asked for, which takes it long for a
// large piece.
func read(hwnd uintptr, limit int) (c Copy, ok bool) {
	c.At = time.Now()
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
		// A text of limit bytes has at most limit characters of two bytes
		// each on the clipboard, and the zero behind them. More than that
		// is not read: a text that has no end within them is too long.
		most := 0
		if limit > 0 {
			most = 2 * (limit + 1)
		}
		if b, _ := dataUpTo(cfUnicodeText, most); b != nil {
			u := make([]uint16, len(b)/2)
			ended := false
			for i := range u {
				u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
				ended = ended || u[i] == 0
			}
			c.Text = windows.UTF16ToString(u) // up to the terminating zero
			if limit > 0 && (len(c.Text) > limit || !ended && len(u) > limit) {
				c.Text, c.TooLong = "", true
				return
			}
			if strings.TrimSpace(c.Text) != "" {
				for _, form := range []struct {
					name   string
					format uintptr
					into   *[]byte
				}{{"HTML", fmtHTML(), &c.HTML}, {"RTF", fmtRTF(), &c.RTF}} {
					var tooLong bool
					if *form.into, tooLong = rich(form.format, RichLimit(limit)); tooLong {
						c.LeftOut = append(c.LeftOut, form.name)
					}
				}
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
	if c.Files == nil && c.Text == "" && c.PNG == nil && !c.TooLong {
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

// ForegroundTitle is the title of the window in front.
func ForegroundTitle() string {
	front, _, _ := pGetForegroundWindow.Call()
	buf := make([]uint16, 1024)
	if n, _, _ := pGetWindowTextW.Call(front, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
		return windows.UTF16ToString(buf)
	}
	return ""
}

// The value under which Windows starts nclipd when the user signs in. The
// installer sets it; the settings switch it on and off.
const (
	runKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName = "nclip"
)

// Autostart reports whether Windows starts nclipd when the user signs in.
func Autostart() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	command, _, err := k.GetStringValue(runName)
	return err == nil && strings.TrimSpace(command) != ""
}

// SetAutostart has Windows start this program when the user signs in, or
// no longer start any nclipd then.
func SetAutostart(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(runName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(runName, `"`+self+`"`)
}

// OpenFolder shows a folder in the Explorer.
func OpenFolder(path string) error { return exec.Command("explorer.exe", path).Start() }

// EditFile opens a text file in Notepad, which every Windows has.
func EditFile(path string) error { return exec.Command("notepad.exe", path).Start() }
