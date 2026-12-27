//go:build windows || darwin

package main

import (
	"image"
	"io"
	"log"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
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
)

// A widget is a window without a frame or a background: only what is drawn is
// there, shadows and all, and the desktop shows everywhere else. This is what
// Windows and the Mac share; stage_windows.go and stage_darwin.go do the rest.
// Places and sizes are in pixels, from the top left of the desktop.
type stage struct {
	waiting atomic.Bool // a frame is on its way

	// The rest belongs to the window's own thread.
	u                  *ui
	router             input.Router
	ops                op.Ops
	gpu                *headless.Window
	gpuSize            image.Point
	shot               *image.RGBA
	at                 image.Point // the top left corner on the desktop
	size               image.Point
	scale              float32
	busy               bool // drawing right now
	last               time.Time
	timer              bool
	over               bool // the mouse is on it
	buttons            pointer.Buttons
	sel                key.Range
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
	failures           int
	frames             int
	restX, restY       int // where the person put it
}

var processStart = time.Now()

// setFull has the next frame fill the screen, or stop filling it.
func (n *nativeWindow) setFull(bool) { n.invalidate() }

func (n *nativeWindow) turnFull(on bool) {
	n.full = on
	if on {
		n.home = n.main()
		whole, _ := n.monitor()
		n.at = whole.Min
	} else {
		n.at, n.size, n.shift = n.home, image.Point{}, image.Point{}
	}
	n.draw()
	n.raise(on || n.u.config().OnTop) // above the taskbar while it fills the screen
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
	return n.placeFor(image.Pt(x, at.Y))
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

// release lets go of the graphics card while nothing shows.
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
		n.raise(n.raised || n.u.config().OnTop)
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

// paint renders the frame on the graphics card and hands it over.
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
	if n.at != n.u.origin {
		n.u.ask() // the glass should see what's behind it there
	}
	n.size = size
	return n.hand(size, place)
}

// flatten turns the graphics card's pixels into the ones a desktop wants.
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

// ---- The mouse and the keys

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

func (n *nativeWindow) pointer(k pointer.Kind, p image.Point) {
	n.queue(pointer.Event{Kind: k, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y)), Buttons: n.buttons, Time: n.clock(), Modifiers: modifiers()})
}

// typed puts words where the cursor is.
func (n *nativeWindow) typed(s string) {
	w := utf8.RuneCountInString(s)
	from, to := min(n.sel.Start, n.sel.End), max(n.sel.Start, n.sel.End)
	n.queue(key.EditEvent{Range: key.Range{Start: from, End: to}, Text: s})
	n.sel = key.Range{Start: from + w, End: from + w}
	n.queue(key.SelectionEvent(n.sel))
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

// gone notices that the mouse left without a word, as it can after a drag.
func (n *nativeWindow) gone() {
	u := n.u
	if !(n.over || u.over || u.onGlass || u.edge) || n.pull != 0 || n.carried || n.buttons != 0 {
		return
	}
	if n.underMouse() {
		return
	}
	n.over, u.over, u.onGlass, u.edge = false, false, false, false
	n.offEdge()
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

// ---- Size and place

// part says which edge is under the mouse, by the numbers Windows uses. The cards' edges are the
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
	if at := n.carryAt.Add(n.mouse().Sub(n.carryFrom)); at != n.at {
		n.moveTo(at)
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
	n.at = n.corner()
	n.restX, n.restY = n.main().X, n.main().Y
	at := n.placeFor(n.main())
	n.u.configure(func(t *tile) { t.Place = at })
	n.u.ask()
}
