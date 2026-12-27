package main

/*
#include <stdlib.h>
#include "mac_darwin.h"
*/
import "C"

import (
	"errors"
	"image"
	"math"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// On the Mac every widget lives on the main thread, as AppKit wants it. Its
// picture becomes the contents of the window's layer. AppKit counts in points
// and from the bottom; mac_darwin.m turns that into points from the top, and
// here a widget's scale turns those into pixels.
type nativeWindow struct {
	stage
	win     atomic.Uintptr
	shows   atomic.Bool // on the screen, as far as AppKit has told us
	focused atomic.Bool
	bits    []byte
	ticker  *time.Timer
	ignores bool // clicks go through it, to what's under its shadow
	cursor  int
}

var stages []*nativeWindow // the main thread's

func init() { runtime.LockOSThread() } // so main has the main thread

func (h *hub) run() {
	C.macStart()
	h.start()
	for _, t := range h.settings().Widgets {
		u := h.open(t)
		u.native.open(u)
	}
	C.macRun()
}

func leave() { os.Exit(0) }

// ---- The main thread

var mainCalls struct {
	sync.Mutex
	list []func()
}

func onMain(f func()) {
	mainCalls.Lock()
	mainCalls.list = append(mainCalls.list, f)
	mainCalls.Unlock()
	C.macNudge()
}

// goCalls runs one of what's waiting: the mouse and the keys get their turn
// in between.
//
//export goCalls
func goCalls() {
	mainCalls.Lock()
	var f func()
	if len(mainCalls.list) > 0 {
		f = mainCalls.list[0]
		mainCalls.list = slices.Delete(mainCalls.list, 0, 1)
	}
	mainCalls.Unlock()
	if f != nil {
		f()
	}
}

func stageOf(win C.uintptr_t) *nativeWindow {
	for _, n := range stages {
		if n.win.Load() == uintptr(win) {
			return n
		}
	}
	return nil
}

func yes(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// ---- Asked for from any thread

func (n *nativeWindow) open(u *ui) {
	n.u = u
	onMain(n.create)
}

func (n *nativeWindow) create() {
	t := n.u.config()
	x, y := C.double(0), C.double(0)
	if len(t.Place) >= 2 {
		x, y = C.double(t.Place[0]), C.double(t.Place[1])
	}
	win := C.macWindow(x, y, yes(len(t.Place) >= 2), yes(t.OnTop))
	n.win.Store(uintptr(win))
	stages = append(stages, n)
	n.scale = float32(C.macScale(win))
	_, in := n.monitor()
	w := int(float32(t.Width+2*margin) * n.scale)
	if len(t.Place) >= 2 {
		n.at = image.Pt(int(float32(t.Place[0])*n.scale), int(float32(t.Place[1])*n.scale))
	} else { // near the right edge, where widgets live
		n.at = image.Pt(in.Max.X-w, in.Min.Y+in.Dy()/12)
	}
	n.at.X = max(in.Min.X-w/3, min(in.Max.X-w*2/3, n.at.X)) // never lost beyond the edge of a screen
	n.at.Y = max(in.Min.Y-int(margin*n.scale), min(in.Max.Y-int(200*n.scale), n.at.Y))
	n.size = image.Pt(1, 1)
	n.restX, n.restY = n.at.X, n.at.Y
	n.draw()
	C.macShow(win)
	n.shows.Store(true)
	n.u.ask()
}

func (n *nativeWindow) handle() C.uintptr_t { return C.uintptr_t(n.win.Load()) }

// do runs f on the main thread, if the window is still there by then.
func (n *nativeWindow) do(f func()) {
	onMain(func() {
		if n.win.Load() != 0 {
			f()
		}
	})
}

func (n *nativeWindow) invalidate() {
	if n.win.Load() != 0 && !n.waiting.Swap(true) {
		n.do(n.frame)
	}
}

func (n *nativeWindow) frame() {
	switch {
	case n.pull != 0:
		n.waiting.Store(false) // the edge draws as it goes
	case time.Since(n.last) < 9*time.Millisecond && !n.timer:
		n.wake(0)
	default:
		n.draw()
	}
}

// wake asks for a frame after d, but never so soon that nobody could see it.
func (n *nativeWindow) wake(d time.Duration) {
	d = max(time.Millisecond, max(d, 15*time.Millisecond)-time.Since(n.last))
	n.timer = true
	if n.ticker == nil {
		n.ticker = time.AfterFunc(d, func() {
			n.do(func() {
				n.timer = false
				n.draw()
			})
		})
		return
	}
	n.ticker.Reset(d)
}

func (n *nativeWindow) hidden() bool  { return !n.shows.Load() }
func (n *nativeWindow) inFront() bool { return n.focused.Load() && !n.hidden() }
func (n *nativeWindow) canHide() bool { return true }

func (n *nativeWindow) show() {
	n.do(func() {
		n.shows.Store(true)
		n.draw()
		C.macShow(n.handle())
	})
}

func (n *nativeWindow) hide() {
	n.do(func() {
		n.shows.Store(false)
		C.macHide(n.handle())
		n.release()
	})
}

func (n *nativeWindow) minimise() { n.do(func() { C.macMinimise(n.handle()) }) }

func (n *nativeWindow) close() {
	n.do(func() {
		win := n.handle()
		n.win.Store(0)
		n.shows.Store(false)
		stages = slices.DeleteFunc(stages, func(o *nativeWindow) bool { return o == n })
		n.release()
		C.macClose(win)
	})
}

func (n *nativeWindow) setOnTop(on bool) { n.do(func() { n.raise(on) }) }

// raise puts it above the other windows, or among them.
func (n *nativeWindow) raise(on bool) { C.macLevel(n.handle(), yes(on), yes(n.full)) }

// drag lets the mouse carry the window.
func (n *nativeWindow) drag() {
	n.do(func() {
		n.queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
		if n.buttons == 0 { // let go already
			return
		}
		n.buttons = 0
		n.carried, n.carryFrom, n.carryAt = true, n.pressed, n.at
		n.carry()
	})
}

// ---- Places

func (n *nativeWindow) px(v C.double) int { return int(math.Round(float64(v) * float64(n.scale))) }

func (n *nativeWindow) monitor() (whole, inside image.Rectangle) {
	var r [8]C.double
	C.macScreen(n.handle(), &r[0])
	return image.Rect(n.px(r[0]), n.px(r[1]), n.px(r[0]+r[2]), n.px(r[1]+r[3])),
		image.Rect(n.px(r[4]), n.px(r[5]), n.px(r[4]+r[6]), n.px(r[5]+r[7]))
}

func (n *nativeWindow) mouse() image.Point {
	var x, y C.double
	C.macMouse(&x, &y)
	return image.Pt(n.px(x), n.px(y))
}

func (n *nativeWindow) points(v int) C.double {
	return C.double(math.Round(float64(v) / float64(n.scale)))
}

func (n *nativeWindow) moveTo(at image.Point) {
	n.at = at
	C.macMove(n.handle(), n.points(at.X), n.points(at.Y))
	n.u.ask()
}

func (n *nativeWindow) corner() image.Point {
	var x, y C.double
	C.macCorner(n.handle(), &x, &y)
	return image.Pt(n.px(x), n.px(y))
}

// placeFor is how a place is remembered: in points, which mean the same on
// every screen.
func (n *nativeWindow) placeFor(at image.Point) []int {
	return []int{int(n.points(at.X)), int(n.points(at.Y))}
}

func (n *nativeWindow) underMouse() bool { return C.macUnderMouse(n.handle()) != 0 }
func (n *nativeWindow) offEdge()         {}

// hand gives the picture to the window's layer, and the window its place.
func (n *nativeWindow) hand(size image.Point, place bool) error {
	if need := size.X * size.Y * 4; len(n.bits) != need {
		n.bits = make([]byte, need)
	}
	flatten(n.bits, n.shot.Pix, size.X, size.Y, n.shot.Stride)
	if C.macPicture(n.handle(), unsafe.Pointer(&n.bits[0]), C.int(size.X), C.int(size.Y), C.double(n.scale),
		yes(place), n.points(n.at.X), n.points(n.at.Y)) == 0 {
		return errors.New("no picture for the window")
	}
	return nil
}

// ---- What the Mac tells us

const (
	macMoved = iota
	macLeft
	macPressed
	macReleased
)

//export goMouse
func goMouse(win C.uintptr_t, kind C.int, x, y C.double, button, mods C.int) {
	n := stageOf(win)
	if n == nil {
		return
	}
	held = modifiersOf(mods)
	p := image.Pt(n.px(x), n.px(y))
	switch kind {
	case macMoved:
		switch {
		case n.pull != 0:
			n.stretch(n.mouse())
			return
		case n.carried:
			n.carry()
			return
		}
		if n.buttons == 0 && n.through() {
			return
		}
		edge := n.part(p.Add(n.at)) >= 10 && n.buttons == 0
		n.over = true
		n.lit(edge)
		n.pointer(pointer.Move, p)
		n.point()
	case macLeft:
		n.over = false
		if n.buttons == 0 && n.pull == 0 && !n.carried {
			n.away()
		}
	case macPressed:
		b := buttonOf(button)
		if at := n.part(p.Add(n.at)); at >= 10 && at <= 17 && b == pointer.ButtonPrimary && n.buttons == 0 {
			n.pull, n.pullFrom, n.pullWide = at, p.Add(n.at), n.u.config().Width
			n.pullMain = image.Rectangle{Min: n.main(), Max: n.main().Add(n.mainSize)}
			return
		}
		n.buttons |= b
		n.pressed = p.Add(n.at)
		n.pointer(pointer.Press, p)
	case macReleased:
		b := buttonOf(button)
		if n.pull != 0 {
			n.stretch(n.mouse()) // the last bit may not have come as a move
			n.pull = 0
			n.sized()
			return
		}
		if n.carried {
			n.carry()
			n.carried = false
			n.settled()
			return
		}
		n.buttons &^= b
		n.pointer(pointer.Release, p)
		if b == pointer.ButtonSecondary {
			C.macMenu(win)
		}
	}
}

func buttonOf(b C.int) pointer.Buttons {
	switch b {
	case 0:
		return pointer.ButtonPrimary
	case 1:
		return pointer.ButtonSecondary
	}
	return pointer.ButtonTertiary
}

func (n *nativeWindow) away() {
	n.queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
	n.u.moved = time.Now().Add(-1800 * time.Millisecond)
	n.lit(false)
	n.u.ask()
}

// through lets clicks on the shadow go to what's under it. While they do, the
// window hears nothing of the mouse, so it looks for itself now and then
// until the mouse has come back or gone.
func (n *nativeWindow) through() bool {
	p := n.mouse()
	on := p.In(image.Rectangle{Min: n.at, Max: n.at.Add(n.size)}) && n.part(p) == ^uintptr(0)
	if on != n.ignores {
		n.ignores = on
		C.macIgnore(n.handle(), yes(on))
		if on && n.over {
			n.over = false
			n.away()
		}
	}
	if on {
		time.AfterFunc(50*time.Millisecond, func() { n.do(func() { n.through() }) })
	}
	return on
}

//export goScroll
func goScroll(win C.uintptr_t, x, y, by C.double, mods C.int) {
	if n := stageOf(win); n != nil {
		held = modifiersOf(mods)
		n.queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Buttons: n.buttons, Time: n.clock(), Modifiers: held,
			Position: f32.Pt(float32(n.px(x)), float32(n.px(y))), Scroll: f32.Pt(0, float32(by))})
	}
}

// held is which modifier keys were down at the last event.
var held key.Modifiers

func modifiers() key.Modifiers { return held }

func modifiersOf(m C.int) (k key.Modifiers) {
	for i, o := range []key.Modifiers{key.ModShift, key.ModCtrl, key.ModAlt, key.ModCommand} {
		if m&(1<<i) != 0 {
			k |= o
		}
	}
	return
}

var keyNames = map[C.int]key.Name{
	36: key.NameReturn, 76: key.NameReturn, 48: key.NameTab, 49: key.NameSpace, 51: key.NameDeleteBackward, 53: key.NameEscape,
	117: key.NameDeleteForward, 123: key.NameLeftArrow, 124: key.NameRightArrow, 125: key.NameDownArrow, 126: key.NameUpArrow,
	115: key.NameHome, 119: key.NameEnd, 116: key.NamePageUp, 121: key.NamePageDown, 103: key.NameF11,
}

//export goKey
func goKey(win C.uintptr_t, code, letter, mods, down C.int, text *C.char) {
	n := stageOf(win)
	if n == nil {
		return
	}
	held = modifiersOf(mods)
	name, ok := keyNames[code]
	if !ok && letter > 0x20 && letter < 0x7F {
		if letter >= 'a' && letter <= 'z' {
			letter -= 'a' - 'A'
		}
		name = key.Name(rune(letter))
	}
	if name == key.NameTab && down != 0 {
		if held == key.ModShift {
			n.router.MoveFocus(key.FocusBackward)
		} else if held == 0 {
			n.router.MoveFocus(key.FocusForward)
		}
		n.u.ask()
		return
	}
	if name != "" {
		e := key.Event{Name: name, Modifiers: held, State: key.Release}
		if down != 0 {
			e.State = key.Press
		}
		n.queue(e)
	}
	if text != nil {
		if s := C.GoString(text); s != "" {
			n.typed(s)
		}
	}
}

//export goFocus
func goFocus(win C.uintptr_t, on C.int) {
	if n := stageOf(win); n != nil {
		n.focused.Store(on != 0)
		n.queue(key.FocusEvent{Focus: on != 0})
	}
}

// goShown hears that a widget went to the Dock or came back from it.
//
//export goShown
func goShown(win C.uintptr_t, on C.int) {
	if n := stageOf(win); n != nil {
		n.shows.Store(on != 0)
		if on != 0 {
			n.u.ask()
		} else {
			n.release()
		}
	}
}

// goScale hears that a widget moved to a screen of another sharpness.
//
//export goScale
func goScale(win C.uintptr_t) {
	n := stageOf(win)
	if n == nil {
		return
	}
	old, now := n.scale, float32(C.macScale(win))
	if old == now {
		return
	}
	n.scale = now
	k := func(p image.Point) image.Point {
		return image.Pt(int(float32(p.X)*now/old), int(float32(p.Y)*now/old))
	}
	n.at, n.shift, n.mainSize, n.home = n.corner(), k(n.shift), k(n.mainSize), k(n.home)
	n.size, n.restX, n.restY = image.Point{}, n.main().X, n.main().Y
	if n.carried { // keep it under the mouse
		n.carryFrom, n.carryAt = n.mouse(), n.at
	}
	n.u.ask()
}

//export goScreens
func goScreens() { // the wallpaper or the screens may have changed
	for _, n := range stages {
		n.u.desk.again()
		n.u.ask()
	}
}

//export goClose
func goClose(win C.uintptr_t) {
	n := stageOf(win)
	if n == nil {
		return
	}
	if len(n.u.hub.settings().printers) == 0 {
		go n.u.hub.quit()
		return
	}
	n.hide()
	go n.u.hub.stepAside()
}

// ---- The cursor and the clipboard

// point shows the cursor the thing under the mouse asks for.
func (n *nativeWindow) point() {
	id := 0
	switch n.router.Cursor() {
	case pointer.CursorPointer:
		id = 1
	case pointer.CursorText:
		id = 2
	case pointer.CursorGrab, pointer.CursorGrabbing:
		id = 3
	}
	if n.over && n.buttons == 0 && n.pull == 0 {
		if e := n.part(n.mouse()); e >= 10 && e <= 17 {
			id = int(e)
		}
	}
	if n.pull != 0 {
		id = int(n.pull)
	}
	if id != n.cursor || id >= 10 {
		n.cursor = id
		if n.over || n.pull != 0 {
			C.macCursor(C.int(id))
		}
	}
}

func readClipboard() (string, bool) {
	s := C.macPaste()
	if s == nil {
		return "", false
	}
	defer C.free(unsafe.Pointer(s))
	return C.GoString(s), true
}

func writeClipboard(s string) {
	c := C.CString(s)
	defer C.free(unsafe.Pointer(c))
	C.macCopy(c)
}
