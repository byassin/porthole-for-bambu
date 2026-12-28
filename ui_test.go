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
	h.set.printers = []target{{"192.168.50.40", "S", "x", ""}}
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

func TestViewsHoldStill(t *testing.T) {
	for name, free := range map[string]room{
		"below": {left: 700, right: 700, above: 100, below: 1400, across: 1800},
		"above": {left: 700, right: 700, above: 900, below: 400, across: 1800},
		"right": {left: 200, right: 700, above: 300, below: 500, across: 1300},
		"left":  {left: 900, right: 50, above: 300, below: 500, across: 1350},
	} {
		b := newBench(t, tile{Printer: "S", Size: small, Width: 400}, image.Pt(460, 1500))
		b.u.room = free
		b.frame()
		b.frame()
		// The mouse stays where it is on the screen while the window grows around it.
		stay := image.Point{}
		mouse := func(k pointer.Kind) { b.mouse(k, stay.Add(b.u.shift)) }
		cam := b.u.camRect.Sub(b.u.shift)
		stay = image.Pt((cam.Min.X+cam.Max.X)/2, cam.Max.Y-14-22)
		for !b.u.infoKey.Hovered() {
			if stay.X++; stay.X > cam.Max.X {
				t.Fatal("no key for the views")
			}
			mouse(pointer.Move)
		}
		stay.X += 9 // well inside it
		for i := 1; i <= 7; i++ {
			mouse(pointer.Press)
			mouse(pointer.Release)
			for range 3 {
				b.frame()
				if now := b.u.camRect.Sub(b.u.shift); now != cam {
					t.Fatalf("%s: the camera went from %v to %v", name, cam, now)
				}
				all := b.u.mainRect.Sub(b.u.shift).Sub(cam.Min)
				if all.Min.X < -free.left || all.Min.Y < -free.above || all.Max.X > cam.Dx()+free.right || all.Max.Y > free.below {
					t.Fatalf("%s: %v is beyond the screen", name, all)
				}
			}
			if got := b.u.config().Size; got != i%3 || b.u.full || b.u.open != sheetNone {
				t.Fatalf("%s: after %d clicks in one place: size %d, full %v, sheet %v", name, i, got, b.u.full, b.u.open)
			}
		}
		for i := range 3 { // and so does Settings beside it
			b.u.configure(func(t *tile) { t.Size = i })
			b.u.show(sheetSettings)
			b.frame()
			b.frame()
			if i == 0 {
				cam = b.u.sideRect.Sub(b.u.shift)
			} else if now := b.u.sideRect.Sub(b.u.shift); now.Min != cam.Min {
				t.Errorf("%s: settings went from %v to %v", name, cam, now)
			}
			b.u.show(sheetNone)
		}
	}
}

func TestZoomKeyStays(t *testing.T) {
	b := newBench(t, tile{Printer: "S", Size: small, Width: 400}, image.Pt(460, 1500))
	p := image.Pt(b.u.camRect.Min.X, b.u.camRect.Max.Y-36)
	for !b.u.inKey.Hovered() && p.X < 460 {
		p.X++
		b.mouse(pointer.Move, p)
	}
	last := float32(1)
	for range 4 {
		b.click(p)
		if b.u.zoom <= last {
			t.Fatalf("zoom %v after %v", b.u.zoom, last)
		}
		last = b.u.zoom
	}
}

func TestTwinsAreRemovedOnce(t *testing.T) {
	list := []tile{{Printer: "A", Size: middle, Blind: true}, {Printer: "A", Size: large}, {Printer: "B", Size: small, Blind: true}, {Printer: "A", Size: large, Blind: true}}
	got := withoutTwins(list)
	if len(got) != 2 || got[0].Blind || got[1].Printer != "B" || len(list) != 4 || !list[0].Blind {
		t.Errorf("left with %v", got)
	}
}
