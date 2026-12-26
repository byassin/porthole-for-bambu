package main

import (
	"image"
	"math"
)

// emblem is the app's icon, drawn rather than stored: a porthole's ring in
// milky glass, and through it a printer at work. Small sizes are fitted to the
// pixels they'll be seen in, so the printer stays sharp in a taskbar.
func emblem(n int) *image.RGBA {
	N := n * max(2, min(8, 1024/n))
	s := float64(N)
	bg := image.NewRGBA(image.Rect(0, 0, N, N))
	stops := [][3]float64{{0x2F, 0xF0, 0xC0}, {0x08, 0xA6, 0xE0}, {0x3A, 0x4B, 0xF2}, {0x5A, 0x22, 0xC8}}
	rows(N, func(from, to int) {
		for y := from; y < to; y++ {
			for x := 0; x < N; x++ {
				fx, fy := float64(x)/s, float64(y)/s
				t := max(0, min(2.999, (fx*.42+fy)/1.42*3+.22*math.Sin(fx*3.4+.5)))
				i := int(t)
				f := t - float64(i)
				o := bg.Pix[y*bg.Stride+x*4:]
				for k := 0; k < 3; k++ {
					o[k] = byte(stops[i][k] + (stops[i+1][k]-stops[i][k])*f)
				}
				o[3] = 255
			}
		}
	})
	back := place(bg, bg.Rect)
	f := float32(N)
	out := image.NewRGBA(bg.Rect)
	m := glass{bevel: f * .035, bend: f * .07, shine: .45, clear: 1}
	m.render(out, image.Point{}, &drops{list: []blob{{f / 2, f / 2, f * .475, f * .475, f * .25}}}, &back, &back, nil)

	lay := func(shape blob, g glass) {
		top := image.NewRGBA(bg.Rect)
		g.render(top, image.Point{}, &drops{list: []blob{shape}}, &back, &back, nil)
		for i := 0; i < len(out.Pix); i += 4 {
			if a := int(top.Pix[i+3]); a > 0 && out.Pix[i+3] > 0 {
				for k := i; k < i+3; k++ {
					out.Pix[k] = byte(min(255, int(top.Pix[k])+int(out.Pix[k])*(255-a)/255))
				}
			}
		}
	}
	// The smaller the icon, the more of it the porthole takes.
	R, r := f*.355, f*.272
	switch {
	case n <= 24:
		R, r = f*.435, f*.36
	case n <= 48:
		R, r = f*.41, f*.33
	}
	c := f / 2
	disc := func(r float32) blob { return blob{c, c, r, r, r} }
	lay(disc(R), glass{bevel: (R - r) * .9, bend: f * .1, shine: .6, clear: .4, shade: .4, spread: f * .09, drop: f * .025,
		top: rgba{0xFF, 0xFF, 0xFF, 0xFA}, low: rgba{0xD6, 0xE6, 0xFF, 0xE6}})
	lay(disc(r), glass{bevel: r * .2, bend: f * .05, shine: .2, clear: .15,
		top: rgba{0x07, 0x0C, 0x2C, 0xFA}, low: rgba{0x10, 0x1C, 0x5C, 0xF4}})

	// The printer, in icon pixels from the middle.
	px := f / float32(n)
	snap := func(v float32) float32 {
		if n > 64 {
			return v
		}
		return float32(math.Round(float64(v/px))) * px
	}
	line := max(px, snap(r*.17))
	half := max(4*px, snap(r*.66))
	if half*1.41-line*.6 > r*.97 {
		half -= px
	}
	draw := func(x0, y0, x1, y1, rad float32, top, low rgba) {
		b := blob{c + (x0+x1)/2, c + (y0+y1)/2, (x1 - x0) / 2, (y1 - y0) / 2, min(rad, (x1-x0)/2, (y1-y0)/2)}
		for y := max(0, int(c+y0)-1); y < min(N, int(c+y1)+2); y++ {
			t := max(0, min(1, (float32(y)-c-y0)/(y1-y0)))
			col := mix(top, low, t)
			for x := max(0, int(c+x0)-1); x < min(N, int(c+x1)+2); x++ {
				a := max(0, min(1, .5-b.dist(float32(x)+.5, float32(y)+.5)))
				o := out.Pix[y*out.Stride+x*4:]
				for k, v := range [3]uint8{col.R, col.G, col.B} {
					o[k] = byte(float32(o[k]) + (float32(v)-float32(o[k]))*a)
				}
			}
		}
	}
	pale, soft := rgba{0xFF, 0xFF, 0xFF, 0xFF}, rgba{0xD8, 0xE6, 0xFF, 0xFF}
	mint, deep := rgba{0x7C, 0xFF, 0xDC, 0xFF}, rgba{0x22, 0xDC, 0xC8, 0xFF}
	// the frame: a top, two sides, and a wider foot
	round := line * .5
	draw(-half, -half, half, -half+line, round, pale, pale)
	draw(-half, -half, -half+line, half, round, pale, soft)
	draw(half-line, -half, half, half, round, pale, soft)
	draw(-half, half-line, half, half, round, soft, soft)
	// the head that hangs from its top, and the nozzle under it
	in := half - line
	head := max(px, snap(in*.44))
	low := -in + max(px, snap(in*.36))
	draw(-head, -in-line*.5, head, low, line*.2, pale, pale)
	tip := low
	if n >= 24 {
		tip = low + max(px, snap(in*.30))
		for y := low - 1; y < tip; y++ { // it narrows to where the plastic comes out
			w := head * (1 - .72*max(0, y-low)/(tip-low))
			if n <= 36 {
				w = max(px, snap(head*.4))
			}
			draw(-w, y-1.5, w, y+1.5, 0, pale, pale)
		}
	}
	// what it's printing
	wide := max(2*px, snap(in*.66))
	high := max(px, snap(in*.72))
	if in-high < tip+px*.9 {
		high = in - tip - px
	}
	draw(-wide, in-high, wide, in+line*.3, line*.35, mint, deep)
	return shrinkAlpha(out, n)
}

// shrinkAlpha averages an image with clear parts down to n by n.
func shrinkAlpha(src *image.RGBA, n int) *image.RGBA {
	N := src.Rect.Dx()
	k := N / n
	if k <= 1 {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			var c [4]int
			for j := 0; j < k*k; j++ {
				p := src.Pix[(y*k+j/k)*src.Stride+(x*k+j%k)*4:]
				for i := range c {
					c[i] += int(p[i])
				}
			}
			o := dst.Pix[y*dst.Stride+x*4:]
			for i := range c {
				o[i] = byte(c[i] / (k * k))
			}
		}
	}
	return dst
}
