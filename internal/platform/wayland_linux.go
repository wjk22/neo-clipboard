package platform

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// A small Wayland client: as much of the wire protocol as it takes to speak
// to the registry and to the data-control protocol, by which a clipboard
// manager reads and sets the clipboard without a window of its own. It
// needs no C library; a message is an object's number, a size and an
// opcode, and then the arguments in words of four bytes.

// wire is a connection to the compositor.
type wire struct {
	conn *net.UnixConn

	in  []byte // what was read and is not a whole message yet
	fds []int  // the file descriptors that came with it

	mu   sync.Mutex // guards the writing and the numbers
	last uint32     // the highest object number given out
	free []uint32   // numbers the compositor gave back
}

// waylandSocket is the socket of the desktop: the one WAYLAND_DISPLAY names,
// or, in a terminal that is no window of that desktop (over ssh), the
// user's first.
func waylandSocket() (string, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		found, _ := filepath.Glob(filepath.Join(dir, "wayland-[0-9]*"))
		for _, f := range found {
			if !strings.HasSuffix(f, ".lock") {
				return f, nil
			}
		}
		return "", errors.New("there is no Wayland desktop to reach from here")
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, name)
	}
	return name, nil
}

func dial() (*wire, error) {
	name, err := waylandSocket()
	if err != nil {
		return nil, err
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("the Wayland desktop does not answer: %w", err)
	}
	return &wire{conn: conn, last: 1}, nil // 1 is the display
}

// id is a number for a new object.
func (w *wire) id() uint32 {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := len(w.free); n > 0 {
		id := w.free[n-1]
		w.free = w.free[:n-1]
		return id
	}
	w.last++
	return w.last
}

// fd is a file descriptor among a request's arguments.
type fd int

// send writes one request: to an object, with its opcode and arguments. An
// argument is a uint32 (a number, an object, a new object's number), a
// string, or an fd.
func (w *wire) send(object uint32, opcode uint16, args ...any) error {
	body := make([]byte, 8, 64)
	var rights []byte
	for _, a := range args {
		switch a := a.(type) {
		case uint32:
			body = binary.NativeEndian.AppendUint32(body, a)
		case string:
			body = binary.NativeEndian.AppendUint32(body, uint32(len(a)+1))
			body = append(body, a...)
			body = append(body, 0)
			for len(body)%4 != 0 {
				body = append(body, 0)
			}
		case fd:
			rights = syscall.UnixRights(int(a))
		default:
			panic("wayland: an argument of a kind that is not written")
		}
	}
	binary.NativeEndian.PutUint32(body[0:], object)
	binary.NativeEndian.PutUint32(body[4:], uint32(len(body))<<16|uint32(opcode))
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _, err := w.conn.WriteMsgUnix(body, rights, nil)
	return err
}

// event is one message of the compositor.
type event struct {
	object uint32
	opcode uint16
	body   []byte
}

// number takes the next word off an event's arguments.
func (e *event) number() uint32 {
	if len(e.body) < 4 {
		return 0
	}
	v := binary.NativeEndian.Uint32(e.body)
	e.body = e.body[4:]
	return v
}

// text takes a string off an event's arguments.
func (e *event) text() string {
	n := int(e.number())
	if n == 0 || n > len(e.body) {
		return ""
	}
	s := string(e.body[:n-1])
	e.body = e.body[min(len(e.body), (n+3)&^3):]
	return s
}

// next reads the next event. The display's own are taken care of here: an
// error ends the connection, and a number that was given back is free.
func (w *wire) next() (event, error) {
	for {
		if len(w.in) >= 8 {
			head := binary.NativeEndian.Uint32(w.in[4:])
			size := int(head >> 16)
			if size < 8 {
				return event{}, errors.New("wayland: a message that is none")
			}
			if len(w.in) >= size {
				e := event{binary.NativeEndian.Uint32(w.in), uint16(head), append([]byte(nil), w.in[8:size]...)}
				w.in = w.in[size:]
				if e.object != 1 {
					return e, nil
				}
				switch e.opcode {
				case 0: // error
					e.number()
					code := e.number()
					return event{}, fmt.Errorf("wayland: %s (%d)", e.text(), code)
				case 1: // delete_id
					w.mu.Lock()
					w.free = append(w.free, e.number())
					w.mu.Unlock()
				}
				continue
			}
		}
		buf, oob := make([]byte, 4096), make([]byte, 256)
		n, oobn, _, _, err := w.conn.ReadMsgUnix(buf, oob)
		if err != nil {
			return event{}, err
		}
		if n == 0 && oobn == 0 {
			return event{}, errors.New("wayland: the desktop closed the connection")
		}
		w.in = append(w.in, buf[:n]...)
		if oobn > 0 {
			if messages, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
				for _, m := range messages {
					if got, err := syscall.ParseUnixRights(&m); err == nil {
						w.fds = append(w.fds, got...)
					}
				}
			}
		}
	}
}

// descriptor takes the file descriptor that came with an event.
func (w *wire) descriptor() (int, bool) {
	if len(w.fds) == 0 {
		return 0, false
	}
	got := w.fds[0]
	w.fds = w.fds[1:]
	return got, true
}

// global is something the compositor offers, as its registry names it.
type global struct {
	name, version uint32
}

// globals asks the registry what the compositor offers and returns it by
// interface, with the registry's object.
func (w *wire) globals() (registry uint32, all map[string]global, err error) {
	registry = w.id()
	if err := w.send(1, 1 /* get_registry */, registry); err != nil {
		return 0, nil, err
	}
	done := w.id()
	if err := w.send(1, 0 /* sync */, done); err != nil {
		return 0, nil, err
	}
	all = map[string]global{}
	for {
		e, err := w.next()
		if err != nil {
			return 0, nil, err
		}
		switch {
		case e.object == done:
			return registry, all, nil
		case e.object == registry && e.opcode == 0:
			name := e.number()
			iface := e.text()
			if _, known := all[iface]; !known { // the first seat is the one
				all[iface] = global{name, e.number()}
			}
		}
	}
}

// bind makes an object of something the registry offers.
func (w *wire) bind(registry uint32, g global, iface string, version uint32) (uint32, error) {
	object := w.id()
	return object, w.send(registry, 0 /* bind */, g.name, iface, min(version, g.version), object)
}
