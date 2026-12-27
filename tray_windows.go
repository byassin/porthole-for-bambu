//go:build windows

package main

import (
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The icon by the clock, Windows notifications, and Ctrl+Alt+P. They share one
// small invisible window on a thread of its own.

const (
	trayClass = "PortholeTray"

	wmTray   = 0x8001 // from the icon
	wmUpdate = 0x8002 // from us: tip or notification waiting
	wmMenu   = 0x8004 // from a widget: show the menu here
	wmShow   = 0x8003 // from a second Porthole: come to the front

	wmQuit = 0x8005 // from the installer: close

	menuOpen, menuAlerts, menuKeep, menuQuit, menuAdd = 1, 2, 3, 4, 5
)

var (
	shell32                = windows.NewLazySystemDLL("shell32.dll")
	procNotifyIcon         = shell32.NewProc("Shell_NotifyIconW")
	procRegisterClass      = user32.NewProc("RegisterClassExW")
	procCreateWindow       = user32.NewProc("CreateWindowExW")
	procDefWindowProc      = user32.NewProc("DefWindowProcW")
	procGetMessage         = user32.NewProc("GetMessageW")
	procDispatchMessage    = user32.NewProc("DispatchMessageW")
	procPostMessage        = user32.NewProc("PostMessageW")
	procRegisterMessage    = user32.NewProc("RegisterWindowMessageW")
	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procLoadImage          = user32.NewProc("LoadImageW")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procGetForeground      = user32.NewProc("GetForegroundWindow")
	procAllowSetForeground = user32.NewProc("AllowSetForegroundWindow")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
)

type notifyIconData struct {
	size        uint32
	hwnd        uintptr
	id, flags   uint32
	callback    uint32
	icon        uintptr
	tip         [128]uint16
	state, mask uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        windows.GUID
	balloonIcon uintptr
}

type wndClassEx struct {
	size, style            uint32
	proc                   uintptr
	clsExtra, wndExtra     int32
	instance, icon, cursor uintptr
	background             uintptr
	menu, name             *uint16
	iconSmall              uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	w, l    uintptr
	time    uint32
	pt      [2]int32
	private uint32
}

type trayHooks struct {
	open, toggle, add, quit func()
	options                 func() (alerts, keep bool)
	flip                    func(id int)
}

type tray struct {
	mu      sync.Mutex
	hwnd    uintptr
	icon    uintptr
	tipText string
	waiting []alert
	hooks   trayHooks
	reborn  uint32 // Explorer restarted and lost our icon
}

func (t *tray) start(h trayHooks) {
	t.hooks = h
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		t.run(ready)
	}()
	<-ready
}

func (t *tray) run(ready chan struct{}) {
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	w, _, _ := procGetSystemMetrics.Call(49) // small icon size
	h, _, _ := procGetSystemMetrics.Call(50)
	icon, _, _ := procLoadImage.Call(uintptr(inst), 32512, 1, w, h, 0)
	name, _ := windows.UTF16PtrFromString(trayClass)
	taskbar, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := procRegisterMessage.Call(uintptr(unsafe.Pointer(taskbar)))
	t.reborn = uint32(r)
	wc := wndClassEx{proc: windows.NewCallback(t.proc), instance: uintptr(inst), name: name}
	wc.size = uint32(unsafe.Sizeof(wc))
	procRegisterClass.Call(uintptr(unsafe.Pointer(&wc)))
	hwnd, _, err := procCreateWindow.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	t.mu.Lock()
	t.hwnd, t.icon = hwnd, icon
	t.mu.Unlock()
	close(ready)
	if hwnd == 0 {
		log.Print("no tray: ", err)
		return
	}
	t.put(0)
	// Ctrl+Alt+P, without repeats.
	if ok, _, err := procRegisterHotKey.Call(hwnd, 1, 0x4000|1|2, 'P'); ok == 0 {
		log.Print("Ctrl+Alt+P is taken by another app: ", err)
	}
	var m winMsg
	for {
		if r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (t *tray) proc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case wmTray:
		switch uint32(lp) {
		case 0x0202, 0x0405: // left click, or a click on a notification
			t.hooks.open()
		case 0x0205: // right click
			t.menu(hwnd)
		}
		return 0
	case wmUpdate:
		t.put(1)
		t.mu.Lock()
		list := t.waiting
		t.waiting = nil
		t.mu.Unlock()
		for _, a := range list {
			t.balloon(a)
		}
		return 0
	case wmMenu:
		t.menu(hwnd)
		return 0
	case wmShow:
		t.hooks.open()
		return 0
	case wmQuit:
		go t.hooks.quit()
		return 0
	case 0x0312: // the shortcut
		t.hooks.toggle()
		return 0
	case 0x0010: // nobody closes this window but us
		return 0
	}
	if t.reborn != 0 && uint32(msg) == t.reborn {
		t.put(0)
		return 0
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

func (t *tray) data() *notifyIconData {
	t.mu.Lock()
	defer t.mu.Unlock()
	d := &notifyIconData{hwnd: t.hwnd, id: 1, flags: 1 | 2 | 4, callback: wmTray, icon: t.icon}
	d.size = uint32(unsafe.Sizeof(*d))
	tip := appName
	if t.tipText != "" {
		tip += "\n" + t.tipText
	}
	fill(d.tip[:], tip)
	return d
}

// put adds (0) or refreshes (1) the icon; 2 takes it away.
func (t *tray) put(how uintptr) bool {
	ok, _, err := procNotifyIcon.Call(how, uintptr(unsafe.Pointer(t.data())))
	if ok == 0 && how == 0 {
		log.Print("tray icon not added: ", err)
	}
	return ok != 0
}

func (t *tray) balloon(a alert) {
	d := t.data()
	d.flags = 0x10
	fill(d.infoTitle[:], a.title)
	body := a.body
	if body == "" {
		body = "Click to look." // Windows shows nothing without a body
	}
	fill(d.info[:], body)
	d.infoFlags = 4 // our own icon
	d.balloonIcon = d.icon
	if a.warn {
		d.infoFlags = 2
		d.balloonIcon = 0
	}
	if ok, _, err := procNotifyIcon.Call(1, uintptr(unsafe.Pointer(d))); ok == 0 {
		log.Print("notification not shown: ", err)
	}
}

func fill(dst []uint16, s string) {
	u := windows.StringToUTF16(s)
	if len(u) > len(dst) {
		u = append(u[:len(dst)-2], '…', 0)
	}
	copy(dst, u)
}

func (t *tray) nudge() {
	t.mu.Lock()
	h := t.hwnd
	t.mu.Unlock()
	if h != 0 {
		procPostMessage.Call(h, wmUpdate, 0, 0)
	}
}

func (t *tray) tip(s string) {
	t.mu.Lock()
	same := t.tipText == s
	t.tipText = s
	t.mu.Unlock()
	if !same {
		t.nudge()
	}
}

func (t *tray) notify(a alert) {
	t.mu.Lock()
	t.waiting = append(t.waiting, a)
	t.mu.Unlock()
	t.nudge()
}

func (t *tray) stop() { t.put(2) }

func (t *tray) menu(hwnd uintptr) {
	if openMenu != nil { // asked for somewhere else: this one goes first
		openMenu.leave()
		procPostMessage.Call(hwnd, wmMenu, 0, 0)
		return
	}
	alerts, keep := t.hooks.options()
	t.mu.Lock()
	tip := t.tipText
	t.mu.Unlock()
	var list []menuItem
	if tip != "" {
		list = append(list, menuItem{text: strings.ReplaceAll(tip, "\n", ", ")}, menuItem{line: true})
	}
	list = append(list,
		menuItem{id: menuOpen, text: "Open Porthole", keys: "Ctrl+Alt+P"},
		menuItem{id: menuAdd, text: "Add a widget"},
		menuItem{line: true},
		menuItem{id: menuAlerts, text: "Print alerts", tick: alerts},
		menuItem{id: menuKeep, text: "Camera on while printing", tick: keep},
		menuItem{line: true},
		menuItem{id: menuQuit, text: "Quit"})
	(&popMenu{items: list}).run(mouse(), func(id int) {
		switch id {
		case menuOpen:
			t.hooks.open()
		case menuAdd:
			t.hooks.add()
		case menuAlerts, menuKeep:
			t.hooks.flip(id)
		case menuQuit:
			go t.hooks.quit()
		}
	})
}

// callOther brings a Porthole that is already running to the front.
func callOther() bool {
	name, _ := windows.UTF16PtrFromString(trayClass)
	hwnd, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(name)), 0)
	if hwnd == 0 {
		return false
	}
	procAllowSetForeground.Call(^uintptr(0))
	procPostMessage.Call(hwnd, wmShow, 0, 0)
	return true
}

func crashLog(f *os.File) { windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd())) }

func (t *tray) askMenu() {
	t.mu.Lock()
	h := t.hwnd
	t.mu.Unlock()
	procPostMessage.Call(h, wmMenu, 0, 0)
}
