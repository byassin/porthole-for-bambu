//go:build windows

package main

import (
	"image"
	"io"
	"log"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"golang.org/x/sys/windows"
)

// On Windows a widget is a window without a frame or a background: only what
// is drawn is there, shadows and all, and the desktop shows everywhere else.
// Each one runs on a thread of its own and hands its picture to Windows whole.

const (
	stageClass = "PortholeWidget"

	wmFrame = 0x8010 // draw when you can
	wmMove  = 0x8011 // hand the window to the mouse
	wmDo    = 0x8012 // run what's waiting in the calls channel

	timerFrame = 1
)

var (
	gdi32                 = windows.NewLazySystemDLL("gdi32.dll")
	kernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procUpdateLayered     = user32.NewProc("UpdateLayeredWindow")
	procSetTimer          = user32.NewProc("SetTimer")
	procKillTimer         = user32.NewProc("KillTimer")
	procSetCapture        = user32.NewProc("SetCapture")
	procReleaseCapture    = user32.NewProc("ReleaseCapture")
	procTranslateMessage  = user32.NewProc("TranslateMessage")
	procPostQuit          = user32.NewProc("PostQuitMessage")
	procDestroyWindow     = user32.NewProc("DestroyWindow")
	procPeekMessage       = user32.NewProc("PeekMessageW")
	procTrackMouse        = user32.NewProc("TrackMouseEvent")
	procLoadCursor        = user32.NewProc("LoadCursorW")
	procSetCursor         = user32.NewProc("SetCursor")
	procGetKeyState       = user32.NewProc("GetKeyState")
	procMonitorFromWindow = user32.NewProc("MonitorFromWindow")
	procWindowFromPoint   = user32.NewProc("WindowFromPoint")
	procMonitorFromPoint  = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfo    = user32.NewProc("GetMonitorInfoW")
	procGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
	procSetDpiAware       = user32.NewProc("SetProcessDpiAwarenessContext")
	procScreenToClient    = user32.NewProc("ScreenToClient")
	procOpenClipboard     = user32.NewProc("OpenClipboard")
	procCloseClipboard    = user32.NewProc("CloseClipboard")
	procGetClipboard      = user32.NewProc("GetClipboardData")
	procSetClipboard      = user32.NewProc("SetClipboardData")
	procEmptyClipboard    = user32.NewProc("EmptyClipboard")
	procGlobalLock        = kernel32.NewProc("GlobalLock")
	procGlobalUnlock      = kernel32.NewProc("GlobalUnlock")
	procGlobalAlloc       = kernel32.NewProc("GlobalAlloc")
	procCreateDC          = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC          = gdi32.NewProc("DeleteDC")
	procCreateDIB         = gdi32.NewProc("CreateDIBSection")
	procSelectObject      = gdi32.NewProc("SelectObject")
	procDeleteObject      = gdi32.NewProc("DeleteObject")
)

type nativeWindow struct {
	hwnd    atomic.Uintptr
	waiting atomic.Bool // a frame message is on its way
	calls   chan func()

	// The rest belongs to the window's own thread.
	u                  *ui
	router             input.Router
	ops                op.Ops
	gpu                *headless.Window
	gpuSize            image.Point
	shot               *image.RGBA
	dc, dib            uintptr
	bits               []byte
	dibSize            image.Point
	at                 image.Point // the top left corner on the desktop
	size               image.Point
	scale              float32
	busy               bool // drawing right now
	last               time.Time
	started            time.Time
	timer              bool
	over               bool // the mouse is on it
	buttons            pointer.Buttons
	wheel              float32
	sel                key.Range
	high               uint16 // the first half of a character outside the basic plane
	cursor             uintptr
	home               image.Point // where it was before full screen
	full               bool
	pull               uintptr // the edge being dragged
	pullFrom           image.Point
	pullWide           int
	pullMain           image.Rectangle // the widget as it was then, with its margins
	carried            bool            // by the mouse, right now
	pressed            image.Point     // where the button went down, on the screen
	carryFrom, carryAt image.Point     // the mouse and the window when that began
	mainSize           image.Point     // the widget without the sheet beside it, with its margins
	shift              image.Point     // where that starts in the window
	raised             bool            // above the others while a sheet is open
	edgeSeen           bool            // Windows will say when the mouse leaves the edge
	failures           int
	frames             int
	atRight            bool
	restX              int // where the person put it
	restY              int
}

var stages = make(map[uintptr]*nativeWindow) // by window; see stageLock
var stageLock = make(chan struct{}, 1)
var goodbye = make(chan struct{})

func (h *hub) run() {
	if procSetDpiAware.Find() == nil {
		procSetDpiAware.Call(^uintptr(3)) // per monitor, version 2
	}
	registerStage()
	h.start()
	for _, t := range h.settings().Widgets {
		u := h.open(t)
		u.native.open(u)
	}
	<-goodbye
	time.Sleep(50 * time.Millisecond)
}

func leave() { close(goodbye) }

func registerStage() {
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	name, _ := windows.UTF16PtrFromString(stageClass)
	big, _, _ := procLoadImage.Call(uintptr(inst), 32512, 1, 0, 0, 0x40)
	w, _, _ := procGetSystemMetrics.Call(49)
	h, _, _ := procGetSystemMetrics.Call(50)
	little, _, _ := procLoadImage.Call(uintptr(inst), 32512, 1, w, h, 0)
	wc := wndClassEx{proc: windows.NewCallback(stageProc), instance: uintptr(inst), icon: big, iconSmall: little, name: name}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClass.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		log.Print("window class: ", err)
	}
}

type monitorInfo struct {
	size          uint32
	whole, inside rect
	flags         uint32
}

func (r rect) image() image.Rectangle {
	return image.Rect(int(r.left), int(r.top), int(r.right), int(r.bottom))
}

func monitorOf(m uintptr) (whole, inside image.Rectangle) {
	i := monitorInfo{}
	i.size = uint32(unsafe.Sizeof(i))
	procGetMonitorInfo.Call(m, uintptr(unsafe.Pointer(&i)))
	return i.whole.image(), i.inside.image()
}

// monitorAt is the monitor at a point, or the nearest one. The point is passed
// the way Windows wants it: both halves in one register.
func monitorAt(p image.Point) uintptr {
	m, _, _ := procMonitorFromPoint.Call(uintptr(uint32(int32(p.X)))|uintptr(uint32(int32(p.Y)))<<32, 2)
	return m
}

func (n *nativeWindow) monitor() (whole, inside image.Rectangle) {
	m, _, _ := procMonitorFromWindow.Call(n.hwnd.Load(), 2)
	return monitorOf(m)
}

// open makes the window and runs it until it's closed.
func (n *nativeWindow) open(u *ui) {
	n.u = u
	n.calls = make(chan func(), 32)
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		n.create()
		close(ready)
		var m winMsg
		for {
			if r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
				return
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
	<-ready
}

func (n *nativeWindow) create() {
	t := n.u.config()
	at := image.Pt(120, 90)
	placed := len(t.Place) >= 2
	if placed {
		at = image.Pt(t.Place[0], t.Place[1])
	}
	mon := monitorAt(at.Add(image.Pt(200, 120)))
	_, in := monitorOf(mon)
	if !placed { // near the right edge, where widgets live
		at = image.Pt(in.Max.X-in.Dx()/3, in.Min.Y+in.Dy()/12)
		n.atRight = true
	}
	n.at, n.size = at, image.Pt(1, 1)
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	class, _ := windows.UTF16PtrFromString(stageClass)
	title, _ := windows.UTF16PtrFromString(appName)
	const layered, appWindow, topMost = 0x80000, 0x40000, 0x8
	ex := uintptr(layered | appWindow)
	if t.OnTop {
		ex |= topMost
	}
	making = n
	x, y := int32(at.X), int32(at.Y)
	hwnd, _, err := procCreateWindow.Call(ex, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x80000000|0x80000|0x20000,
		uintptr(x), uintptr(y), 1, 1, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		log.Print("window not made: ", err)
		return
	}
	n.hwnd.Store(hwnd)
	n.rescale()
	if n.atRight {
		n.at.X = in.Max.X - int(float32(t.Width+2*margin)*n.scale)
		n.atRight = false
	}
	_, in = n.monitor() // never lost beyond the edge of a screen
	w := int(float32(t.Width+2*margin) * n.scale)
	n.at.X = max(in.Min.X-w/3, min(in.Max.X-w*2/3, n.at.X))
	n.at.Y = max(in.Min.Y-int(margin*n.scale), min(in.Max.Y-int(200*n.scale), n.at.Y))
	n.restX, n.restY = n.at.X, n.at.Y
	n.draw()
	procShowWindow.Call(hwnd, 5)
	procSetForeground.Call(hwnd)
	n.u.ask()
}

// making is the window being created on this thread, until Windows has told us
// its handle. Only one is made at a time.
var making *nativeWindow

func stageFor(hwnd uintptr) *nativeWindow {
	stageLock <- struct{}{}
	defer func() { <-stageLock }()
	n := stages[hwnd]
	if n == nil && making != nil && making.hwnd.Load() == 0 {
		n = making
		stages[hwnd] = n
	}
	return n
}

func (n *nativeWindow) rescale() {
	n.scale = 1
	if procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(n.hwnd.Load()); d > 0 {
			n.scale = float32(d) / 96
		}
	}
}

// ---- Asked for from any thread

func (n *nativeWindow) invalidate() {
	if h := n.hwnd.Load(); h != 0 && !n.waiting.Swap(true) {
		procPostMessage.Call(h, wmFrame, 0, 0)
	}
}

// do runs f on the window's own thread.
func (n *nativeWindow) do(f func()) {
	h := n.hwnd.Load()
	if h == 0 {
		return
	}
	select {
	case n.calls <- f:
		procPostMessage.Call(h, wmDo, 0, 0)
	default:
	}
}

func (n *nativeWindow) hidden() bool {
	h := n.hwnd.Load()
	if h == 0 {
		return true
	}
	min, _, _ := procIsIconic.Call(h)
	vis, _, _ := procIsVisible.Call(h)
	return min != 0 || vis == 0
}

func (n *nativeWindow) inFront() bool {
	front, _, _ := procGetForeground.Call()
	return front != 0 && front == n.hwnd.Load() && !n.hidden()
}

func (n *nativeWindow) canHide() bool { return true }

func (n *nativeWindow) show() {
	n.do(func() {
		h := n.hwnd.Load()
		if min, _, _ := procIsIconic.Call(h); min != 0 {
			procShowWindow.Call(h, windows.SW_RESTORE)
		} else {
			procShowWindow.Call(h, windows.SW_SHOW)
		}
		procSetForeground.Call(h)
		n.draw()
	})
}

func (n *nativeWindow) hide() {
	n.do(func() {
		procShowWindow.Call(n.hwnd.Load(), windows.SW_HIDE)
		n.release()
	})
}

func (n *nativeWindow) minimise() {
	n.do(func() { procShowWindow.Call(n.hwnd.Load(), windows.SW_MINIMIZE) })
}

func (n *nativeWindow) close() { n.do(func() { procDestroyWindow.Call(n.hwnd.Load()) }) }

func (n *nativeWindow) setOnTop(on bool) {
	n.do(func() {
		after := ^uintptr(1) // not topmost
		if on {
			after = ^uintptr(0)
		}
		procSetWindowPos.Call(n.hwnd.Load(), after, 0, 0, 0, 0, 0x1|0x2|0x10)
	})
}

// drag lets the mouse carry the window.
func (n *nativeWindow) drag() { procPostMessage.Call(n.hwnd.Load(), wmMove, 0, 0) }

// setFull has the next frame fill the screen, or stop filling it.
func (n *nativeWindow) setFull(bool) { n.invalidate() }

func (n *nativeWindow) turnFull(on bool) {
	n.full = on
	after := ^uintptr(1)
	if on || n.u.config().OnTop { // above the taskbar while it fills the screen
		after = ^uintptr(0)
	}
	if on {
		n.home = n.main()
		whole, _ := n.monitor()
		n.at = whole.Min
	} else {
		n.at, n.size, n.shift = n.home, image.Point{}, image.Point{}
	}
	n.draw()
	procSetWindowPos.Call(n.hwnd.Load(), after, 0, 0, 0, 0, 0x1|0x2|0x10)
}

// beside finds a place for a new widget next to this one. It is called from
// the window's own thread.
func (n *nativeWindow) beside(t tile) []int {
	_, in := n.monitor()
	at := n.main()
	w := int(float32(t.Width+2*margin) * n.scale)
	lap := int((2*margin - cardGap) * n.scale) // their shadows may cross
	x := at.X + int(float32(n.u.config().Width+2*margin)*n.scale) - lap
	if x+w > in.Max.X {
		x = at.X - w + lap
	}
	if x < in.Min.X-int(margin*n.scale) {
		x = at.X + int(40*n.scale)
	}
	return []int{x, at.Y}
}

// main is where the widget itself starts, whatever stands beside it.
func (n *nativeWindow) main() image.Point { return n.at.Add(n.shift) }

// look tells the widget how much of the screen is free around it.
func (n *nativeWindow) look(in image.Rectangle) {
	r := &n.u.room
	r.hold = n.pull != 0 || n.carried
	if r.hold {
		return
	}
	m := int(margin * n.scale)
	at := image.Pt(n.restX, n.restY)
	if n.mainSize != (image.Point{}) {
		at = n.main()
	}
	box := image.Rectangle{Min: at, Max: at.Add(n.mainSize)}.Inset(m)
	box.Max.X = max(box.Max.X, box.Min.X+int(float32(n.u.config().Width)*n.scale))
	*r = room{left: box.Min.X - in.Min.X, right: in.Max.X - box.Max.X, above: box.Min.Y - in.Min.Y, below: in.Max.Y - box.Min.Y, across: in.Dx()}
}

// ---- Drawing

func (n *nativeWindow) release() {
	if n.gpu != nil {
		n.gpu.Release()
		n.gpu = nil
	}
	n.shot = nil
}

func (n *nativeWindow) draw() {
	if n.busy || n.hidden() && n.size.X > 1 {
		n.waiting.Store(false)
		return
	}
	if n.u.full != n.full {
		n.turnFull(n.u.full)
		return
	}
	n.busy = true
	defer func() { n.busy = false }()
	n.waiting.Store(false)
	start := time.Now()
	n.last = start
	whole, in := n.monitor()
	n.u.desk.look(whole, n.u.ask)
	n.u.origin = n.at
	m := unit.Metric{PxPerDp: n.scale, PxPerSp: n.scale}
	room := image.Pt(int(float32(n.u.width()+2*margin)*n.scale+.5), in.Dy()+int(2*margin*n.scale))
	if n.full {
		room = whole.Size()
		n.at = whole.Min
	}
	n.ops.Reset()
	gtx := layout.Context{Ops: &n.ops, Now: start, Metric: m, Source: n.router.Source(), Constraints: layout.Exact(room)}
	n.look(in)
	n.gone()
	wide := n.u.width()
	size := n.u.frame(gtx)
	if n.u.width() != wide {
		n.u.ask()
	}
	if n.full {
		n.raised = false
	} else if n.raised != n.u.aside { // no other widget may hide an open sheet
		n.raised = n.u.aside
		after := ^uintptr(1)
		if n.raised || n.u.config().OnTop {
			after = ^uintptr(0)
		}
		procSetWindowPos.Call(n.hwnd.Load(), after, 0, 0, 0, 0, 0x1|0x2|0x10)
	}
	n.router.Frame(&n.ops)
	n.sel = n.router.EditorState().Selection.Range
	n.clipboard()
	n.point()
	if err := n.paint(size); err != nil {
		if n.failures++; n.failures < 4 || n.failures%200 == 0 {
			log.Print("drawing: ", err)
		}
		n.release()
		n.wake(500 * time.Millisecond) // the graphics card may be waking up, too
		return
	}
	n.failures = 0
	if at, ok := n.router.WakeupTime(); ok {
		n.wake(at.Sub(start))
	}
}

// wake asks for a frame after d, but never so soon that nobody could see it.
func (n *nativeWindow) wake(d time.Duration) {
	d = max(d, 15*time.Millisecond) - time.Since(n.last)
	n.timer = true
	procSetTimer.Call(n.hwnd.Load(), timerFrame, uintptr(max(1, d.Milliseconds())), 0)
}

// paint renders the frame on the graphics card and gives it to Windows.
func (n *nativeWindow) paint(size image.Point) error {
	if n.frames++; n.frames > 100_000 && !n.over { // about an hour: start fresh, so nothing can pile up
		n.frames = 0
		n.release()
	}
	need := image.Pt((size.X+127)&^127, (size.Y+127)&^127)
	if n.gpu == nil || need.X > n.gpuSize.X || need.Y > n.gpuSize.Y || n.gpuSize.X*n.gpuSize.Y > 3*need.X*need.Y {
		n.release()
		g, err := headless.NewWindow(need.X, need.Y)
		if err != nil {
			return err
		}
		n.gpu, n.gpuSize = g, need
	}
	if err := n.gpu.Frame(&n.ops); err != nil {
		return err
	}
	if n.shot == nil || n.shot.Rect.Max != size {
		n.shot = image.NewRGBA(image.Rectangle{Max: size})
	}
	if err := n.gpu.Screenshot(n.shot); err != nil {
		return err
	}
	if err := n.canvas(size); err != nil {
		return err
	}
	flatten(n.bits, n.shot.Pix, size.X, size.Y, n.shot.Stride)

	m := int(margin*n.scale + .5)
	shift, main := n.u.shift, n.u.anchor.Size().Add(image.Pt(2*m, 2*m))
	changed := size != n.size || shift != n.shift || main != n.mainSize
	place := true
	switch {
	case n.full:
	case n.pull != 0: // the sides that aren't pulled stay where they were
		at := n.pullMain.Min
		if n.pull == 10 || n.pull == 13 || n.pull == 16 {
			at.X = n.pullMain.Max.X - main.X
		}
		if n.pull == 12 || n.pull == 13 || n.pull == 14 {
			at.Y = n.pullMain.Max.Y - main.Y
		}
		n.at = at.Sub(shift)
	case n.carried:
		place = false
	case changed:
		// A widget that grows stays on the screen, and goes back when it can.
		_, in := n.monitor()
		x, y := n.restX-shift.X, n.restY-shift.Y
		n.at = image.Pt(max(min(x, in.Max.X+m-size.X), min(n.restX, in.Min.X-m)), max(min(y, in.Max.Y+m-size.Y), min(n.restY, in.Min.Y-m)))
	default:
		place = false // it may be on its way somewhere with the mouse
	}
	if !n.full {
		n.shift, n.mainSize = shift, main
	}
	pos, sz, src := [2]int32{int32(n.at.X), int32(n.at.Y)}, [2]int32{int32(size.X), int32(size.Y)}, [2]int32{}
	blend := uint32(0xFF<<16 | 1<<24) // as solid as each pixel says
	where := uintptr(unsafe.Pointer(&pos))
	if !place {
		where = 0
	}
	if n.at != n.u.origin {
		n.u.ask() // the glass should see what's behind it there
	}
	n.size = size
	r, _, err := procUpdateLayered.Call(n.hwnd.Load(), 0, where, uintptr(unsafe.Pointer(&sz)), n.dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	if r == 0 {
		return err
	}
	return nil
}

type bitmapInfo struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	rest          [6]uint32
	colours       [1]uint32
}

func (n *nativeWindow) canvas(size image.Point) error {
	if n.dib != 0 && n.dibSize == size {
		return nil
	}
	if n.dc == 0 {
		n.dc, _, _ = procCreateDC.Call(0)
	}
	bi := bitmapInfo{width: int32(size.X), height: -int32(size.Y), planes: 1, bits: 32}
	bi.size = 40
	var p unsafe.Pointer
	dib, _, err := procCreateDIB.Call(n.dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&p)), 0, 0)
	if dib == 0 {
		return err
	}
	procSelectObject.Call(n.dc, dib)
	if n.dib != 0 {
		procDeleteObject.Call(n.dib)
	}
	n.dib, n.dibSize = dib, size
	n.bits = unsafe.Slice((*byte)(p), size.X*size.Y*4)
	return nil
}

// flatten turns the graphics card's pixels into the ones Windows wants.
func flatten(dst, src []byte, w, h, stride int) {
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			s, d := src[y*stride:y*stride+w*4], dst[y*w*4:y*w*4+w*4]
			for i := 0; i < len(s); i += 4 {
				p, q := s[i:i+4:i+4], d[i:i+4:i+4]
				switch a := p[3]; a {
				case 255:
					q[0], q[1], q[2], q[3] = p[2], p[1], p[0], 255
				case 0:
					*(*uint32)(unsafe.Pointer(&q[0])) = 0
				default:
					t := &flat[a]
					q[0], q[1], q[2], q[3] = t[p[2]], t[p[1]], t[p[0]], a
				}
			}
		}
	})
}

// ---- What Windows tells us

func low(l uintptr) int  { return int(int16(l)) }
func high(l uintptr) int { return int(int16(l >> 16)) }

func stageProc(hwnd, msg, wp, lp uintptr) uintptr {
	n := stageFor(hwnd)
	if n != nil {
		if r, done := n.handle(hwnd, uint32(msg), wp, lp); done {
			return r
		}
	}
	r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
	return r
}

func (n *nativeWindow) handle(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case wmFrame:
		n.hearInput()
		if n.pull != 0 {
			n.waiting.Store(false)
			return 0, true // the edge draws as it goes
		}
		if d := time.Since(n.last); d < 9*time.Millisecond && !n.timer {
			n.wake(0)
		} else {
			n.draw()
		}
	case 0x0113: // timer
		if wp == timerFrame {
			procKillTimer.Call(hwnd, timerFrame)
			n.timer = false
			n.draw()
		}
	case wmDo:
		for {
			select {
			case f := <-n.calls:
				f()
				continue
			default:
			}
			break
		}
	case wmMove:
		n.queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
		if n.buttons == 0 { // let go already
			break
		}
		n.buttons = 0
		n.carried, n.carryFrom, n.carryAt = true, n.pressed, n.at
		n.carry()
	case 0x0003: // moved
		if n.pull == 0 && !n.full && !n.hidden() {
			at := image.Pt(low(lp), high(lp))
			if at != n.at && !n.busy {
				n.at = at
				n.u.ask()
			}
		}
	case 0x0084: // which part is under the mouse
		return n.part(image.Pt(low(lp), high(lp))), true
	case 0x00A1: // pressed on an edge
		if wp >= 10 && wp <= 17 {
			n.pull, n.pullFrom, n.pullWide = wp, mouse(), n.u.config().Width
			n.pullMain = image.Rectangle{Min: n.main(), Max: n.main().Add(n.mainSize)}
			procSetCapture.Call(hwnd)
			return 0, true
		}
		return 0, false
	case 0x00A0: // over an edge: its mark lights up
		if !n.edgeSeen {
			n.edgeSeen = true
			trackMouse(hwnd, 2|0x10)
		}
		n.lit(wp >= 10 && wp <= 17)
		return 0, false
	case 0x02A2: // off it again
		n.edgeSeen = false
		if n.pull == 0 {
			n.u.moved = time.Now().Add(-1800 * time.Millisecond)
			n.lit(false)
		}
	case 0x0200: // mouse moved
		p := image.Pt(low(lp), high(lp))
		if n.pull != 0 {
			n.stretch(mouse())
			return 0, true
		}
		if n.carried {
			n.carry()
			return 0, true
		}
		if !n.over {
			n.over = true
			trackMouse(hwnd, 2)
			n.lit(false)
			n.pointer(pointer.Move, p)
			break
		}
		n.pointer(pointer.Move, p)
	case 0x02A3: // mouse left
		n.over = false
		if n.buttons == 0 {
			n.queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
			n.u.moved = time.Now().Add(-1800 * time.Millisecond)
			n.u.ask()
		}
	case 0x0201, 0x0204, 0x0207, 0x0202, 0x0205, 0x0208: // buttons
		b := map[uint32]pointer.Buttons{0: pointer.ButtonPrimary, 1: pointer.ButtonSecondary, 2: pointer.ButtonTertiary}[(msg-0x0201)/3]
		p := image.Pt(low(lp), high(lp))
		if (msg-0x0201)%3 == 0 {
			if n.buttons == 0 {
				procSetCapture.Call(hwnd)
			}
			n.buttons |= b
			n.pressed = mouse()
			n.pointer(pointer.Press, p)
			break
		}
		if n.pull != 0 {
			n.pull = 0
			procReleaseCapture.Call()
			n.sized()
			return 0, true
		}
		if n.carried {
			n.carried = false
			procReleaseCapture.Call()
			n.settled()
			return 0, true
		}
		n.buttons &^= b
		n.pointer(pointer.Release, p)
		if n.buttons == 0 {
			procReleaseCapture.Call()
		}
		if msg == 0x0205 {
			n.u.hub.tray.askMenu()
		}
	case 0x0215: // the mouse was taken away
		if n.buttons != 0 {
			n.buttons = 0
			n.queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
		}
		if n.pull != 0 {
			n.pull = 0
			n.sized()
		}
		if n.carried {
			n.carried = false
			n.settled()
		}
	case 0x020A: // wheel
		q := [2]int32{int32(low(lp)), int32(high(lp))}
		procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&q)))
		n.queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Buttons: n.buttons, Time: n.clock(), Modifiers: modifiers(),
			Position: f32.Pt(float32(q[0]), float32(q[1])), Scroll: f32.Pt(0, -float32(high(wp)))})
	case 0x0020: // cursor
		if low(lp) == 1 {
			procSetCursor.Call(n.cursor)
			return 1, true
		}
		if id := edgeCursors[low(lp)]; id != 0 {
			c, _, _ := procLoadCursor.Call(0, id)
			procSetCursor.Call(c)
			return 1, true
		}
		return 0, false
	case 0x0100, 0x0101, 0x0104: // keys
		if name, ok := keyNames[wp]; ok || wp >= '0' && wp <= '9' || wp >= 'A' && wp <= 'Z' {
			if name == "" {
				name = key.Name(rune(wp))
			}
			e := key.Event{Name: name, Modifiers: modifiers(), State: key.Press}
			if msg == 0x0101 {
				e.State = key.Release
			}
			if name == key.NameTab && e.State == key.Press {
				if e.Modifiers == key.ModShift {
					n.router.MoveFocus(key.FocusBackward)
				} else if e.Modifiers == 0 {
					n.router.MoveFocus(key.FocusForward)
				}
				n.u.ask()
				return 0, true
			}
			n.queue(e)
		}
		return 0, false // Alt+F4 and friends
	case 0x0102: // a character
		n.typed(uint16(wp))
	case 0x0007, 0x0008: // focus came, or went
		n.queue(key.FocusEvent{Focus: msg == 7})
	case 0x02E0: // another scale: moved to another screen, or the setting changed
		old := n.scale
		n.rescale()
		r := (*rect)(ptr(lp))
		n.at = image.Pt(int(r.left), int(r.top))
		n.shift = image.Pt(int(float32(n.shift.X)*n.scale/old), int(float32(n.shift.Y)*n.scale/old))
		n.size, n.restX, n.restY = image.Point{}, n.main().X, n.main().Y
		if n.carried { // it crossed to another screen: keep it under the mouse
			n.carryFrom, n.carryAt = mouse(), n.at
		}
		n.u.ask()
	case 0x001A, 0x007E: // the wallpaper or the screens may have changed
		n.u.desk.again()
		n.u.ask()
		return 0, false
	case 0x0005: // back from the taskbar
		if wp != 1 {
			n.u.ask()
		}
	case 0x0010: // close
		if len(n.u.hub.settings().printers) == 0 {
			go n.u.hub.quit()
			break
		}
		n.hide()
		go n.u.hub.stepAside()
	case 0x0002: // gone
		n.release()
		if n.dib != 0 {
			procDeleteDC.Call(n.dc)
			procDeleteObject.Call(n.dib)
			n.dib, n.dc = 0, 0
		}
		n.hwnd.Store(0)
		procPostQuit.Call(0)
	default:
		return 0, false
	}
	return 0, true
}

// hearInput handles the mouse and keys that are waiting. Windows puts messages
// between programs' own parts first, so on a slow PC a stream of pictures could
// otherwise keep the mouse waiting for ever.
func (n *nativeWindow) hearInput() {
	const take, input = 1, 0x407 << 16
	var m winMsg
	next := func(from, to, how uintptr) bool {
		if r, _, _ := procPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, from, to, how); r == 0 {
			return false
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
		return true
	}
	for range 64 {
		if !next(0, 0, take|input) {
			return
		}
		// A key's letter comes as a message of its own, and must be heard
		// before the key after it: that one may be Enter.
		for next(0x0102, 0x0103, take) {
		}
	}
}

// ptr reads a pointer Windows passed as a number.
func ptr(l uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&l)) }

func (n *nativeWindow) queue(e interface{ ImplementsEvent() }) {
	n.router.Queue(e)
	if t, ok := n.router.WakeupTime(); ok {
		if t.IsZero() || time.Until(t) <= 0 {
			n.invalidate()
		} else {
			n.wake(time.Until(t))
		}
	}
	n.point()
}

func (n *nativeWindow) clock() time.Duration { return time.Since(processStart) }

var processStart = time.Now()

func (n *nativeWindow) pointer(k pointer.Kind, p image.Point) {
	n.queue(pointer.Event{Kind: k, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y)), Buttons: n.buttons, Time: n.clock(), Modifiers: modifiers()})
}

func modifiers() (m key.Modifiers) {
	down := func(vk uintptr) bool { s, _, _ := procGetKeyState.Call(vk); return int16(s) < 0 }
	if down(0x10) {
		m |= key.ModShift
	}
	if down(0x11) {
		m |= key.ModCtrl
	}
	if down(0x12) {
		m |= key.ModAlt
	}
	return m
}

var keyNames = map[uintptr]key.Name{
	0x08: key.NameDeleteBackward, 0x09: key.NameTab, 0x0D: key.NameReturn, 0x1B: key.NameEscape, 0x20: key.NameSpace,
	0x21: key.NamePageUp, 0x22: key.NamePageDown, 0x23: key.NameEnd, 0x24: key.NameHome,
	0x25: key.NameLeftArrow, 0x26: key.NameUpArrow, 0x27: key.NameRightArrow, 0x28: key.NameDownArrow, 0x2E: key.NameDeleteForward,
	0x60: "0", 0x61: "1", 0x62: "2", 0x63: "3", 0x64: "4", 0x65: "5", 0x66: "6", 0x67: "7", 0x68: "8", 0x69: "9",
	0x6B: "+", 0x6D: "-", 0x7A: key.NameF11, 0xBB: "+", 0xBD: "-",
}

func (n *nativeWindow) typed(c uint16) {
	r := rune(c)
	if utf16.IsSurrogate(r) {
		if n.high == 0 {
			n.high = c
			return
		}
		r, n.high = utf16.DecodeRune(rune(n.high), r), 0
	}
	if r < 0x20 || r == 0x7F {
		return
	}
	from, to := min(n.sel.Start, n.sel.End), max(n.sel.Start, n.sel.End)
	n.queue(key.EditEvent{Range: key.Range{Start: from, End: to}, Text: string(r)})
	n.sel = key.Range{Start: from + 1, End: from + 1}
	n.queue(key.SelectionEvent(n.sel))
}

// point shows the cursor the thing under the mouse asks for.
func (n *nativeWindow) point() {
	id := uintptr(32512) // arrow
	switch n.router.Cursor() {
	case pointer.CursorPointer:
		id = 32649
	case pointer.CursorText:
		id = 32513
	case pointer.CursorGrab, pointer.CursorGrabbing:
		id = 32646
	}
	c, _, _ := procLoadCursor.Call(0, id)
	if c != n.cursor {
		n.cursor = c
		if n.over && n.pull == 0 {
			procSetCursor.Call(c)
		}
	}
}

func (n *nativeWindow) clipboard() {
	if n.router.ClipboardRequested() {
		if s, ok := readClipboard(); ok {
			n.queue(transfer.DataEvent{Type: "application/text", Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }})
		}
	}
	if _, b, ok := n.router.WriteClipboard(); ok {
		writeClipboard(string(b))
	}
}

func readClipboard() (string, bool) {
	if ok, _, _ := procOpenClipboard.Call(0); ok == 0 {
		return "", false
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboard.Call(13)
	if h == 0 {
		return "", false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(h)
	return windows.UTF16PtrToString((*uint16)(ptr(p))), true
}

func writeClipboard(s string) {
	u := windows.StringToUTF16(s)
	h, _, _ := procGlobalAlloc.Call(2, uintptr(len(u)*2))
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		return
	}
	copy(unsafe.Slice((*uint16)(ptr(p)), len(u)), u)
	procGlobalUnlock.Call(h)
	if ok, _, _ := procOpenClipboard.Call(0); ok == 0 {
		return
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	procSetClipboard.Call(13, h)
}

// ---- Size and place

// edgeCursors are the arrows for each edge and corner.
var edgeCursors = map[int]uintptr{10: 32644, 11: 32644, 12: 32645, 15: 32645, 13: 32642, 17: 32642, 14: 32643, 16: 32643}

func mouse() image.Point {
	var p [2]int32
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return image.Pt(int(p[0]), int(p[1]))
}

func trackMouse(hwnd uintptr, flags uint32) {
	track := struct {
		size, flags uint32
		hwnd        uintptr
		hover       uint32
	}{flags: flags, hwnd: hwnd}
	track.size = uint32(unsafe.Sizeof(track))
	procTrackMouse.Call(uintptr(unsafe.Pointer(&track)))
}

// gone notices that the mouse left without a word, as it can after a drag.
func (n *nativeWindow) gone() {
	u := n.u
	if !(n.over || u.over || u.onGlass || u.edge) || n.pull != 0 || n.carried || n.buttons != 0 {
		return
	}
	p := mouse()
	if at, _, _ := procWindowFromPoint.Call(uintptr(uint32(int32(p.X))) | uintptr(uint32(int32(p.Y)))<<32); at == n.hwnd.Load() {
		return
	}
	n.over, n.edgeSeen, u.over, u.onGlass, u.edge = false, false, false, false, false
	n.router.Queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
	u.moved = time.Now().Add(-1800 * time.Millisecond)
}

// lit has the mark in the camera's corner show that an edge is in reach.
func (n *nativeWindow) lit(on bool) {
	if n.u.edge != on {
		n.u.edge = on
		n.u.ask()
	}
}

// part tells Windows which edge is under the mouse. The cards' edges are the
// widget's, not the shadow's. The camera's own lower edge and corners count
// too, wherever its mark is drawn.
func (n *nativeWindow) part(p image.Point) uintptr {
	const client, through = 1, ^uintptr(0)
	if n.full {
		return client
	}
	p = p.Sub(n.at)
	dp := func(v float32) int { return int(v*n.scale + .5) }
	box := n.u.mainRect
	if n.u.aside && p.In(n.u.sideRect) {
		return client
	}
	out, in, corner := dp(8), dp(5), dp(20)
	near := n.u.camShown && p.In(n.u.camRect.Inset(-out))
	for _, r := range n.u.boxes {
		near = near || p.In(r.Inset(-out)) && r != n.u.sideRect
	}
	if !near {
		return through // the shadow isn't there to be clicked
	}
	grab := func(r image.Rectangle, top bool) uintptr {
		if !p.In(r.Inset(-out)) {
			return 0
		}
		l, r2, t, b := p.X-r.Min.X, r.Max.X-1-p.X, p.Y-r.Min.Y, r.Max.Y-1-p.Y
		left, right, up, down := l < in, r2 < in, t < in && top, b < in
		if n.u.camShown {
			// Near a corner, either edge means the corner.
			switch {
			case right && b < corner, down && r2 < corner, r2 < dp(26) && b < dp(26) && r2+b < dp(36):
				return 17
			case left && b < corner, down && l < corner:
				return 16
			case right && t < corner && top, up && r2 < corner:
				return 14
			case left && t < corner && top, up && l < corner:
				return 13
			case up:
				return 12
			case down:
				return 15
			}
		}
		switch {
		case left:
			return 10
		case right:
			return 11
		}
		return 0
	}
	if n.u.camShown {
		if e := grab(n.u.camRect, true); e != 0 {
			return e
		}
		if n.u.spot == spotRight || n.u.spot == spotLeft {
			return client
		}
	}
	if e := grab(box, !n.u.camShown); e != 0 {
		return e
	}
	return client
}

// carry keeps the window under the mouse that holds it.
func (n *nativeWindow) carry() {
	if at := n.carryAt.Add(mouse().Sub(n.carryFrom)); at != n.at {
		procSetWindowPos.Call(n.hwnd.Load(), 0, uintptr(at.X), uintptr(at.Y), 0, 0, 0x1|0x4|0x10)
	}
}

// stretch follows an edge being dragged. The picture keeps its shape, so its
// width says it all; the cards decide their height themselves.
func (n *nativeWindow) stretch(p image.Point) {
	d := p.Sub(n.pullFrom)
	x, y := float32(0), float32(0)
	switch n.pull {
	case 11, 14, 17:
		x = float32(d.X)
	case 10, 13, 16:
		x = -float32(d.X)
	}
	switch n.pull {
	case 15, 16, 17:
		y = float32(d.Y)
	case 12, 13, 14:
		y = -float32(d.Y)
	}
	k := n.u.ratio
	switch n.pull {
	case 12, 15:
		x = y * k
	case 13, 14, 16, 17: // along the diagonal, so the corner stays under the mouse
		x = (x*k + y) * k / (k*k + 1)
	}
	// It stops at the edges of the screen, unless it was beyond them already.
	_, in := n.monitor()
	box, most := n.pullMain.Inset(int(margin*n.scale)), maxWidth
	if left := n.pull == 10 || n.pull == 13 || n.pull == 16; left {
		most = min(most, int(float32(box.Max.X-in.Min.X-n.u.extra.left)/n.scale))
	} else {
		most = min(most, int(float32(in.Max.X-box.Min.X-n.u.extra.right)/n.scale))
	}
	if n.u.camShown {
		high := in.Max.Y - box.Min.Y - n.u.extra.below
		if n.pull >= 12 && n.pull <= 14 {
			high = box.Max.Y - in.Min.Y - n.u.extra.above
		}
		most = min(most, int(float32(high)*k/n.scale))
	}
	n.u.hub.mu.Lock()
	t := &n.u.tile
	t.Width = max(t.least(), min(max(most, n.pullWide), n.pullWide+int(x/n.scale)))
	n.u.hub.mu.Unlock()
	n.draw()
}

// sized remembers how wide the widget became, which is less than was asked
// for when the screen isn't tall enough.
func (n *nativeWindow) sized() {
	w := int(float32(n.u.anchor.Dx())/n.scale + .5)
	n.u.hub.mu.Lock()
	if w < n.u.tile.Width && n.u.camShown {
		n.u.tile.Width = max(n.u.tile.least(), w)
	}
	n.u.hub.mu.Unlock()
	n.settled()
	n.u.ask()
}

// settled remembers where the window ended up, and how wide.
func (n *nativeWindow) settled() {
	if n.full {
		return
	}
	var r rect
	procGetWindowRect.Call(n.hwnd.Load(), uintptr(unsafe.Pointer(&r)))
	n.at = image.Pt(int(r.left), int(r.top))
	n.restX, n.restY = n.main().X, n.main().Y
	at := []int{n.restX, n.restY}
	n.u.configure(func(t *tile) { t.Place = at })
	n.u.ask()
}
