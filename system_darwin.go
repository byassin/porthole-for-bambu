package main

/*
#cgo CFLAGS: -fobjc-arc -fblocks -Wno-deprecated-declarations
#cgo LDFLAGS: -framework AppKit -framework QuartzCore -framework ImageIO -framework Carbon -framework Security -framework UserNotifications
#cgo LDFLAGS: -framework VideoToolbox -framework CoreMedia -framework CoreVideo -framework CoreFoundation
#include <stdlib.h>
#include "mac_darwin.h"
*/
import "C"

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"image"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unsafe"
)

const (
	trayWords     = "It keeps an eye on the print from the menu bar. Click the porthole up there for more."
	closeWords    = "Closing a widget only puts it away."
	shortcutWords = "Click the picture to hide its buttons or bring them back. Scroll on it to zoom, double-click for full screen. ⌃⌥P shows or hides your widgets."
	networkWords  = "If macOS asks, let Porthole find devices on your network. It's in System Settings, Privacy & Security, Local Network."

	menuAlerts, menuKeep = 2, 3
)

// Access codes are locked with a key that lives in the Mac's Keychain.
var appKey = func() ([]byte, error) {
	key := make([]byte, 32)
	if C.macKey((*C.uint8_t)(unsafe.Pointer(&key[0])), 32) == 0 {
		return nil, errors.New("the Keychain didn't give Porthole its key")
	}
	return key, nil
}

var sealer = sync.OnceValues(func() (cipher.AEAD, error) {
	key, err := appKey()
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
})

func lock(b []byte) ([]byte, error) {
	s, err := sealer()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, s.NonceSize())
	rand.Read(nonce)
	return s.Seal(nonce, nonce, b, nil), nil
}

func unlock(b []byte) ([]byte, error) {
	s, err := sealer()
	if err != nil {
		return nil, err
	}
	if len(b) < s.NonceSize() {
		return nil, errors.New("too short")
	}
	return s.Open(nil, b[:s.NonceSize()], b[s.NonceSize():], nil)
}

var onlyOne *os.File

// alreadyOpen brings a running Porthole to the front instead of opening a second one.
func alreadyOpen() bool {
	f, err := os.OpenFile(filepath.Join(dataDir(), "open"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	onlyOne = f // held until we end
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		return false
	}
	C.macActivateOther()
	return true
}

func crashLog(f *os.File) { syscall.Dup2(int(f.Fd()), 2) }

type trayHooks struct {
	open, toggle, add, quit func()
	options                 func() (alerts, keep bool)
	flip                    func(id int)
}

type tray struct{ last string }

var hooks trayHooks

func (t *tray) start(h trayHooks) {
	hooks = h
	C.macTray()
}

func (t *tray) tip(s string) {
	if s == t.last {
		return
	}
	t.last = s
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	C.macTip(c)
}

func (t *tray) notify(a alert) {
	title, body := C.CString(a.title), C.CString(a.body)
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(body))
	C.macNotify(title, body)
}

func (t *tray) stop() {}

//export goFlip
func goFlip(id C.int) { go hooks.flip(int(id)) }

//export goQuit
func goQuit() { go hooks.quit() }

//export goOpen
func goOpen() { go hooks.open() }

//export goToggle
func goToggle() { go hooks.toggle() }

//export goAdd
func goAdd() { go hooks.add() }

//export goOptions
func goOptions() (o C.int) {
	alerts, keep := hooks.options()
	if alerts {
		o |= 1
	}
	if keep {
		o |= 2
	}
	return
}

// ---- The wallpaper

func wallpaperName() string {
	c := C.macWallpaperName()
	if c == nil {
		return "none"
	}
	defer C.free(unsafe.Pointer(c))
	return C.GoString(c)
}

// wallpaper reads a small copy of it, only ever to blur it on this Mac.
func wallpaper(name string) image.Image {
	const most = 640
	img := image.NewRGBA(image.Rect(0, 0, most, most))
	c := C.CString(name)
	defer C.free(unsafe.Pointer(c))
	var w, h C.int
	if C.macWallpaper(c, (*C.uint8_t)(unsafe.Pointer(&img.Pix[0])), most, &w, &h) == 0 {
		return nil
	}
	return img.SubImage(image.Rect(0, 0, int(w), int(h)))
}
