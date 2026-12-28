package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func readPNG(t testing.TB, name string) *image.RGBA {
	f, err := os.Open(name)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
	return out
}

func writePNG(name string, img image.Image) {
	f, _ := os.Create(name)
	png.Encode(f, img)
	f.Close()
}

func sampleJob() job {
	pla := func(r, g, b uint8, left int, on bool) slot {
		return slot{kind: "PLA", colour: color.NRGBA{r, g, b, 255}, remain: left, active: on}
	}
	petg := pla(0xF4, 0xF6, 0xF8, 31, false)
	petg.kind = "PETG"
	return job{state: "RUNNING", name: "Lattice vase", percent: 57, minutes: 73, layer: 162, layers: 284, at: time.Now(),
		nozzles: []nozzle{{heat{220, 220}, "Left", true}, {heat{38, 0}, "Right", false}}, bed: &heat{55, 55}, chamber: &heat{34, 0},
		ams: []amsUnit{{id: 0, humidity: 24, slots: []slot{pla(0x12, 0xC8, 0xB4, 72, true), petg, pla(0xFF, 0x7A, 0x3C, 55, false), {remain: -1}}}}}
}

type shot struct {
	name  string
	tile  tile
	scale float32
	phase phase
	hover image.Point
	set   func(u *ui)
	free  room // beside it, in units
}

// TestLook draws the widgets to PNG files over a wallpaper, to look at.
func TestLook(t *testing.T) {
	dir := os.Getenv("LOOK")
	if dir == "" {
		t.Skip("set LOOK to a folder")
	}
	still := readPNG(t, os.Getenv("LOOK_STILL"))
	wall := readPNG(t, os.Getenv("LOOK_WALL"))
	os.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cam := func(size int) tile { return tile{Printer: "S", Size: size, Width: 400} }
	blind := func(size, w int) tile { return tile{Printer: "S", Size: size, Width: w, Blind: true} }
	shots := []shot{
		{name: "large", tile: cam(large)},
		{name: "large-hover", tile: cam(large), hover: image.Pt(230, 200)},
		{name: "small-hover", tile: cam(small), hover: image.Pt(230, 200)},
		{name: "large-edge", tile: cam(large), hover: image.Pt(230, 200), set: func(u *ui) { u.edge = true }},
		{name: "quiet", tile: tile{Printer: "S", Size: middle, Width: 400, Quiet: true}, hover: image.Pt(230, 200), set: func(u *ui) { u.note, u.noteAt = "Click again for the buttons", time.Now().Add(time.Second) }},
		{name: "tiny-hover", tile: tile{Printer: "S", Size: small, Width: 240}, hover: image.Pt(130, 100)},
		{name: "tiny-large", tile: tile{Printer: "S", Size: large, Width: 240}, hover: image.Pt(130, 100)},
		{name: "settings", tile: cam(middle), free: room{right: 500, below: 800}, set: func(u *ui) { u.show(sheetSettings) }},
		{name: "settings-left", tile: cam(small), free: room{left: 500, above: 250, below: 420}, set: func(u *ui) { u.show(sheetSettings) }},
		{name: "settings-under", tile: cam(small), set: func(u *ui) { u.show(sheetSettings) }},
		{name: "blind-settings", tile: blind(middle, 340), free: room{right: 500, below: 800}, set: func(u *ui) { u.show(sheetSettings) }},
		{name: "add", tile: cam(large), free: room{right: 500, below: 800}, set: func(u *ui) { u.show(sheetAdd) }},
		{name: "change", tile: cam(large), free: room{right: 500, below: 800}, set: func(u *ui) { u.change(false) }},
		{name: "offline", tile: cam(large), phase: phaseAway},
		{name: "stranger", tile: cam(large), phase: phaseStranger},
		{name: "stranger-blind", tile: blind(large, 340), phase: phaseStranger},
		{name: "switch", tile: cam(large), phase: phaseSwitch},
		{name: "opening", tile: cam(large), phase: phaseOpening},
		{name: "code", tile: cam(large), phase: phaseCode},
		{name: "first", tile: cam(large), phase: phaseNone},
		{name: "wide", tile: tile{Printer: "S", Size: large, Width: 760}},
		{name: "blind-s", tile: blind(small, 250)},
		{name: "blind-m", tile: blind(middle, 340)},
		{name: "blind-l", tile: blind(large, 340), hover: image.Pt(200, 100)},
	}
	only := os.Getenv("LOOK_ONLY")
	for _, s := range shots {
		if only != "" && only != s.name {
			continue
		}
		img := lookShot(t, s, still, wall)
		writePNG(dir+"/"+s.name+".png", img)
	}
}

func lookShot(t testing.TB, s shot, still, wall *image.RGBA) *image.RGBA {
	h := newHub()
	h.set.printers = []target{{"192.168.50.40", "S", "x", ""}, {"192.168.50.41", "S2", "x", ""}}
	e := &engine{hub: h, t: h.set.printers[0], phase: phaseLive, job: sampleJob(), wake: make(chan struct{}, 1), jobWake: make(chan struct{}, 1)}
	if s.phase != 0 || s.name == "first" {
		e.phase, e.claim = s.phase, printer{ip: "192.168.50.41"}
	} else {
		e.pic, e.picAt = &picture{still}, time.Now()
	}
	u := newUI(h, s.tile)
	u.still = true
	if s.name == "first" {
		h.set.printers = nil
	} else {
		u.eng.Store(e)
	}
	h.uis = []*ui{u, u}
	if s.set != nil {
		s.set(u)
	}
	k := s.scale
	if k == 0 {
		k = 1.5
	}
	m := unit.Metric{PxPerDp: k, PxPerSp: k}
	u.origin = image.Pt(120, 40)
	u.desk.at = wall.Rect
	u.desk.use(wall)
	u.room = room{left: m.Dp(unit.Dp(s.free.left)), right: m.Dp(unit.Dp(s.free.right)), above: m.Dp(unit.Dp(s.free.above)), below: m.Dp(unit.Dp(s.free.below)), across: m.Dp(unit.Dp(s.free.left + s.free.right + 100))}
	w := m.Dp(unit.Dp(s.tile.Width + 2*margin))
	max := image.Pt(w, 2000)
	var r input.Router
	var ops op.Ops
	var size image.Point
	now := time.Now()
	for i := 0; i < 6; i++ {
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Now: now.Add(time.Duration(i) * 400 * time.Millisecond), Metric: m, Source: r.Source(), Constraints: layout.Exact(max)}
		e.picAt, e.job.at = gtx.Now, gtx.Now
		size = u.frame(gtx)
		r.Frame(&ops)
		if s.hover != (image.Point{}) {
			at := f32.Pt(float32(s.hover.X)*k, float32(s.hover.Y)*k)
			r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at.Add(f32.Pt(float32(i&1), 0))})
		}
	}
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip(err)
	}
	defer win.Release()
	if err := win.Frame(&ops); err != nil {
		t.Fatal(err)
	}
	got := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Screenshot(got); err != nil {
		t.Fatal(err)
	}
	out := image.NewRGBA(got.Rect)
	draw.Draw(out, out.Rect, wall, u.origin, draw.Src)
	over(out, got)
	return out
}

// over lays a premultiplied-in-linear-light picture on another, as the app
// hands it to Windows.
func over(dst, src *image.RGBA) {
	for i := 0; i < len(dst.Pix); i += 4 {
		a := src.Pix[i+3]
		for c := 0; c < 3; c++ {
			dst.Pix[i+c] = flat[a][src.Pix[i+c]] + byte(int(dst.Pix[i+c])*int(255-a)/255)
		}
	}
}

// BenchmarkFrame times everything but the graphics card, with a new picture
// every time.
func BenchmarkFrame(b *testing.B) {
	if os.Getenv("LOOK_STILL") == "" {
		b.Skip()
	}
	still := readPNG(b, os.Getenv("LOOK_STILL"))
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	for _, hover := range []bool{false, true} {
		b.Run(fmt.Sprint("hover ", hover), func(b *testing.B) {
			h := newHub()
			h.set.printers = []target{{"192.168.50.40", "S", "x", ""}}
			e := &engine{hub: h, t: h.set.printers[0], phase: phaseLive, job: sampleJob()}
			u := newUI(h, tile{Printer: "S", Size: large, Width: 400})
			u.eng.Store(e)
			h.uis = []*ui{u}
			var r input.Router
			var ops op.Ops
			for i := 0; b.Loop(); i++ {
				ops.Reset()
				gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5}, Source: r.Source(), Constraints: layout.Exact(image.Pt(690, 2000))}
				e.pic, e.picAt, e.job.at = &picture{still}, gtx.Now, gtx.Now
				if hover {
					u.moved = gtx.Now
				} else {
					u.moved = time.Time{}
				}
				u.frame(gtx)
				r.Frame(&ops)
			}
		})
	}
}
