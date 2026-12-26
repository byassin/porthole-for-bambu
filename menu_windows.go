//go:build windows

package main

import (
	"image"
	"log"
	"math"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The menu by the clock is drawn here, since Windows still gives programs like
// this one the menus of long ago. It has the measures and colours of Windows
// 11's own, and is light or dark as Windows is set.

const (
	menuClass = "PortholeMenu"

	menuPad  = 4   // around the rows
	menuRow  = 34  // the height of one
	menuGap  = 9   // of a line between them
	menuRad  = 8   // the menu's corners
	menuRoom = 22  // for its shadow
	menuMost = 340 // wide
)

var (
	procCreateFont   = gdi32.NewProc("CreateFontW")
	procSetTextColor = gdi32.NewProc("SetTextColor")
	procSetBkMode    = gdi32.NewProc("SetBkMode")
	procTextExtent   = gdi32.NewProc("GetTextExtentPoint32W")
	procGdiFlush     = gdi32.NewProc("GdiFlush")
	procDrawText     = user32.NewProc("DrawTextW")
	procGetAsyncKey  = user32.NewProc("GetAsyncKeyState")
)

type menuItem struct {
	id     int // 0 for words that do nothing
	text   string
	keys   string
	tick   bool
	line   bool
	y0, y1 int
}

type menuLook struct{ back, edge, words, quiet, over, press, line rgba }

var (
	menuDark = menuLook{back: rgba{0x2C, 0x2C, 0x2C, 0xFF}, edge: white(0x24), words: white(0xFF), quiet: white(0x96),
		over: white(0x12), press: white(0x0B), line: white(0x18)}
	menuLight = menuLook{back: rgba{0xF9, 0xF9, 0xF9, 0xFF}, edge: rgba{A: 0x22}, words: rgba{A: 0xE4}, quiet: rgba{A: 0x90},
		over: rgba{A: 0x0C}, press: rgba{A: 0x07}, line: rgba{A: 0x16}}
)

// darkApps says whether Windows is set to dark.
func darkApps() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

// popMenu is one showing of the menu.
type popMenu struct {
	items       []menuItem
	look        menuLook
	hwnd        uintptr
	scale       float32
	font, small uintptr
	dc, dib     uintptr
	bits        []byte
	at          image.Point
	size        image.Point // with the shadow
	hot         int         // the row under the mouse or the arrow keys
	down, over  bool
	shown       time.Time
	chosen      int
	done        bool
}

func (m *popMenu) px(v float32) int { return int(v*m.scale + .5) }

// run shows the menu at a point, waits for a choice and acts on it; 0 is none.
func (m *popMenu) run(p image.Point, act func(id int)) {
	m.hot = -1
	m.look = menuLight
	if darkApps() {
		m.look = menuDark
	}
	var inst windows.Handle
	windows.GetModuleHandleEx(0, nil, &inst)
	class, _ := windows.UTF16PtrFromString(menuClass)
	title, _ := windows.UTF16PtrFromString(appName + " menu")
	wc := wndClassEx{proc: menuProc, instance: uintptr(inst), name: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	procRegisterClass.Call(uintptr(unsafe.Pointer(&wc))) // the first time
	openMenu = m
	defer func() { openMenu = nil }()
	const layered, topMost, toolWindow = 0x80000, 0x8, 0x80
	hwnd, _, err := procCreateWindow.Call(layered|topMost|toolWindow, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x80000000,
		uintptr(p.X), uintptr(p.Y), 1, 1, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		log.Print("menu not made: ", err)
		return
	}
	m.hwnd, m.scale = hwnd, 1
	if procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d > 0 {
			m.scale = float32(d) / 96
		}
	}
	defer m.close()
	if !m.lay(p) {
		return
	}
	m.draw()
	procShowWindow.Call(hwnd, 5)
	procSetForeground.Call(hwnd)
	m.shown = time.Now()
	procSetTimer.Call(hwnd, 1, 80, 0)
	var msg winMsg
	for !m.done {
		if r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0); int32(r) <= 0 {
			procPostQuit.Call(0)
			break
		}
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
	// Out of sight at once; the window itself may take Windows a moment.
	m.show(0)
	act(m.chosen)
}

func (m *popMenu) close() {
	h := m.hwnd
	m.done = true
	procDestroyWindow.Call(h)
	if m.dc != 0 {
		procDeleteDC.Call(m.dc)
	}
	for _, o := range []uintptr{m.dib, m.font, m.small} {
		if o != 0 {
			procDeleteObject.Call(o)
		}
	}
}

// lay sizes the menu to its words and finds its place: by the mouse, and
// always whole on the screen.
func (m *popMenu) lay(p image.Point) bool {
	m.dc, _, _ = procCreateDC.Call(0)
	face := "Segoe UI"
	if v := windows.RtlGetVersion(); v.BuildNumber >= 22000 {
		face = "Segoe UI Variable Text"
	}
	name, _ := windows.UTF16PtrFromString(face)
	font := func(size float32) uintptr {
		f, _, _ := procCreateFont.Call(uintptr(-m.px(size)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 4, 0, uintptr(unsafe.Pointer(name)))
		return f
	}
	m.font, m.small = font(14), font(12)
	wide := 0
	y := m.px(menuRoom) + m.px(menuPad)
	for i := range m.items {
		it := &m.items[i]
		it.y0 = y
		if it.line {
			y += m.px(menuGap)
			it.y1 = y
			continue
		}
		y += m.px(menuRow)
		it.y1 = y
		w := m.width(it.text, m.font)
		if it.keys != "" {
			w += m.px(28) + m.width(it.keys, m.small)
		}
		wide = max(wide, w)
	}
	w := min(wide+m.px(2*menuPad+36+16), m.px(menuMost))
	h := y + m.px(menuPad) - m.px(menuRoom)
	_, in := monitorOf(monitorAt(p))
	in = in.Inset(m.px(6))
	x, top := p.X, p.Y
	if x+w > in.Max.X {
		x = p.X - w
	}
	if top+h > in.Max.Y {
		top = p.Y - h
	}
	x, top = max(in.Min.X, min(in.Max.X-w, x)), max(in.Min.Y, min(in.Max.Y-h, top))
	r := m.px(menuRoom)
	m.at, m.size = image.Pt(x-r, top-r), image.Pt(w+2*r, h+2*r)

	bi := bitmapInfo{size: 40, width: int32(m.size.X), height: -int32(m.size.Y), planes: 1, bits: 32}
	var bits unsafe.Pointer
	m.dib, _, _ = procCreateDIB.Call(m.dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if m.dib == 0 {
		return false
	}
	procSelectObject.Call(m.dc, m.dib)
	procSetBkMode.Call(m.dc, 1)
	m.bits = unsafe.Slice((*byte)(bits), m.size.X*m.size.Y*4)
	return true
}

func (m *popMenu) width(s string, font uintptr) int {
	procSelectObject.Call(m.dc, font)
	u := windows.StringToUTF16(s)
	var size [2]int32
	procTextExtent.Call(m.dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&size)))
	return int(size[0])
}

// lie puts a colour that lets light through on one that doesn't.
func lie(c, under rgba) rgba {
	a := c.A
	c.A = 0xFF
	return mix(under, c, float32(a)/255)
}

func (m *popMenu) draw() {
	W, H := m.size.X, m.size.Y
	r := m.px(menuRoom)
	card := image.Rect(r, r, W-r, H-r)
	// First everything on a plain ground, so the words sit on solid colour.
	for i := 0; i < len(m.bits); i += 4 {
		m.bits[i], m.bits[i+1], m.bits[i+2], m.bits[i+3] = m.look.back.B, m.look.back.G, m.look.back.R, 0xFF
	}
	pad := m.px(menuPad)
	for i, it := range m.items {
		if it.line {
			y := (it.y0 + it.y1) / 2
			m.shape(image.Rect(card.Min.X, y, card.Max.X, y+max(1, int(m.scale))), 0, m.look.line)
			continue
		}
		row := image.Rect(card.Min.X+pad, it.y0+m.px(1), card.Max.X-pad, it.y1-m.px(1))
		if i == m.hot && it.id != 0 {
			c := m.look.over
			if m.down {
				c = m.look.press
			}
			m.shape(row, float32(m.px(4)), c)
		}
		c := lie(m.look.words, m.look.back)
		if it.id == 0 {
			c = lie(m.look.quiet, m.look.back)
		}
		words := image.Rect(row.Min.X+m.px(36), row.Min.Y, row.Max.X-m.px(14), row.Max.Y)
		if it.keys != "" {
			m.write(it.keys, words, m.small, lie(m.look.quiet, m.look.back), 2)
			words.Max.X -= m.width(it.keys, m.small) + m.px(12)
		}
		m.write(it.text, words, m.font, c, 0)
		if it.tick {
			m.check(float32(row.Min.X)+18*m.scale, float32(row.Min.Y+row.Max.Y)/2, c)
		}
	}
	procGdiFlush.Call()
	// Then the menu's shape is cut out, and its edge and shadow drawn.
	b := boxBlob(card, menuRad*m.scale)
	low := b
	low.cy += 6 * m.scale
	soft := float32(r) - 6*m.scale
	edge, thick := m.look.edge, max(1, m.scale*.8)
	rows(H, func(from, to int) {
		for y := from; y < to; y++ {
			for x := 0; x < W; x++ {
				fx, fy := float32(x)+.5, float32(y)+.5
				d := b.dist(fx, fy)
				o := m.bits[(y*W+x)*4:][:4:4]
				if d < -thick-1 {
					o[3] = 0xFF // writing words clears it
					continue
				}
				in := max(0, min(1, .5-d)) // how much of the pixel is menu
				line := in * max(0, min(1, d+thick+.5)) * float32(edge.A) / 255
				dark := max(0, min(1, 1-(low.dist(fx, fy)+3*m.scale)/soft))
				shade := dark * dark * (3 - 2*dark) * .26 * (1 - in)
				for k, e := range [3]uint8{edge.B, edge.G, edge.R} {
					o[k] = byte((float32(o[k])+(float32(e)-float32(o[k]))*line)*in + .5)
				}
				o[3] = byte(min(255, (in+shade)*255+.5))
			}
		}
	})
	m.show(0xFF)
}

// show gives Windows the picture, as solid as asked.
func (m *popMenu) show(solid uint32) {
	pos, sz, src := [2]int32{int32(m.at.X), int32(m.at.Y)}, [2]int32{int32(m.size.X), int32(m.size.Y)}, [2]int32{}
	blend := solid<<16 | 1<<24
	procUpdateLayered.Call(m.hwnd, 0, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&sz)), m.dc, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2)
}

func (m *popMenu) dot(x, y int, c rgba, a float32) {
	o := m.bits[(y*m.size.X+x)*4:][:4:4]
	a *= float32(c.A) / 255
	for k, v := range [3]uint8{c.B, c.G, c.R} {
		o[k] = byte(float32(o[k]) + (float32(v)-float32(o[k]))*a + .5)
	}
}

func (m *popMenu) shape(r image.Rectangle, rad float32, c rgba) {
	b := boxBlob(r, rad)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if a := max(0, min(1, .5-b.dist(float32(x)+.5, float32(y)+.5))); a > 0 {
				m.dot(x, y, c, a)
			}
		}
	}
}

// check draws a tick around a point.
func (m *popMenu) check(cx, cy float32, c rgba) {
	s := m.scale
	pts := [3][2]float32{{cx - 5*s, cy + .2*s}, {cx - 1.6*s, cy + 3.6*s}, {cx + 5.4*s, cy - 3.8*s}}
	to := func(x, y float32, a, b [2]float32) float32 {
		dx, dy := b[0]-a[0], b[1]-a[1]
		t := max(0, min(1, ((x-a[0])*dx+(y-a[1])*dy)/(dx*dx+dy*dy)))
		return float32(math.Hypot(float64(x-a[0]-dx*t), float64(y-a[1]-dy*t)))
	}
	for y := int(cy - 8*s); y < int(cy+8*s); y++ {
		for x := int(cx - 9*s); x < int(cx+9*s); x++ {
			fx, fy := float32(x)+.5, float32(y)+.5
			d := min(to(fx, fy, pts[0], pts[1]), to(fx, fy, pts[1], pts[2]))
			if a := max(0, min(1, .65*s+.5-d)); a > 0 {
				m.dot(x, y, c, a)
			}
		}
	}
}

func (m *popMenu) write(s string, r image.Rectangle, font uintptr, c rgba, how uintptr) {
	procSelectObject.Call(m.dc, font)
	procSetTextColor.Call(m.dc, uintptr(c.R)|uintptr(c.G)<<8|uintptr(c.B)<<16)
	u := windows.StringToUTF16(s)
	box := rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)}
	procDrawText.Call(m.dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&box)), how|0x4|0x20|0x800|0x8000)
	runtime.KeepAlive(u)
}

func (m *popMenu) rowAt(p image.Point) int {
	r := m.px(menuRoom)
	if p.X < r || p.X >= m.size.X-r {
		return -1
	}
	for i, it := range m.items {
		if it.id != 0 && p.Y >= it.y0 && p.Y < it.y1 {
			return i
		}
	}
	return -1
}

func (m *popMenu) heat(i int, down bool) {
	if i != m.hot || down != m.down {
		m.hot, m.down = i, down
		m.draw()
	}
}

// step moves to the next row that does something.
func (m *popMenu) step(by int) {
	i := m.hot
	if i < 0 && by < 0 {
		i = 0
	}
	for range m.items {
		if i = (i + by + len(m.items)) % len(m.items); m.items[i].id != 0 {
			m.heat(i, false)
			return
		}
	}
}

func (m *popMenu) take(i int) {
	if i >= 0 && !m.done {
		m.chosen, m.done = m.items[i].id, true
		procPostMessage.Call(m.hwnd, 0, 0, 0)
	}
}

func (m *popMenu) leave() {
	m.done = true
	procPostMessage.Call(m.hwnd, 0, 0, 0)
}

// openMenu is the one on the screen. Everything here is on the tray's thread.
var openMenu *popMenu

var menuProc = windows.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
	m := openMenu
	if m == nil || m.hwnd != hwnd || m.done {
		r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
		return r
	}
	p := image.Pt(low(lp), high(lp))
	switch uint32(msg) {
	case 0x0200: // mouse moved
		if !m.over {
			m.over = true
			trackMouse(hwnd, 2)
		}
		i := m.rowAt(p)
		m.heat(i, m.down && i == m.hot)
	case 0x02A3: // mouse left
		m.over = false
		m.heat(-1, false)
	case 0x0201, 0x0204:
		m.heat(m.rowAt(p), true)
	case 0x0202, 0x0205:
		m.take(m.rowAt(p))
	case 0x0020:
		c, _, _ := procLoadCursor.Call(0, 32512)
		procSetCursor.Call(c)
		return 1
	case 0x0006: // another window came forward
		if wp&0xFFFF == 0 {
			if time.Since(m.shown) < 200*time.Millisecond { // the click that asked for it, arriving late
				procSetForeground.Call(hwnd)
				break
			}
			m.leave()
		}
	case 0x0113: // clicked elsewhere, if Windows didn't let us come forward
		front, _, _ := procGetForeground.Call()
		if front == hwnd || time.Since(m.shown) < 250*time.Millisecond {
			break
		}
		for _, b := range []uintptr{1, 2} {
			if s, _, _ := procGetAsyncKey.Call(b); int16(s) < 0 && !mouse().In(image.Rectangle{Min: m.at, Max: m.at.Add(m.size)}) {
				m.leave()
			}
		}
	case 0x0100: // keys
		switch wp {
		case 0x1B:
			m.leave()
		case 0x26:
			m.step(-1)
		case 0x28, 0x09:
			m.step(1)
		case 0x24:
			m.hot = -1
			m.step(1)
		case 0x23:
			m.hot = 0
			m.step(-1)
		case 0x0D, 0x20:
			m.take(m.hot)
		}
	case 0x0104, 0x0010: // Alt, or asked to close
		m.leave()
	default:
		r, _, _ := procDefWindowProc.Call(hwnd, msg, wp, lp)
		return r
	}
	return 0
})
