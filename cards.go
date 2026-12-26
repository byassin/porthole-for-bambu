package main

import (
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	xdraw "golang.org/x/image/draw"
)

// The parts everything is made of: floating cards, drops of glass on the
// picture, icons, text, buttons.

var (
	paper  = rgba{0xFF, 0xFF, 0xFF, 0xF7}
	mist   = rgba{0xEB, 0xF0, 0xF5, 0x7C}
	faint  = rgba{0xEB, 0xF0, 0xF5, 0x3C}
	leaf   = rgba{0x34, 0xE0, 0x8A, 0xFF}
	amber  = rgba{0xFF, 0xB0, 0x40, 0xFF}
	coral  = rgba{0xFF, 0x6B, 0x66, 0xFF}
	ember  = rgba{0xFF, 0x7A, 0x4D, 0xFF}
	sky    = rgba{0x6C, 0xC4, 0xFF, 0xFF}
	violet = rgba{0xB0, 0x9C, 0xFF, 0xFF}
	ink    = rgba{0x12, 0x16, 0x1A, 0xFF}
)

const (
	cardRad = 24
	cardPad = 18
	cardGap = 12
	margin  = 30 // room around the cards for their shadows
)

func white(a uint8) rgba         { return rgba{0xFF, 0xFF, 0xFF, a} }
func alpha(c rgba, a uint8) rgba { c.A = a; return c }

func mix(a, b rgba, t float32) rgba {
	f := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t) }
	return rgba{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), f(a.A, b.A)}
}

func pt(p image.Point) f32.Point { return f32.Pt(float32(p.X), float32(p.Y)) }

func gradient(ops *op.Ops, from, to f32.Point, a, b rgba) {
	paint.LinearGradientOp{Stop1: from, Color1: a, Stop2: to, Color2: b}.Add(ops)
	paint.PaintOp{}.Add(ops)
}

func fillRound(ops *op.Ops, r image.Rectangle, rad int, c rgba) {
	paint.FillShape(ops, c, clip.UniformRRect(r, min(rad, r.Dx()/2, r.Dy()/2)).Op(ops))
}

func drawImage(ops *op.Ops, img paint.ImageOp, scale, off f32.Point) {
	defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, scale).Offset(off)).Push(ops).Pop()
	defer clip.Rect{Max: img.Size()}.Push(ops).Pop()
	img.Add(ops)
	paint.PaintOp{}.Add(ops)
}

// ---- Pieces of glass

// pane is one piece of glass and the last picture made of it.
type pane struct {
	key  any
	list []blob
	bufs [2]*image.RGBA
	turn int
	op   paint.ImageOp
	at   image.Point
}

// next hands out the buffer that isn't on the screen.
func (p *pane) next(size image.Point) *image.RGBA {
	p.turn ^= 1
	b := p.bufs[p.turn]
	if b == nil || b.Rect.Size() != size {
		b = image.NewRGBA(image.Rectangle{Max: size})
		p.bufs[p.turn] = b
	}
	return b
}

func (u *ui) pane(id string) *pane {
	p := u.panes[id]
	if p == nil {
		p = &pane{}
		u.panes[id] = p
	}
	return p
}

type cardKey struct {
	r    image.Rectangle
	org  image.Point
	desk int
	glow int
	over bool
}

// card is a floating sheet of smoked glass. It looks through to the desktop,
// catches light on its edge, and near the camera some of the picture's light.
func (u *ui) card(gtx layout.Context, id string, r image.Rectangle) {
	p := u.pane("card " + id)
	key := cardKey{r: r, org: u.origin, desk: u.deskTurn, over: u.full}
	soft, sharp := u.deskSoft, u.deskSharp
	px := gtx.Metric.PxPerDp
	var glow func(x, y, r, g, b float32) (float32, float32, float32)
	if u.full { // over the picture itself
		key.glow = u.glowTick
		soft, sharp = u.camSoft, u.camMid
	} else if u.camShown && u.camSoft.img != nil && r.Min.Y >= u.camRect.Max.Y && float32(r.Min.Y-u.camRect.Max.Y) < 150*px {
		key.glow = u.glowTick
		cam, light, reach := u.camRect, u.camSoft, 150*px
		glow = func(x, y, r, g, b float32) (float32, float32, float32) {
			d := y - float32(cam.Max.Y)
			if d < 0 || d > reach {
				return r, g, b
			}
			k := 1 - d/reach
			k *= k * .34
			lr, lg, lb := light.at(x, float32(cam.Max.Y)-d*.6)
			return r + lr*k, g + lg*k, b + lb*k
		}
	}
	out := gtx.Dp(margin)
	if p.key != key {
		p.key = key
		m := glass{bevel: 13 * px, bend: 30 * px, top: rgba{0x2C, 0x2F, 0x34, 0xE4}, low: rgba{0x10, 0x13, 0x17, 0xEE},
			clear: .62, shine: .62, shade: .50, spread: float32(out) * .92, drop: 7 * px}
		if u.full {
			m.top.A, m.low.A = 0xB4, 0xC4
		}
		img := p.next(r.Inset(-out).Size())
		m.render(img, r.Min.Sub(image.Pt(out, out)), &drops{list: []blob{boxBlob(r, cardRad*1.12*px)}}, &soft, &sharp, glow)
		p.op = paint.NewImageOp(img)
		p.op.Filter = paint.FilterNearest
	}
	drawImage(gtx.Ops, p.op, f32.Pt(1, 1), pt(r.Min.Sub(image.Pt(out, out))))
	area := clip.UniformRRect(r, gtx.Dp(cardRad)).Push(gtx.Ops)
	event.Op(gtx.Ops, &u.cardTag)
	pointer.CursorDefault.Add(gtx.Ops)
	area.Pop()
}

type dropKey struct {
	r           image.Rectangle
	light, desk int
	x, y        float32
}

// drop puts liquid glass on the camera picture. Shapes that come close flow
// into one another.
func (u *ui) drop(gtx layout.Context, id string, list []blob, k float32) image.Rectangle {
	px := gtx.Metric.PxPerDp
	shape := &drops{list: list, k: k * px}
	b := shape.bounds()
	if b.Empty() {
		return b
	}
	out := gtx.Dp(12)
	r := b.Inset(-out)
	p := u.pane("drop " + id)
	key := dropKey{r, u.lightTurn, u.deskTurn, u.camSoft.ox, u.camSoft.oy}
	if p.key == key && slices.Equal(p.list, list) {
		drawImage(gtx.Ops, p.op, f32.Pt(1, 1), pt(r.Min))
		return b
	}
	p.key, p.list = key, append(p.list[:0], list...)
	img := p.next(r.Size())
	m := glass{bevel: 11 * px, bend: 34 * px, top: rgba{0x1C, 0x22, 0x28, 0x66}, low: rgba{0x0C, 0x10, 0x14, 0x80},
		clear: .85, shine: .95, shade: .34, spread: 12 * px, drop: 2.5 * px, lift: 6}
	if !u.camShown { // on a card, not on a picture
		m.top, m.low, m.lift = rgba{0x46, 0x4B, 0x52, 0xE0}, rgba{0x2A, 0x2E, 0x34, 0xE8}, 0
	}
	m.render(img, r.Min, shape, &u.camSoft, &u.camMid, nil)
	p.op = paint.NewImageOp(img)
	p.op.Filter = paint.FilterNearest
	drawImage(gtx.Ops, p.op, f32.Pt(1, 1), pt(r.Min))
	return b
}

// slab is the rounded edge of the thick glass that lies over the camera.
func (u *ui) slab(gtx layout.Context, r image.Rectangle) {
	px := gtx.Metric.PxPerDp
	out := gtx.Dp(margin)
	org := r.Min.Sub(image.Pt(out, out))

	// The shadow never changes, so it's kept apart.
	s := u.pane("camera shadow")
	if s.key != r {
		s.key = r
		img := s.next(r.Inset(-out).Size())
		m := glass{shade: .55, spread: float32(out) * .95, drop: 8 * px, cast: true}
		m.render(img, org, &drops{list: []blob{boxBlob(r, cardRad*1.12*px)}}, &u.deskSoft, &u.deskSoft, nil)
		s.op = paint.NewImageOp(img)
		s.op.Filter = paint.FilterNearest
	}
	drawImage(gtx.Ops, s.op, f32.Pt(1, 1), pt(org))
}

func (u *ui) slabEdge(gtx layout.Context, r image.Rectangle) {
	px := gtx.Metric.PxPerDp
	p := u.pane("camera edge")
	if key := (dropKey{r, u.lightTurn, 0, u.camSoft.ox, u.camSoft.oy}); p.key != key {
		p.key = key
	} else {
		drawImage(gtx.Ops, p.op, f32.Pt(1, 1), pt(r.Min))
		return
	}
	img := p.next(r.Size())
	m := glass{bevel: 12 * px, bend: 30 * px, clear: 1, shine: .85, hollow: true}
	m.render(img, r.Min, &drops{list: []blob{boxBlob(r, cardRad*1.12*px)}}, &u.camMid, &u.camMid, nil)
	p.op = paint.NewImageOp(img)
	p.op.Filter = paint.FilterNearest
	drawImage(gtx.Ops, p.op, f32.Pt(1, 1), pt(r.Min))
}

// ---- Icons

//go:embed assets/icons/*.png
var iconFiles embed.FS

type iconKey struct {
	name string
	px   int
	c    rgba
}

func (u *ui) icon(name string, size unit.Dp, c rgba) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		k := iconKey{name, gtx.Dp(size), c}
		img, ok := u.icons[k]
		if !ok {
			f, err := iconFiles.Open("assets/icons/" + name + ".png")
			if err != nil {
				log.Fatal(err)
			}
			src, err := png.Decode(f)
			f.Close()
			if err != nil {
				log.Fatal(err)
			}
			mask := image.NewAlpha(image.Rect(0, 0, k.px, k.px))
			full := image.NewAlpha(src.Bounds())
			for y := full.Rect.Min.Y; y < full.Rect.Max.Y; y++ {
				for x := full.Rect.Min.X; x < full.Rect.Max.X; x++ {
					_, _, _, a := src.At(x, y).RGBA()
					full.SetAlpha(x, y, color.Alpha{A: uint8(a >> 8)})
				}
			}
			xdraw.CatmullRom.Scale(mask, mask.Rect, full, full.Rect, draw.Src, nil)
			out := image.NewRGBA(mask.Rect)
			for i, a := range mask.Pix {
				f := float32(a) / 255 * float32(c.A) / 255
				out.Pix[i*4], out.Pix[i*4+1], out.Pix[i*4+2], out.Pix[i*4+3] = faded(float32(c.R), f), faded(float32(c.G), f), faded(float32(c.B), f), byte(f*255+.5)
			}
			img = paint.NewImageOp(out)
			img.Filter = paint.FilterNearest
			u.icons[k] = img
		}
		drawImage(gtx.Ops, img, f32.Pt(1, 1), f32.Point{})
		return layout.Dimensions{Size: image.Pt(k.px, k.px)}
	}
}

// ---- Text

const (
	normal = font.Normal
	medium = font.Medium
	bold   = font.SemiBold
)

func (u *ui) label(size unit.Sp, s string, c rgba, w font.Weight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		l := material.Label(u.th, size, s)
		if size >= 19 {
			l.Font.Typeface = "Display"
			if w == normal {
				w = medium
			}
		}
		l.Color, l.Font.Weight, l.MaxLines, l.Truncator = c, w, 1, "…"
		return l.Layout(gtx)
	}
}

func (u *ui) prose(size unit.Sp, s string, c rgba, w font.Weight, al text.Alignment) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(u.th, size, s)
		if size >= 19 {
			l.Font.Typeface = "Display"
		}
		l.Color, l.Font.Weight, l.Alignment, l.LineHeightScale = c, w, al, 1.34
		return l.Layout(gtx)
	}
}

func gap(h unit.Dp) layout.FlexChild  { return layout.Rigid(layout.Spacer{Height: h}.Layout) }
func hgap(w unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: w}.Layout) }

func row(gtx layout.Context, kids ...layout.FlexChild) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
}

// apart puts one thing at the left and one at the right, on one line of text.
func apart(left, right layout.Widget, al layout.Alignment) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Alignment: al}.Layout(gtx, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			d := left(gtx)
			d.Size.X = gtx.Constraints.Max.X
			return d
		}), layout.Rigid(right))
	}
}

func dot(d unit.Dp, c rgba) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		s := gtx.Dp(d)
		for i := 6; i > 0; i-- { // its light, fading outwards
			g := s * i / 7
			paint.FillShape(gtx.Ops, alpha(c, uint8(9-i)), clip.Ellipse(image.Rect(-g, -g, s+g, s+g)).Op(gtx.Ops))
		}
		paint.FillShape(gtx.Ops, c, clip.Ellipse{Max: image.Pt(s, s)}.Op(gtx.Ops))
		return layout.Dimensions{Size: image.Pt(s, s)}
	}
}

// ---- Small parts

// bar is a tube with lit liquid in it.
func (u *ui) bar(gtx layout.Context, h unit.Dp, share float32, c rgba, flowing bool) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(h))
	fillRound(gtx.Ops, image.Rectangle{Max: size}, size.Y/2, white(0x0B))
	share = u.ease(gtx, "bar", max(0, min(1, share)), 600*time.Millisecond)
	n := int(float32(size.X) * share)
	if n <= 0 {
		return layout.Dimensions{Size: size}
	}
	n = max(n, size.Y)
	r := image.Rect(0, 0, n, size.Y)
	for i := 4; i > 0; i-- { // its light
		g := gtx.Dp(unit.Dp(i)) * 3 / 2
		fillRound(gtx.Ops, r.Inset(-g), size.Y/2+g, alpha(c, 7))
	}
	st := clip.UniformRRect(r, size.Y/2).Push(gtx.Ops)
	gradient(gtx.Ops, f32.Point{}, f32.Pt(float32(n), 0), mix(c, ink, .30), c)
	if flowing { // a soft gleam runs along it
		const every = 3200 * time.Millisecond
		t := float32(gtx.Now.UnixMilli()%every.Milliseconds()) / float32(every.Milliseconds())
		w := float32(gtx.Dp(70))
		x := t*(float32(n)+2*w)*1.4 - w
		for _, s := range []float32{-1, 1} {
			half := clip.Rect(image.Rect(int(min(x, x+s*w/2)), 0, int(max(x, x+s*w/2)), size.Y)).Push(gtx.Ops)
			gradient(gtx.Ops, f32.Pt(x, 0), f32.Pt(x+s*w/2, 0), white(0x40), white(0))
			half.Pop()
		}
	}
	top := clip.UniformRRect(image.Rect(size.Y/3, size.Y/8, max(size.Y/3+1, n-size.Y/3), size.Y*4/9), size.Y/5).Push(gtx.Ops)
	paint.Fill(gtx.Ops, white(0x30))
	top.Pop()
	st.Pop()
	return layout.Dimensions{Size: size}
}

type easing struct {
	from, goal float32
	at         time.Time
	used       int
}

// ease moves a named value towards its goal over a few frames.
func (u *ui) ease(gtx layout.Context, id any, goal float32, dur time.Duration) float32 {
	a, ok := u.eases[id]
	if !ok {
		a = &easing{from: goal, goal: goal}
		if s, ok := id.(string); ok && strings.HasPrefix(s, "card ") && !u.still {
			a.from, a.at = 0, gtx.Now // cards arrive
		}
		u.eases[id] = a
	}
	a.used = u.tick
	now := func() float32 {
		t := float32(gtx.Now.Sub(a.at)) / float32(dur)
		if t >= 1 {
			return a.goal
		}
		t = 1 - (1-t)*(1-t)*(1-t)
		return a.from + (a.goal-a.from)*t
	}
	if a.goal != goal {
		a.from = now()
		a.goal, a.at = goal, gtx.Now
	}
	if gtx.Now.Sub(a.at) < dur {
		gtx.Execute(op.InvalidateCmd{})
	}
	return now()
}

func on(b bool) float32 {
	if b {
		return 1
	}
	return 0
}

const quick = 180 * time.Millisecond

// button is a pill: filled with colour for the main act, quiet for the rest.
func (u *ui) button(b *widget.Clickable, s string, main bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		hover := u.ease(gtx, b, on(b.Hovered() && gtx.Enabled()), quick)
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			semantic.Button.Add(gtx.Ops)
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(42))
			r := image.Rectangle{Max: size}
			st := clip.UniformRRect(r, size.Y/2).Push(gtx.Ops)
			c := paper
			if main && gtx.Enabled() {
				gradient(gtx.Ops, f32.Point{}, f32.Pt(0, float32(size.Y)), mix(leaf, white(0xFF), .10+.12*hover), mix(rgba{0x16, 0xBE, 0x78, 0xFF}, leaf, .5*hover))
				c = rgba{0x04, 0x22, 0x16, 0xFF}
			} else {
				paint.Fill(gtx.Ops, white(uint8(0x09+0x08*hover)))
			}
			if gtx.Enabled() {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			st.Pop()
			gtx.Constraints = layout.Exact(size)
			return layout.Center.Layout(gtx, u.label(14.5, s, c, bold))
		})
	}
}

func (u *ui) link(b *widget.Clickable, s string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			c := mist
			if b.Hovered() {
				c = paper
			}
			d := layout.UniformInset(7).Layout(gtx, u.label(13, s, c, medium))
			defer clip.Rect{Max: d.Size}.Push(gtx.Ops).Pop()
			pointer.CursorPointer.Add(gtx.Ops)
			return d
		})
	}
}

// key is a round button on glass.
func (u *ui) key(b *widget.Clickable, name string, lit bool, size unit.Dp) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		hover := u.ease(gtx, b, on(b.Hovered()), quick)
		press := u.ease(gtx, [2]any{b, "press"}, on(b.Pressed()), 90*time.Millisecond)
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			semantic.Button.Add(gtx.Ops)
			s := gtx.Dp(size)
			r := image.Rect(0, 0, s, s)
			g := int(float32(gtx.Dp(2)) * (1 - hover + press))
			c := paper
			if lit {
				paint.FillShape(gtx.Ops, white(0xEE), clip.Ellipse(r.Inset(g)).Op(gtx.Ops))
				c = ink
			} else if hover > 0 {
				paint.FillShape(gtx.Ops, white(uint8(0x30*hover)), clip.Ellipse(r.Inset(g)).Op(gtx.Ops))
			}
			st := clip.Ellipse(r).Push(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			st.Pop()
			gtx.Constraints = layout.Exact(r.Max)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return u.icon(name, size*.5, c)(gtx)
			})
		})
	}
}

func (u *ui) toggle(on1 bool, id any) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		t := u.ease(gtx, [2]any{id, "toggle"}, on(on1), 240*time.Millisecond)
		size := image.Pt(gtx.Dp(46), gtx.Dp(26))
		fillRound(gtx.Ops, image.Rectangle{Max: size}, size.Y/2, mix(white(0x12), leaf, t))
		in := float32(gtx.Dp(2.5))
		// The knob stretches like a drop while it moves.
		pull := float32(math.Sin(float64(t)*math.Pi)) * float32(gtx.Dp(6))
		d := float32(size.Y) - 2*in
		x := in + (float32(size.X)-2*in-d-pull)*t
		k := image.Rect(int(x), int(in), int(x+d+pull), int(in+d))
		fillRound(gtx.Ops, k.Add(image.Pt(0, gtx.Dp(1))), k.Dy()/2, rgba{A: 0x38})
		fillRound(gtx.Ops, k, k.Dy()/2, white(0xFF))
		return layout.Dimensions{Size: size}
	}
}

// well is a soft inset area inside a card.
func well(gtx layout.Context, c rgba, in layout.Inset, w layout.Widget) layout.Dimensions {
	rec := op.Record(gtx.Ops)
	d := in.Layout(gtx, w)
	call := rec.Stop()
	fillRound(gtx.Ops, image.Rectangle{Max: d.Size}, gtx.Dp(14), c)
	call.Add(gtx.Ops)
	return d
}

func lightness(c rgba) float32 {
	return (float32(c.R)*.3 + float32(c.G)*.59 + float32(c.B)*.11) / 255
}

// ring draws an open circle filled clockwise by share.
func ring(gtx layout.Context, size, wide float32, share float32, back, c rgba) {
	mid := f32.Pt(size/2, size/2)
	r := size/2 - wide/2
	arc := func(to float32, c rgba) {
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(mid.X, mid.Y-r))
		p.ArcTo(mid, mid, to*2*math.Pi)
		paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: wide}.Op())
	}
	arc(.9999, back)
	if share > 0 {
		arc(min(.9999, share), c)
	}
}

// spool is a roll of filament seen from the side.
func spool(gtx layout.Context, s slot) layout.Dimensions {
	size := gtx.Dp(44)
	c := rgba(s.colour)
	at := layout.Dimensions{Size: image.Pt(size, size)}
	if s.kind == "" {
		ring(gtx, float32(size), float32(gtx.Dp(2)), 0, white(0x10), white(0x10))
		return at
	}
	lit := white(0xC8)
	if s.active {
		lit = leaf
		for i := 3; i > 0; i-- {
			g := gtx.Dp(unit.Dp(i)) * 2
			paint.FillShape(gtx.Ops, alpha(leaf, 10), clip.Ellipse(image.Rect(-g, -g, size+g, size+g)).Op(gtx.Ops))
		}
	}
	share := float32(s.remain) / 100
	if s.remain < 0 {
		share = 0
	}
	ring(gtx, float32(size), float32(gtx.Dp(2.5)), share, white(0x10), lit)
	in := image.Rect(0, 0, size, size).Inset(gtx.Dp(5.5))
	st := clip.Ellipse(in).Push(gtx.Ops)
	gradient(gtx.Ops, pt(in.Min), pt(in.Max), mix(c, white(0xFF), .26), mix(c, rgba{A: 0xFF}, .24))
	for i := 1; i < 4; i++ { // the winding
		r := in.Inset(gtx.Dp(unit.Dp(i) * 2.6))
		paint.FillShape(gtx.Ops, rgba{A: 0x1C}, clip.Stroke{Path: clip.Ellipse(r).Path(gtx.Ops), Width: float32(gtx.Metric.PxPerDp) * .8}.Op())
	}
	st.Pop()
	core := in.Inset(in.Dx()/2 - gtx.Dp(5))
	paint.FillShape(gtx.Ops, rgba{0x14, 0x18, 0x1C, 0xFF}, clip.Ellipse(core).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, mix(c, rgba{A: 0xFF}, .5), clip.Ellipse(core.Inset(gtx.Dp(3))).Op(gtx.Ops))
	return at
}

func clock(minutes int) string {
	return time.Now().Add(time.Duration(minutes) * time.Minute).Format("3:04 PM")
}

func degrees(n int) string { return fmt.Sprintf("%d°", n) }
