//go:build windows

package main

import (
	"math"
	"sync/atomic"
	"time"
	"unsafe"

	"gioui.org/app"
	"golang.org/x/sys/windows"
)

var (
	user32                 = windows.NewLazySystemDLL("user32.dll")
	dwmapi                 = windows.NewLazySystemDLL("dwmapi.dll")
	procFindWindow         = user32.NewProc("FindWindowW")
	procShowWindow         = user32.NewProc("ShowWindow")
	procSetForeground      = user32.NewProc("SetForegroundWindow")
	procIsIconic           = user32.NewProc("IsIconic")
	procGetPlacement       = user32.NewProc("GetWindowPlacement")
	procSetPlacement       = user32.NewProc("SetWindowPlacement")
	procMonitorFromRect    = user32.NewProc("MonitorFromRect")
	procGetWindowLong      = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLong      = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProc     = user32.NewProc("CallWindowProcW")
	procGetWindowRect      = user32.NewProc("GetWindowRect")
	procGetClientRect      = user32.NewProc("GetClientRect")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procIsVisible          = user32.NewProc("IsWindowVisible")
	procSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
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

type placement struct {
	length, flags, show uint32
	min, max            [2]int32
	normal              rect
}

const (
	trayWords     = "It keeps an eye on the print from here. Right-click the icon by the clock to quit."
	closeWords    = "Closing the window leaves Porthole by the clock, so alerts keep working."
	networkWords  = ""
	shortcutWords = "Ctrl+Alt+P opens Porthole from anywhere. Scroll to zoom, drag to move, double-click for full screen."
)

// nativeWindow does what the interface toolkit can't. Windows answers most of
// these through the window's own thread, which may be waiting for our event
// loop, so nothing here may be called from that loop unless it says so.
type nativeWindow struct {
	hwnd  atomic.Uintptr
	ratio atomic.Uint32 // the held shape, as float bits; 0 for none
	home  atomic.Pointer[placement]
	old   uintptr
}

// attach is safe to call from the event loop.
func (n *nativeWindow) attach(e app.ViewEvent, at []int, max, onTop bool) {
	v, ok := e.(app.Win32ViewEvent)
	if !ok {
		return
	}
	n.hwnd.Store(v.HWND)
	if !v.Valid() {
		return
	}
	go func() {
		n.dress(v.HWND)
		if len(at) == 4 && at[2] >= 200 && at[3] >= 150 {
			p := placement{normal: rect{int32(at[0]), int32(at[1]), int32(at[0] + at[2]), int32(at[1] + at[3])}, show: windows.SW_SHOWNORMAL}
			p.length = uint32(unsafe.Sizeof(p))
			n.settle(v.HWND, p)
			if max {
				procShowWindow.Call(v.HWND, windows.SW_SHOWMAXIMIZED)
			}
		}
		if onTop {
			n.setOnTop(true)
		}
	}()
}

// settle puts the window at a remembered place, if a screen is still there.
func (n *nativeWindow) settle(hwnd uintptr, p placement) {
	if m, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&p.normal)), 0); m == 0 {
		return
	}
	// Twice, because moving to a screen with another scale makes Windows resize it.
	for i := 0; i < 2; i++ {
		procSetPlacement.Call(hwnd, uintptr(unsafe.Pointer(&p)))
	}
}

// dress darkens the title bar and watches for resizing.
func (n *nativeWindow) dress(hwnd uintptr) {
	dark := uint32(1)
	if procSetWindowAttribute.Find() == nil {
		procSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
		colour := uint32(0x100D0A) // the title bar takes the app's own night colour on Windows 11
		procSetWindowAttribute.Call(hwnd, 35, uintptr(unsafe.Pointer(&colour)), 4)
	}
	n.old, _, _ = procGetWindowLong.Call(hwnd, gwlpWndProc)
	procSetWindowLong.Call(hwnd, gwlpWndProc, windows.NewCallback(n.proc))
}

const gwlpWndProc = ^uintptr(3) // -4

// proc sees the window's messages first, to hold its shape while it's resized.
func (n *nativeWindow) proc(hwnd, msg, wp, lp uintptr) uintptr {
	const wmSizing = 0x214
	if msg == wmSizing {
		if ratio := math.Float32frombits(n.ratio.Load()); ratio > 0 {
			hold((*rect)(unsafe.Pointer(lp)), wp, ratio, n.frame(hwnd))
			return 1
		}
	}
	r, _, _ := procCallWindowProc.Call(n.old, hwnd, msg, wp, lp)
	return r
}

// frame is how much wider and taller the window is than the picture in it.
func (n *nativeWindow) frame(hwnd uintptr) (extra [2]int32) {
	var w, c rect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&w)))
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&c)))
	return [2]int32{w.right - w.left - c.right, w.bottom - w.top - c.bottom}
}

// hold corrects a rectangle being dragged by the given edge.
func hold(r *rect, edge uintptr, ratio float32, extra [2]int32) {
	const left, right, top, topLeft, topRight, bottom, bottomLeft = 1, 2, 3, 4, 5, 6, 7
	w, h := r.right-r.left-extra[0], r.bottom-r.top-extra[1]
	if edge == top || edge == bottom {
		r.right = r.left + int32(float32(h)*ratio+.5) + extra[0]
		return
	}
	h = int32(float32(w)/ratio+.5) + extra[1]
	if edge == topLeft || edge == topRight {
		r.top = r.bottom - h
	} else {
		r.bottom = r.top + h
	}
}

func (n *nativeWindow) setShape(ratio float32) {
	n.ratio.Store(math.Float32bits(ratio))
	h := n.hwnd.Load()
	if h == 0 || ratio <= 0 {
		return
	}
	p, ok := n.placement()
	if !ok || p.show != windows.SW_SHOWNORMAL || n.isFull(h) {
		return
	}
	var r rect
	procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
	was := r
	hold(&r, 2, ratio, n.frame(h))
	if r == was {
		return
	}
	procSetWindowPos.Call(h, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0x4|0x10)
}

func (n *nativeWindow) setOnTop(on bool) {
	if h := n.hwnd.Load(); h != 0 {
		after := ^uintptr(1) // not topmost
		if on {
			after = ^uintptr(0)
		}
		procSetWindowPos.Call(h, after, 0, 0, 0, 0, 0x1|0x2|0x10)
	}
}

func (n *nativeWindow) isFull(h uintptr) bool {
	style, _, _ := procGetWindowLong.Call(h, ^uintptr(15))
	return style&0xC00000 == 0 // no title bar
}

// hidden is safe to call from anywhere: true when nobody can see the window.
func (n *nativeWindow) hidden() bool {
	h := n.hwnd.Load()
	if h == 0 {
		return false
	}
	min, _, _ := procIsIconic.Call(h)
	vis, _, _ := procIsVisible.Call(h)
	return min != 0 || vis == 0
}

func (n *nativeWindow) canHide() bool { return true }

func (n *nativeWindow) placement() (p placement, ok bool) {
	h := n.hwnd.Load()
	if h == 0 {
		return p, false
	}
	p.length = uint32(unsafe.Sizeof(p))
	r, _, _ := procGetPlacement.Call(h, uintptr(unsafe.Pointer(&p)))
	return p, r != 0
}

// place says where the window is when it's an ordinary window. Safe anywhere.
func (n *nativeWindow) place() (at []int, max, ok bool) {
	h := n.hwnd.Load()
	if h == 0 || n.hidden() || n.isFull(h) {
		return nil, false, false
	}
	p, ok := n.placement()
	if !ok {
		return nil, false, false
	}
	q := p
	n.home.Store(&q)
	r := p.normal
	return []int{int(r.left), int(r.top), int(r.right - r.left), int(r.bottom - r.top)}, p.show == windows.SW_SHOWMAXIMIZED, true
}

// resettle puts the window back where it was before full screen.
func (n *nativeWindow) resettle() {
	p, h := n.home.Load(), n.hwnd.Load()
	if p != nil && h != 0 {
		q := *p
		q.flags = 0
		go n.settle(h, q)
	}
}

func (n *nativeWindow) show() {
	h := n.hwnd.Load()
	if h == 0 {
		return
	}
	if min, _, _ := procIsIconic.Call(h); min != 0 {
		procShowWindow.Call(h, windows.SW_RESTORE)
	} else {
		procShowWindow.Call(h, windows.SW_SHOW)
	}
	procSetForeground.Call(h)
}

func (n *nativeWindow) hide() { procShowWindow.Call(n.hwnd.Load(), windows.SW_HIDE) }

// toggle opens the window, or puts it away when it's already in front.
func (n *nativeWindow) toggle() {
	h := n.hwnd.Load()
	if front, _, _ := procGetForeground.Call(); front == h && !n.hidden() {
		n.hide()
		return
	}
	n.show()
}

func (n *nativeWindow) close() { procPostMessage.Call(n.hwnd.Load(), 0x10, 0, 0) }
