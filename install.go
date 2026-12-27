package main

import (
	"image"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/text"
	"gioui.org/widget"
)

// installer is Porthole putting itself on this computer, or taking itself off.
// It shows as one card, drawn like every other. Only Windows has one; on a Mac
// people drag the app to Applications.
type installer struct {
	removing bool // it was opened to go away
	update   bool // there is one already
	work     func(tick bool) error

	tick       bool // a desktop icon, or forget the printers too
	busy, done bool
	err        error
	result     chan error

	goBtn, stopBtn, tickRow widget.Clickable
}

func (n *installer) input(gtx layout.Context, u *ui) {
	select {
	case err := <-n.result:
		n.busy, n.err = false, err
		n.done = err == nil
		if n.done && !n.removing { // Porthole itself is open by now
			go leave()
			return
		}
	default:
	}
	start, stop := n.goBtn.Clicked(gtx), n.stopBtn.Clicked(gtx)
	if n.tickRow.Clicked(gtx) && !n.busy {
		n.tick = !n.tick
	}
	for {
		e, ok := gtx.Event(key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NameReturn})
		if !ok {
			break
		}
		if k, ok := e.(key.Event); ok && k.State == key.Press {
			start = start || k.Name == key.NameReturn && !n.removing
			stop = stop || k.Name == key.NameEscape
		}
	}
	switch {
	case n.busy:
	case stop || n.done && start:
		go leave()
	case start:
		n.busy, n.err = true, nil
		tick := n.tick
		go func() {
			began := time.Now()
			err := n.work(tick)
			time.Sleep(900*time.Millisecond - time.Since(began)) // long enough to be seen
			n.result <- err
			u.ask()
		}()
	}
}

func (n *installer) card(u *ui) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		title, about, row, note, act := "Install Porthole", "Version "+version+". It needs no administrator.", "Desktop icon", "It opens from the Start menu too.", "Install"
		switch {
		case n.done:
			title, about, act = "Porthole is gone", "Thanks for trying it.", "Close"
			if !n.tick {
				about = "Your printers are kept, in case you come back."
			}
		case n.removing:
			title, about, row, note, act = "Remove Porthole?", "The app and its shortcuts go.", "Forget my printers too", "And the widgets, and the access codes.", "Remove"
		case n.update:
			title, about, act = "Update Porthole", "To version "+version+". Your printers and widgets stay.", "Update"
		}
		var kids []layout.FlexChild
		add := func(c ...layout.FlexChild) { kids = append(kids, c...) }
		add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			s := gtx.Dp(60)
			k := float32(s) / float32(u.mark.Size().X)
			drawImage(gtx.Ops, u.mark, f32.Pt(k, k), f32.Point{})
			return layout.Dimensions{Size: image.Pt(s, s)}
		}), gap(16), layout.Rigid(u.prose(21, title, paper, bold, text.Start)), gap(4), layout.Rigid(u.prose(13.5, about, mist, normal, text.Start)), gap(16))
		if !n.done && !n.busy {
			add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return n.tickRow.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return well(gtx, white(0x07), layout.Inset{Top: 12, Bottom: 12, Left: 15, Right: 13}, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return apart(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(u.label(14.5, row, paper, bold)), gap(2), layout.Rigid(u.label(12.5, note, mist, normal)))
						}, u.toggle(n.tick, &n.tickRow), layout.Middle)(gtx)
					})
				})
			}), gap(16))
		}
		if n.err != nil {
			add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return well(gtx, alpha(amber, 0x14), layout.UniformInset(12), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return u.prose(13, "That didn't work. "+n.err.Error(), paper, normal, text.Start)(gtx)
				})
			}), gap(16))
		}
		if n.busy {
			s := "Putting it in place…"
			if n.removing {
				s = "Taking it away…"
			}
			add(layout.Rigid(u.label(13.5, s, mist, medium)), gap(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.bar(gtx, 8, 1, leaf, true) }), gap(6))
		} else if n.done {
			add(layout.Rigid(u.button(&n.goBtn, act, true)))
		} else {
			add(layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx, layout.Flexed(1, u.button(&n.goBtn, act, true)), hgap(9), layout.Flexed(1, u.button(&n.stopBtn, "Cancel", false)))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	}
}
