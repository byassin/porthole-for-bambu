package main

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"gioui.org/f32"
)

// bench runs a widget without a window.
type bench struct {
	u   *ui
	r   input.Router
	ops op.Ops
	now time.Time
	max image.Point
	eng *engine
}

func newBench(t *testing.T, w tile, size image.Point) *bench {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	h := newHub()
	h.set.printers = []target{{"192.168.50.40", "S", "x"}}
	e := &engine{hub: h, t: h.set.printers[0], phase: phaseLive, job: sampleJob(), wake: make(chan struct{}, 1), jobWake: make(chan struct{}, 1)}
	e.pic = &picture{image.NewRGBA(image.Rect(0, 0, 640, 480))}
	u := newUI(h, w)
	u.eng.Store(e)
	h.uis = []*ui{u}
	b := &bench{u: u, now: time.Now(), max: size, eng: e}
	b.frame()
	b.frame()
	return b
}

func (b *bench) frame() image.Point {
	b.now = b.now.Add(300 * time.Millisecond)
	b.eng.picAt, b.eng.job.at = b.now, b.now
	b.ops.Reset()
	gtx := layout.Context{Ops: &b.ops, Now: b.now, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Source: b.r.Source(), Constraints: layout.Exact(b.max)}
	size := b.u.frame(gtx)
	b.r.Frame(&b.ops)
	return size
}

func (b *bench) mouse(k pointer.Kind, p image.Point) {
	e := pointer.Event{Kind: k, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y))}
	if k == pointer.Press || k == pointer.Drag {
		e.Buttons = pointer.ButtonPrimary
	}
	b.r.Queue(e)
	b.frame()
}

func (b *bench) click(p image.Point) {
	b.mouse(pointer.Move, p)
	b.mouse(pointer.Press, p)
	b.mouse(pointer.Release, p)
	b.frame()
}

func TestCameraKeepsItsShape(t *testing.T) {
	for _, size := range []int{small, middle, large} {
		for _, w := range []int{240, 400, 900, 1500} {
			for _, high := range []int{700, 1100, 2000} {
				b := newBench(t, tile{Printer: "S", Size: size, Width: w}, image.Pt(w+2*margin, high))
				r := b.u.camRect
				low := size == large && high == 700 // no room for all of it at any width
				if got, want := r.Dy(), r.Dx()*3/4; !low && (got < want-2 || got > want+2) || low && r.Dx() < min(w, 400) {
					t.Errorf("size %d, %d wide on a screen %d high: camera is %v", size, w, high, r.Size())
				}
				if s := b.frame(); s.Y > high && w > 400 {
					t.Errorf("size %d, %d wide: %d high on a screen of %d", size, w, s.Y, high)
				}
			}
		}
	}
}

func TestClickHidesButtons(t *testing.T) {
	b := newBench(t, tile{Printer: "S", Size: middle, Width: 400}, image.Pt(460, 1000))
	mid := image.Pt(230, 150)
	shown := func() bool { return b.u.eases["tools"].goal > 0 }
	b.mouse(pointer.Move, mid)
	b.frame()
	if !shown() {
		t.Fatal("no buttons with the mouse on the picture")
	}
	b.click(mid)
	if !b.u.config().Quiet || shown() {
		t.Error("a click should hide the buttons")
	}
	b.mouse(pointer.Move, mid.Add(image.Pt(9, 0)))
	if shown() {
		t.Error("moving the mouse shouldn't bring them back")
	}
	b.now = b.now.Add(time.Second)
	b.click(mid)
	if b.u.config().Quiet || !shown() {
		t.Error("another click should bring them back")
	}
	b.now = b.now.Add(time.Second)
	b.click(image.Pt(b.u.camRect.Min.X+230-30, b.u.camRect.Max.Y-15)) // the glass under the buttons
	if b.u.config().Quiet {
		t.Error("a click between the buttons isn't one on the picture")
	}
	// Two quick clicks fill the screen and change nothing else.
	b.now = b.now.Add(time.Second)
	b.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(230, 150)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(230, 150)},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(230, 150)},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(230, 150)})
	b.frame()
	if !b.u.full || b.u.config().Quiet {
		t.Errorf("after a double-click: full %v, hidden %v", b.u.full, b.u.config().Quiet)
	}
}

func TestSheetStandsBeside(t *testing.T) {
	b := newBench(t, tile{Printer: "S", Size: small, Width: 400}, image.Pt(460, 1000))
	was := b.u.mainRect.Size()
	open := func(r room) {
		b.u.show(sheetNone)
		b.frame()
		b.u.room = r
		b.u.show(sheetSettings)
		b.frame()
	}
	open(room{left: 900, right: 500, below: 2000, across: 1800})
	if !b.u.aside || b.u.side != sideRight || b.u.mainRect.Size() != was || b.u.sideRect.Min.X < b.u.mainRect.Max.X {
		t.Errorf("room on the right: %v %v beside %v", b.u.side, b.u.sideRect, b.u.mainRect)
	}
	open(room{left: 900, right: 100, above: 500, below: 400, across: 1400})
	if b.u.side != sideLeft || b.u.sideRect.Max.X > b.u.mainRect.Min.X || b.u.mainRect.Size() != was {
		t.Errorf("room on the left: %v %v beside %v", b.u.side, b.u.sideRect, b.u.mainRect)
	}
	if low := b.u.sideRect.Max.Y - b.u.mainRect.Min.Y; low > 400 {
		t.Errorf("the sheet reaches %d below a widget with 400 to spare", low)
	}
	open(room{left: 100, right: 100, below: 900, across: 600})
	if b.u.aside {
		t.Error("no room at either side, but it isn't under the camera")
	}
}
