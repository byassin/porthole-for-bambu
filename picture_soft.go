package main

import (
	"image"
	"math"
)

// shrink makes a small copy of a picture for the glass to look at. rich pushes
// its colours, which glass needs to read as glass.
func shrink(src *image.RGBA, w, h, radius int, rich float32) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	if sw == 0 || sh == 0 {
		return out
	}
	const n = 2
	push := int(rich * 256)
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			for x := 0; x < w; x++ {
				var r, g, b int
				for k := 0; k < n*n; k++ {
					px, py := (x*n+k%n)*sw/(w*n), (y*n+k/n)*sh/(h*n)
					p := src.Pix[py*src.Stride+px*4:]
					r, g, b = r+int(p[0]), g+int(p[1]), b+int(p[2])
				}
				r, g, b = r/(n*n), g/(n*n), b/(n*n)
				grey := (r*3 + g*6 + b) / 10
				more := func(c int) byte { return byte(max(0, min(255, grey+(c-grey)*push>>8))) }
				o := out.Pix[y*out.Stride+x*4:]
				o[0], o[1], o[2], o[3] = more(r), more(g), more(b), 255
			}
		}
	})
	if radius > 0 {
		for i := 0; i < 2; i++ {
			blur(out.Pix, w, h, 4, out.Stride, radius)
			blur(out.Pix, h, w, out.Stride, 4, radius)
		}
	}
	return out
}

// blur runs a box of the given radius along every line of n pixels.
func blur(pix []byte, n, lines, step, next, radius int) {
	rows(lines, func(from, to int) {
		tmp := make([]byte, n*3)
		for l := from; l < to; l++ {
			base := l * next
			for c := 0; c < 3; c++ {
				at := func(i int) int { return int(pix[base+max(0, min(n-1, i))*step+c]) }
				sum := 0
				for i := -radius; i <= radius; i++ {
					sum += at(i)
				}
				for i := 0; i < n; i++ {
					tmp[i*3+c] = byte((sum + radius) / (2*radius + 1))
					sum += at(i+radius+1) - at(i-radius)
				}
			}
			for i := 0; i < n; i++ {
				copy(pix[base+i*step:base+i*step+3], tmp[i*3:i*3+3])
			}
		}
	})
}

// aurora is the backdrop when there's no picture and no wallpaper to look at:
// slow light in a dark room. phase moves it.
func aurora(w, h int, phase float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	lights := []struct{ x, y, r, cr, cg, cb, sp float64 }{
		{.18, .10, .62, 16, 150, 110, 1}, {.90, .22, .55, 24, 92, 190, -.7},
		{.70, 1.0, .60, 92, 60, 190, .8}, {.05, .92, .50, 10, 110, 140, -1.1},
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b := 13.0, 16.0, 21.0
			for i, l := range lights {
				a := phase*l.sp + float64(i)*1.7
				dx, dy := float64(x)/float64(w)-l.x-.07*math.Sin(a), float64(y)/float64(h)-l.y-.06*math.Cos(a*.8)
				k := math.Exp(-(dx*dx + dy*dy) / (l.r * l.r * .26))
				r, g, b = r+l.cr*k*.8, g+l.cg*k*.8, b+l.cb*k*.8
			}
			o := img.Pix[y*img.Stride+x*4:]
			o[0], o[1], o[2], o[3] = byte(min(r, 255)), byte(min(g, 255)), byte(min(b, 255)), 255
		}
	}
	return img
}

// average shrinks a picture k times, each new pixel the mean of k by k.
func average(src, dst *image.RGBA, k int) *image.RGBA {
	w, h := src.Rect.Dx()/k, src.Rect.Dy()/k
	if dst == nil || dst.Rect.Dx() != w || dst.Rect.Dy() != h {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	n := uint32(k * k)
	mul := (1<<16 + n - 1) / n
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			o := dst.Pix[y*dst.Stride : y*dst.Stride+w*4]
			for x := 0; x < w; x++ {
				var r, g, b uint32
				for j := 0; j < k; j++ {
					p := src.Pix[(y*k+j)*src.Stride+x*k*4:][: k*4 : k*4]
					for i := 0; i < k*4; i += 4 {
						r, g, b = r+uint32(p[i]), g+uint32(p[i+1]), b+uint32(p[i+2])
					}
				}
				o[x*4], o[x*4+1], o[x*4+2], o[x*4+3] = byte(min(255, r*mul>>16)), byte(min(255, g*mul>>16)), byte(min(255, b*mul>>16)), 255
			}
		}
	})
	return dst
}
