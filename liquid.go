package main

import (
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"
)

// The glass is worked out here, pixel by pixel. A shape is described by its
// distance field, so drops can flow into each other, and light passing its
// rounded edge is bent the way a thick piece of glass bends it.

type rgba = color.NRGBA

// blob is a rounded box; a circle is a box whose corners are as wide as it is.
type blob struct{ cx, cy, hx, hy, r float32 }

func boxBlob(r image.Rectangle, rad float32) blob {
	hx, hy := float32(r.Dx())/2, float32(r.Dy())/2
	return blob{float32(r.Min.X) + hx, float32(r.Min.Y) + hy, hx, hy, min(rad, min(hx, hy))}
}

func sqrt(v float32) float32 { return float32(math.Sqrt(float64(v))) }

// dist is how far a point is outside the blob; inside it is negative. Corners
// leave the straight sides gently instead of all at once, as Apple's do.
func (b *blob) dist(x, y float32) float32 {
	qx, qy := abs(x-b.cx)-b.hx, abs(y-b.cy)-b.hy
	ax, ay := qx+b.r, qy+b.r
	if ax <= 0 || ay <= 0 {
		return max(qx, qy)
	}
	if b.r >= min(b.hx, b.hy)-1 { // round ends stay round
		return sqrt(ax*ax+ay*ay) - b.r
	}
	x2, y2 := ax*ax, ay*ay
	// A blend of a circle and a squarer curve through the same tangent points.
	c := sqrt(x2 + y2)
	s := sqrt(sqrt(x2*x2 + y2*y2))
	return c*.62 + s*.38 - b.r
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// drops joins blobs smoothly: k is how far apart they start to flow together.
type drops struct {
	list []blob
	k    float32
}

func (d *drops) dist(x, y float32) float32 {
	out := d.list[0].dist(x, y)
	for i := 1; i < len(d.list); i++ {
		e := d.list[i].dist(x, y)
		if d.k > 0 {
			if h := d.k - abs(out-e); h > 0 {
				out = min(out, e) - h*h/(4*d.k)
				continue
			}
		}
		out = min(out, e)
	}
	return out
}

func (d *drops) bounds() image.Rectangle {
	var r image.Rectangle
	for _, b := range d.list {
		r = r.Union(image.Rect(int(b.cx-b.hx-1), int(b.cy-b.hy-1), int(b.cx+b.hx+2), int(b.cy+b.hy+2)))
	}
	return r
}

// scene is a picture placed in window space, to be looked at through glass.
type scene struct {
	img    *image.RGBA
	sx, sy float32 // window to picture
	ox, oy float32
}

func place(img *image.RGBA, at image.Rectangle) scene {
	s := scene{img: img}
	s.sx, s.sy = float32(img.Rect.Dx())/float32(max(1, at.Dx())), float32(img.Rect.Dy())/float32(max(1, at.Dy()))
	s.ox, s.oy = -float32(at.Min.X)*s.sx-.5, -float32(at.Min.Y)*s.sy-.5
	return s
}

// at reads the picture between its pixels.
func (s *scene) at(x, y float32) (r, g, b float32) {
	x, y = x*s.sx+s.ox, y*s.sy+s.oy
	w, h := s.img.Rect.Dx(), s.img.Rect.Dy()
	x, y = max(0, min(float32(w-1)-.001, x)), max(0, min(float32(h-1)-.001, y))
	xi, yi := int(x), int(y)
	fx, fy := x-float32(xi), y-float32(yi)
	i := yi*s.img.Stride + xi*4
	p := s.img.Pix
	j, dn := i, 0
	if xi+1 < w {
		j = i + 4
	}
	if yi+1 < h {
		dn = s.img.Stride
	}
	a, c, d, e := p[i:i+3:i+3], p[j:j+3:j+3], p[i+dn:i+dn+3:i+dn+3], p[j+dn:j+dn+3:j+dn+3]
	k0, k1, k2, k3 := (1-fx)*(1-fy), fx*(1-fy), (1-fx)*fy, fx*fy
	r = float32(a[0])*k0 + float32(c[0])*k1 + float32(d[0])*k2 + float32(e[0])*k3
	g = float32(a[1])*k0 + float32(c[1])*k1 + float32(d[1])*k2 + float32(e[1])*k3
	b = float32(a[2])*k0 + float32(c[2])*k1 + float32(d[2])*k2 + float32(e[2])*k3
	return
}

// glass says what a piece is made of. Lengths are in pixels.
type glass struct {
	bevel  float32 // how wide the rounded edge is
	bend   float32 // how far the edge throws light
	top    rgba    // tint, from the top...
	low    rgba    // ...to the bottom; A is how much of it there is
	clear  float32 // share of the tint that is gone at the very edge
	shine  float32 // strength of the light on the rim
	shade  float32 // the shadow it casts
	spread float32 // how far that shadow reaches
	drop   float32 // how far down it falls
	cast   bool    // nothing but its shadow
	hollow bool    // only the edge: the middle is left open
	lift   float32 // brightens what is behind
}

var encode = func() (t [1025]byte) {
	for i := range t {
		v := float64(i) / 1024
		if v <= .0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - .055
		}
		t[i] = byte(v*255 + .5)
	}
	return
}()

var linear = func() (t [256]float32) {
	for i := range t {
		v := float64(i) / 255
		if v <= .04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+.055)/1.055, 2.4)
		}
		t[i] = float32(v)
	}
	return
}()

// faded is a colour at the given opacity as the screen's own mixing expects it.
func faded(v, a float32) byte {
	c := byte(max(0, min(255, v+.5)))
	if a >= 1 {
		return c
	}
	return encode[int(linear[c]*max(0, a)*1024)]
}

// rows runs f over the rows of an image on every core.
func rows(h int, f func(from, to int)) {
	n := min(runtime.GOMAXPROCS(0), 8, h/16+1)
	if n < 2 {
		f(0, h)
		return
	}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(h*i/n, h*(i+1)/n)
		}()
	}
	wg.Wait()
}

// noise breaks up the steps that dark gradients would show.
var noise = func() (t [64 * 64]float32) {
	s := uint32(2463534242)
	for i := range t {
		s ^= s << 13
		s ^= s >> 17
		s ^= s << 5
		t[i] = float32(s>>8)/float32(1<<24) - .5
	}
	return
}()

// render draws the shape into dst, whose corner lies at org in the window.
func (m *glass) render(dst *image.RGBA, org image.Point, shape *drops, soft, sharp *scene, glow func(x, y, r, g, b float32) (float32, float32, float32)) {
	b := shape.bounds()
	h := float32(max(1, b.Dy()))
	w := dst.Rect.Dx()
	rows(dst.Rect.Dy(), func(from, to int) {
		for yi := from; yi < to; yi++ {
			line := dst.Pix[yi*dst.Stride : yi*dst.Stride+w*4]
			y := float32(yi+org.Y) + .5
			t := max(0, min(1, (y-float32(b.Min.Y))/h))
			tr := float32(m.top.R) + (float32(m.low.R)-float32(m.top.R))*t
			tg := float32(m.top.G) + (float32(m.low.G)-float32(m.top.G))*t
			tb := float32(m.top.B) + (float32(m.low.B)-float32(m.top.B))*t
			ta := (float32(m.top.A) + (float32(m.low.A)-float32(m.top.A))*t) / 255
			// Rows that cross the open middle of a frame jump over it.
			skipFrom, skipTo := w, w
			if m.hollow && len(shape.list) == 1 {
				c := &shape.list[0]
				if abs(y-c.cy) < c.hy-c.r-m.bevel {
					skipFrom, skipTo = int(c.cx-c.hx+m.bevel)+2-org.X, int(c.cx+c.hx-m.bevel)-2-org.X
				}
			}
			for xi := 0; xi < w; xi++ {
				if xi == skipFrom && skipTo > xi {
					clear(line[xi*4 : skipTo*4])
					xi = skipTo
				}
				x := float32(xi+org.X) + .5
				o := line[xi*4 : xi*4+4 : xi*4+4]
				d := shape.dist(x, y)
				var under float32 // the shadow, also just under the rim
				if m.shade > 0 && d > -1 {
					if s := max(0, shape.dist(x, y-m.drop)); s < m.spread {
						k := 1 - s/m.spread
						under = m.shade * k * k * (3 - 2*k) * k
					}
				}
				if d > .5 || m.cast {
					a := under
					o[0], o[1], o[2], o[3] = 0, 0, 0, byte(a*255+noise[(yi&63)<<6|xi&63]*.9+.5*min(1, a*50))
					continue
				}
				if m.hollow && d < -m.bevel {
					o[0], o[1], o[2], o[3] = 0, 0, 0, 0
					continue
				}
				var r, g, bl float32
				tint, light := ta, float32(0)
				if d > -m.bevel {
					// The way the surface faces, from the slope of the distance.
					nx, ny := shape.dist(x+1, y)-shape.dist(x-1, y), shape.dist(x, y+1)-shape.dist(x, y-1)
					if l := sqrt(nx*nx + ny*ny); l > .001 {
						nx, ny = nx/l, ny/l
					}
					e := 1 + min(0, d)/m.bevel // 0 at the inner end of the edge, 1 at the outside
					e = e * e
					// Light through the edge comes from further in, turned round.
					off := -m.bend * e * (.35 + .65*e)
					r, _, _ = sharp.at(x+nx*off*.90, y+ny*off*.90)
					_, g, _ = sharp.at(x+nx*off, y+ny*off)
					_, _, bl = sharp.at(x+nx*off*1.12, y+ny*off*1.12)
					sr, sg, sb := soft.at(x+nx*off*.4, y+ny*off*.4)
					k := min(1, e*1.6)
					r, g, bl = sr+(r-sr)*k, sg+(g-sg)*k, sb+(bl-sb)*k
					tint *= 1 - m.clear*e
					// Two lamps: one high on the left, a weaker one opposite.
					lamp := -(nx*.55 + ny*.835)
					line := max(0, 1-abs(d+1)/1.25)
					glowy := e * e * e
					if lamp > 0 {
						light = m.shine * (line*(.16+.84*lamp*lamp) + glowy*.20*lamp)
					} else {
						light = m.shine * (line*(.12+.50*lamp*lamp) + glowy*.13*-lamp)
					}
				} else {
					r, g, bl = soft.at(x, y)
				}
				if m.lift != 0 {
					r, g, bl = r+m.lift, g+m.lift, bl+m.lift
				}
				r, g, bl = r+(tr-r)*tint, g+(tg-g)*tint, bl+(tb-bl)*tint
				if glow != nil {
					r, g, bl = glow(x, y, r, g, bl)
				}
				if light > 0 {
					l := min(1, light)
					r, g, bl = r+(255-r)*l, g+(255-g)*l, bl+(255-bl)*l
				}
				n := noise[(yi&63)<<6|xi&63] * 1.5
				r, g, bl = r+n, g+n, bl+n
				a := min(1, max(0, .5-d))
				if m.hollow { // the open middle starts softly
					a = min(a, min(1, (d+m.bevel)/(m.bevel*.5)))
				}
				o[0], o[1], o[2], o[3] = faded(r, a), faded(g, a), faded(bl, a), byte((a+under*(1-a))*255+.5)
			}
		}
	})
}

// flat turns the graphics card's half-clear colours, mixed as light, into the
// ones Windows expects: flat[opacity][colour].
var flat = func() (t [256][256]byte) {
	for a := range t {
		for c := range t[a] {
			if a == 0 {
				continue
			}
			v := min(1, linear[c]*255/float32(a))
			t[a][c] = byte(float32(encode[int(v*1024)])*float32(a)/255 + .5)
		}
	}
	return
}()
