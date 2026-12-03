package platform

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/sys/unix"
)

// ErrNoReader: Tesseract, which reads the text in pictures, is not on this
// computer, or has no language.
var ErrNoReader = errors.New("Tesseract, which reads the text in pictures, is not installed or has no language; `sudo apt install tesseract-ocr tesseract-ocr-eng` brings both, and the pictures are read then")

// LineEnd is what ends a line of a text nclip puts on the clipboard.
const LineEnd = "\n"

// The history's key is kept in a file that only the user can read, in the
// history's folder: Linux has nothing like the key store Windows gives
// every login. The file says what it is, so that a key file from Windows,
// which only that Windows login can read, is told from one of these.
const keyHead = "nclip key 1\n"

// Protect is a key as it is written to its file.
func Protect(key []byte) ([]byte, error) {
	return []byte(keyHead + hex.EncodeToString(key) + "\n"), nil
}

// Unprotect is the key in such a file.
func Unprotect(file []byte) ([]byte, error) {
	rest, ok := strings.CutPrefix(string(file), keyHead)
	if !ok {
		return nil, errors.New("this is no key file of nclip on Linux")
	}
	return hex.DecodeString(strings.TrimSpace(rest))
}

// Start starts a program on its own: it stays when nclip ends.
func Start(path string) error {
	run := exec.Command(path)
	run.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := run.Start(); err != nil {
		return err
	}
	return run.Process.Release()
}

// ForegroundTitle is the title of the window in front. Wayland tells a
// program none but its own, and nclip on the command line has no window.
func ForegroundTitle() string { return "" }

// Width is how many characters fit on a line of a terminal, or 0.
func Width(f *os.File) int {
	size, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0
	}
	return int(size.Col)
}

// holding is what nclip is called with to keep something on the clipboard.
const holding = "--hold-the-clipboard"

// SetClipboardText puts a text on the clipboard with nclip's own marker, so
// the watcher doesn't record it a second time; private keeps it out of
// KDE's own clipboard history.
//
// On Wayland a copy is there for as long as the program that made it offers
// it. So nclip starts itself once more, in the background, and gives that
// run the text through a pipe: it holds the text until something else is
// copied, and ends then.
func SetClipboardText(text string, private bool) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	run := exec.Command(self, holding)
	if private {
		run.Args = append(run.Args, "private")
	}
	run.Stdin = strings.NewReader(text)
	run.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	said, err := run.StdoutPipe()
	if err != nil {
		return err
	}
	if err := run.Start(); err != nil {
		return err
	}
	// It says one line: "ok", or why not.
	line, _ := bufio.NewReader(said).ReadString('\n')
	if line = strings.TrimSpace(line); line != "ok" {
		run.Wait()
		if line == "" {
			line = "the clipboard could not be reached"
		}
		return errors.New(line)
	}
	go run.Wait() // it goes on after this run of nclip has ended
	return nil
}

// Hold is that background run, if this process is one: it reports whether
// it was, when what it held is no longer the clipboard.
func Hold() bool {
	if len(os.Args) < 2 || os.Args[1] != holding {
		return false
	}
	text, err := io.ReadAll(os.Stdin)
	say := func(line string) {
		os.Stdout.WriteString(line + "\n")
		os.Stdout.Close()
	}
	if err != nil {
		say(err.Error())
		return true
	}
	b, err := openBoard(0)
	if err != nil {
		say(err.Error())
		return true
	}
	gone := make(chan error, 1)
	go func() { gone <- b.watch(nil) }()
	mark, err := b.put(Clip{Text: string(text), Private: len(os.Args) > 2})
	if err != nil {
		say(err.Error())
		return true
	}
	say("ok")
	for b.mine(mark) == nil {
		select {
		case <-gone:
			return true
		case <-time.After(250 * time.Millisecond):
		}
	}
	return true
}

// languages are the languages Tesseract can read here, as it names them.
func languages() ([]string, error) {
	out, err := exec.Command("tesseract", "--list-langs").Output()
	if err != nil {
		return nil, ErrNoReader
	}
	var langs []string
	for i, line := range strings.Split(string(out), "\n") {
		// The first line is a heading; osd and equ are no languages.
		if line = strings.TrimSpace(line); i > 0 && line != "" && line != "osd" && line != "equ" {
			langs = append(langs, line)
		}
	}
	if len(langs) == 0 {
		return nil, ErrNoReader
	}
	return langs, nil
}

// ReadText reads what is written in a picture, with Tesseract, in every
// language it has here. The picture goes to it through a pipe and the text
// comes back through one: nothing of either is written to a file.
func ReadText(file []byte) (string, error) {
	langs, err := languages()
	if err != nil {
		return "", err
	}
	picture, err := enlarged(file)
	if err != nil {
		return "", err
	}
	run := exec.Command("tesseract", "stdin", "stdout", "-l", strings.Join(langs, "+"))
	run.Stdin = bytes.NewReader(picture)
	out, err := run.Output()
	if err != nil {
		return "", errors.New("Tesseract could not read the picture")
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// enlarged makes a picture ready to be read: on white, and twice as large
// if it is small, as letters on a screen are too small for Tesseract.
func enlarged(file []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(file))
	if err != nil {
		return nil, err
	}
	from := img.Bounds()
	scale := 1
	if from.Dx() <= smallPicture && from.Dy() <= smallPicture {
		scale = 2
	}
	out := image.NewRGBA(image.Rect(0, 0, from.Dx()*scale, from.Dy()*scale))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Bounds(), img, from, draw.Over, nil)
	var buf bytes.Buffer
	err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, out)
	return buf.Bytes(), err
}

// autostartFile is the entry KDE, like every desktop, starts when the user
// logs in.
func autostartFile() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "autostart", AppID+".desktop")
}

// Autostart reports whether the desktop starts nclipd when the user logs in.
func Autostart() bool {
	_, err := os.Stat(autostartFile())
	return err == nil
}

// SetAutostart has the desktop start this program when the user logs in,
// or no longer start any nclipd then.
func SetAutostart(on bool) error {
	file := autostartFile()
	if !on {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(DesktopEntry(self)), 0o644)
}

// DesktopEntry is the desktop file of nclipd at a path: what the desktop
// starts, and by whose name it knows nclip's hotkey and its leave to type.
func DesktopEntry(nclipd string) string {
	return "[Desktop Entry]\nType=Application\nName=nclip\nComment=Clipboard history: everything you copied, to search and paste\n" +
		"Exec=\"" + nclipd + "\"\nIcon=" + AppID + "\nCategories=Utility;\nStartupNotify=false\n"
}

// OpenFolder shows a folder in the file manager, and EditFile a text file
// in the editor the desktop opens such files with.
func OpenFolder(path string) error { return exec.Command("xdg-open", path).Start() }
func EditFile(path string) error   { return exec.Command("xdg-open", path).Start() }
