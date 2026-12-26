package main

import (
	"bytes"
	_ "embed"
	"errors"
	"image"
	_ "image/png"
	"log"
	"math"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

//go:embed assets/Inter-Regular.otf
var interRegular []byte

//go:embed assets/Inter-SemiBold.otf
var interSemiBold []byte

//go:embed assets/mark.png
var markPNG []byte

const maxZoom = 8

type ui struct {
	win    *app.Window
	th     *material.Theme
	eng    *engine
	native nativeWindow
	asked  atomic.Bool
	leave  atomic.Bool // quitting for real, not just closing the window

	mark, ambient, soft paint.ImageOp
	softOK              bool
	shown               *picture
	shownOp             paint.ImageOp
	scale               float32   // picture to window
	off                 f32.Point // where its top left corner lands

	zoom     float32
	pan      f32.Point // from the middle, in window pixels
	last     f32.Point
	dragging bool
	click    time.Time
	clickAt  f32.Point

	area, paneTag int // pointer tags
	moved         time.Time
	mode          app.WindowMode
	ratio         float32
	onTop         bool
	eases         map[any]*easing
	settings      bool // the settings pane is open

	code, addr                                      widget.Editor
	watchBtn, cancelBtn, manualBtn, otherBtn        widget.Clickable
	topKey, fitKey, shapeKey, infoKey, fullKey      widget.Clickable
	inKey, outKey, gearKey, resetKey                widget.Clickable
	alertsRow, keepRow, changeRow, quitRow, doneBtn widget.Clickable
	retryBtn, helpChangeBtn                         widget.Clickable
	picks                                           []widget.Clickable
	picked                                          target
	manual, focused, wasSetup, refused              bool
	hint                                            string
	infoList, setList                               widget.List
	liveCtx                                         layout.Context
}

var ic = map[string]*widget.Icon{}

func loadIcon(name string, data []byte) {
	i, err := widget.NewIcon(data)
	if err != nil {
		log.Fatal(name, err)
	}
	ic[name] = i
}

func newUI() *ui {
	u := &ui{win: new(app.Window), zoom: 1, eases: map[any]*easing{}}
	u.eng = newEngine(func() {
		// One request at a time: on a slow PC pictures are skipped, never queued up.
		if !u.asked.Swap(true) {
			u.win.Invalidate()
		}
	})
	u.onTop = u.eng.set.OnTop
	u.win.Option(app.Title(appName), app.Size(960, 720), app.MinSize(360, 300))

	var faces []font.FontFace
	for _, f := range []struct {
		data   []byte
		weight font.Weight
	}{{interRegular, font.Normal}, {interSemiBold, font.SemiBold}} {
		face, err := opentype.Parse(f.data)
		if err != nil {
			log.Fatal(err)
		}
		faces = append(faces, font.FontFace{Font: font.Font{Typeface: "Inter", Weight: f.weight}, Face: face})
	}
	u.th = material.NewTheme()
	u.th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	u.th.Face = "Inter"
	u.th.Palette = material.Palette{Bg: night, Fg: paper, ContrastBg: leaf, ContrastFg: paper}

	img, _, err := image.Decode(bytes.NewReader(markPNG))
	if err != nil {
		log.Fatal(err)
	}
	u.mark = paint.NewImageOp(img)
	u.ambient = paint.NewImageOp(ambient())
	u.ambient.Filter = paint.FilterLinear
	for n, d := range map[string][]byte{
		"top": icons.ActionFlipToFront, "fit": icons.MapsZoomOutMap, "shape": icons.ActionAspectRatio,
		"info": icons.ActionDashboard, "full": icons.NavigationFullscreen, "unfull": icons.NavigationFullscreenExit,
		"in": icons.ActionZoomIn, "out": icons.ActionZoomOut, "gear": icons.ActionSettings, "clock": icons.ActionSchedule,
		"flame": icons.SocialWhatsHot, "warn": icons.AlertWarning, "check": icons.NavigationCheck,
	} {
		loadIcon(n, d)
	}
	u.code = widget.Editor{SingleLine: true, Submit: true, MaxLen: 32}
	u.addr = widget.Editor{SingleLine: true, Submit: true, MaxLen: 64}
	u.infoList.Axis, u.setList.Axis = layout.Vertical, layout.Vertical
	return u
}

func (u *ui) loop() error {
	set := u.eng.set
	u.eng.tray.start(trayHooks{
		open:   u.native.show,
		toggle: u.native.toggle,
		quit:   u.quit,
		leaving: func() {
			u.leave.Store(true)
			u.eng.glance(true)
		},
		options: func() (bool, bool) {
			u.eng.mu.Lock()
			defer u.eng.mu.Unlock()
			return !u.eng.set.AlertsOff, u.eng.set.KeepAlive
		},
		flip: func(id int) {
			if id == menuAlerts {
				u.eng.option(func(s *settings) { s.AlertsOff = !s.AlertsOff })
			} else {
				u.eng.option(func(s *settings) { s.KeepAlive = !s.KeepAlive })
			}
		},
	})
	u.eng.start()
	go u.lookOut()

	var ops op.Ops
	for {
		switch e := u.win.Event().(type) {
		case app.ViewEvent:
			u.native.attach(e, set.Place, set.Max, set.OnTop)
		case app.ConfigEvent:
			if u.mode == app.Fullscreen && e.Config.Mode == app.Windowed {
				u.native.resettle()
				go u.native.setOnTop(u.onTop)
			}
			u.mode = e.Config.Mode
		case *app.ClosingEvent:
			// With a printer to follow, closing only hides the window: the tray
			// icon stays, and so do alerts. Quit is in the tray and in Settings.
			if !u.leave.Load() && u.eng.busyWithPrinter() && u.native.canHide() {
				e.Abort()
				go u.stepAside()
			}
		case app.DestroyEvent:
			u.eng.tray.stop()
			if !u.leave.Swap(true) {
				u.eng.glance(true)
				time.Sleep(150 * time.Millisecond)
			}
			return e.Err
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			u.frame(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// lookOut notes twice a second whether the window can be seen and where it is.
func (u *ui) lookOut() {
	var before []int
	for range time.Tick(500 * time.Millisecond) {
		if hidden := u.native.hidden(); !u.leave.Load() {
			u.eng.glance(hidden)
		}
		if at, max, ok := u.native.place(); ok {
			if before != nil && equal(before, at) { // settled, not mid-drag
				u.eng.keep(at, max)
			}
			before = at
		}
	}
}

func equal(a, b []int) bool {
	for i := range a {
		if i >= len(b) || a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

func (u *ui) stepAside() {
	u.native.hide()
	u.eng.mu.Lock()
	told := u.eng.set.TrayTold
	u.eng.mu.Unlock()
	if !told {
		u.eng.option(func(s *settings) { s.TrayTold = true })
		u.eng.tray.notify(alert{title: "Porthole is still here", body: trayWords})
	}
}

func (u *ui) quit() {
	u.leave.Store(true)
	u.eng.glance(true)
	time.Sleep(150 * time.Millisecond) // let the printer hear goodbye
	u.eng.tray.stop()
	u.native.close()
}

func (u *ui) frame(gtx layout.Context) {
	u.asked.Store(false)
	v := u.eng.view()
	u.input(gtx, v)
	win := gtx.Constraints.Max

	// The whole window listens for the mouse, under every pane.
	area := clip.Rect{Max: win}.Push(gtx.Ops)
	event.Op(gtx.Ops, &u.area)
	if u.zoom > 1 {
		pointer.CursorGrab.Add(gtx.Ops)
	}
	area.Pop()

	if v.setup != u.wasSetup {
		u.wasSetup, u.focused, u.moved = v.setup, false, gtx.Now
		u.hint, u.settings, u.setList.Position = "", false, layout.Position{}
		if !v.setup {
			u.code.SetText("")
		}
	}
	// A refused code is marked, so typing replaces it.
	refused := errors.Is(v.failed, errCode) || v.phase == phaseCode && !v.choosing
	if refused && !u.refused {
		u.code.SetCaret(u.code.Len(), 0)
	}
	u.refused = refused
	stale := gtx.Now.Sub(v.picAt)
	if v.pic != nil {
		u.prepare(v.pic, win, v.set.Fill)
		u.video(gtx, v.phase == phaseLive && stale < picFresh, v.setup || u.settings)
		if v.phase == phaseLive {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)}) // to notice if pictures stop
		}
	} else {
		u.shown = nil
		u.room(gtx.Ops, win)
	}
	if v.setup {
		u.setup(gtx, v)
		return
	}
	u.head(gtx, v, stale)
	switch {
	case u.settings:
		u.options(gtx, v)
	case v.phase == phaseLive || v.phase == phaseOpening:
	default:
		u.help(gtx, v)
	}
	if v.set.Details && !u.settings && (v.phase == phaseLive || v.pic != nil && win.X > gtx.Dp(820)) {
		u.details(gtx, v)
	}
	if !u.settings {
		if v.pic == nil {
			u.moved = gtx.Now // nothing to cover, so the way to Settings stays in sight
		}
		u.dock(gtx, v)
	}
}

// prepare works out where the picture goes: fitted or filling, zoomed, panned.
func (u *ui) prepare(p *picture, win image.Point, fill bool) {
	if p != u.shown {
		u.shown = p
		u.shownOp = paint.NewImageOp(p.img)
		u.shownOp.Filter = paint.FilterLinear
		u.soft = paint.NewImageOp(soften(p.img))
		u.soft.Filter = paint.FilterLinear
		u.softOK = true
	}
	in := p.img.Rect.Size()
	if r := float32(in.X) / float32(in.Y); r != u.ratio {
		u.ratio = r
		u.shape()
	}
	kx, ky := float32(win.X)/float32(in.X), float32(win.Y)/float32(in.Y)
	base := min(kx, ky)
	if fill {
		base = max(kx, ky)
	}
	u.scale = base * u.zoom
	w, h := float32(in.X)*u.scale, float32(in.Y)*u.scale
	limit := func(v, over float32) float32 {
		over = max(0, over/2)
		return max(-over, min(over, v))
	}
	u.pan = f32.Pt(limit(u.pan.X, w-float32(win.X)), limit(u.pan.Y, h-float32(win.Y)))
	u.off = f32.Pt((float32(win.X)-w)/2+u.pan.X, (float32(win.Y)-h)/2+u.pan.Y)
}

// zoomTo changes the zoom and keeps the point under the pointer where it is.
func (u *ui) zoomTo(z float32, at f32.Point, win image.Point) {
	z = max(1, min(maxZoom, z))
	mid := f32.Pt(float32(win.X)/2, float32(win.Y)/2)
	d := at.Sub(mid)
	u.pan = d.Sub(d.Sub(u.pan).Mul(z / u.zoom))
	u.zoom = z
	if z == 1 {
		u.pan = f32.Point{}
	}
}

func (u *ui) video(gtx layout.Context, live, covered bool) {
	u.room(gtx.Ops, gtx.Constraints.Max)
	paint.Fill(gtx.Ops, rgba{0x06, 0x08, 0x0A, 0xD8})
	k := f32.Pt(u.scale, u.scale)
	if covered {
		u.behind(gtx.Ops, gtx.Constraints.Max)
		paint.Fill(gtx.Ops, rgba{A: 0x50})
		return
	}
	u.stretch(gtx.Ops, u.shownOp, k, u.off)
	if veil := u.ease(gtx, "veil", map[bool]float32{false: 1}[live]); veil > 0 {
		paint.Fill(gtx.Ops, rgba{0x08, 0x0B, 0x0E, uint8(0x9C * veil)})
	}
}

func (u *ui) input(gtx layout.Context, v view) {
	win := gtx.Constraints.Max
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &u.area, Kinds: pointer.Move | pointer.Press | pointer.Drag | pointer.Release |
			pointer.Cancel | pointer.Enter | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1e6, Max: 1e6}})
		if !ok {
			break
		}
		p, ok := e.(pointer.Event)
		if !ok {
			continue
		}
		u.moved = gtx.Now
		if v.setup || v.pic == nil {
			continue
		}
		switch p.Kind {
		case pointer.Scroll:
			if p.Scroll.Y != 0 {
				step := max(-1.5, min(1.5, -p.Scroll.Y/80))
				u.zoomTo(u.zoom*float32(math.Pow(1.25, float64(step))), p.Position, win)
			}
		case pointer.Press:
			if u.settings {
				u.settings = false
				break
			}
			if !p.Buttons.Contain(pointer.ButtonPrimary) {
				break
			}
			d := p.Position.Sub(u.clickAt)
			if gtx.Now.Sub(u.click) < 400*time.Millisecond && d.X*d.X+d.Y*d.Y < 100 {
				u.fullscreen()
				u.click = time.Time{}
				break
			}
			u.click, u.clickAt = gtx.Now, p.Position
			u.dragging, u.last = true, p.Position
		case pointer.Drag:
			if u.dragging {
				u.pan = u.pan.Add(p.Position.Sub(u.last))
				u.last = p.Position
			}
		case pointer.Release, pointer.Cancel:
			u.dragging = false
		}
	}
	for { // glass keeps its clicks, and the dock stays while the mouse is on it
		if _, ok := gtx.Event(pointer.Filter{Target: &u.paneTag, Kinds: pointer.Press | pointer.Move | pointer.Enter}); !ok {
			break
		}
		u.moved = gtx.Now
	}
	filters := []event.Filter{key.Filter{Name: key.NameF11}, key.Filter{Name: key.NameEscape}}
	if !v.setup {
		for _, n := range []key.Name{"F", "T", "I", "L", "0", "+", "=", "-"} {
			filters = append(filters, key.Filter{Name: n, Optional: key.ModShift})
		}
	}
	mid := f32.Pt(float32(win.X)/2, float32(win.Y)/2)
	for {
		e, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		k, ok := e.(key.Event)
		if !ok || k.State != key.Press {
			continue
		}
		switch k.Name {
		case key.NameF11, "F":
			u.fullscreen()
		case key.NameEscape:
			switch {
			case v.choosing:
				u.eng.back()
			case u.settings:
				u.settings = false
			case u.mode == app.Fullscreen:
				u.fullscreen()
			}
		case "T":
			u.toggleTop()
		case "I":
			u.eng.option(func(s *settings) { s.Details = !s.Details })
		case "L":
			u.toggleFill()
		case "0":
			u.zoomTo(1, mid, win)
		case "+", "=":
			u.zoomTo(u.zoom*1.25, mid, win)
		case "-":
			u.zoomTo(u.zoom/1.25, mid, win)
		}
	}
	did := func(b *widget.Clickable, f func()) {
		if b.Clicked(gtx) {
			u.moved = gtx.Now
			f()
		}
	}
	did(&u.topKey, u.toggleTop)
	did(&u.fitKey, u.toggleFill)
	did(&u.shapeKey, func() {
		u.eng.option(func(s *settings) { s.LockShape = !s.LockShape })
		u.shape()
	})
	did(&u.infoKey, func() { u.eng.option(func(s *settings) { s.Details = !s.Details }) })
	did(&u.fullKey, u.fullscreen)
	did(&u.inKey, func() { u.zoomTo(u.zoom*1.25, mid, win) })
	did(&u.outKey, func() { u.zoomTo(u.zoom/1.25, mid, win) })
	did(&u.resetKey, func() { u.zoomTo(1, mid, win) })
	did(&u.gearKey, func() { u.settings, u.setList.Position = !u.settings, layout.Position{} })
	did(&u.doneBtn, func() { u.settings = false })
	did(&u.alertsRow, func() { u.eng.option(func(s *settings) { s.AlertsOff = !s.AlertsOff }) })
	did(&u.keepRow, func() { u.eng.option(func(s *settings) { s.KeepAlive = !s.KeepAlive }) })
	did(&u.quitRow, func() { go u.quit() })
	did(&u.retryBtn, u.eng.nudge)
	change := func() {
		u.code.SetText("")
		u.addr.SetText("")
		u.manual, u.picked, u.hint, u.settings = false, target{}, "", false
		u.eng.choose()
	}
	did(&u.changeRow, change)
	did(&u.helpChangeBtn, change)
	did(&u.otherBtn, change)
	did(&u.cancelBtn, u.eng.back)
	did(&u.manualBtn, func() { u.manual, u.focused, u.hint = !u.manual, false, "" })

	goOn := u.watchBtn.Clicked(gtx)
	for _, ed := range []*widget.Editor{&u.code, &u.addr} {
		for {
			e, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := e.(widget.SubmitEvent); ok {
				goOn = true
			}
		}
	}
	if goOn && v.setup && !v.trying {
		u.submit(v)
	}
}

func (u *ui) submit(v view) {
	t := u.pick(v)
	if u.manual {
		t = target{host: trimmed(u.addr.Text())}
	}
	t.code = trimmed(u.code.Text())
	_, known := u.eng.knows(t)
	switch {
	case t.host == "" && u.manual:
		u.hint = "Type the printer's address first."
	case t.host == "":
		u.hint = "Still looking for the printer."
	case t.code == "" && (!known || !v.choosing):
		u.hint = "Type the access code first."
	default:
		u.hint = ""
		u.eng.use(t)
	}
}

// pick is the printer chosen on the setup screen: theirs if still listed,
// otherwise the first new one, otherwise the saved one.
func (u *ui) pick(v view) target {
	for _, c := range v.list {
		if u.picked.host != "" && c.same(u.picked) {
			return target{host: c.host, serial: c.serial}
		}
	}
	for _, c := range v.list {
		if !c.current {
			return target{host: c.host, serial: c.serial}
		}
	}
	if len(v.list) > 0 {
		return target{host: v.list[0].host, serial: v.list[0].serial}
	}
	return target{}
}

func (u *ui) toggleTop() {
	u.onTop = !u.onTop
	on := u.onTop
	go u.native.setOnTop(on)
	u.eng.option(func(s *settings) { s.OnTop = on })
}

func (u *ui) toggleFill() {
	u.pan = f32.Point{}
	u.eng.option(func(s *settings) { s.Fill = !s.Fill })
}

// shape holds the window to the picture's proportions, or lets go.
func (u *ui) shape() {
	u.eng.mu.Lock()
	on := u.eng.set.LockShape
	u.eng.mu.Unlock()
	r := u.ratio
	if !on {
		r = 0
	}
	go u.native.setShape(r)
}

func (u *ui) fullscreen() {
	if u.mode == app.Fullscreen {
		u.win.Option(app.Windowed.Option())
	} else {
		u.win.Option(app.Fullscreen.Option())
	}
}
