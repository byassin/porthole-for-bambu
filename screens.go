package main

import (
	"errors"
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/io/key"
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
		if stale < picFresh {
			return "Live", leaf
		}
		return "Frozen", amber
	case phaseOpening:
		return "Connecting", amber
	case phaseSwitch:
		return "Camera off", coral
	case phaseAway:
		return "Offline", coral
	case phaseBusy:
		return "Camera busy", amber
	}
	return "Reconnecting", amber
}

// head is the small pane at the top left: live or not, and the print's progress.
func (u *ui) head(gtx layout.Context, v view, stale time.Duration) {
	word, c := status(v, stale)
	line := v.job.line(gtx.Now)
	if v.set.Details && v.phase == phaseLive {
		line = "" // the details pane says it
	}
	old := ""
	if v.pic != nil && stale >= picFresh {
		old = "Picture is " + age(stale) + " old"
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
	}
	u.pane(gtx, layout.NW, layout.UniformInset(14), 17, layout.Inset{Top: 9, Bottom: 9, Left: 15, Right: 15}, func(gtx layout.Context) layout.Dimensions {
		kids := []layout.FlexChild{layout.Rigid(dot(8, c)), hgap(9), layout.Rigid(u.label(13, word, paper, font.SemiBold))}
		for _, s := range []string{old, line} {
			if s != "" {
				kids = append(kids, hgap(12), layout.Rigid(u.label(13, s, mist, font.Normal)))
			}
		}
		rec := op.Record(gtx.Ops)
		d := row(gtx, kids...)
		call := rec.Stop()
		call.Add(gtx.Ops)
		if p := v.job.progress(gtx.Now); p >= 0 && line != "" {
			from, to := tint(v.job)
			g := gtx
			g.Constraints = layout.Exact(image.Pt(d.Size.X, 0))
			o := op.Offset(image.Pt(0, d.Size.Y+gtx.Dp(7))).Push(gtx.Ops)
			b := bar(g, 4, p, from, to)
			o.Pop()
			d.Size.Y += gtx.Dp(7) + b.Size.Y
		}
		return d
	})
}

func tint(j job) (rgba, rgba) {
	switch j.state {
	case "PAUSE":
		return amberL, amber
	case "FAILED":
		return coralL, coral
	}
	return leafLo, leaf
}

// progress is the share done, or -1 when there's no job to show.
func (j job) progress(now time.Time) float32 {
	if !j.fresh(now) || !j.printing() && j.state != "FINISH" && j.state != "FAILED" {
		return -1
	}
	return float32(j.percent) / 100
}

// dock is the row of buttons that comes with the mouse and leaves with it.
func (u *ui) dock(gtx layout.Context, v view) {
	const stay = 2500 * time.Millisecond
	left := stay - gtx.Now.Sub(u.moved)
	for _, b := range []*widget.Clickable{&u.topKey, &u.fitKey, &u.shapeKey, &u.infoKey, &u.fullKey, &u.inKey, &u.outKey, &u.resetKey, &u.gearKey} {
		if b.Hovered() {
			left = stay
		}
	}
	vis := u.ease(gtx, "dock", map[bool]float32{true: 1}[left > 0])
	if left > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(left)})
	}
	if vis <= 0 {
		return
	}
	defer paint.PushOpacity(gtx.Ops, vis).Pop()

	type item struct {
		b    *widget.Clickable
		icon string
		on   bool
		tip  string
	}
	var items []item
	pic := v.pic != nil
	if pic {
		items = append(items, item{&u.topKey, "top", v.set.OnTop, "Keep on top"})
		fit := "Fill the window"
		if v.set.Fill {
			fit = "Fit the whole picture"
		}
		items = append(items, item{&u.fitKey, "fit", v.set.Fill, fit},
			item{&u.shapeKey, "shape", v.set.LockShape, "Lock the window's shape"},
			item{&u.outKey, "out", false, "Zoom out"}, item{&u.inKey, "in", false, "Zoom in"},
			item{&u.infoKey, "info", v.set.Details, "Temperatures and AMS"})
		full, tip := "full", "Full screen"
		if u.mode == app.Fullscreen {
			full, tip = "unfull", "Leave full screen"
		}
		items = append(items, item{&u.fullKey, full, false, tip})
	}
	items = append(items, item{&u.gearKey, "gear", false, "Settings"})
	tip := ""
	for _, i := range items {
		if i.b.Hovered() {
			tip = i.tip
		}
	}
	r := u.pane(gtx, layout.S, layout.Inset{Bottom: 16, Left: 8, Right: 8}, 20, layout.UniformInset(6), func(gtx layout.Context) layout.Dimensions {
		var kids []layout.FlexChild
		for n, i := range items {
			if n > 0 {
				kids = append(kids, hgap(2))
			}
			if i.b == &u.inKey && u.zoom > 1 {
				kids = append(kids, layout.Rigid(u.link(&u.resetKey, fmt.Sprintf("%.1f×", u.zoom))))
			}
			kids = append(kids, layout.Rigid(u.key(i.b, ic[i.icon], i.on)))
		}
		return row(gtx, kids...)
	})
	if tip != "" {
		b := unit.Dp(float32(gtx.Constraints.Max.Y-r.Min.Y)/gtx.Metric.PxPerDp) + 8
		u.pane(gtx, layout.S, layout.Inset{Bottom: b}, 11, layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}, u.label(12, tip, paper, font.Normal))
	}
}

// help explains why there is no picture, in place of a guess.
func (u *ui) help(gtx layout.Context, v view) {
	type step = string
	var title, foot string
	var steps []step
	switch v.phase {
	case phaseSwitch:
		title = "The printer's camera switch is off"
		steps = []step{"On the printer, open Settings, General.", "Turn on LAN Only Liveview."}
		foot = "Leave LAN Only Mode off, so cloud printing and Bambu Handy keep working. The picture starts by itself."
	case phaseAway:
		title = "The printer isn't answering"
		steps = []step{"Check that it's switched on.", "Check that it's on the same network as this computer.", "If the network changed, change the printer's address here."}
		if networkWords != "" {
			steps = append(steps[:2], networkWords, steps[2])
		}
		foot = "Porthole keeps looking and picks it up by itself."
	case phaseBusy:
		title = "The camera may be busy"
		steps = []step{"Close the camera view in Bambu Studio or any other viewer.", "Still nothing? Turn LAN Only Liveview off and on again on the printer."}
		foot = "The printer answers but sends no picture. It may only serve one viewer this way. Porthole keeps trying."
	default:
		if v.tries < 3 && v.pic != nil {
			return // a short hiccup: the status at the top says enough
		}
		title = "The picture stopped"
		steps = []step{"Check the printer's Wi-Fi signal.", "Close other camera views."}
		foot = "Porthole keeps trying."
	}
	u.pane(gtx, layout.Center, layout.UniformInset(16), 24, layout.UniformInset(24), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(380))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		kids := []layout.FlexChild{layout.Rigid(u.prose(20, title, paper, font.SemiBold, text.Start)), gap(14)}
		for i, s := range steps {
			kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(u.number(i+1)), hgap(11),
					layout.Flexed(1, u.prose(14, s, paper, font.Normal, text.Start)))
			}), gap(9))
		}
		kids = append(kids, gap(5), layout.Rigid(u.prose(13, foot, mist, font.Normal, text.Start)), gap(18),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return row(gtx, layout.Flexed(1, u.button(&u.retryBtn, "Try now", true)), hgap(10),
					layout.Flexed(1, u.button(&u.helpChangeBtn, "Change printer", false)))
			}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}

func (u *ui) number(n int) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		s := gtx.Dp(21)
		r := image.Rect(0, 0, s, s)
		paint.FillShape(gtx.Ops, white(0x22), clip.Ellipse(r).Op(gtx.Ops))
		gtx.Constraints = layout.Exact(r.Max)
		return layout.Center.Layout(gtx, u.label(12, fmt.Sprint(n), paper, font.SemiBold))
	}
}

// details is the optional pane with the job, temperatures and the AMS.
func (u *ui) details(gtx layout.Context, v view) {
	j := v.job
	now := gtx.Now
	top := unit.Dp(14)
	at := layout.NE
	if gtx.Constraints.Max.X < gtx.Dp(560) {
		top, at = 62, layout.NW // under the status, on a narrow window
	}
	u.pane(gtx, at, layout.Inset{Top: top, Right: 14, Left: 14, Bottom: 84}, 22, layout.UniformInset(10), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(296))
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		if !j.fresh(now) {
			return layout.UniformInset(8).Layout(gtx, u.prose(13, "The printer isn't sharing its status right now.", mist, font.Normal, text.Start))
		}
		var parts []layout.Widget
		parts = append(parts, func(gtx layout.Context) layout.Dimensions { return tile(gtx, white(0), u.jobTile(j)) })
		for _, p := range j.problems {
			if t := errorTable()[p]; t != "" && p != cancelled {
				parts = append(parts, func(gtx layout.Context) layout.Dimensions {
					return tile(gtx, amber, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Flex{}.Layout(gtx, layout.Rigid(icon(ic["warn"], 17, amber)), hgap(9),
							layout.Flexed(1, u.prose(12, t, paper, font.SemiBold, text.Start)))
					})
				})
			}
		}
		type cell struct {
			name string
			h    heat
			lit  bool
		}
		var cells []cell
		for _, n := range j.nozzles {
			name := n.name
			if len(j.nozzles) > 1 {
				name += " nozzle"
			}
			cells = append(cells, cell{name, n.heat, n.target > 0})
		}
		if j.bed != nil {
			cells = append(cells, cell{"Bed", *j.bed, j.bed.target > 0})
		}
		if j.chamber != nil {
			cells = append(cells, cell{"Chamber", *j.chamber, j.chamber.target > 0})
		}
		for i := 0; i < len(cells); i += 2 {
			pair := cells[i:min(i+2, len(cells))]
			parts = append(parts, func(gtx layout.Context) layout.Dimensions {
				one := func(c cell) layout.Widget {
					return func(gtx layout.Context) layout.Dimensions {
						return tile(gtx, white(0), func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							goal := "Off"
							if c.h.target > 0 {
								goal = fmt.Sprintf("to %d°", c.h.target)
							} else if c.name == "Chamber" {
								goal = " "
							}
							col := faint
							if c.lit {
								col = amber
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return row(gtx, layout.Rigid(icon(ic["flame"], 13, col)), hgap(5), layout.Rigid(u.label(11, c.name, mist, font.Normal)))
								}), gap(3),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
										layout.Rigid(u.label(21, fmt.Sprintf("%d°", c.h.now), paper, font.SemiBold)), hgap(7),
										layout.Rigid(u.label(11, goal, faint, font.Normal)))
								}))
						})
					}
				}
				kids := []layout.FlexChild{layout.Flexed(1, one(pair[0]))}
				if len(pair) > 1 {
					kids = append(kids, hgap(8), layout.Flexed(1, one(pair[1])))
				}
				return layout.Flex{}.Layout(gtx, kids...)
			})
		}
		for n, a := range j.ams {
			parts = append(parts, func(gtx layout.Context) layout.Dimensions {
				return tile(gtx, white(0), u.amsTile(a, n, len(j.ams)))
			})
		}
		return u.infoList.Layout(gtx, len(parts), func(gtx layout.Context, i int) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			in := layout.Inset{Top: 8}
			if i == 0 {
				in.Top = 0
			}
			return in.Layout(gtx, parts[i])
		})
	})
}

func (u *ui) jobTile(j job) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		from, to := tint(j)
		c := to
		if !j.printing() && j.state != "FAILED" {
			c = leaf
		}
		kids := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return row(gtx, layout.Rigid(dot(6, c)), hgap(8), layout.Rigid(u.label(12, j.word(), c, font.SemiBold)))
		})}
		if j.name != "" && (j.printing() || j.state == "FINISH" || j.state == "FAILED") {
			kids = append(kids, gap(5), layout.Rigid(u.label(14, j.name, paper, font.SemiBold)))
		}
		if j.printing() || j.state == "FAILED" {
			kids = append(kids, gap(2), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				layers := ""
				if j.layers > 0 {
					layers = fmt.Sprintf("Layer %d of %d", j.layer, j.layers)
				}
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(u.label(34, fmt.Sprint(j.percent), paper, font.SemiBold)), hgap(3),
					layout.Rigid(u.label(16, "%", mist, font.SemiBold)),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.E.Layout(gtx, u.label(12, layers, mist, font.Normal))
					}))
			}), gap(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return bar(gtx, 6, float32(j.percent)/100, from, to)
			}))
			if j.minutes > 0 && j.printing() {
				done := ""
				if j.state != "PAUSE" {
					done = "Done " + time.Now().Add(time.Duration(j.minutes)*time.Minute).Format("3:04 PM")
				}
				kids = append(kids, gap(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return row(gtx, layout.Rigid(icon(ic["clock"], 13, mist)), hgap(5),
						layout.Rigid(u.label(12, span(j.minutes)+" left", paper, font.SemiBold)),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.E.Layout(gtx, u.label(12, done, mist, font.Normal))
						}))
				}))
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
}

func (u *ui) amsTile(a amsUnit, n, of int) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		name := "AMS"
		if of > 1 {
			name = fmt.Sprintf("AMS %d", n+1)
		}
		if a.id >= 128 {
			name = "AMS HT"
		}
		damp := ""
		if a.humidity >= 0 {
			damp = fmt.Sprintf("%d%% humidity", a.humidity)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return row(gtx, layout.Rigid(u.label(11, name, mist, font.SemiBold)),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.E.Layout(gtx, u.label(11, damp, faint, font.Normal))
					}))
			}), gap(9),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				var kids []layout.FlexChild
				for _, s := range a.slots {
					kids = append(kids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return spool(gtx, s) }), gap(5),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								k, c := s.kind, paper
								if k == "" {
									k, c = "Empty", faint
								}
								return u.label(11, k, c, font.SemiBold)(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								t := " "
								if s.kind != "" && s.remain >= 0 {
									t = fmt.Sprintf("%d%%", s.remain)
								}
								return u.label(10, t, mist, font.Normal)(gtx)
							}))
					}))
				}
				return layout.Flex{}.Layout(gtx, kids...)
			}))
	}
}

// options is the settings pane.
func (u *ui) options(gtx layout.Context, v view) {
	u.pane(gtx, layout.Center, layout.UniformInset(16), 24, layout.UniformInset(20), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		choice := func(b *widget.Clickable, name, about string, right layout.Widget) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return tile(gtx, white(0), func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return row(gtx, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(u.label(14, name, paper, font.SemiBold)), gap(2),
								layout.Rigid(u.prose(12, about, mist, font.Normal, text.Start)))
						}), hgap(12), layout.Rigid(right))
					})
				})
			}
		}
		list := []layout.Widget{
			u.label(20, "Settings", paper, font.SemiBold),
			choice(&u.alertsRow, "Print alerts", "When a print finishes, fails or pauses, or the printer reports a problem.", u.toggle(!v.set.AlertsOff, &u.alertsRow)),
			choice(&u.keepRow, "Camera on while printing", "Keeps the picture ready even when Porthole is hidden.", u.toggle(v.set.KeepAlive, &u.keepRow)),
			choice(&u.changeRow, "Printer", "At "+v.set.cur.host, u.label(13, "Change", mist, font.SemiBold)),
			choice(&u.quitRow, "Quit Porthole", closeWords, u.label(13, "Quit", mist, font.SemiBold)),
			u.prose(12, shortcutWords, faint, font.Normal, text.Start),
			u.button(&u.doneBtn, "Done", true),
		}
		return u.setList.Layout(gtx, len(list), func(gtx layout.Context, i int) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			in := layout.Inset{Top: 9}
			if i == 0 {
				in = layout.Inset{Bottom: 5}
			}
			return in.Layout(gtx, list[i])
		})
	})
}

func (u *ui) field(ed *widget.Editor, hint string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		rec := op.Record(gtx.Ops)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		d := layout.Inset{Top: 13, Bottom: 13, Left: 15, Right: 15}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			st := material.Editor(u.th, ed, hint)
			st.TextSize, st.HintColor, st.Color, st.SelectionColor = 16, faint, paper, alpha(leaf, 0x60)
			return st.Layout(gtx)
		})
		call := rec.Stop()
		r := image.Rectangle{Max: d.Size}
		rad := gtx.Dp(13)
		paint.FillShape(gtx.Ops, rgba{A: 0x52}, clip.UniformRRect(r, rad).Op(gtx.Ops))
		if gtx.Focused(ed) {
			paint.FillShape(gtx.Ops, alpha(leaf, 0xD0), clip.Stroke{Path: clip.UniformRRect(r, rad).Path(gtx.Ops), Width: float32(gtx.Dp(1)) * 1.5}.Op())
		} else {
			rim(gtx, r, rad, 0x18, 0x34)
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
	case errors.Is(err, errAway):
		return "That printer isn't answering. Is it on, and on this network?"
	case errors.Is(err, errBusy):
		return "That printer answered but sent no picture. Close its camera view in other apps and try again."
	}
	return "That printer sent no picture. Try again."
}

func (u *ui) setup(gtx layout.Context, v view) {
	pick := u.pick(v)
	_, known := u.eng.knows(pick)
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
	say := func(size unit.Sp, s string, c rgba, w font.Weight) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return u.prose(size, s, c, w, text.Middle)(gtx)
		})
	}
	tall := gtx.Constraints.Max.Y > gtx.Dp(600)
	if tall {
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(84)
			gtx.Constraints = layout.Exact(image.Pt(s, s))
			return widget.Image{Src: u.mark, Fit: widget.Contain, Position: layout.Center}.Layout(gtx)
		}), gap(16))
	}
	badCode := v.phase == phaseCode && !v.choosing
	switch {
	case badCode:
		add(say(21, "The access code doesn't work", paper, font.SemiBold), gap(5),
			say(13, "The printer at "+v.set.cur.host+" refused it, so it may have changed.", mist, font.Normal), gap(16))
	case u.manual:
		add(say(21, "Where is the printer?", paper, font.SemiBold), gap(16), layout.Rigid(u.field(&u.addr, "Address, like 192.168.1.50")), gap(9))
	case v.choosing:
		add(say(21, "Change printer", paper, font.SemiBold), gap(14))
	case len(v.list) == 1:
		add(say(21, "Found your printer", paper, font.SemiBold), gap(4), say(13, "at "+v.list[0].host, mist, font.Normal), gap(16))
	case len(v.list) > 1:
		add(say(21, "Which printer?", paper, font.SemiBold), gap(14))
	default:
		add(say(21, "Looking for your printer…", paper, font.SemiBold))
		if v.scanned {
			add(gap(5), say(13, strings.TrimSpace("Is it on, and on the same network as this computer? "+networkWords), mist, font.Normal))
		}
		add(gap(16))
	}
	if !u.manual && !badCode && (v.choosing || len(v.list) > 1) {
		for len(u.picks) < len(v.list) {
			u.picks = append(u.picks, widget.Clickable{})
		}
		for i, c := range v.list {
			if u.picks[i].Clicked(gtx) {
				u.picked = c.target
				gtx.Execute(op.InvalidateCmd{})
			}
			about := "New"
			switch {
			case c.current:
				about = "Showing now"
			case c.known:
				about = "Used before"
			}
			add(layout.Rigid(u.choiceRow(&u.picks[i], c.host, about, c.same(pick))), gap(8))
		}
		if v.choosing && len(v.list) < 2 {
			s := "Looking for others…"
			if v.scanned {
				s = "No other printer found on this network."
			}
			add(say(13, s, mist, font.Normal), gap(10))
		}
		add(gap(4))
	}
	hint := "Access code"
	if known {
		hint = "Access code (saved)"
	}
	add(layout.Rigid(u.field(&u.code, hint)), gap(7))
	if known {
		add(say(12, "Leave it empty to use the saved code.", mist, font.Normal))
	} else {
		add(say(12, "It's on the printer's screen, under Settings, Network.", mist, font.Normal))
	}
	note := u.hint
	if note == "" && v.failed != nil {
		note = sorry(v.failed)
		if v.choosing {
			note += " Your saved printer hasn't changed."
		}
	}
	if note != "" {
		add(gap(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return tile(gtx, amber, u.prose(13, note, paper, font.Normal, text.Start))
		}))
	}
	add(gap(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		s := "Watch"
		if v.trying {
			s = "Connecting…"
			gtx = gtx.Disabled()
		}
		main := u.button(&u.watchBtn, s, true)
		if !v.choosing {
			return main(gtx)
		}
		live := gtx
		return row(gtx, layout.Flexed(1, main), hgap(10), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			c := gtx.Constraints
			gtx = live
			if v.trying {
				gtx = u.liveCtx
			}
			gtx.Constraints = c
			return u.button(&u.cancelBtn, "Cancel", false)(gtx)
		}))
	}), gap(8))
	if badCode {
		add(layout.Rigid(u.link(&u.otherBtn, "Use another printer")))
	} else {
		s := "Type its address instead"
		if u.manual {
			s = "Pick from the network"
		}
		add(layout.Rigid(u.link(&u.manualBtn, s)))
	}
	u.liveCtx = gtx
	u.pane(gtx, layout.Center, layout.UniformInset(14), 26, layout.Inset{Top: 24, Bottom: 14, Left: 26, Right: 26}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(350))
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		return u.setList.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, kids...)
		})
	})
}

func (u *ui) choiceRow(b *widget.Clickable, name, about string, on bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return b.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			c := white(0)
			if on {
				c = leaf
			}
			return tile(gtx, c, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				mark := layout.Rigid(layout.Spacer{Width: 18, Height: 18}.Layout)
				if on {
					mark = layout.Rigid(icon(ic["check"], 18, leaf))
				}
				return row(gtx, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					d := u.label(14, name, paper, font.SemiBold)(gtx)
					d.Size.X = gtx.Constraints.Max.X
					return d
				}), layout.Rigid(u.label(12, about, mist, font.Normal)), hgap(8), mark)
			})
		})
	}
}
