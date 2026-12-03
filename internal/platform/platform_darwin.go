//go:build darwin && cgo

package platform

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// AppID is the name nclip has for macOS: its start at login goes by it.
const AppID = "net.sn-s.nclip"

// ErrNoReader: nothing here reads the text in pictures. macOS always has
// Vision, so nothing on a Mac says this.
var ErrNoReader = errors.New("nothing here reads the text in pictures")

// ErrRefused: macOS does not let nclip type. It does once nclipd is switched
// on under Privacy & Security, Accessibility, in the System Settings.
var ErrRefused = errors.New("macOS does not let nclip type, so nothing was typed; the entry is on the clipboard")

// LineEnd is what ends a line of a text nclip puts on the clipboard.
const LineEnd = "\n"

// The history's key is bound to the login as it is on Windows: the key file
// in the history's folder holds the key encrypted with a secret that is in
// the user's login keychain, and nowhere else. The keychain is open while
// the user is logged in at the Mac, and closed to a session from elsewhere,
// as over ssh, until `security unlock-keychain` opens it.
//
// The secret is read and made through /usr/bin/security, the keychain's own
// tool, and is open to every program of the login, as a key on Windows is.
// A program that asks the keychain itself is asked for the login password
// once it is another build than the one that made the item, which for a
// program built on the Mac it runs on is every update, and nclip and nclipd
// each.
const (
	keyHead    = "nclip key mac 1\n"
	keyService = "nclip"
	keyAccount = "history"
	security   = "/usr/bin/security"
)

// loginSecret is the secret in the login keychain; with create, one is
// made where there is none.
func loginSecret(create bool) ([]byte, error) {
	find := func() ([]byte, int, error) {
		var said bytes.Buffer
		run := exec.Command(security, "find-generic-password", "-s", keyService, "-a", keyAccount, "-w")
		run.Stderr = &said
		out, err := run.Output()
		if err != nil {
			code := -1
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			}
			return nil, code, errors.New(strings.TrimSpace(said.String()))
		}
		secret, err := hex.DecodeString(strings.TrimSpace(string(out)))
		if err != nil || len(secret) != 32 {
			return nil, 0, errors.New("the item nclip has in the login keychain is not its secret")
		}
		return secret, 0, nil
	}
	const notFound = 44 // what security ends with where there is no such item
	secret, code, err := find()
	if err == nil {
		return secret, nil
	}
	if code == 0 {
		return nil, err // an item of that name that is no secret of nclip's
	}
	if code != notFound {
		return nil, &LockedStore{"its key opens with your login keychain, which is closed to this session, as it is over ssh; `security unlock-keychain` opens it"}
	}
	if !create {
		return nil, errors.New("the login keychain has no secret of nclip")
	}
	secret = make32()
	// The secret goes to the tool on its standard input, where no other
	// program sees it; -A opens the item to every program of this login.
	add := exec.Command(security, "-i")
	add.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -s %s -a %s -l nclip -j %q -A -w %s\n",
		keyService, keyAccount, "The key file of an nclip history opens with this.", hex.EncodeToString(secret)))
	add.Run() // another run may have made it this very moment: what is there counts
	if secret, _, err = find(); err != nil {
		return nil, &LockedStore{"the login keychain, which keeps what the history's key opens with, is closed to this session, as it is over ssh; `security unlock-keychain` opens it"}
	}
	return secret, nil
}

func make32() []byte {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

// Protect is a key as it is written to its file: encrypted with the login's
// secret.
func Protect(key []byte) ([]byte, error) {
	secret, err := loginSecret(true)
	if err != nil {
		return nil, err
	}
	seal, err := sealer(secret)
	if err != nil {
		return nil, err
	}
	nonce := make32()[:seal.NonceSize()]
	return []byte(keyHead + hex.EncodeToString(seal.Seal(nonce, nonce, key, []byte(keyHead))) + "\n"), nil
}

// Unprotect is the key in such a file.
func Unprotect(file []byte) ([]byte, error) {
	rest, ok := strings.CutPrefix(string(file), keyHead)
	if !ok {
		return nil, errors.New("this is no key file of nclip on a Mac")
	}
	sealed, err := hex.DecodeString(strings.TrimSpace(rest))
	if err != nil {
		return nil, err
	}
	secret, err := loginSecret(false)
	if err != nil {
		return nil, err
	}
	seal, err := sealer(secret)
	if err != nil {
		return nil, err
	}
	if len(sealed) < seal.NonceSize() {
		return nil, errors.New("the key file is cut short")
	}
	return seal.Open(nil, sealed[:seal.NonceSize()], sealed[seal.NonceSize():], []byte(keyHead))
}

func sealer(secret []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// second hears a second start of nclipd for the same history, and lock is
// what tells the first from it: a file that the first keeps locked.
var (
	second net.Listener
	lock   *os.File
)

// Single reports whether this is the only nclipd for a history. A second
// one asks the first to bring up its popup.
func Single(name string) bool {
	dir, err := os.UserCacheDir()
	if err != nil {
		return true
	}
	dir = filepath.Join(dir, "nclip")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return true
	}
	socket := filepath.Join(dir, name+".sock")
	f, err := os.OpenFile(filepath.Join(dir, name+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if c, err := net.Dial("unix", socket); err == nil {
			c.Write([]byte("open\n"))
			c.Close()
		}
		return false
	}
	lock = f
	os.Remove(socket) // one that a watcher left that did not end by itself
	second, _ = net.Listen("unix", socket)
	return true
}

// opened calls open whenever nclipd is started a second time.
func opened(open func()) {
	if second == nil {
		return
	}
	for {
		c, err := second.Accept()
		if err != nil {
			return
		}
		if line, _ := bufio.NewReader(c).ReadString('\n'); strings.TrimSpace(line) == "open" {
			go open()
		}
		c.Close()
	}
}

// Start starts nclipd on its own: it stays when nclip ends. Where the
// start at login is set up, launchd starts it, as at login: macOS then
// asks in nclipd's name what it asks, not in the terminal's.
func Start(path string) error {
	if _, err := os.Stat(agentFile()); err == nil {
		domain := "gui/" + strconv.Itoa(os.Getuid())
		exec.Command("/bin/launchctl", "bootstrap", domain, agentFile()).Run() // it may be loaded already
		if exec.Command("/bin/launchctl", "kickstart", domain+"/"+AppID).Run() == nil {
			return nil
		}
	}
	run := exec.Command(path)
	run.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := run.Start(); err != nil {
		return err
	}
	return run.Process.Release()
}

// SetClipboardText puts a text on the clipboard with nclip's own marker, so
// the watcher doesn't record it a second time; private keeps it out of
// other clipboard histories. On a Mac it stays there when nclip has ended.
func SetClipboardText(text string, private bool) error {
	var mark Mark
	copy(mark[:], make32())
	_, err := pasteboard{}.write(Clip{Text: text, Private: private}, mark)
	return err
}

// Hold is for systems where a copy is gone with the program that made it.
func Hold() bool { return false }

// ForegroundTitle is the title of the window in front. macOS tells it only
// to a program that may watch the screen, and nclip asks for no such leave.
func ForegroundTitle() string { return "" }

// Width is how many characters fit on a line of a terminal, or 0.
func Width(f *os.File) int {
	size, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0
	}
	return int(size.Col)
}

// agentFile is what has launchd start nclipd: a launch agent of the user.
func agentFile() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", AppID+".plist")
}

// agent is that file for an nclipd: started in the user's desktop session,
// at login if asked for, and not started again when it was quit.
func agent(nclipd string, atLogin bool) string {
	var path strings.Builder
	for _, r := range nclipd {
		switch r {
		case '&':
			path.WriteString("&amp;")
		case '<':
			path.WriteString("&lt;")
		case '>':
			path.WriteString("&gt;")
		default:
			path.WriteRune(r)
		}
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + AppID + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + path.String() + `</string>
	</array>
	<key>RunAtLoad</key>
	<` + strconv.FormatBool(atLogin) + `/>
	<key>ProcessType</key>
	<string>Interactive</string>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
</dict>
</plist>
`
}

var atLogin = regexp.MustCompile(`<key>RunAtLoad</key>\s*<true/>`)

// Autostart reports whether macOS starts nclipd when the user logs in.
func Autostart() bool {
	file, err := os.ReadFile(agentFile())
	return err == nil && atLogin.Match(file)
}

// SetAutostart has macOS start this program when the user logs in, or no
// longer start any nclipd then. The launch agent stays either way: by it
// nclipd is started in its own name. macOS reads it at the next login.
func SetAutostart(on bool) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(agentFile()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(agentFile(), []byte(agent(self, on)), 0o644)
}

// Setup is what ./install asks of nclipd, which knows its own name:
// "nclipd --desktop on" writes the launch agent that starts it at login,
// "nclipd --desktop off" the one that does not, and "nclipd --desktop
// remove" takes it away. It reports whether the arguments were such a call.
func Setup(args []string) (bool, error) {
	if len(args) == 0 || args[0] != "--desktop" {
		return false, nil
	}
	switch {
	case len(args) > 1 && args[1] == "remove":
		if err := os.Remove(agentFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, err
		}
		return true, nil
	case len(args) > 1 && args[1] == "off":
		return true, SetAutostart(false)
	}
	return true, SetAutostart(true)
}

func OpenFolder(path string) error { return exec.Command("/usr/bin/open", path).Start() }
func EditFile(path string) error   { return exec.Command("/usr/bin/open", "-t", path).Start() }
