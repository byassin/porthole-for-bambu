package main

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"gioui.org/f32"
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

func trimmed(s string) string { return strings.TrimSpace(s) }

// status is the word beside the dot, and its colour.
func status(v view, stale time.Duration) (string, rgba) {
	switch v.phase {
	case phaseLive:
		if stale < v.fresh() {
			return "Live", leaf
		}
		return "Frozen", amber
	case phaseOpening:
		return "Connecting", sky
	case phaseSwitch:
		return "Camera off", coral
	case phaseAway:
		return "Offline", coral
	case phaseBusy:
		return "Camera busy", amber
	case phaseStranger:
		return "Is this yours?", amber
	}
	return "Reconnecting", amber
}

// ---- On the picture

// badge is the drop at the top left: live or not, and what matters most.
func (u *ui) badge(gtx layout.Context, v sight, stale time.Duration) {
	word, c := status(v.view, stale)
	extra := ""
	switch {
	case v.pic != nil && stale >= v.fresh():
		extra = age(stale) + " old"
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
	case v.tile.Size == small || u.full && !u.fullCards:
		extra = v.job.line(gtx.Now)
	}
	rec := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(u.camRect.Dx()-gtx.Dp(28), gtx.Dp(40))}
	kids := []layout.FlexChild{layout.Rigid(dot(8, c)), hgap(8), layout.Rigid(u.label(13, word, paper, bold))}
	if extra != "" {
		kids = append(kids, hgap(9), layout.Rigid(u.label(13, extra, mist, medium)))
	}
	d := row(g, kids...)
	call := rec.Stop()
	if c := u.eases["corner"]; extra != "" && c != nil && c.goal > 0 && !u.full && d.Size.X+gtx.Dp(28+28+84) > u.camRect.Dx() {
		rec = op.Record(gtx.Ops) // the buttons need the room
		d = row(g, kids[:3]...)
		call = rec.Stop()
	}
	h := gtx.Dp(34)
	w := u.ease(gtx, "badge", float32(d.Size.X+gtx.Dp(28)), 260*time.Millisecond)
	at := u.camRect.Min.Add(image.Pt(gtx.Dp(14), gtx.Dp(14)))
	r := image.Rectangle{Min: at, Max: at.Add(image.Pt(int(w), h))}
	u.drop(gtx, "badge", []blob{boxBlob(r, float32(h)/2)}, 0)
	in := clip.UniformRRect(r, h/2).Push(gtx.Ops)
	o := op.Offset(at.Add(image.Pt(gtx.Dp(14), (h-d.Size.Y)/2))).Push(gtx.Ops)
	call.Add(gtx.Ops)
	o.Pop()
	in.Pop()
}

type tool struct {
	b    *widget.Clickable
	icon string
	lit  bool
	tip  string
	wide string // words in place of an icon
}

// quiet says whether the camera's buttons were sent away by a click.
func (u *ui) quiet(v sight) bool {
	if v.pic == nil {
		return false
	}
	return u.full && u.fullQuiet || !u.full && v.tile.Quiet
}

// tools are the drops that come with the mouse: they start as one and part.
func (u *ui) tools(gtx layout.Context, v sight) {
	left := !u.quiet(v) && u.near(gtx, v.pic == nil)
	t := u.ease(gtx, "tools", on(left), 320*time.Millisecond)
	bottom := u.camRect.Max.Y - gtx.Dp(14)
	if t <= .01 {
		u.toast(gtx, bottom)
		return
	}
	fade := paint.PushOpacity(gtx.Ops, min(1, t*1.6))

	size, pad, between := unit.Dp(36), gtx.Dp(4), gtx.Dp(9)
	wide := u.camRect.Dx()
	switch {
	case wide < gtx.Dp(300):
		size, between = 28, gtx.Dp(6)
	case wide < gtx.Dp(384):
		size = 32
	}
	var groups [][]tool
	if v.pic != nil {
		if !u.full {
			groups = append(groups, []tool{{b: &u.topKey, icon: "pin", lit: v.tile.OnTop, tip: "Keep on top"}})
		}
		zoom := []tool{{b: &u.outKey, icon: "minus", tip: "Zoom out"}}
		if wide >= gtx.Dp(330) { // always there, so that the keys beside it stay put
			say := "1×"
			if u.zoom > 1 {
				say = fmt.Sprintf("%.1f×", u.zoom)
			}
			zoom = append(zoom, tool{b: &u.resetKey, wide: say, tip: "Whole picture"})
		}
		zoom = append(zoom, tool{b: &u.inKey, icon: "plus", tip: "Zoom in"})
		groups = append(groups, zoom)
	}
	last := []tool{}
	if v.pic != nil {
		full, tip := "maximize", "Full screen"
		if u.full {
			full, tip = "minimize", "Leave full screen"
		}
		more := [3]string{"Show the print too", "Show everything", "Show only the camera"}[v.tile.Size]
		if u.full {
			more = "Print details"
		}
		last = append(last, tool{b: &u.infoKey, icon: "rows-2", lit: u.full && u.fullCards, tip: more}, tool{b: &u.fullKey, icon: full, tip: tip})
	}
	last = append(last, tool{b: &u.gearKey, icon: "settings-2", lit: u.open == sheetSettings, tip: "Settings"})
	groups = append(groups, last)

	px := func(d unit.Dp) int { return gtx.Dp(d) }
	widths := make([]int, len(groups))
	total := between * (len(groups) - 1)
	for i, g := range groups {
		widths[i] = 2 * pad
		for _, k := range g {
			if k.wide != "" {
				widths[i] += px(46)
			} else {
				widths[i] += px(size)
			}
		}
		total += widths[i]
	}
	h := px(size) + 2*pad
	mid := float32(u.camRect.Min.X+u.camRect.Max.X) / 2
	y := u.camRect.Max.Y - px(14) - h
	x := int(mid) - total/2
	var shape []blob
	type spot struct{ at, w int }
	var spots []spot
	for i := range groups {
		c := float32(x) + float32(widths[i])/2
		c = mid + (c-mid)*(.35+.65*t)
		w := float32(widths[i]) * (.55 + .45*t)
		shape = append(shape, blob{c, float32(y) + float32(h)/2 + (1-t)*float32(px(10)), w / 2, float32(h) / 2, float32(h) / 2})
		spots = append(spots, spot{int(c - float32(widths[i])/2), widths[i]})
		x += widths[i] + between
	}
	u.drop(gtx, "tools", shape, 14)
	u.glassArea(gtx, image.Rect(int(mid)-total/2, y, int(mid)-total/2+total, y+h))
	tip, tipAt := "", 0
	for i, g := range groups {
		kx := spots[i].at + pad
		for _, k := range g {
			o := op.Offset(image.Pt(kx, y+pad+int((1-t)*float32(px(10))))).Push(gtx.Ops)
			g := gtx
			g.Constraints = layout.Constraints{Max: image.Pt(px(60), px(size))}
			w := px(size)
			if k.wide != "" {
				w = px(46)
				g.Constraints = layout.Exact(image.Pt(w, px(size)))
				k.b.Layout(g, func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, u.label(12.5, k.wide, paper, bold))
				})
			} else {
				u.key(k.b, k.icon, k.lit, size)(g)
			}
			o.Pop()
			if k.b.Hovered() {
				tip, tipAt = k.tip, kx+w/2
			}
			kx += w
		}
	}
	fade.Pop()
	if !u.toast(gtx, y-px(10)) && tip != "" && t > .9 {
		u.tip(gtx, tip, tipAt, y-px(10))
	}
}

// glassArea keeps clicks beside a button from reaching the picture.
func (u *ui) glassArea(gtx layout.Context, r image.Rectangle) {
	defer clip.UniformRRect(r, r.Dy()/2).Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &u.glassTag)
	pointer.CursorDefault.Add(gtx.Ops)
}

// toast shows what was just said, and fades.
func (u *ui) toast(gtx layout.Context, bottom int) bool {
	const stay = 2 * time.Second
	left := stay - gtx.Now.Sub(u.noteAt)
	t := u.ease(gtx, "toast", on(u.note != "" && left > 0), 220*time.Millisecond)
	if u.note == "" || left <= 0 && t <= .01 {
		return false
	}
	if left > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
	}
	defer paint.PushOpacity(gtx.Ops, t).Pop()
	u.tip(gtx, u.note, (u.camRect.Min.X+u.camRect.Max.X)/2, bottom)
	return true
}

func (u *ui) tip(gtx layout.Context, s string, x, bottom int) {
	rec := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: u.camRect.Size()}
	d := u.label(12, s, paper, medium)(g)
	call := rec.Stop()
	w, h := d.Size.X+gtx.Dp(22), gtx.Dp(27)
	x = max(u.camRect.Min.X+gtx.Dp(8)+w/2, min(u.camRect.Max.X-gtx.Dp(8)-w/2, x))
	r := image.Rect(x-w/2, bottom-h, x-w/2+w, bottom)
	u.drop(gtx, "tip", []blob{boxBlob(r, float32(h)/2)}, 0)
	defer op.Offset(r.Min.Add(image.Pt(gtx.Dp(11), (h-d.Size.Y)/2))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// corner holds what a title bar would: put away, and close.
func (u *ui) corner(gtx layout.Context, v sight) {
	if !u.full {
		u.handles(gtx, u.camRect, []tool{{b: &u.minKey, icon: "minus"}, {b: &u.closeKey, icon: "x"}}, !u.quiet(v) && u.near(gtx, false))
	}
}

// grip is the mark in the camera's corner that says it can be pulled bigger.
// It comes with the mouse even when the buttons were sent away.
func (u *ui) grip(gtx layout.Context) {
	if u.full {
		return
	}
	t := u.ease(gtx, "grip", on(u.edge || u.near(gtx, false)), 260*time.Millisecond)
	hot := u.ease(gtx, "grip hot", on(u.edge), quick)
	if t <= .01 {
		return
	}
	px := gtx.Metric.PxPerDp
	end := pt(u.camRect.Max)
	in, r := 8*px, 13*px
	arc := func(width float32, c rgba) {
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(end.X-in, end.Y-in-r))
		k := r * .5523
		p.CubeTo(f32.Pt(end.X-in, end.Y-in-r+k), f32.Pt(end.X-in-r+k, end.Y-in), f32.Pt(end.X-in-r, end.Y-in))
		paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: width}.Op())
		for _, at := range []f32.Point{{X: end.X - in, Y: end.Y - in - r}, {X: end.X - in - r, Y: end.Y - in}} { // round ends
			h := width / 2
			paint.FillShape(gtx.Ops, c, clip.Ellipse(image.Rect(int(at.X-h+.5), int(at.Y-h+.5), int(at.X+h+.5), int(at.Y+h+.5))).Op(gtx.Ops))
		}
	}
	defer paint.PushOpacity(gtx.Ops, t).Pop()
	arc((4.6+1.2*hot)*px, rgba{A: 0x50})
	arc((2.8+1.2*hot)*px, white(uint8(0xD8+0x27*hot)))
}

// cardCorner is the same for a widget without a camera.
func (u *ui) cardCorner(gtx layout.Context, r image.Rectangle) {
	if (u.open == sheetNone || u.aside) && u.eng.Load() != nil {
		u.handles(gtx, r, []tool{{b: &u.infoKey, icon: "rows-2"}, {b: &u.gearKey, icon: "settings-2"}, {b: &u.closeKey, icon: "x"}}, u.near(gtx, false))
	}
}

// near says whether the mouse was just here, and has the frame that comes when
// it no longer was.
func (u *ui) near(gtx layout.Context, always bool) bool {
	const stay = 2200 * time.Millisecond
	left := stay - gtx.Now.Sub(u.moved)
	if (u.over || u.onGlass || u.edge) && !u.full {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)}) // to look again
		return true
	}
	for _, b := range u.keys() {
		if b.Hovered() {
			left = stay
		}
	}
	if always {
		return true
	}
	if left > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
	}
	return left > 0
}

func (u *ui) handles(gtx layout.Context, r image.Rectangle, list []tool, show bool) {
	t := u.ease(gtx, "corner", on(show), 320*time.Millisecond)
	if t <= .01 {
		return
	}
	defer paint.PushOpacity(gtx.Ops, min(1, t*1.6)).Pop()
	s := float32(gtx.Dp(34))
	in := gtx.Dp(14)
	if !u.camShown {
		in = gtx.Dp(11)
	}
	y := float32(r.Min.Y+in) + s/2
	last := float32(r.Max.X-in) - s/2
	var shape []blob
	for i := range list { // they start as one drop and part
		x := last - t*float32(len(list)-1-i)*(s+float32(gtx.Dp(6)))
		shape = append(shape, blob{x, y, s / 2, s / 2, s / 2})
	}
	u.drop(gtx, "corner", shape, 12)
	u.glassArea(gtx, image.Rect(int(shape[0].cx-s/2), int(y-s/2), int(last+s/2), int(y+s/2)))
	for i, k := range list {
		o := op.Offset(image.Pt(int(shape[i].cx-s/2), int(y-s/2))).Push(gtx.Ops)
		u.key(k.b, k.icon, k.lit, 34)(gtx)
		o.Pop()
	}
}

// waiting fills the camera card when there is no picture to show.
func (u *ui) waiting(gtx layout.Context, v sight) {
	r := u.camRect
	name, words := "", ""
	switch v.phase {
	case phaseSwitch:
		name = "video-off"
	case phaseAway:
		name = "wifi-off"
	case phaseBusy:
		name = "eye"
	case phaseStranger:
		name = "lock"
	default:
		words = "Connecting to your printer"
	}
	mid := r.Min.Add(r.Size().Div(2))
	s := gtx.Dp(76)
	at := image.Rect(mid.X-s/2, mid.Y-s/2, mid.X+s/2, mid.Y+s/2)
	if words != "" {
		at = at.Sub(image.Pt(0, gtx.Dp(14)))
	}
	u.drop(gtx, "waiting", []blob{boxBlob(at, float32(s)/2)}, 0)
	if name != "" {
		o := op.Offset(at.Min.Add(image.Pt(s/2-gtx.Dp(15), s/2-gtx.Dp(15)))).Push(gtx.Ops)
		u.icon(name, 30, paper)(gtx)
		o.Pop()
		return
	}
	// A bright bead circles inside the drop.
	a := float64(gtx.Now.UnixMilli()%1400) / 1400 * 2 * math.Pi
	rad := float64(s) * .27
	for i := 14; i >= 0; i-- {
		b := a - float64(i)*.17
		c := f32.Pt(float32(at.Min.X+s/2)+float32(math.Cos(b)*rad), float32(at.Min.Y+s/2)+float32(math.Sin(b)*rad))
		k := float32(15-i) / 15
		h := float32(gtx.Dp(4)) * (.45 + .55*k) / 1
		paint.FillShape(gtx.Ops, alpha(mix(sky, leaf, k), uint8(230*k*k)), clip.Ellipse(image.Rect(int(c.X-h), int(c.Y-h), int(c.X+h), int(c.Y+h))).Op(gtx.Ops))
	}
	gtx.Execute(op.InvalidateCmd{})
	rec := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: r.Size()}
	d := u.label(14, words, mist, medium)(g)
	call := rec.Stop()
	defer op.Offset(image.Pt(mid.X-d.Size.X/2, at.Max.Y+gtx.Dp(16))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// ---- Cards

// accent is the filament's own colour when it shows up on a dark card.
func accent(j job) rgba {
	switch j.state {
	case "PAUSE":
		return amber
	case "FAILED":
		return coral
	case "FINISH":
		return leaf
	}
	for _, a := range j.ams {
		for _, s := range a.slots {
			if c := rgba(s.colour); s.active && s.kind != "" && lightness(c) > .28 {
				return c
			}
		}
	}
	return leaf
}

func feeding(j job) string {
	for i, a := range j.ams {
		for n, s := range a.slots {
			if s.active && s.kind != "" {
				if a.id >= 128 {
					return s.kind + " · AMS HT"
				}
				if len(j.ams) > 1 {
					return fmt.Sprintf("%s · AMS %d, slot %d", s.kind, i+1, n+1)
				}
				return fmt.Sprintf("%s · slot %d", s.kind, n+1)
			}
		}
	}
	return "Print"
}

func (u *ui) printCard(v sight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		j := v.job
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		col := layout.Flex{Axis: layout.Vertical}
		if !j.fresh(gtx.Now) {
			return col.Layout(gtx, layout.Rigid(u.label(13, "Print", mist, medium)), gap(3),
				layout.Rigid(u.label(17, "Waiting for the printer's status", paper, bold)))
		}
		c := accent(j)
		state := c
		if j.printing() && j.state != "PAUSE" {
			state = leaf
		}
		busy := j.printing() || j.state == "FAILED"
		head := "Print"
		if j.printing() {
			head = feeding(j)
		}
		name := j.name
		if name == "" || !busy && j.state != "FINISH" {
			name = "Nothing printing"
		}
		kids := []layout.FlexChild{
			layout.Rigid(apart(u.label(13, head, mist, medium), func(gtx layout.Context) layout.Dimensions {
				return row(gtx, layout.Rigid(dot(7, state)), hgap(7), layout.Rigid(u.label(13, j.word(), state, bold)))
			}, layout.Middle)),
			gap(3), layout.Rigid(u.label(18, name, paper, bold)),
		}
		if busy {
			layers := ""
			if j.layers > 0 {
				layers = fmt.Sprintf("Layer %d of %d", j.layer, j.layers)
			}
			kids = append(kids, layout.Rigid(apart(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(u.label(46, fmt.Sprint(j.percent), paper, medium)), hgap(2), layout.Rigid(u.label(21, "%", mist, medium)))
			}, u.label(13, layers, mist, medium), layout.Baseline)),
				gap(5), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return u.bar(gtx, 8, float32(j.percent)/100, c, j.state == "RUNNING" && u.camShown)
				}))
			if j.minutes > 0 && j.printing() {
				done := ""
				if j.state != "PAUSE" {
					done = "Done " + clock(j.minutes)
				}
				kids = append(kids, gap(11), layout.Rigid(apart(u.label(14, span(j.minutes)+" left", paper, bold), u.label(13, done, mist, medium), layout.Baseline)))
			}
		}
		for _, p := range j.problems {
			if t := errorTable()[p]; t != "" && p != cancelled {
				kids = append(kids, gap(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return well(gtx, alpha(amber, 0x14), layout.UniformInset(12), func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Flex{}.Layout(gtx, layout.Rigid(u.icon("bell", 17, amber)), hgap(10), layout.Flexed(1, u.prose(13, t, paper, medium, text.Start)))
					})
				}))
			}
		}
		return col.Layout(gtx, kids...)
	}
}

func (u *ui) heatCard(v sight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		j := v.job
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		type cell struct {
			icon, name string
			c          rgba
			h          heat
		}
		var cells []cell
		for _, n := range j.nozzles {
			cells = append(cells, cell{"flame", n.name, ember, n.heat})
		}
		if j.bed != nil {
			cells = append(cells, cell{"heater", "Bed", amber, *j.bed})
		}
		if j.chamber != nil {
			cells = append(cells, cell{"thermometer", "Chamber", sky, *j.chamber})
		}
		per := len(cells)
		if gtx.Constraints.Max.X < gtx.Dp(330) {
			per = 2
		}
		var kids []layout.FlexChild
		for i := 0; i < len(cells); i += per {
			var line []layout.FlexChild
			for n, c := range cells[i:min(i+per, len(cells))] {
				if n > 0 {
					line = append(line, hgap(8))
				}
				line = append(line, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return well(gtx, white(0x07), layout.Inset{Top: 10, Bottom: 10, Left: 10, Right: 3}, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						col := c.c
						if c.h.target == 0 && c.name != "Chamber" {
							col = faint
						}
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return row(gtx, layout.Rigid(u.icon(c.icon, 13, col)), hgap(5), layout.Rigid(u.label(11.5, c.name, mist, medium)))
							}), gap(3),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								goal := ""
								if d := c.h.target - c.h.now; c.h.target > 0 && (d > 2 || d < -2) {
									goal = degrees(c.h.target)
								}
								return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, layout.Rigid(u.label(22, degrees(c.h.now), paper, medium)), hgap(4), layout.Rigid(u.label(11, goal, faint, medium)))
							}))
					})
				}))
			}
			if i > 0 {
				kids = append(kids, gap(8))
			}
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Flex{}.Layout(gtx, line...) }))
		}
		for n, a := range j.ams {
			name := "AMS"
			if len(j.ams) > 1 {
				name = fmt.Sprintf("AMS %d", n+1)
			}
			if a.id >= 128 {
				name = "AMS HT"
			}
			if len(kids) > 0 {
				kids = append(kids, gap(16))
			}
			kids = append(kids, layout.Rigid(apart(u.label(12, name, mist, bold), func(gtx layout.Context) layout.Dimensions {
				if a.humidity < 0 {
					return layout.Dimensions{}
				}
				return row(gtx, layout.Rigid(u.icon("droplet", 12, sky)), hgap(4), layout.Rigid(u.label(12, fmt.Sprintf("%d%%", a.humidity), mist, medium)))
			}, layout.Middle)), gap(11), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				across := 4
				if len(a.slots) > 8 {
					across = 5
				}
				var lines, line []layout.FlexChild
				for i, s := range a.slots {
					if i > 0 && i%across == 0 {
						full := line
						lines, line = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Flex{}.Layout(gtx, full...) }), gap(12)), nil
					}
					line = append(line, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						kind, c, left := s.kind, paper, " "
						if kind == "" {
							kind, c = "Empty", faint
						} else if s.remain >= 0 {
							left = fmt.Sprintf("%d%%", s.remain)
						}
						return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return spool(gtx, s) }), gap(7),
							layout.Rigid(u.label(13, kind, c, bold)), layout.Rigid(u.label(12, left, mist, medium)))
					}))
				}
				for len(lines) > 0 && len(line) < across { // the last ones line up with those above
					line = append(line, layout.Flexed(1, layout.Spacer{}.Layout))
				}
				lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Flex{}.Layout(gtx, line...) }))
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
			}))
		}
		if len(kids) == 0 {
			kids = append(kids, layout.Rigid(u.label(14, "No temperatures or AMS reported", mist, medium)))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
}

// helpCard explains why there is no picture, in place of a guess. It is nil
// while a short hiccup needs no explaining.
func (u *ui) helpCard(v sight) layout.Widget {
	var title, foot string
	var steps []string
	switch v.phase {
	case phaseSwitch:
		title = "The printer's camera switch is off"
		steps = []string{"On the printer, open Settings, then General.", "Turn on LAN Only Liveview."}
		foot = "Leave LAN Only Mode off, so cloud printing and Bambu Handy keep working. The picture starts by itself."
	case phaseAway:
		title = "The printer isn't answering"
		steps = []string{"Check that it's switched on.", "Check that it's on the same network as this computer.", "If its address changed, choose Change printer."}
		if networkWords != "" {
			steps = append(steps[:2], networkWords, steps[2])
		}
		foot = "Porthole keeps looking and picks it up by itself."
	case phaseBusy:
		if v.stills {
			title = "The printer sends no picture"
			steps = []string{"On the printer, open Settings, then Camera Options, and turn on Video.", "Close the camera view in Bambu Studio or any other viewer."}
			foot = "The printer answers, but no picture comes. Porthole keeps trying."
			break
		}
		title = "The camera may be busy"
		steps = []string{"Close the camera view in Bambu Studio or any other viewer.", "Still nothing? Turn LAN Only Liveview off and on again on the printer."}
		foot = "The printer answers but sends no picture. It may only serve one viewer this way. Porthole keeps trying."
	case phaseStranger:
		title = "Is this your printer?"
		steps = []string{"Check that your printer is on, and that its own screen shows the address " + v.claim.ip + ".", "Say yes only if you updated or reset it, or if it moved to a new address."}
		foot = "Something at that address says it's your printer, but its certificate isn't one Porthole knows. Your access code hasn't been sent to it."
	case phaseLost:
		if v.tries < 3 && v.pic != nil {
			return nil
		}
		title = "The picture stopped"
		steps = []string{"Check the printer's Wi-Fi signal.", "Close other camera views."}
		foot = "Porthole keeps trying."
	default:
		return nil
	}
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		kids := []layout.FlexChild{layout.Rigid(u.prose(19, title, paper, bold, text.Start)), gap(14)}
		for i, s := range steps {
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx, layout.Rigid(u.number(i+1)), hgap(11), layout.Flexed(1, u.prose(14, s, paper, normal, text.Start)))
			}), gap(9))
		}
		kids = append(kids, gap(4), layout.Rigid(u.prose(13, foot, mist, normal, text.Start)), gap(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if v.phase == phaseStranger {
				return row(gtx, layout.Flexed(1, u.button(&u.mineBtn, "Yes, it's mine", false)), hgap(9), layout.Flexed(1, u.button(&u.helpChangeBtn, "Change printer", false)))
			}
			return row(gtx, layout.Flexed(1, u.button(&u.retryBtn, "Try now", true)), hgap(9), layout.Flexed(1, u.button(&u.helpChangeBtn, "Change printer", false)))
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
}

func (u *ui) number(n int) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		s := gtx.Dp(21)
		r := image.Rect(0, 0, s, s)
		paint.FillShape(gtx.Ops, white(0x0E), clip.Ellipse(r).Op(gtx.Ops))
		gtx.Constraints = layout.Exact(r.Max)
		return layout.Center.Layout(gtx, u.label(12, fmt.Sprint(n), paper, bold))
	}
}

func hairline(gtx layout.Context) layout.Dimensions {
	s := image.Pt(gtx.Constraints.Max.X, max(1, gtx.Dp(1)))
	paint.FillShape(gtx.Ops, white(0x06), clip.Rect{Max: s}.Op())
	return layout.Dimensions{Size: s}
}

func (u *ui) settingsCard(v sight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		line := func(b *widget.Clickable, icon string, c rgba, name, about string, right layout.Widget) layout.FlexChild {
			return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					in := unit.Dp(11)
					if u.tight {
						in = 7
					}
					return layout.Inset{Top: in, Bottom: in}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return row(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return well(gtx, alpha(c, 0x16), layout.UniformInset(8), u.icon(icon, 17, c))
						}), hgap(12), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if u.tight {
								d := u.label(14.5, name, paper, bold)(gtx)
								d.Size.X = gtx.Constraints.Max.X
								return d
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(u.label(14.5, name, paper, bold)), gap(2), layout.Rigid(u.prose(12.5, about, mist, normal, text.Start)))
						}), hgap(12), layout.Rigid(right))
					})
				})
			})
		}
		more := func(s string) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return row(gtx, layout.Rigid(u.label(13, s, mist, medium)), hgap(3), layout.Rigid(u.icon("chevron-right", 15, faint)))
			}
		}
		last := line(&u.quitRow, "power", coral, "Quit Porthole", closeWords, more("Quit"))
		if !v.alone {
			last = line(&u.removeRow, "x", coral, "Remove widget", "Your other widgets stay.", more("Remove"))
		}
		where := "Printer"
		if u.tight {
			where += " at " + v.t.host
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(apart(u.label(19, "Settings", paper, bold), func(gtx layout.Context) layout.Dimensions {
				return u.key(&u.doneBtn, "x", false, 30)(gtx)
			}, layout.Middle)), gap(8),
			layout.Rigid(u.sizePick(&u.sizes, v.tile, v)), gap(8),
			line(&u.blindRow, "video", sky, "Show the camera", "In this widget.", u.toggle(!v.tile.Blind, &u.blindRow)),
			layout.Rigid(hairline),
			line(&u.alertsRow, "bell", leaf, "Print alerts", "Finished, failed, paused, or a problem.", u.toggle(!v.set.AlertsOff, &u.alertsRow)),
			layout.Rigid(hairline),
			line(&u.keepRow, "clock", sky, "Camera on while printing", "So it opens at once after hiding.", u.toggle(v.set.KeepAlive, &u.keepRow)),
			layout.Rigid(hairline),
			line(&u.topRow, "pin", violet, "Keep on top", "Stays above your other windows.", u.toggle(v.tile.OnTop, &u.topRow)),
			layout.Rigid(hairline),
			line(&u.addRow, "plus", leaf, "Add a widget", "Any size, with or without the camera.", more("")),
			layout.Rigid(hairline),
			line(&u.changeRow, "printer", amber, where, "At "+v.t.host, more("Change")),
			layout.Rigid(hairline),
			last,
			gap(4), layout.Rigid(u.prose(12.5, shortcutWords, faint, normal, text.Start)))
	}
}

func (u *ui) field(ed *widget.Editor, hint string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		rec := op.Record(gtx.Ops)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		d := layout.Inset{Top: 13, Bottom: 13, Left: 17, Right: 17}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			st := material.Editor(u.th, ed, hint)
			st.TextSize, st.HintColor, st.Color, st.SelectionColor = 15.5, faint, paper, alpha(leaf, 0x60)
			return st.Layout(gtx)
		})
		call := rec.Stop()
		r := image.Rectangle{Max: d.Size}
		rad := gtx.Dp(16)
		fillRound(gtx.Ops, r, rad, rgba{A: 0x4C})
		f := u.ease(gtx, ed, on(gtx.Focused(ed)), quick)
		if f > 0 {
			paint.FillShape(gtx.Ops, alpha(leaf, uint8(0xC0*f)), clip.Stroke{Path: clip.UniformRRect(r, rad).Path(gtx.Ops), Width: gtx.Metric.PxPerDp * 1.5}.Op())
		}
		call.Add(gtx.Ops)
		return d
	}
}

// sorry puts a failed attempt into words.
func sorry(err error) string {
	switch {
	case errors.Is(err, errCode):
		return "The printer said no to that code. Codes change when the printer makes a new one, so copy it from its screen."
	case errors.Is(err, errSwitch):
		return "That printer's camera is off. On its screen: Settings, General, LAN Only Liveview."
	case errors.Is(err, errOther):
		return "That's a different printer from the one you used at this address before. If that's right, press the button again."
	case errors.Is(err, errStranger):
		return "That printer's certificate has changed, so your code wasn't sent. If you updated or reset the printer, press the button again."
	case errors.Is(err, errAway):
		return "That printer isn't answering. Is it on, and on this network?"
	case errors.Is(err, errBusy):
		return "That printer answered but sent no picture. Close its camera view in other apps and try again."
	}
	return "That printer sent no picture. Try again."
}

// setupCard asks for a printer: the first one, another one, or a new code.
func (u *ui) setupCard(v sight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		pick := u.pick(v)
		_, known := v.set.find(pick)
		known = known && v.choosing && !u.manual
		if !u.focused {
			u.focused = true
			if u.manual {
				gtx.Execute(key.FocusCmd{Tag: &u.addr})
			} else {
				gtx.Execute(key.FocusCmd{Tag: &u.code})
			}
		}
		var kids []layout.FlexChild
		add := func(c ...layout.FlexChild) { kids = append(kids, c...) }
		say := func(size unit.Sp, s string, c rgba) layout.FlexChild {
			return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				w := normal
				if size > 18 {
					w = bold
				}
				return u.prose(size, s, c, w, text.Start)(gtx)
			})
		}
		badCode := v.phase == phaseCode && !v.choosing
		if !u.camShown && !u.aside {
			add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				s := gtx.Dp(60)
				k := float32(s) / float32(u.mark.Size().X)
				drawImage(gtx.Ops, u.mark, f32.Pt(k, k), f32.Point{})
				return layout.Dimensions{Size: image.Pt(s, s)}
			}), gap(16))
		}
		switch {
		case badCode:
			add(say(21, "The access code doesn't work", paper), gap(4), say(13.5, "The printer at "+v.t.host+" refused it, so it may have changed.", mist), gap(16))
		case u.manual:
			add(say(21, "Where is the printer?", paper), gap(14), layout.Rigid(u.field(&u.addr, "Address, like 192.168.1.50")), gap(9))
		case u.forNew:
			add(say(21, "Another printer", paper), gap(12))
		case v.choosing:
			add(say(21, "Change printer", paper), gap(12))
		case len(v.list) == 1:
			add(say(21, "Found your printer", paper), gap(4), say(13.5, "It's at "+v.list[0].host+".", mist), gap(16))
		case len(v.list) > 1:
			add(say(21, "Which printer?", paper), gap(12))
		default:
			s := "Make sure it's on, and on the same network as this computer. " + networkWords
			if !v.scanned {
				s = "This takes a moment."
			}
			add(say(21, "Looking for your printer…", paper), gap(4), say(13.5, trimmed(s), mist), gap(16))
		}
		if !u.manual && !badCode && (v.choosing || len(v.list) > 1) {
			u.havePicks(len(v.list))
			for i, c := range v.list {
				about := "New"
				switch {
				case c.current:
					about = "Showing now"
				case c.known:
					about = "Used before"
				}
				add(layout.Rigid(u.choiceRow(&u.picks[i], c.host, about, c.same(pick))), gap(8))
			}
			if v.choosing && len(v.list) < 2 && !(u.forNew && len(v.list) == 1) {
				s := "Looking for others…"
				if v.scanned {
					s = "No other printer found on this network."
				}
				add(say(13, s, mist), gap(8))
			}
			add(gap(3))
		}
		hint := "Access code"
		if known {
			hint = "Access code (saved)"
		}
		add(layout.Rigid(u.field(&u.code, hint)), gap(8))
		if known {
			add(say(12.5, "Leave it empty to use the saved code.", mist))
		} else {
			add(say(12.5, "It's on the printer's screen, with its network settings.", mist))
		}
		note := u.hint
		if note == "" && u.failed != nil {
			note = sorry(u.failed)
			if v.choosing {
				note += " Your saved printer hasn't changed."
			}
		}
		if note != "" {
			add(gap(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return well(gtx, alpha(amber, 0x14), layout.UniformInset(12), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return u.prose(13, note, paper, normal, text.Start)(gtx)
				})
			}))
		}
		add(gap(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			live, s := gtx, "Watch"
			if u.forNew {
				s = "Use this one"
			}
			if v.trying {
				s = "Connecting…"
				gtx = gtx.Disabled()
			}
			main := u.button(&u.watchBtn, s, true)
			if !v.choosing {
				return main(gtx)
			}
			return row(gtx, layout.Flexed(1, main), hgap(9), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				c := gtx.Constraints
				gtx = live
				gtx.Constraints = c
				return u.button(&u.cancelBtn, "Cancel", false)(gtx)
			}))
		}), gap(6))
		foot := u.link(&u.manualBtn, map[bool]string{false: "Type its address instead", true: "Pick from the network"}[u.manual])
		if badCode {
			foot = u.link(&u.otherBtn, "Use another printer")
		}
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.N.Layout(gtx, foot)
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
}

func (u *ui) choiceRow(b *widget.Clickable, name, about string, picked bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			t := u.ease(gtx, b, on(picked), quick)
			c := mix(white(0x07), alpha(leaf, 0x1A), t)
			return well(gtx, c, layout.Inset{Top: 12, Bottom: 12, Left: 15, Right: 13}, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return apart(u.label(14.5, name, paper, bold), func(gtx layout.Context) layout.Dimensions {
					mark := layout.Rigid(layout.Spacer{Width: 18, Height: 18}.Layout)
					if picked {
						mark = layout.Rigid(u.icon("check", 18, leaf))
					}
					return row(gtx, layout.Rigid(u.label(12.5, about, mist, medium)), hgap(8), mark)
				}, layout.Middle)(gtx)
			})
		})
	}
}

func (u *ui) havePicks(n int) {
	for len(u.picks) < n {
		u.picks = append(u.picks, widget.Clickable{})
	}
}

// glanceCard is the smallest widget: how far, and how long still.
func (u *ui) glanceCard(v sight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		j := v.job
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		fresh := j.fresh(gtx.Now)
		c := accent(j)
		busy := fresh && (j.printing() || j.state == "FAILED")
		return row(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(74)
			size := image.Pt(s, s)
			share, mid := float32(0), u.icon("printer", 26, mist)
			if busy {
				share = u.ease(gtx, "glance", float32(j.percent)/100, 600*time.Millisecond)
				mid = func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx, layout.Rigid(u.label(22, fmt.Sprint(j.percent), paper, medium)), hgap(1), layout.Rigid(u.label(11, "%", mist, medium)))
				}
			} else if fresh && j.state == "FINISH" {
				share, mid = 1, u.icon("check", 30, leaf)
			}
			for i := 3; i > 0 && share > 0; i-- {
				o := op.Offset(image.Pt(-i*gtx.Dp(1), -i*gtx.Dp(1))).Push(gtx.Ops)
				ring(gtx, float32(s+2*i*gtx.Dp(1)), float32(gtx.Dp(7)+2*i*gtx.Dp(1)), share, rgba{}, alpha(c, 12))
				o.Pop()
			}
			ring(gtx, float32(s), float32(gtx.Dp(7)), share, white(0x0B), c)
			gtx.Constraints = layout.Exact(size)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return mid(gtx)
			})
		}), hgap(15), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			head, big, foot := "", "Waiting for status", ""
			hc := mist
			if fresh {
				head, hc, big = j.word(), c, "Nothing printing"
				if j.printing() && j.state != "PAUSE" {
					hc = leaf
				}
				if j.name != "" && (busy || j.state == "FINISH") {
					big = j.name
				}
				if j.minutes > 0 && j.printing() {
					big = span(j.minutes) + " left"
					foot = "Done " + clock(j.minutes)
					if j.state == "PAUSE" {
						foot = j.name
					}
				}
			}
			kids := []layout.FlexChild{}
			if head != "" {
				kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return row(gtx, layout.Rigid(dot(7, hc)), hgap(7), layout.Rigid(u.label(12.5, head, hc, bold)))
				}), gap(3))
			}
			kids = append(kids, layout.Rigid(u.label(17, big, paper, bold)))
			if foot != "" {
				kids = append(kids, gap(2), layout.Rigid(u.label(12.5, foot, mist, medium)))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
		}))
	}
}

// addCard puts together another widget: its size, what's in it, whose it is.
func (u *ui) addCard(v sight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		n := u.newTile
		kids := []layout.FlexChild{
			layout.Rigid(u.label(19, "Add a widget", paper, bold)), gap(14),
			layout.Rigid(u.sizePick(&u.looks, n, v)), gap(6),
		}
		if v.shownAlready(n) {
			kids = append(kids, gap(4), layout.Rigid(u.prose(12.5, "Another widget already shows this.", amber, medium, text.Start)), gap(2))
		}
		kids = append(kids,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return u.camRow.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 11, Bottom: 11}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return row(gtx, layout.Rigid(u.icon("video", 18, sky)), hgap(11), layout.Flexed(1, apart(u.label(14.5, "Show the camera", paper, bold), u.toggle(!n.Blind, &u.camRow), layout.Middle)))
					})
				})
			}),
			layout.Rigid(hairline), gap(12))
		u.havePicks(len(v.set.printers))
		for i, p := range v.set.printers {
			kids = append(kids, layout.Rigid(u.choiceRow(&u.picks[i], p.host, "", p.id() == n.Printer)), gap(8))
		}
		kids = append(kids, layout.Rigid(u.link(&u.newPrinterRow, "Use a printer that isn't here yet")), gap(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return row(gtx, layout.Flexed(1, u.button(&u.addBtn, "Add widget", true)), hgap(9), layout.Flexed(1, u.button(&u.addCancel, "Cancel", false)))
			}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
}

var sizeNames = [3]string{"Small", "Medium", "Large"}

// shows says in a word or two what a widget of this size has on it.
func shows(t tile) string {
	if t.Blind {
		return [3]string{"Time left", "Print details", "Print + temps"}[t.Size]
	}
	return [3]string{"Camera only", "Camera + print", "Everything"}[t.Size]
}

// about says the same in a sentence.
func about(t tile) string {
	if t.Blind {
		return [3]string{
			"Just the percent and the time left.",
			"The print's name, percent, time left and layers.",
			"The print, temperatures and AMS filament.",
		}[t.Size]
	}
	return [3]string{
		"Just the picture, with nothing under it.",
		"Adds the print: percent, time left and layers.",
		"Adds temperatures and AMS filament, too.",
	}[t.Size]
}

// shownAlready says whether there is a widget with all that n would have.
func (v sight) shownAlready(n tile) bool {
	for _, t := range v.tiles {
		if t.Printer == n.Printer && (n.Blind || !t.Blind) && (t.Size >= n.Size || n.Blind && n.Size == small && !t.Blind) {
			return true
		}
	}
	return false
}

// sizePick shows what each size has on it, as a little drawing and in words.
func (u *ui) sizePick(b *[3]widget.Clickable, now tile, v sight) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		var kids []layout.FlexChild
		for i, name := range sizeNames {
			if i > 0 {
				kids = append(kids, hgap(8))
			}
			kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return b[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					t := u.ease(gtx, &b[i], on(i == now.Size), quick)
					h := u.ease(gtx, [2]any{&b[i], "over"}, on(b[i].Hovered()), quick)
					size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(120))
					r := image.Rectangle{Max: size}
					fillRound(gtx.Ops, r, gtx.Dp(16), mix(white(uint8(0x06+0x05*h)), alpha(leaf, 0x14), t))
					if t > 0 {
						paint.FillShape(gtx.Ops, alpha(leaf, uint8(0xD0*t)), clip.Stroke{Path: clip.UniformRRect(r, gtx.Dp(16)).Path(gtx.Ops), Width: gtx.Metric.PxPerDp * 1.5}.Op())
					}
					miniature(gtx, image.Rect(0, gtx.Dp(9), size.X, gtx.Dp(76)), i, now.Blind)
					line := func(y unit.Dp, w layout.Widget) {
						defer op.Offset(image.Pt(0, gtx.Dp(y))).Push(gtx.Ops).Pop()
						g := gtx
						g.Constraints = layout.Exact(image.Pt(size.X, gtx.Dp(17)))
						layout.Center.Layout(g, w)
					}
					line(79, u.label(12.5, name, mix(mist, paper, t), bold))
					line(96, u.label(11.5, shows(tile{Size: i, Blind: now.Blind}), mix(alpha(mist, 0xB8), mist, t), medium))
					defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
					pointer.CursorPointer.Add(gtx.Ops)
					return layout.Dimensions{Size: size}
				})
			}))
		}
		say := about(now)
		if now.Size == large && b == &u.sizes && !(v.job.fresh(gtx.Now) && (len(v.job.nozzles) > 0 || len(v.job.ams) > 0)) {
			say = "The printer isn't sharing temperatures right now." // one line, so nothing below it moves
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.label(13, "What this widget shows", mist, medium)), gap(9),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Flex{}.Layout(gtx, kids...) }), gap(10),
			layout.Rigid(u.prose(13, say, paper, normal, text.Start)), gap(4),
			layout.Rigid(u.prose(12.5, "To make it bigger or smaller, drag "+map[bool]string{false: "any edge or corner.", true: "either side."}[now.Blind], mist, normal, text.Start)))
	}
}

// miniature draws a tiny widget in the middle of r.
func miniature(gtx layout.Context, r image.Rectangle, size int, blind bool) {
	px := func(d unit.Dp) int { return gtx.Dp(d) }
	type part struct {
		h    int
		draw func(r image.Rectangle)
	}
	w := px(52)
	cam := part{px(30), func(r image.Rectangle) {
		st := clip.UniformRRect(r, px(5)).Push(gtx.Ops)
		gradient(gtx.Ops, pt(r.Min), pt(r.Max), rgba{0x2C, 0x9C, 0x8E, 0xFF}, rgba{0x22, 0x3C, 0x86, 0xFF})
		fillRound(gtx.Ops, image.Rect(r.Min.X+px(20), r.Min.Y+px(11), r.Max.X-px(20), r.Max.Y-px(5)), px(3), white(0x90))
		st.Pop()
	}}
	line := func(x0, y, x1, h int, c rgba) { fillRound(gtx.Ops, image.Rect(x0, y, x1, y+h), h, c) }
	prt := part{px(17), func(r image.Rectangle) {
		fillRound(gtx.Ops, r, px(5), white(0x14))
		line(r.Min.X+px(5), r.Min.Y+px(4), r.Min.X+px(24), px(3), white(0xB0))
		line(r.Min.X+px(5), r.Max.Y-px(7), r.Max.X-px(5), px(3), white(0x28))
		line(r.Min.X+px(5), r.Max.Y-px(7), r.Min.X+px(32), px(3), leaf)
	}}
	hot := part{px(14), func(r image.Rectangle) {
		fillRound(gtx.Ops, r, px(5), white(0x14))
		for i, c := range []rgba{ember, amber, sky, leaf} {
			x := r.Min.X + px(5) + i*px(11.6)
			paint.FillShape(gtx.Ops, c, clip.Ellipse(image.Rect(x, r.Min.Y+px(4), x+px(7), r.Min.Y+px(11))).Op(gtx.Ops))
		}
	}}
	small1 := part{px(24), func(r image.Rectangle) {
		fillRound(gtx.Ops, r, px(6), white(0x14))
		o := op.Offset(r.Min.Add(image.Pt(px(5), px(4)))).Push(gtx.Ops)
		ring(gtx, float32(px(16)), float32(px(3)), .62, white(0x28), leaf)
		o.Pop()
		line(r.Min.X+px(26), r.Min.Y+px(7), r.Max.X-px(6), px(3), white(0xB0))
		line(r.Min.X+px(26), r.Min.Y+px(14), r.Max.X-px(13), px(3), white(0x50))
	}}
	var parts []part
	switch {
	case blind && size == small:
		parts = []part{small1}
	case blind && size == middle:
		parts = []part{prt}
	case blind:
		parts = []part{prt, hot}
	default:
		parts = []part{cam, prt, hot}[:size+1]
	}
	h := px(3) * (len(parts) - 1)
	for _, p := range parts {
		h += p.h
	}
	y := r.Min.Y + (r.Dy()-h)/2
	x := r.Min.X + (r.Dx()-w)/2
	for _, p := range parts {
		p.draw(image.Rect(x, y, x+w, y+p.h))
		y += p.h + px(3)
	}
}
