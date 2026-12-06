//go:build windows && live

package platform

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The paste on a real desktop: two windows of this test, a made-up text on
// the clipboard, and real keys. It takes the keyboard and the clipboard, so
// it sits behind a build tag and runs only on a computer nobody is working
// at:
//
//	GOOS=windows go test -c -tags live -o platform-live.test.exe ./internal/platform
//	platform-live.test.exe -test.run TestLivePaste -test.v
//
// Everything the clipboard holds is kept first and put back at the end; see
// keep. If it can't be kept whole, the test does not start.

var (
	pPeekMessageW      = user32.NewProc("PeekMessageW")
	pTranslateMessage  = user32.NewProc("TranslateMessage")
	pSetWindowTextW    = user32.NewProc("SetWindowTextW")
	pAttachThreadInput = user32.NewProc("AttachThreadInput")
)

// pump lets this thread's windows take what was sent to them.
func pump(d time.Duration) {
	var m msg
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for {
			if got, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1 /* PM_REMOVE */); got == 0 {
				break
			}
			pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}
}

// field makes a window that is one text field.
func field(t *testing.T, x int) uintptr {
	t.Helper()
	class, _ := windows.UTF16PtrFromString("EDIT")
	hwnd, _, err := pCreateWindowExW.Call(0x00000008 /* WS_EX_TOPMOST */, uintptr(unsafe.Pointer(class)), 0,
		0x10CF0000|0x0004 /* WS_OVERLAPPEDWINDOW, WS_VISIBLE, ES_MULTILINE */, uintptr(x), 120, 420, 160, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal("no window: ", err)
	}
	t.Cleanup(func() { pDestroyWindow.Call(hwnd) })
	return hwnd
}

func text(hwnd uintptr) string {
	buf := make([]uint16, 512)
	pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf)
}

// front brings one of the test's windows to the front, as the popup's
// hotkey lets nclipd do. A test has no hotkey; it joins the input of the
// window that is in front, which gives it the same right.
func front(t *testing.T, hwnd uintptr) {
	t.Helper()
	for range 3 {
		now, _, _ := pGetForegroundWindow.Call()
		if now == hwnd {
			return
		}
		other, _, _ := pGetWindowThreadProcessId.Call(now, 0)
		mine := uintptr(windows.GetCurrentThreadId())
		if other != 0 && other != mine {
			pAttachThreadInput.Call(mine, other, 1)
		}
		pSetForegroundWindow.Call(hwnd)
		if other != 0 && other != mine {
			pAttachThreadInput.Call(mine, other, 0)
		}
		pump(150 * time.Millisecond)
	}
	if now, _, _ := pGetForegroundWindow.Call(); now != hwnd {
		t.Fatal("Windows did not let the test's window come to the front")
	}
}

func TestLivePaste(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	held, err := keep()
	if err != nil {
		t.Fatal("the test did not start, and the clipboard is as it was: ", err)
	}
	defer func() {
		if err := held.putBack(); err != nil {
			t.Error("the clipboard does not hold again what it held before the test: ", err)
		}
	}()
	a, b := field(t, 120), field(t, 600)
	blank := func() {
		empty, _ := windows.UTF16PtrFromString("")
		pSetWindowTextW.Call(a, uintptr(unsafe.Pointer(empty)))
		pSetWindowTextW.Call(b, uintptr(unsafe.Pointer(empty)))
	}
	copied := func(words string) (uint32, Mark) {
		mark, err := SetClipboard(Clip{Text: words})
		if err != nil {
			t.Fatal(err)
		}
		return ClipboardSequence(), mark
	}
	// The windows are this thread's: while paste waits, they take what is
	// sent to them.
	live := desktop
	live.wait = pump

	// The target is in front: the text arrives there and nowhere else.
	sequence, mark := copied("made up for the test, one")
	front(t, a)
	if _, err := live.paste(a, sequence, mark); err != nil {
		t.Fatal("the plain paste: ", err)
	}
	pump(400 * time.Millisecond)
	if text(a) != "made up for the test, one" || text(b) != "" {
		t.Errorf("the plain paste: A has %q, B has %q", text(a), text(b))
	}

	// Another window comes to the front between bringing the target there
	// and typing: nothing is typed, into neither.
	blank()
	sequence, mark = copied("made up for the test, two")
	front(t, a)
	stolen := live
	stolen.wait = func(d time.Duration) {
		pump(d)
		if d == 40*time.Millisecond {
			front(t, b)
		}
	}
	_, err = stolen.paste(a, sequence, mark)
	pump(400 * time.Millisecond)
	if err == nil || text(a) != "" || text(b) != "" {
		t.Errorf("another window came to the front: %v, A has %q, B has %q", err, text(a), text(b))
	}
	t.Log("another window in front: ", err)

	// Something else is copied before the keys are typed: nothing is typed.
	blank()
	sequence, mark = copied("made up for the test, three")
	front(t, a)
	changed := live
	changed.wait = func(d time.Duration) {
		pump(d)
		if d == 40*time.Millisecond {
			copied("copied by something else")
		}
	}
	_, err = changed.paste(a, sequence, mark)
	pump(400 * time.Millisecond)
	if err == nil || text(a) != "" || text(b) != "" {
		t.Errorf("the clipboard changed: %v, A has %q, B has %q", err, text(a), text(b))
	}
	t.Log("the clipboard changed: ", err)

	// Another nclip writes right after this one, before the sequence number
	// is read: the number is that write's, the mark is not. Nothing is typed.
	blank()
	_, mark = copied("made up for the test, four")
	sequence, other := copied("written by another nclip")
	if mark == other {
		t.Fatal("two writes have the same mark")
	}
	front(t, a)
	_, err = live.paste(a, sequence, mark)
	pump(400 * time.Millisecond)
	if err == nil || text(a) != "" || text(b) != "" {
		t.Errorf("another nclip wrote: %v, A has %q, B has %q", err, text(a), text(b))
	}
	t.Log("another nclip wrote: ", err)
	// And that other write, checked as its own, is typed.
	if _, err := live.paste(a, sequence, other); err != nil {
		t.Fatal("the other write's own paste: ", err)
	}
	pump(400 * time.Millisecond)
	if text(a) != "written by another nclip" {
		t.Errorf("the other write's own paste: A has %q", text(a))
	}

	// Shift and Alt are held on, as after Shift+Enter: nclip lets go of
	// them and types the paste, and they are up afterwards.
	blank()
	sequence, mark = copied("made up for the test, five")
	front(t, a)
	press := func(vk uint16, flags uint32) {
		k := []keyInput{{kind: 1, vk: vk, flags: flags}}
		pSendInput.Call(1, uintptr(unsafe.Pointer(&k[0])), unsafe.Sizeof(k[0]))
	}
	press(0xA0, 0) // left Shift
	press(0xA4, 0) // left Alt
	pump(50 * time.Millisecond)
	letGo, err := live.paste(a, sequence, mark)
	pump(400 * time.Millisecond)
	if err != nil || letGo == "" || text(a) != "made up for the test, five" || text(b) != "" {
		t.Errorf("Shift and Alt held: %q, %v, A has %q, B has %q", letGo, err, text(a), text(b))
	}
	if down(0xA0) || down(0xA4) {
		t.Error("Shift or Alt is still down after the paste")
		press(0xA0, 2)
		press(0xA4, 2)
	}
	t.Log("held and let go: ", letGo)
}
