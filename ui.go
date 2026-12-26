package main

import (
	"embed"
	"errors"
	"image"
	"log"
	"math"
	"sync"
	"sync/atomic"
	"time"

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
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

//go:embed assets/*.otf
var fontFiles embed.FS

const maxZoom = 8

type sheet int

// A sheet is a card that takes the place of the print's own.
const (
	sheetNone sheet = iota
	sheetSettings
	sheetSetup
	sheetAdd
)

// ui is one widget on the screen and everything it remembers between frames.
type ui struct {
	hub    *hub
	native nativeWindow
	th     *material.Theme
	tile   tile // guarded by hub.mu
	eng    atomic.Pointer[engine]
	asked  atomic.Bool

	// The glass
	panes               map[string]*pane
	icons               map[iconKey]paint.ImageOp
	eases               map[any]*easing
	origin              image.Point // the window's corner on the desktop
	desk                desk
	deskSoft, deskSharp scene
	deskTurn            int
	mark                paint.ImageOp

	// The camera
	shown           *picture
	shownOp         paint.ImageOp
	shownK          int
	small           [2]*image.RGBA
	turn            int
	softPic, midPic *image.RGBA
	camSoft, camMid scene
	camRect         image.Rectangle
	camShown        bool
	glowTick        int
	lightTurn       int // counts what the glass on the picture sees
	lightAge        int
	glowAt          time.Time
	scale           float32   // picture to window
	off             f32.Point // where its top left corner lands
	ratio           float32

	zoom      float32
	pan       f32.Point // from the middle, in window pixels
	press     f32.Point
	last      f32.Point
	dragging  bool
	moving    bool
	click     time.Time
	clickAt   f32.Point
	full      bool
	fullCards bool

	area, cardTag int // pointer tags
	moved         time.Time
	inside        bool
	measuring     bool
	still         bool // no entrances, for pictures of it
	tick          int
	restH         int // what the other cards take, for resizing

	open      sheet
	wantAdd   atomic.Bool
	forNew    bool // the setup card was opened from "Add a widget"
	seeking   bool
	newTile   tile
	trying    *attempt
	outcome   chan outcome
	failed    error
	hint      string
	picked    target
	manual    bool
	focused   bool
	refused   bool
	firstLook time.Time

	code, addr                                                      widget.Editor
	watchBtn, cancelBtn, manualBtn, otherBtn                        widget.Clickable
	topKey, fitKey, shapeKey, infoKey, fullKey, popKey              widget.Clickable
	inKey, outKey, gearKey, resetKey, minKey, closeKey              widget.Clickable
	alertsRow, keepRow, topRow, changeRow, addRow, quitRow, doneBtn widget.Clickable
	removeRow, retryBtn, helpChangeBtn                              widget.Clickable
	addBtn, addCancel, camRow, blindRow, newPrinterRow              widget.Clickable
	sizes, looks                                                    [3]widget.Clickable
	picks                                                           []widget.Clickable
}

type outcome struct {
	a   *attempt
	t   target
	err error
}

var faces = sync.OnceValue(func() (out []font.FontFace) {
	for _, f := range []struct {
		file, face string
		weight     font.Weight
	}{{"Inter-Regular", "Inter", font.Normal}, {"Inter-Medium", "Inter", font.Medium}, {"Inter-SemiBold", "Inter", font.SemiBold},
		{"InterDisplay-Medium", "Display", font.Medium}, {"InterDisplay-SemiBold", "Display", font.SemiBold}} {
		data, err := fontFiles.ReadFile("assets/" + f.file + ".otf")
		if err != nil {
			log.Fatal(err)
		}
		face, err := opentype.Parse(data)
		if err != nil {
			log.Fatal(err)
		}
		out = append(out, font.FontFace{Font: font.Font{Typeface: font.Typeface(f.face), Weight: f.weight}, Face: face})
	}
	return out
})

func newUI(h *hub, t tile) *ui {
	u := &ui{hub: h, tile: t, zoom: 1, ratio: 4. / 3, outcome: make(chan outcome, 4),
		panes: map[string]*pane{}, icons: map[iconKey]paint.ImageOp{}, eases: map[any]*easing{}}
	u.th = material.NewTheme()
	u.th.Shaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces()))
	u.th.Face = "Inter"
	u.th.Palette = material.Palette{Bg: ink, Fg: paper, ContrastBg: leaf, ContrastFg: ink}
	u.mark = paint.NewImageOp(emblem(256))
	u.code = widget.Editor{SingleLine: true, Submit: true, MaxLen: 32}
	u.addr = widget.Editor{SingleLine: true, Submit: true, MaxLen: 64}
	return u
}

// ask wants a new frame. One at a time: on a slow PC pictures are skipped,
// never queued up.
func (u *ui) ask() {
	if !u.asked.Swap(true) {
		u.native.invalidate()
	}
}

func (u *ui) config() tile {
	u.hub.mu.Lock()
	defer u.hub.mu.Unlock()
	return u.tile
}

// width is how wide the cards are now. Settings and the like need more room
// than the smallest widgets have.
func (u *ui) width() int {
	w := u.config().Width
	if u.open != sheetNone || u.seeking {
		w = max(w, 380)
	}
	return w
}

func (u *ui) configure(f func(*tile)) { u.hub.option(func(*settings) { f(&u.tile) }) }

// sight is all a frame needs to know.
type sight struct {
	view
	tile     tile
	set      settings
	setup    bool // the setup card is up
	choosing bool // for another printer, so it can be cancelled
	trying   bool
	list     []choice
	scanned  bool
	alone    bool // the only widget
}

type choice struct {
	host, serial   string
	current, known bool
}

func (c choice) same(t target) bool { return target{host: c.host, serial: c.serial}.same(t) }

func (u *ui) sight() sight {
	s := sight{trying: u.trying != nil}
	e := u.eng.Load()
	if e != nil {
		s.view = e.view()
	}
	h := u.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	s.tile, s.set, s.scanned, s.alone = u.tile, h.set, h.scanned, len(h.uis) < 2
	s.set.printers = append([]target(nil), h.set.printers...)
	s.choosing = u.open == sheetSetup && len(s.set.printers) > 0
	s.setup = u.open == sheetSetup || e == nil || s.phase == phaseCode && u.open == sheetNone
	if s.setup {
		for _, p := range s.set.printers {
			if u.forNew {
				break // those are on the "Add a widget" card already
			}
			s.list = append(s.list, choice{host: p.host, serial: p.serial, known: true, current: e != nil && p.same(s.t) && !u.forNew})
		}
		for _, p := range h.found {
			c := choice{host: p.ip, serial: p.serial}
			dup := false
			for i, o := range s.list {
				if o.same(target{host: c.host, serial: c.serial}) {
					dup, s.list[i].host = true, c.host
				}
			}
			if _, known := s.set.find(target{host: c.host, serial: c.serial}); !dup && !(known && u.forNew) {
				s.list = append(s.list, c)
			}
		}
	}
	return s
}

func (u *ui) keys() []*widget.Clickable {
	return []*widget.Clickable{&u.topKey, &u.fitKey, &u.shapeKey, &u.infoKey, &u.fullKey, &u.popKey, &u.inKey, &u.outKey, &u.gearKey, &u.resetKey, &u.minKey, &u.closeKey}
}

// ---- A frame

// frame draws the widget into a window that is Constraints.Max wide and may be
// as tall as that, and says how much of it was used.
func (u *ui) frame(gtx layout.Context) image.Point {
	u.asked.Store(false)
	u.tick++
	u.settle(gtx)
	v := u.sight()
	u.input(gtx, v)
	v = u.sight() // what was pressed shows at once
	if v.setup != u.seeking {
		u.seeking, u.focused = v.setup, false
		u.hub.seek(v.setup)
	}
	refused := errors.Is(u.failed, errCode) || v.phase == phaseCode && !v.choosing
	if refused && !u.refused { // a refused code is marked, so typing replaces it
		u.code.SetCaret(u.code.Len(), 0)
	}
	u.refused = refused
	u.deskSoft, u.deskSharp, u.deskTurn = u.desk.behind(u.origin)

	out := gtx.Dp(margin)
	win := gtx.Constraints.Max
	u.camShown = !v.tile.Blind && u.eng.Load() != nil && !(v.setup && v.phase == phaseCode)
	if u.full && u.camShown {
		u.camRect = image.Rectangle{Max: win}
		u.camera(gtx, v)
		if u.fullCards || u.open != sheetNone || v.setup || u.needHelp(v) {
			w := min(gtx.Dp(360), win.X-2*out)
			u.stack(gtx, v, image.Rect(win.X-w-out, out, win.X-out, win.Y-out))
		}
		return win
	}
	inner := image.Rect(out, out, win.X-out, win.Y-out)
	y := inner.Min.Y
	if u.camShown {
		// The cards below are measured first, so a tall pile leaves room for itself.
		rec := op.Record(gtx.Ops)
		u.measuring = true
		rest := u.stack(gtx, v, image.Rect(inner.Min.X, 0, inner.Max.X, 1<<20))
		u.measuring = false
		rec.Stop()
		if rest > 0 {
			rest += gtx.Dp(cardGap)
		}
		u.restH = rest
		h := int(float32(inner.Dx())/u.ratio + .5)
		if v.tile.Free && v.tile.Height > 0 {
			h = gtx.Dp(unit.Dp(v.tile.Height))
		}
		h = max(gtx.Dp(130), min(h, inner.Dy()-rest))
		u.camRect = image.Rect(inner.Min.X, y, inner.Max.X, y+h)
		y = u.camRect.Max.Y + gtx.Dp(cardGap)
	} else {
		u.camSoft, u.camMid = u.deskSoft, u.deskSharp
		u.shown = nil
	}
	u.slabShadow(gtx)
	h := u.stack(gtx, v, image.Rect(inner.Min.X, y, inner.Max.X, 1<<20))
	if u.camShown {
		u.camera(gtx, v)
		if h == 0 {
			y -= gtx.Dp(cardGap)
		}
	}
	return image.Pt(win.X, y+h+out)
}

func (u *ui) needHelp(v sight) bool {
	return u.camShown && u.open == sheetNone && !v.setup && u.helpCard(v) != nil
}

// stack draws the cards that belong in r, from its top, and says how tall they are.
func (u *ui) stack(gtx layout.Context, v sight, r image.Rectangle) int {
	var one layout.Widget
	name := ""
	switch {
	case v.setup:
		one, name = u.setupCard(v), "setup"
	case u.open == sheetSettings:
		one, name = u.settingsCard(v), "settings"
	case u.open == sheetAdd:
		one, name = u.addCard(v), "add"
	case u.camShown && u.helpCard(v) != nil:
		one, name = u.helpCard(v), "help"
	}
	if one != nil {
		return u.cards(gtx, r, []layout.Widget{one}, []string{name})
	}
	size := v.tile.Size
	if u.full {
		size = large
	}
	if v.tile.Blind && size == small && !u.full {
		return u.cards(gtx, r, []layout.Widget{u.glanceCard(v)}, []string{"glance"})
	}
	var list []layout.Widget
	var names []string
	if size >= middle {
		list, names = append(list, u.printCard(v)), append(names, "print")
	}
	if size == large && v.job.fresh(gtx.Now) && (len(v.job.nozzles) > 0 || len(v.job.ams) > 0) {
		list, names = append(list, u.heatCard(v)), append(names, "heat")
	}
	return u.cards(gtx, r, list, names)
}

// cards lays cards out one under the other, or side by side in a wide widget.
func (u *ui) cards(gtx layout.Context, r image.Rectangle, list []layout.Widget, names []string) int {
	if len(list) == 0 {
		return 0
	}
	pad, space := gtx.Dp(cardPad), gtx.Dp(cardGap)
	wide := r.Dx() >= gtx.Dp(620) && !u.full
	w := r.Dx()
	x := r.Min.X
	if wide {
		w = (r.Dx() - space) / 2
		if len(list) == 1 {
			w = min(r.Dx(), gtx.Dp(460))
			x += (r.Dx() - w) / 2
		}
	}
	var calls []op.CallOp
	var highs []int
	for _, c := range list {
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(w-2*pad, 1<<20)}
		rec := op.Record(gtx.Ops)
		d := c(g)
		calls = append(calls, rec.Stop())
		highs = append(highs, d.Size.Y+2*pad)
	}
	if wide && len(list) == 2 {
		highs[0] = max(highs[0], highs[1])
		highs[1] = highs[0]
	}
	y, used := r.Min.Y, 0
	for i := range list {
		if u.measuring {
			if used += highs[i]; i > 0 && !wide {
				used += space
			} else if wide {
				used = highs[i]
			}
			continue
		}
		box := image.Rect(x, y, x+w, y+highs[i])
		// A new card comes up from under the one above.
		t := u.ease(gtx, "card "+names[i], 1, 340*time.Millisecond)
		func() {
			defer paint.PushOpacity(gtx.Ops, t).Pop()
			defer op.Offset(image.Pt(0, -int((1-t)*float32(gtx.Dp(22))))).Push(gtx.Ops).Pop()
			u.card(gtx, names[i], box)
			defer op.Offset(box.Min.Add(image.Pt(pad, pad))).Push(gtx.Ops).Pop()
			calls[i].Add(gtx.Ops)
		}()
		used = max(used, box.Max.Y-r.Min.Y)
		if i == 0 && !u.camShown {
			u.cardCorner(gtx, box)
		}
		if wide {
			x += w + space
		} else {
			y = box.Max.Y + space
		}
	}
	if u.measuring {
		return used
	}
	for id, e := range u.eases { // cards that left will come in again
		if s, ok := id.(string); ok && len(s) > 5 && s[:5] == "card " && e.used != u.tick {
			delete(u.eases, id)
		}
	}
	return used
}

// ---- The camera card

func (u *ui) slabShadow(gtx layout.Context) {
	if u.camShown {
		u.slab(gtx, u.camRect)
	}
}

func (u *ui) camera(gtx layout.Context, v sight) {
	r := u.camRect
	stale := gtx.Now.Sub(v.picAt)
	rad := gtx.Dp(cardRad)
	if u.full {
		rad = 0
	}
	in := clip.UniformRRect(r, rad).Push(gtx.Ops)
	event.Op(gtx.Ops, &u.area)
	if u.zoom > 1 {
		pointer.CursorGrab.Add(gtx.Ops)
	}
	if v.pic != nil {
		u.prepare(gtx, v)
		paint.Fill(gtx.Ops, rgba{0x08, 0x0A, 0x0D, 0xFF})
		if v.tile.Fill || !v.tile.Free && !u.full { // nothing shows around it
		} else {
			u.haze(gtx, r)
		}
		drawImage(gtx.Ops, u.shownOp, f32.Pt(u.scale*float32(u.shownK), u.scale*float32(u.shownK)), u.off)
		live := v.phase == phaseLive && stale < picFresh
		if veil := u.ease(gtx, "veil", 1-on(live), 300*time.Millisecond); veil > 0 {
			paint.Fill(gtx.Ops, rgba{0x08, 0x0B, 0x0E, uint8(0x9C * veil)})
		}
		if v.phase == phaseLive {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)}) // to notice if pictures stop
		}
	} else {
		u.shown = nil
		phase := float64(gtx.Now.UnixMilli()%600000) / 2600
		u.softPic = aurora(48, 36, phase)
		u.midPic = u.softPic
		u.lightTurn++
		u.camSoft, u.camMid = place(u.softPic, r), place(u.midPic, r)
		if gtx.Now.Sub(u.glowAt) > 200*time.Millisecond {
			u.glowTick, u.glowAt = u.glowTick+1, gtx.Now
		}
		img := paint.NewImageOp(u.softPic)
		img.Filter = paint.FilterLinear
		drawImage(gtx.Ops, img, f32.Pt(float32(r.Dx())/48, float32(r.Dy())/36), pt(r.Min))
		if v.phase == phaseOpening || v.phase == phaseLost {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(66 * time.Millisecond)})
		}
		u.waiting(gtx, v)
	}
	in.Pop()
	if !u.full {
		u.slabEdge(gtx, r)
	}
	u.badge(gtx, v, stale)
	u.tools(gtx, v)
	u.corner(gtx)
}

// haze fills the room around a fitted picture with a blur of it.
func (u *ui) haze(gtx layout.Context, r image.Rectangle) {
	img := paint.NewImageOp(u.softPic)
	img.Filter = paint.FilterLinear
	s := u.softPic.Rect.Size()
	drawImage(gtx.Ops, img, f32.Pt(float32(r.Dx())/float32(s.X), float32(r.Dy())/float32(s.Y)), pt(r.Min))
	paint.Fill(gtx.Ops, rgba{0x06, 0x08, 0x0A, 0x90})
}

// prepare works out where the picture goes: fitted or filling, zoomed, panned.
func (u *ui) prepare(gtx layout.Context, v sight) {
	p, r := v.pic, u.camRect
	in := p.img.Rect.Size()
	if in.X > 0 && in.Y > 0 {
		if n := float32(in.X) / float32(in.Y); n != u.ratio {
			u.ratio = n
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	w, h := float32(r.Dx()), float32(r.Dy())
	kx, ky := w/float32(in.X), h/float32(in.Y)
	base := min(kx, ky)
	if v.tile.Fill || !v.tile.Free && !u.full {
		base = max(kx, ky)
	}
	u.scale = base * u.zoom
	pw, ph := float32(in.X)*u.scale, float32(in.Y)*u.scale
	limit := func(v, over float32) float32 {
		over = max(0, over/2)
		return max(-over, min(over, v))
	}
	u.pan = f32.Pt(limit(u.pan.X, pw-w), limit(u.pan.Y, ph-h))
	u.off = f32.Pt(float32(r.Min.X)+(w-pw)/2+u.pan.X, float32(r.Min.Y)+(h-ph)/2+u.pan.Y)

	// Far fewer pixels on the screen than in the picture: average them, since
	// skipping most of them would make fine lines crawl.
	k := max(1, min(4, int(1/u.scale+.15)))
	if p != u.shown || k != u.shownK {
		u.shown, u.shownK = p, k
		img := p.img
		if k > 1 {
			u.turn ^= 1
			u.small[u.turn] = average(p.img, u.small[u.turn], k)
			img = u.small[u.turn]
		}
		u.shownOp = paint.NewImageOp(img)
		u.shownOp.Filter = paint.FilterLinear
		// What the glass sees may lag a picture or two; nobody can tell.
		if every := u.lightEvery(); u.midPic == nil || u.midPic == u.softPic || u.lightAge >= every-1 {
			u.midPic = shrink(img, 240, max(1, 240*in.Y/in.X), 1, 1.2)
			u.softPic = shrink(u.midPic, 72, max(1, 72*in.Y/in.X), 3, 1.35)
			u.lightAge = 0
			u.lightTurn++
		} else {
			u.lightAge++
		}
		if gtx.Now.Sub(u.glowAt) > 450*time.Millisecond { // the light it casts changes slowly
			u.glowTick, u.glowAt = u.glowTick+1, gtx.Now
		}
	}
	at := image.Rect(int(u.off.X), int(u.off.Y), int(u.off.X+pw), int(u.off.Y+ph))
	u.camSoft, u.camMid = place(u.softPic, at), place(u.midPic, at)
}

// zoomTo changes the zoom and keeps the point under the pointer where it is.
func (u *ui) zoomTo(z float32, at f32.Point) {
	z = max(1, min(maxZoom, z))
	if u.zoom*1.01 > z && z < 1.03 {
		z = 1
	}
	d := at.Sub(u.camMiddle())
	u.pan = d.Sub(d.Sub(u.pan).Mul(z / u.zoom))
	u.zoom = z
	if z == 1 {
		u.pan = f32.Point{}
	}
}

func (u *ui) camMiddle() f32.Point { return pt(u.camRect.Min.Add(u.camRect.Max)).Mul(.5) }

// ---- What the person does

func (u *ui) input(gtx layout.Context, v sight) {
	if u.wantAdd.Swap(false) {
		u.show(sheetAdd)
	}
	for {
		e, ok := gtx.Event(pointer.Filter{Target: &u.area, Kinds: pointer.Move | pointer.Press | pointer.Drag | pointer.Release |
			pointer.Cancel | pointer.Enter | pointer.Leave | pointer.Scroll, ScrollY: pointer.ScrollRange{Min: -1e6, Max: 1e6}})
		if !ok {
			break
		}
		p, ok := e.(pointer.Event)
		if !ok {
			continue
		}
		u.moved = gtx.Now
		switch p.Kind {
		case pointer.Scroll:
			if p.Scroll.Y != 0 && v.pic != nil {
				step := max(-1.5, min(1.5, -p.Scroll.Y/80))
				u.zoomTo(u.zoom*float32(math.Pow(1.25, float64(step))), p.Position)
			}
		case pointer.Press:
			if !p.Buttons.Contain(pointer.ButtonPrimary) {
				break
			}
			d := p.Position.Sub(u.clickAt)
			if gtx.Now.Sub(u.click) < 400*time.Millisecond && d.X*d.X+d.Y*d.Y < 100 && v.pic != nil {
				u.fullscreen()
				u.click = time.Time{}
				break
			}
			u.click, u.clickAt = gtx.Now, p.Position
			u.dragging, u.press, u.last = true, p.Position, p.Position
		case pointer.Drag:
			if !u.dragging {
				break
			}
			d := p.Position.Sub(u.press)
			switch {
			case u.zoom > 1:
				u.pan = u.pan.Add(p.Position.Sub(u.last))
				u.last = p.Position
			case !u.full && d.X*d.X+d.Y*d.Y > 16:
				u.dragging, u.click = false, time.Time{}
				u.native.drag()
			}
		case pointer.Release, pointer.Cancel:
			u.dragging = false
		}
	}
	for { // a card is a handle too
		e, ok := gtx.Event(pointer.Filter{Target: &u.cardTag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Move | pointer.Enter})
		if !ok {
			break
		}
		p, ok := e.(pointer.Event)
		if !ok {
			continue
		}
		u.moved = gtx.Now
		switch p.Kind {
		case pointer.Press:
			u.moving, u.press = p.Buttons.Contain(pointer.ButtonPrimary), p.Position
			gtx.Execute(key.FocusCmd{})
		case pointer.Drag:
			if d := p.Position.Sub(u.press); u.moving && !u.full && d.X*d.X+d.Y*d.Y > 16 {
				u.moving = false
				u.native.drag()
			}
		case pointer.Release, pointer.Cancel:
			u.moving = false
		}
	}

	filters := []event.Filter{key.Filter{Name: key.NameF11}, key.Filter{Name: key.NameEscape}}
	if !v.setup {
		for _, n := range []key.Name{"F", "T", "I", "L", "N", "0", "+", "=", "-"} {
			filters = append(filters, key.Filter{Name: n, Optional: key.ModShift})
		}
	}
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
			case u.open == sheetSetup:
				u.back()
			case u.open != sheetNone:
				u.show(sheetNone)
			case u.full:
				u.fullscreen()
			}
		case "T":
			u.toggleTop()
		case "I":
			u.resize()
		case "L":
			u.toggleFill()
		case "N":
			u.show(sheetAdd)
		case "0":
			u.zoomTo(1, u.camMiddle())
		case "+", "=":
			u.zoomTo(u.zoom*1.25, u.camMiddle())
		case "-":
			u.zoomTo(u.zoom/1.25, u.camMiddle())
		}
	}
	did := func(b *widget.Clickable, f func()) {
		if b.Clicked(gtx) {
			u.moved = gtx.Now
			f()
		}
	}
	did(&u.topKey, u.toggleTop)
	did(&u.topRow, u.toggleTop)
	did(&u.fitKey, u.toggleFill)
	did(&u.shapeKey, func() {
		h := int(float32(u.camRect.Dy())/gtx.Metric.PxPerDp + .5)
		u.configure(func(t *tile) { t.Free, t.Height = !t.Free, h })
	})
	did(&u.infoKey, u.resize)
	did(&u.popKey, u.popOut)
	did(&u.fullKey, u.fullscreen)
	did(&u.inKey, func() { u.zoomTo(u.zoom*1.25, u.camMiddle()) })
	did(&u.outKey, func() { u.zoomTo(u.zoom/1.25, u.camMiddle()) })
	did(&u.resetKey, func() { u.zoomTo(1, u.camMiddle()) })
	did(&u.gearKey, func() {
		if u.open == sheetSettings {
			u.show(sheetNone)
		} else if u.eng.Load() != nil {
			u.show(sheetSettings)
		}
	})
	did(&u.minKey, u.native.minimise)
	did(&u.closeKey, func() {
		if !u.native.canHide() || len(u.hub.settings().printers) == 0 {
			go u.hub.quit()
			return
		}
		u.native.hide()
		go u.hub.stepAside()
	})
	did(&u.doneBtn, func() { u.show(sheetNone) })
	did(&u.alertsRow, func() { u.hub.option(func(s *settings) { s.AlertsOff = !s.AlertsOff }) })
	did(&u.keepRow, func() { u.hub.option(func(s *settings) { s.KeepAlive = !s.KeepAlive }) })
	did(&u.quitRow, func() { go u.hub.quit() })
	did(&u.addRow, func() { u.show(sheetAdd) })
	did(&u.removeRow, func() { go u.hub.remove(u) })
	for i := range u.sizes {
		did(&u.sizes[i], func() { u.configure(func(t *tile) { t.Size = i }) })
		did(&u.looks[i], func() { u.newTile.Size = i })
	}
	did(&u.camRow, func() { u.newTile.Blind = !u.newTile.Blind })
	did(&u.blindRow, func() {
		u.configure(func(t *tile) { t.Blind = !t.Blind; t.Width = max(t.Width, t.least()) })
	})
	did(&u.newPrinterRow, func() { u.change(true) })
	did(&u.addCancel, func() {
		u.show(sheetNone)
		u.hub.tidy() // a printer that was only tried
	})
	did(&u.addBtn, func() {
		t := u.newTile
		t.Width = t.usual()
		u.show(sheetNone)
		u.spawn(t)
		u.hub.tidy()
	})
	did(&u.retryBtn, func() {
		if e := u.eng.Load(); e != nil {
			e.nudge()
		}
	})
	did(&u.changeRow, func() { u.change(false) })
	did(&u.helpChangeBtn, func() { u.change(false) })
	did(&u.otherBtn, func() { u.change(false) })
	did(&u.cancelBtn, u.back)
	did(&u.manualBtn, func() { u.manual, u.focused, u.hint = !u.manual, false, "" })
	list := v.list
	if u.open == sheetAdd {
		list = nil
		for _, p := range v.set.printers {
			list = append(list, choice{host: p.host, serial: p.serial})
		}
	}
	for i, c := range list {
		if i < len(u.picks) && u.picks[i].Clicked(gtx) {
			if t := (target{host: c.host, serial: c.serial}); u.open == sheetAdd {
				u.newTile.Printer = t.id()
			} else {
				u.picked = t
			}
		}
	}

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

// show puts a sheet up in place of the print's cards, or takes it down.
func (u *ui) show(s sheet) {
	if u.open == sheetSetup && s != sheetSetup {
		u.hub.drop(u.trying)
		u.trying, u.failed, u.hint = nil, nil, ""
	}
	if s == sheetAdd && u.open != sheetAdd {
		u.newTile = tile{Printer: u.config().Printer, Size: middle, Blind: true}
	}
	u.open = s
}

// change opens the setup card for another printer: for this widget, or to put
// in a new one.
func (u *ui) change(forNew bool) {
	keep := u.newTile
	u.code.SetText("")
	u.addr.SetText("")
	u.show(sheetSetup)
	u.manual, u.picked, u.hint, u.failed, u.focused, u.forNew, u.newTile = false, target{}, "", nil, false, forNew, keep
}

// back leaves the setup card, and everything is as it was.
func (u *ui) back() {
	keep := u.newTile
	if u.forNew {
		u.show(sheetAdd)
		u.newTile = keep
	} else {
		u.show(sheetNone)
	}
	u.forNew = false
}

func (u *ui) submit(v sight) {
	t := u.pick(v)
	if u.manual {
		t = target{host: trimmed(u.addr.Text())}
	}
	t.code = trimmed(u.code.Text())
	_, known := v.set.find(t)
	switch {
	case t.host == "" && u.manual:
		u.hint = "Type the printer's address first."
	case t.host == "":
		u.hint = "Still looking for the printer."
	case t.code == "" && (!known || v.phase == phaseCode && !v.choosing):
		u.hint = "Type the access code first."
	default:
		u.hint, u.failed = "", nil
		var a *attempt
		ready := make(chan struct{})
		a = u.hub.try(t, func(got target, err error) {
			<-ready
			u.outcome <- outcome{a, got, err}
			u.ask()
		})
		u.trying = a
		close(ready)
	}
}

// settle hears how trying a printer went.
func (u *ui) settle(gtx layout.Context) {
	for {
		var o outcome
		select {
		case o = <-u.outcome:
		default:
			return
		}
		if o.a != u.trying {
			continue // cancelled meanwhile
		}
		u.trying = nil
		if o.err != nil {
			u.failed = o.err
			continue
		}
		u.code.SetText("")
		if u.forNew {
			u.newTile.Printer = o.t.id()
			u.back()
			continue
		}
		u.show(sheetNone)
		u.hub.follow(u, o.t.id())
		u.zoom, u.pan = 1, f32.Point{}
		u.hub.tidy()
	}
}

// pick is the printer chosen on the setup card: theirs if still listed,
// otherwise the first new one, otherwise the one showing.
func (u *ui) pick(v sight) target {
	if v.phase == phaseCode && !v.choosing {
		return target{host: v.t.host, serial: v.t.serial}
	}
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
	u.configure(func(t *tile) { t.OnTop = !t.OnTop })
	u.native.setOnTop(u.config().OnTop)
}

func (u *ui) toggleFill() {
	u.pan = f32.Point{}
	u.configure(func(t *tile) { t.Fill = !t.Fill })
}

// resize steps through small, medium and large.
func (u *ui) resize() {
	if u.full {
		u.fullCards = !u.fullCards
		return
	}
	u.configure(func(t *tile) { t.Size = (t.Size + 1) % 3 })
}

// popOut gives the camera a widget of its own and leaves the print here.
func (u *ui) popOut() {
	was := u.config()
	if was.Blind || was.Size == small || u.full {
		return
	}
	cam := was
	cam.Size = small
	u.configure(func(t *tile) { t.Blind, t.Width = true, tile{Blind: true, Size: t.Size}.usual() })
	u.spawn(cam)
}

func (u *ui) spawn(t tile) {
	t.OnTop = u.config().OnTop
	t.Place = u.native.beside(t)
	n := u.hub.open(t)
	u.hub.option(func(*settings) {})
	go n.native.open(n)
}

func (u *ui) fullscreen() {
	if u.config().Blind || u.eng.Load() == nil {
		return
	}
	u.full = !u.full
	u.fullCards = false
	u.native.setFull(u.full)
	u.zoom, u.pan = 1, f32.Point{}
}

// lightEvery is how many pictures pass before the glass looks again: fewer
// while there are drops on the picture to look through.
func (u *ui) lightEvery() int {
	if t := u.eases["tools"]; t != nil && t.goal > 0 {
		return 2
	}
	return 4
}
