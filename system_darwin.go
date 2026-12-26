package main

/*
#cgo CFLAGS: -fobjc-arc -fblocks -Wno-deprecated-declarations
#cgo LDFLAGS: -framework AppKit -framework Carbon -framework Security -framework UserNotifications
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
	"log"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"gioui.org/app"
)

const (
	trayWords     = "It keeps an eye on the print from the menu bar. Click the porthole up there to open it or quit."
	closeWords    = "Closing the window leaves Porthole in the menu bar, so alerts keep working."
	shortcutWords = "⌃⌥P opens Porthole from anywhere. Scroll to zoom, drag to move, double-click for full screen."
	networkWords  = "If macOS asks, let Porthole find devices on your network. It's in System Settings, Privacy & Security, Local Network."

	menuAlerts, menuKeep = 2, 3
)

// Access codes are locked with a key that lives in the Mac's Keychain.
var sealer = sync.OnceValues(func() (cipher.AEAD, error) {
	key := make([]byte, 32)
	if C.macKey((*C.uint8_t)(unsafe.Pointer(&key[0])), 32) == 0 {
		return nil, errors.New("the Keychain didn't give Porthole its key")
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

type nativeWindow struct{}

func yes(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

func (n *nativeWindow) attach(e app.ViewEvent, at []int, _, onTop bool) {
	v, ok := e.(app.AppKitViewEvent)
	if !ok || !v.Valid() {
		return
	}
	if len(at) != 4 {
		at = make([]int, 4)
	}
	C.macAttach(C.uintptr_t(v.View), C.int(at[0]), C.int(at[1]), C.int(at[2]), C.int(at[3]), yes(onTop))
}

func (n *nativeWindow) resettle() {} // macOS does it

// hidden is as old as the last call, which is half a second.
func (n *nativeWindow) hidden() bool {
	C.macWatch()
	return C.macHidden() != 0
}

func (n *nativeWindow) place() (at []int, max, ok bool) {
	var x, y, w, h C.int
	if C.macPlace(&x, &y, &w, &h) == 0 {
		return nil, false, false
	}
	return []int{int(x), int(y), int(w), int(h)}, false, true
}

func (n *nativeWindow) canHide() bool      { return true }
func (n *nativeWindow) setOnTop(on bool)   { C.macOnTop(yes(on)) }
func (n *nativeWindow) setShape(r float32) { C.macShape(C.double(r)) }
func (n *nativeWindow) show()              { C.macShow() }
func (n *nativeWindow) hide()              { C.macHide() }
func (n *nativeWindow) toggle()            { C.macToggle() }
func (n *nativeWindow) close()             { log.Print("closed"); os.Exit(0) }

type trayHooks struct {
	open, toggle, quit func()
	options            func() (alerts, keep bool)
	flip               func(id int)
	leaving            func()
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

//export goLeaving
func goLeaving() { hooks.leaving(); time.Sleep(150 * time.Millisecond) }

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
