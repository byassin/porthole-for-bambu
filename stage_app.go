//go:build !windows && !darwin

package main

import (
	"image"
	"os"
	"sync"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// On Linux, only used to develop, a widget is an ordinary window with a backdrop of its own.
type nativeWindow struct {
	mu  sync.Mutex
	win *app.Window
}

func (h *hub) run() {
	h.start()
	for _, t := range h.settings().Widgets {
		u := h.open(t)
		u.native.open(u)
	}
	app.Main()
}

func leave() { os.Exit(0) }

func (n *nativeWindow) open(u *ui) {
	n.mu.Lock()
	n.win = new(app.Window)
	n.mu.Unlock()
	n.win.Option(app.Title(appName), app.Size(unit.Dp(u.config().Width+2*margin), 900), app.Decorated(true))
	go func() {
		var ops op.Ops
		for {
			switch e := n.win.Event().(type) {
			case app.DestroyEvent:
				if n.window() != nil {
					u.hub.quit()
				}
				return
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				u.desk.look(image.Rectangle{Max: e.Size}, u.ask)
				soft, _, _ := u.desk.behind(image.Point{})
				img := paint.NewImageOp(soft.img)
				img.Filter = paint.FilterLinear
				drawImage(gtx.Ops, img, f32.Pt(1/soft.sx, 1/soft.sy), f32.Point{})
				u.frame(gtx)
				e.Frame(gtx.Ops)
			}
		}
	}()
}

func (n *nativeWindow) window() *app.Window {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.win
}

func (n *nativeWindow) invalidate() {
	if w := n.window(); w != nil {
		w.Invalidate()
	}
}

func (n *nativeWindow) close() {
	n.mu.Lock()
	w := n.win
	n.win = nil
	n.mu.Unlock()
	w.Perform(system.ActionClose)
}

func (n *nativeWindow) setFull(on bool) {
	if n.win == nil { // nothing on the screen, as in tests
		return
	}
	if on {
		n.win.Option(app.Fullscreen.Option())
	} else {
		n.win.Option(app.Windowed.Option())
	}
}

func (*nativeWindow) hidden() bool      { return false }
func (*nativeWindow) canHide() bool     { return false }
func (*nativeWindow) inFront() bool     { return false }
func (*nativeWindow) setOnTop(bool)     {}
func (*nativeWindow) drag()             {}
func (*nativeWindow) minimise()         {}
func (*nativeWindow) show()             {}
func (*nativeWindow) hide()             {}
func (*nativeWindow) beside(tile) []int { return nil }
