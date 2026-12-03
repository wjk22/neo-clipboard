package platform

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Text in pictures is read by Windows' own recognition, Windows.Media.Ocr.
// It belongs to the Windows Runtime, whose objects are called through their
// tables of functions; the numbers below are the places in those tables, as
// the Windows SDK's windows.media.ocr.idl and its neighbours give them.

// ErrNoReader: Windows can read text in pictures, but has that for none of
// the languages on this computer.
var ErrNoReader = errors.New("Windows has no text recognition for any language installed here; a language added in Settings, Time & language, brings it, and the pictures are read then")

var (
	combase                    = windows.NewLazySystemDLL("combase.dll")
	pRoInitialize              = combase.NewProc("RoInitialize")
	pRoGetActivationFactory    = combase.NewProc("RoGetActivationFactory")
	pWindowsCreateString       = combase.NewProc("WindowsCreateString")
	pWindowsDeleteString       = combase.NewProc("WindowsDeleteString")
	pWindowsGetStringRawBuffer = combase.NewProc("WindowsGetStringRawBuffer")

	iidOcrEngineStatics      = windows.GUID{Data1: 0x5BFFA85A, Data2: 0x3384, Data3: 0x3540, Data4: [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xD4, 0x28, 0xA8}}
	iidSoftwareBitmapStatics = windows.GUID{Data1: 0xDF0385DB, Data2: 0x672F, Data3: 0x4A9D, Data4: [8]byte{0x80, 0x6E, 0xC2, 0x44, 0x2F, 0x34, 0x3E, 0x86}}
	iidBufferStatics         = windows.GUID{Data1: 0x320B7E22, Data2: 0x3CB0, Data3: 0x4CDF, Data4: [8]byte{0x86, 0x63, 0x1D, 0x28, 0x91, 0x00, 0x65, 0xEB}}
	iidAsyncInfo             = windows.GUID{Data1: 0x00000036, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

// The places of the functions used, in their tables. Every table begins with
// QueryInterface, AddRef, Release and three more.
const (
	queryInterface = 0
	release        = 2

	engineMost       = 6  // IOcrEngineStatics.get_MaxImageDimension
	engineLanguages  = 7  // IOcrEngineStatics.get_AvailableRecognizerLanguages
	engineFor        = 9  // IOcrEngineStatics.TryCreateFromLanguage
	engineForUser    = 10 // IOcrEngineStatics.TryCreateFromUserProfileLanguages
	engineRecognize  = 6  // IOcrEngine.RecognizeAsync
	engineLanguage   = 7  // IOcrEngine.get_RecognizerLanguage
	languageTag      = 6  // ILanguage.get_LanguageTag
	listAt           = 6  // IVectorView.GetAt
	listSize         = 7  // IVectorView.get_Size
	bufferFromBytes  = 9  // ICryptographicBufferStatics.CreateFromByteArray
	bitmapFromBuffer = 10 // ISoftwareBitmapStatics.CreateCopyWithAlphaFromBuffer
	asyncStatus      = 7  // IAsyncInfo.get_Status
	asyncError       = 8  // IAsyncInfo.get_ErrorCode
	asyncResults     = 8  // IAsyncOperation.GetResults
	resultLines      = 6  // IOcrResult.get_Lines
	lineText         = 7  // IOcrLine.get_Text

	pixelsBGRA8          = 87 // BitmapPixelFormat.Bgra8
	alphaPremultiplied   = 0  // BitmapAlphaMode.Premultiplied
	asyncStarted         = 0
	asyncCompleted       = 1
	roInitMultithreaded  = 1
	recognitionTakesMost = time.Minute
)

// object is an object of the Windows Runtime: it begins with the address of
// its table of functions.
type object struct{ table *[16]uintptr }

// call calls one of an object's functions. Arguments that are addresses of
// Go's memory stay where they are until it returns.
//
//go:uintptrescapes
func (o *object) call(place int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(o.table[place], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return failed("reading text in a picture", hr)
}

func (o *object) release() {
	if o != nil {
		syscall.SyscallN(o.table[release], uintptr(unsafe.Pointer(o)))
	}
}

// failed makes an error of what a function of the Windows Runtime returned,
// if that says it failed.
func failed(what string, hr uintptr) error {
	if int32(hr) >= 0 {
		return nil
	}
	return fmt.Errorf("%s: Windows says 0x%08X", what, uint32(hr))
}

// runtimeString hands a text to the Windows Runtime; free gives it back.
func runtimeString(s string) (h uintptr, free func(), err error) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, nil, err
	}
	hr, _, _ := pWindowsCreateString.Call(uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&h)))
	return h, func() { pWindowsDeleteString.Call(h) }, failed("reading text in a picture", hr)
}

// goString is a text of the Windows Runtime as Go's, and gives the former back.
func goString(h uintptr) string {
	if h == 0 {
		return ""
	}
	defer pWindowsDeleteString.Call(h)
	var n uint32
	p, _, _ := pWindowsGetStringRawBuffer.Call(h, uintptr(unsafe.Pointer(&n)))
	if p == 0 || n == 0 {
		return ""
	}
	// p is the address of memory that is Windows', which Go neither moves
	// nor frees.
	return windows.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), n))
}

// factory is what makes the objects of a class of the Windows Runtime.
func factory(class string, iid *windows.GUID) (*object, error) {
	name, free, err := runtimeString(class)
	if err != nil {
		return nil, err
	}
	defer free()
	var f *object
	hr, _, _ := pRoGetActivationFactory.Call(name, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&f)))
	return f, failed("reading text in a picture", hr)
}

// reader is Windows' text recognition, made ready once.
type reader struct {
	engines []*object // one for each language that can be read, the user's first one first
	most    int       // the most pixels along a side the recognition takes
	bitmaps *object
	buffers *object
}

func newReader() (*reader, error) {
	if hr, _, _ := pRoInitialize.Call(roInitMultithreaded); int32(hr) < 0 {
		return nil, failed("reading text in a picture", hr)
	}
	engines, err := factory("Windows.Media.Ocr.OcrEngine", &iidOcrEngineStatics)
	if err != nil {
		return nil, err
	}
	defer engines.release()
	r := &reader{}
	if r.bitmaps, err = factory("Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftwareBitmapStatics); err != nil {
		return nil, err
	}
	if r.buffers, err = factory("Windows.Security.Cryptography.CryptographicBuffer", &iidBufferStatics); err != nil {
		return nil, err
	}
	var most uint32
	if err := engines.call(engineMost, uintptr(unsafe.Pointer(&most))); err != nil {
		return nil, err
	}
	r.most = int(most)

	// The language the user has first, then every other one that is there.
	var tags []string
	add := func(engine *object) {
		if engine == nil {
			return
		}
		var language *object
		var tag uintptr
		if engine.call(engineLanguage, uintptr(unsafe.Pointer(&language))) == nil && language != nil {
			language.call(languageTag, uintptr(unsafe.Pointer(&tag)))
			language.release()
		}
		if t := strings.ToLower(goString(tag)); !slices.Contains(tags, t) {
			tags, r.engines = append(tags, t), append(r.engines, engine)
			return
		}
		engine.release()
	}
	var first *object
	if err := engines.call(engineForUser, uintptr(unsafe.Pointer(&first))); err != nil {
		return nil, err
	}
	add(first)
	var languages *object
	if err := engines.call(engineLanguages, uintptr(unsafe.Pointer(&languages))); err == nil && languages != nil {
		var n uint32
		languages.call(listSize, uintptr(unsafe.Pointer(&n)))
		for i := uint32(0); i < n; i++ {
			var language, engine *object
			if languages.call(listAt, uintptr(i), uintptr(unsafe.Pointer(&language))) != nil || language == nil {
				continue
			}
			engines.call(engineFor, uintptr(unsafe.Pointer(language)), uintptr(unsafe.Pointer(&engine)))
			language.release()
			add(engine)
		}
		languages.release()
	}
	if len(r.engines) == 0 {
		return nil, ErrNoReader
	}
	return r, nil
}

// read reads a picture in every language and gives the best reading.
func (r *reader) read(png []byte) (string, error) {
	pix, width, height, err := readable(png, r.most)
	if err != nil {
		return "", err
	}
	var buffer, bitmap *object
	if err := r.buffers.call(bufferFromBytes, uintptr(len(pix)), uintptr(unsafe.Pointer(&pix[0])), uintptr(unsafe.Pointer(&buffer))); err != nil {
		return "", err
	}
	defer buffer.release()
	if err := r.bitmaps.call(bitmapFromBuffer, uintptr(unsafe.Pointer(buffer)), pixelsBGRA8, uintptr(width), uintptr(height),
		alphaPremultiplied, uintptr(unsafe.Pointer(&bitmap))); err != nil {
		return "", err
	}
	defer bitmap.release()
	var readings []string
	for _, engine := range r.engines {
		text, err := recognize(engine, bitmap)
		if err != nil {
			return "", err
		}
		readings = append(readings, text)
	}
	return choose(readings), nil
}

// recognize reads a picture in one language: its lines, one below the other.
func recognize(engine, bitmap *object) (string, error) {
	var work, info, result, lines *object
	if err := engine.call(engineRecognize, uintptr(unsafe.Pointer(bitmap)), uintptr(unsafe.Pointer(&work))); err != nil {
		return "", err
	}
	defer work.release()
	if err := work.call(queryInterface, uintptr(unsafe.Pointer(&iidAsyncInfo)), uintptr(unsafe.Pointer(&info))); err != nil {
		return "", err
	}
	defer info.release()
	// Windows reads on a thread of its own; this one waits for it.
	status := int32(asyncStarted)
	for begun := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		if err := info.call(asyncStatus, uintptr(unsafe.Pointer(&status))); err != nil {
			return "", err
		}
		if status != asyncStarted {
			break
		}
		if time.Since(begun) > recognitionTakesMost {
			return "", fmt.Errorf("reading text in a picture: Windows did not finish in %v", recognitionTakesMost)
		}
	}
	if status != asyncCompleted {
		var code int32
		info.call(asyncError, uintptr(unsafe.Pointer(&code)))
		return "", fmt.Errorf("reading text in a picture: Windows says 0x%08X", uint32(code))
	}
	if err := work.call(asyncResults, uintptr(unsafe.Pointer(&result))); err != nil {
		return "", err
	}
	defer result.release()
	if err := result.call(resultLines, uintptr(unsafe.Pointer(&lines))); err != nil {
		return "", err
	}
	defer lines.release()
	var n uint32
	lines.call(listSize, uintptr(unsafe.Pointer(&n)))
	var text []string
	for i := uint32(0); i < n; i++ {
		var line *object
		if lines.call(listAt, uintptr(i), uintptr(unsafe.Pointer(&line))) != nil || line == nil {
			continue
		}
		var s uintptr
		line.call(lineText, uintptr(unsafe.Pointer(&s)))
		line.release()
		text = append(text, goString(s))
	}
	return strings.Join(text, "\n"), nil
}

// One thread reads, one picture at a time: the Windows Runtime is set up for
// a thread, and the recognition is made ready once.
var reading struct {
	once sync.Once
	asks chan readAsk
}

type readAsk struct {
	png   []byte
	reply chan readAnswer
}

type readAnswer struct {
	text string
	err  error
}

// ReadText reads the text that is written in a picture, a PNG file's bytes,
// with Windows' own text recognition, in the languages Windows has it for:
// the lines, one below the other, and nothing for a picture without text.
// The text is content: it goes to the history and nowhere else.
func ReadText(png []byte) (string, error) {
	reading.once.Do(func() {
		reading.asks = make(chan readAsk)
		go func() {
			runtime.LockOSThread()
			r, err := newReader()
			for ask := range reading.asks {
				answer := readAnswer{err: err}
				if err == nil {
					answer.text, answer.err = r.read(ask.png)
				}
				ask.reply <- answer
			}
		}()
	})
	ask := readAsk{png, make(chan readAnswer, 1)}
	reading.asks <- ask
	answer := <-ask.reply
	return answer.text, answer.err
}
