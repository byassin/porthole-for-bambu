package main

import (
	"image"
	"image/color"
	"math"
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
)

// The look: dark, smoky glass floating over the picture. Each pane shows a
// blurred copy of what is behind it, tinted, with light caught on its edge.

type rgba = color.NRGBA

var (
	night  = rgba{0x0A, 0x0D, 0x10, 0xFF}
	paper  = rgba{0xFF, 0xFF, 0xFF, 0xF5}
	mist   = rgba{0xFF, 0xFF, 0xFF, 0x9C}
	faint  = rgba{0xFF, 0xFF, 0xFF, 0x62}
	leaf   = rgba{0x35, 0xE0, 0x82, 0xFF}
	leafLo = rgba{0x0C, 0x9A, 0x55, 0xFF}
	amber  = rgba{0xFF, 0xB4, 0x3D, 0xFF}
	amberL = rgba{0xE8, 0x8A, 0x12, 0xFF}
	coral  = rgba{0xFF, 0x6B, 0x5E, 0xFF}
	coralL = rgba{0xD8, 0x3F, 0x3F, 0xFF}
)

func white(a uint8) rgba { return rgba{0xFF, 0xFF, 0xFF, a} }

func alpha(c rgba, a uint8) rgba { c.A = a; return c }

func mix(a, b rgba, t float32) rgba {
	f := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t) }
	return rgba{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), f(a.A, b.A)}
}

func gradient(ops *op.Ops, from, to f32.Point, a, b rgba) {
	paint.LinearGradientOp{Stop1: from, Color1: a, Stop2: to, Color2: b}.Add(ops)
	paint.PaintOp{}.Add(ops)
}

func pt(p image.Point) f32.Point { return f32.Pt(float32(p.X), float32(p.Y)) }

// ambient is the backdrop when there is no picture: soft light in a dark room.
func ambient() *image.RGBA {
	const w, h = 160, 100
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	lights := []struct{ x, y, r, cr, cg, cb float64 }{
		{.16, .12, .62, 18, 120, 84}, {.88, .20, .50, 22, 86, 120}, {.74, .98, .60, 150, 88, 26}, {.10, .95, .45, 14, 62, 72},
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b := 11.0, 15.0, 19.0
			for _, l := range lights {
				dx, dy := float64(x)/w-l.x, (float64(y)/h-l.y)*.75
				k := math.Exp(-(dx*dx + dy*dy) / (l.r * l.r * .28))
				r, g, b = r+l.cr*k*.72, g+l.cg*k*.72, b+l.cb*k*.72
			}
			o := img.Pix[y*img.Stride+x*4:]
			o[0], o[1], o[2], o[3] = byte(min(r, 255)), byte(min(g, 255)), byte(min(b, 255)), 255
		}
	}
	return img
}

// behind draws what lies behind the glass, in window coordinates.
func (u *ui) behind(ops *op.Ops, size image.Point) {
	paint.Fill(ops, night)
	if u.shown != nil && u.softOK {
		in := u.shown.img.Rect.Size()
		k := f32.Pt(u.scale*float32(in.X)/float32(u.soft.Size().X), u.scale*float32(in.Y)/float32(u.soft.Size().Y))
		u.stretch(ops, u.soft, k, u.off)
		return
	}
	u.room(ops, size)
}

func (u *ui) room(ops *op.Ops, size image.Point) {
	s := u.ambient.Size()
	u.stretch(ops, u.ambient, f32.Pt(float32(size.X)/float32(s.X), float32(size.Y)/float32(s.Y)), f32.Point{})
}

func (u *ui) stretch(ops *op.Ops, img paint.ImageOp, scale, off f32.Point) {
	defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, scale).Offset(off)).Push(ops).Pop()
	defer clip.Rect{Max: img.Size()}.Push(ops).Pop()
	img.Add(ops)
	paint.PaintOp{}.Add(ops)
}

// pane lays out w and floats it on glass at one edge or corner of the window.
// It returns where it ended up.
func (u *ui) pane(gtx layout.Context, at layout.Direction, margin layout.Inset, radius unit.Dp, in layout.Inset, w layout.Widget) image.Rectangle {
	win := gtx.Constraints.Max
	l, t := gtx.Dp(margin.Left), gtx.Dp(margin.Top)
	room := image.Pt(win.X-l-gtx.Dp(margin.Right), win.Y-t-gtx.Dp(margin.Bottom))
	if room.X < 1 || room.Y < 1 {
		return image.Rectangle{}
	}
	inner := gtx
	inner.Constraints = layout.Constraints{Max: room}
	rec := op.Record(gtx.Ops)
	dims := in.Layout(inner, w)
	call := rec.Stop()

	free := room.Sub(dims.Size)
	p := image.Pt(l, t)
	switch at {
	case layout.N, layout.Center, layout.S:
		p.X += free.X / 2
	case layout.NE, layout.E, layout.SE:
		p.X += free.X
	}
	switch at {
	case layout.W, layout.Center, layout.E:
		p.Y += free.Y / 2
	case layout.SW, layout.S, layout.SE:
		p.Y += free.Y
	}
	r := image.Rectangle{Min: p, Max: p.Add(dims.Size)}
	rad := min(gtx.Dp(radius), dims.Size.Y/2)

	for i := 7; i > 0; i-- { // a soft shadow
		d := gtx.Dp(unit.Dp(i * 2))
		s := r.Inset(-d).Add(image.Pt(0, gtx.Dp(4)))
		paint.FillShape(gtx.Ops, rgba{A: 9}, clip.UniformRRect(s, rad+d).Op(gtx.Ops))
	}
	shape := clip.UniformRRect(r, rad)
	st := shape.Push(gtx.Ops)
	u.behind(gtx.Ops, win)
	paint.Fill(gtx.Ops, rgba{0x0B, 0x11, 0x16, 0x9E})
	u.lens(gtx, r, rad, win)
	gradient(gtx.Ops, pt(r.Min), f32.Pt(float32(r.Min.X)+float32(r.Dy())*.45, float32(r.Min.Y)+float32(r.Dy())*.9), white(0x12), white(0x02))
	event.Op(gtx.Ops, &u.paneTag) // clicks on glass don't fall through to the picture
	pointer.CursorDefault.Add(gtx.Ops)
	st.Pop()
	rim(gtx, r, rad, 0x78, 0x14)

	o := op.Offset(p).Push(gtx.Ops)
	call.Add(gtx.Ops)
	o.Pop()
	return r
}

// lens bends what is behind the pane along its edge, the way thick glass does.
func (u *ui) lens(gtx layout.Context, r image.Rectangle, rad int, win image.Point) {
	mid := pt(r.Min.Add(r.Max)).Mul(.5)
	for i, w := range []unit.Dp{11, 7, 3.5} {
		st := clip.Stroke{Path: clip.UniformRRect(r, rad).Path(gtx.Ops), Width: 2 * float32(gtx.Metric.PxPerDp) * float32(w)}.Op().Push(gtx.Ops)
		k := 1 - .07*float32(i+1)
		bend := op.Affine(f32.Affine2D{}.Scale(mid, f32.Pt(-k, -k))).Push(gtx.Ops) // light from the far side
		op := paint.PushOpacity(gtx.Ops, .16)
		u.behind(gtx.Ops, win)
		op.Pop()
		bend.Pop()
		paint.Fill(gtx.Ops, white(0x04))
		st.Pop()
	}
}

// rim is the light along the edge of the glass: bright at the top left.
func rim(gtx layout.Context, r image.Rectangle, rad int, hi, lo uint8) {
	w := float32(gtx.Dp(1))
	st := clip.Stroke{Path: clip.UniformRRect(r, rad).Path(gtx.Ops), Width: w}.Op().Push(gtx.Ops)
	gradient(gtx.Ops, pt(r.Min), pt(r.Max), white(hi), white(lo))
	st.Pop()
}

// tile is a lighter sheet lying on a pane.
func tile(gtx layout.Context, tint rgba, w layout.Widget) layout.Dimensions {
	rec := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 11, Bottom: 11, Left: 13, Right: 13}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return w(gtx)
	})
	call := rec.Stop()
	r := image.Rectangle{Max: dims.Size}
	rad := gtx.Dp(14)
	st := clip.UniformRRect(r, rad).Push(gtx.Ops)
	weight := uint8(0x10)
	if tint.R != tint.B { // coloured ones carry a meaning, so they're stronger
		weight = 0x24
	}
	gradient(gtx.Ops, f32.Point{}, f32.Pt(0, float32(r.Max.Y)), alpha(tint, weight), alpha(tint, weight/2))
	st.Pop()
	rim(gtx, r, rad, 0x26, 0x0A)
	call.Add(gtx.Ops)
	return dims
}

func (u *ui) label(size unit.Sp, s string, c rgba, w font.Weight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		l := material.Label(u.th, size, s)
		l.Color, l.Font.Weight, l.MaxLines, l.Truncator = c, w, 1, "…"
		return l.Layout(gtx)
	}
}

func (u *ui) prose(size unit.Sp, s string, c rgba, w font.Weight, al text.Alignment) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(u.th, size, s)
		l.Color, l.Font.Weight, l.Alignment, l.LineHeightScale = c, w, al, 1.32
		return l.Layout(gtx)
	}
}

func gap(h unit.Dp) layout.FlexChild  { return layout.Rigid(layout.Spacer{Height: h}.Layout) }
func hgap(w unit.Dp) layout.FlexChild { return layout.Rigid(layout.Spacer{Width: w}.Layout) }

func row(gtx layout.Context, kids ...layout.FlexChild) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
}

func dot(d unit.Dp, c rgba) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		s := gtx.Dp(d)
		halo := image.Rect(-s/2, -s/2, s+s/2, s+s/2)
		paint.FillShape(gtx.Ops, alpha(c, 0x3C), clip.Ellipse(halo).Op(gtx.Ops))
		paint.FillShape(gtx.Ops, c, clip.Ellipse{Max: image.Pt(s, s)}.Op(gtx.Ops))
		return layout.Dimensions{Size: image.Pt(s, s)}
	}
}

func icon(ic *widget.Icon, size unit.Dp, c rgba) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(size), gtx.Dp(size)))
		return ic.Layout(gtx, c)
	}
}

// bar is a progress line filled with coloured light.
func bar(gtx layout.Context, h unit.Dp, share float32, from, to rgba) layout.Dimensions {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(h))
	paint.FillShape(gtx.Ops, white(0x24), clip.UniformRRect(image.Rectangle{Max: size}, size.Y/2).Op(gtx.Ops))
	if n := int(float32(size.X) * max(0, min(1, share))); n > 0 {
		n = max(n, size.Y)
		st := clip.UniformRRect(image.Rect(0, 0, n, size.Y), size.Y/2).Push(gtx.Ops)
		gradient(gtx.Ops, f32.Point{}, f32.Pt(float32(n), 0), from, to)
		st.Pop()
	}
	return layout.Dimensions{Size: size}
}

// ease moves a named value towards its goal over a few frames.
func (u *ui) ease(gtx layout.Context, id any, goal float32) float32 {
	const dur = 160 * time.Millisecond
	a, ok := u.eases[id]
	if !ok {
		a = &easing{from: goal, goal: goal}
		u.eases[id] = a
	}
	now := func() float32 {
		t := float32(gtx.Now.Sub(a.at)) / float32(dur)
		if t >= 1 {
			return a.goal
		}
		t = 1 - (1-t)*(1-t)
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

type easing struct {
	from, goal float32
	at         time.Time
}

// button is a full-width button: coloured glass for the main act, plain for the rest.
func (u *ui) button(b *widget.Clickable, s string, main bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		hover := u.ease(gtx, b, map[bool]float32{true: 1}[b.Hovered() && gtx.Enabled()])
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			semantic.Button.Add(gtx.Ops)
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(44))
			r := image.Rectangle{Max: size}
			rad := gtx.Dp(13)
			st := clip.UniformRRect(r, rad).Push(gtx.Ops)
			switch {
			case main && gtx.Enabled():
				gradient(gtx.Ops, f32.Point{}, f32.Pt(0, float32(size.Y)), mix(leaf, white(0xFF), .12*hover), mix(leafLo, leaf, .3*hover))
			default:
				paint.Fill(gtx.Ops, white(uint8(0x10+0x10*hover)))
			}
			st.Pop()
			rim(gtx, r, rad, 0x5A, 0x14)
			if gtx.Enabled() {
				st := clip.UniformRRect(r, rad).Push(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				st.Pop()
			}
			gtx.Constraints = layout.Exact(size)
			return layout.Center.Layout(gtx, u.label(15, s, paper, font.SemiBold))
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
			d := layout.UniformInset(6).Layout(gtx, u.label(13, s, c, font.Normal))
			defer clip.Rect{Max: d.Size}.Push(gtx.Ops).Pop()
			pointer.CursorPointer.Add(gtx.Ops)
			return d
		})
	}
}

// key is a round icon button for the dock; it glows when its option is on.
func (u *ui) key(b *widget.Clickable, ic *widget.Icon, on bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		hover := u.ease(gtx, b, map[bool]float32{true: 1}[b.Hovered()])
		lit := u.ease(gtx, [2]any{b, "on"}, map[bool]float32{true: 1}[on])
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(38)
			r := image.Rect(0, 0, s, s)
			defer clip.UniformRRect(r, gtx.Dp(12)).Push(gtx.Ops).Pop()
			pointer.CursorPointer.Add(gtx.Ops)
			if a := uint8(0x22 * hover); a > 0 {
				paint.Fill(gtx.Ops, white(a))
			}
			if lit > 0 {
				gradient(gtx.Ops, f32.Point{}, f32.Pt(0, float32(s)), alpha(leaf, uint8(0xE6*lit)), alpha(leafLo, uint8(0xE6*lit)))
			}
			gtx.Constraints = layout.Exact(image.Pt(s, s))
			return layout.Center.Layout(gtx, icon(ic, 20, paper))
		})
	}
}

func (u *ui) toggle(on bool, id any) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		t := u.ease(gtx, id, map[bool]float32{true: 1}[on])
		size := image.Pt(gtx.Dp(42), gtx.Dp(25))
		r := image.Rectangle{Max: size}
		paint.FillShape(gtx.Ops, mix(white(0x2A), leafLo, t), clip.UniformRRect(r, size.Y/2).Op(gtx.Ops))
		rim(gtx, r, size.Y/2, 0x40, 0x12)
		m := gtx.Dp(3)
		k := size.Y - 2*m
		x := m + int(float32(size.X-2*m-k)*t)
		paint.FillShape(gtx.Ops, white(0xFF), clip.Ellipse{Min: image.Pt(x, m), Max: image.Pt(x+k, m+k)}.Op(gtx.Ops))
		return layout.Dimensions{Size: size}
	}
}

// spool is one AMS slot: the filament's colour, ringed by how much is left.
func spool(gtx layout.Context, s slot) layout.Dimensions {
	d := gtx.Dp(38)
	mid := f32.Pt(float32(d)/2, float32(d)/2)
	ring := func(from, share float32, c rgba, w float32) {
		if share <= 0 {
			return
		}
		rad := float32(d)/2 - w/2
		var p clip.Path
		p.Begin(gtx.Ops)
		a0 := float64(from)
		p.MoveTo(mid.Add(f32.Pt(rad*float32(math.Sin(a0)), -rad*float32(math.Cos(a0)))))
		n := max(2, int(share*48))
		for i := 1; i <= n; i++ {
			a := a0 + float64(share)*2*math.Pi*float64(i)/float64(n)
			p.LineTo(mid.Add(f32.Pt(rad*float32(math.Sin(a)), -rad*float32(math.Cos(a)))))
		}
		paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: w}.Op())
	}
	w := float32(gtx.Dp(3))
	ring(0, 1, white(0x1E), w)
	if s.remain >= 0 {
		c := white(0xB4)
		if s.active {
			c = leaf
		}
		ring(0, float32(s.remain)/100, c, w)
	} else if s.active {
		ring(0, 1, leaf, w)
	}
	in := gtx.Dp(6)
	disc := clip.Ellipse{Min: image.Pt(in, in), Max: image.Pt(d-in, d-in)}
	if s.kind != "" {
		c := s.colour
		if c.A == 0 {
			c = white(0x40)
		}
		st := disc.Push(gtx.Ops)
		gradient(gtx.Ops, f32.Pt(0, float32(in)), f32.Pt(0, float32(d-in)), mix(c, white(0xFF), .16), mix(c, rgba{A: 0xFF}, .16))
		st.Pop()
		paint.FillShape(gtx.Ops, white(0x50), clip.Stroke{Path: disc.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
		hub := gtx.Dp(3)
		m := d / 2
		paint.FillShape(gtx.Ops, rgba{A: 0x90}, clip.Ellipse{Min: image.Pt(m-hub, m-hub), Max: image.Pt(m+hub, m+hub)}.Op(gtx.Ops))
	}
	return layout.Dimensions{Size: image.Pt(d, d)}
}
