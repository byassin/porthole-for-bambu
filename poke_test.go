//go:build windows

package main

import (
	"fmt"
	"os"
	"strconv"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSendMessage = user32.NewProc("SendMessageW")

// Pokes a running Porthole. PORTHOLE_CODE: 6 minimise, 9 restore, 25 move,
// 30 close button, 31 the shortcut, 32 click a notification, 33 nothing, 34 the tray menu.
func TestPoke(t *testing.T) {
	title, _ := windows.UTF16PtrFromString(appName)
	hwnd, _, _ := procFindWindow.Call(0, uintptr(unsafe.Pointer(title)))
	class, _ := windows.UTF16PtrFromString(trayClass)
	tray, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	n, _ := strconv.Atoi(os.Getenv("PORTHOLE_CODE"))
	if hwnd == 0 || n == 0 {
		t.Skip()
	}
	switch n {
	case 25:
		procSetWindowPos.Call(hwnd, 0, 300, 120, 700, 560, 4)
	case 30:
		procPostMessage.Call(hwnd, 0x10, 0, 0)
	case 31:
		procPostMessage.Call(tray, 0x312, 1, 0)
	case 32:
		procPostMessage.Call(tray, wmTray, 0, 0x405)
	case 33:
	case 34:
		procPostMessage.Call(tray, wmTray, 0, 0x205)
	case 35, 36, 37: // drag the right edge
		r := rect{300, 120, 300 + int32(n-30)*150, 680}
		procSendMessage.Call(hwnd, 0x214, 2, uintptr(unsafe.Pointer(&r)))
		procSetWindowPos.Call(hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), 4)
	default:
		procShowWindow.Call(hwnd, uintptr(n))
	}
	var w nativeWindow
	w.hwnd.Store(hwnd)
	ex, _, _ := procGetWindowLong.Call(hwnd, ^uintptr(19))
	at, max, ok := w.place()
	said := fmt.Sprintf("place %v max %v ok %v hidden %v on top %v tray %v", at, max, ok, w.hidden(), ex&8 != 0, tray != 0)
	t.Log(said)
	if f := os.Getenv("PORTHOLE_PNG"); f != "" {
		os.WriteFile(f, []byte(said+"\n"), 0o600)
	}
}

func TestHold(t *testing.T) {
	for edge := uintptr(1); edge <= 8; edge++ {
		r := rect{100, 100, 916, 739}
		hold(&r, edge, 4.0/3, [2]int32{16, 39})
		w, h := r.right-r.left-16, r.bottom-r.top-39
		if d := float64(w)/float64(h) - 4.0/3; d > .003 || d < -.003 {
			t.Errorf("edge %d gives %dx%d", edge, w, h)
		}
	}
}
