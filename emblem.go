package main

import (
	"image"
	"math"
)

// emblem is the app's icon, drawn rather than stored: a camera's lens in milky
// glass, and the glowing layers of a print seen through it.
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
				light := math.Exp(-((fx-.2)*(fx-.2) + (fy-.05)*(fy-.05)) / .16)
				o := bg.Pix[y*bg.Stride+x*4:]
				for k := 0; k < 3; k++ {
					c := stops[i][k] + (stops[i+1][k]-stops[i][k])*f
					o[k] = byte(c + (255-c)*.30*light)
				}
				o[3] = 255
			}
		}
	})
	back := place(bg, bg.Rect)
	f := float32(N)
	out := image.NewRGBA(bg.Rect)
	m := glass{bevel: f * .045, bend: f * .09, shine: .75, clear: 1}
	m.render(out, image.Point{}, &drops{list: []blob{{f / 2, f / 2, f * .475, f * .475, f * .25}}}, &back, &back, nil)

	lay := func(shape *drops, g glass, clip *blob) {
		top := image.NewRGBA(bg.Rect)
		g.render(top, image.Point{}, shape, &back, &back, nil)
		for y := 0; y < N; y++ {
			for x := 0; x < N; x++ {
				i := y*out.Stride + x*4
				a := float32(top.Pix[i+3])
				if out.Pix[i+3] == 0 || a == 0 {
					continue
				}
				in := float32(1)
				if clip != nil {
					in = max(0, min(1, .5-clip.dist(float32(x)+.5, float32(y)+.5)))
				}
				for k := 0; k < 3; k++ {
					under := float32(out.Pix[i+k])
					over := float32(top.Pix[i+k]) + under*(255-a)/255
					out.Pix[i+k] = byte(under + (over-under)*in)
				}
			}
		}
	}
	tiny := n < 40
	R, r := f*.325, f*.232
	if tiny {
		R, r = f*.375, f*.275
	}
	c := f / 2
	disc := func(r float32) blob { return blob{c, c, r, r, r} }
	lay(&drops{list: []blob{disc(R)}}, glass{bevel: (R - r) * .9, bend: f * .14, shine: 1, clear: .5, shade: .5, spread: f * .12, drop: f * .035,
		top: rgba{0xFF, 0xFF, 0xFF, 0xF6}, low: rgba{0xD2, 0xE4, 0xFF, 0xD0}}, nil)
	eye := disc(r)
	lay(&drops{list: []blob{eye}}, glass{bevel: r * .34, bend: f * .10, shine: .55, clear: .30,
		top: rgba{0x05, 0x0A, 0x2A, 0xF4}, low: rgba{0x0C, 0x1A, 0x5A, 0xE6}}, nil)
	count := 4
	if tiny {
		count = 3
	}
	pitch := r * 1.18 / float32(count)
	h := pitch * .36
	var bars []blob
	for i, w := range []float32{.50, .64, .58, .40}[:count] {
		bars = append(bars, blob{c, c + r*.76 - pitch*(float32(i)+.5) + pitch*.22, r * w, h, h})
	}
	lay(&drops{list: bars}, glass{bevel: h * .9, bend: 0, shine: .7, clear: 0, top: rgba{0x7A, 0xFF, 0xDA, 0xFF}, low: rgba{0x16, 0xC8, 0xE8, 0xFF}}, &eye)
	if !tiny { // the glint every lens has
		g := []blob{{c - r*.40, c - r*.60, r * .115, r * .115, r * .115}}
		lay(&drops{list: g}, glass{bevel: 1, top: rgba{0xFF, 0xFF, 0xFF, 0xFF}, low: rgba{0xE8, 0xF4, 0xFF, 0xFF}}, &eye)
	}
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
