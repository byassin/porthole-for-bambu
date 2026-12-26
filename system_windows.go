//go:build windows

package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	procFindWindow    = user32.NewProc("FindWindowW")
	procShowWindow    = user32.NewProc("ShowWindow")
	procSetForeground = user32.NewProc("SetForegroundWindow")
	procIsIconic      = user32.NewProc("IsIconic")
	procGetWindowRect = user32.NewProc("GetWindowRect")
	procSetWindowPos  = user32.NewProc("SetWindowPos")
	procIsVisible     = user32.NewProc("IsWindowVisible")
)

func lock(b []byte) ([]byte, error) {
	return dpapi(b, func(in, out *windows.DataBlob) error {
		return windows.CryptProtectData(in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, out)
	})
}

func unlock(b []byte) ([]byte, error) {
	return dpapi(b, func(in, out *windows.DataBlob) error {
		return windows.CryptUnprotectData(in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, out)
	})
}

func dpapi(b []byte, f func(in, out *windows.DataBlob) error) ([]byte, error) {
	var out windows.DataBlob
	if err := f(&windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

var onlyOne windows.Handle

// alreadyOpen brings a running Porthole to the front instead of opening a second one.
func alreadyOpen() bool {
	name, _ := windows.UTF16PtrFromString(`Local\Porthole.X2D`)
	h, err := windows.CreateMutex(nil, false, name)
	onlyOne = h
	if err != windows.ERROR_ALREADY_EXISTS {
		return false
	}
	for range 20 { // it may still be starting
		if callOther() {
			return true
		}
		time.Sleep(150 * time.Millisecond)
	}
	// the first version of Porthole doesn't listen
	text, _ := windows.UTF16PtrFromString("An older Porthole is still open. Close it, then open this one again.")
	title, _ := windows.UTF16PtrFromString(appName)
	windows.MessageBox(0, text, title, windows.MB_ICONINFORMATION)
	return true
}

type rect struct{ left, top, right, bottom int32 }

const (
	trayWords     = "It keeps an eye on the print from here. Right-click the icon by the clock to quit."
	closeWords    = "Closing a widget only puts it away."
	networkWords  = ""
	shortcutWords = "Click the picture to hide its buttons or bring them back. Scroll on it to zoom, double-click for full screen. Ctrl+Alt+P shows or hides your widgets."
)
