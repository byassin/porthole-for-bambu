package main

import "image"

// soften makes the small, blurred copy of a picture that shows through the glass.
func soften(src *image.RGBA) *image.RGBA {
	const w, h = 96, 72
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, b int
			for k := 0; k < 9; k++ { // nine samples a cell is plenty before blurring
				px := (x*3 + k%3) * sw / (w * 3)
				py := (y*3 + k/3) * sh / (h * 3)
				p := src.Pix[py*src.Stride+px*4:]
				r, g, b = r+int(p[0]), g+int(p[1]), b+int(p[2])
			}
			o := out.Pix[y*out.Stride+x*4:]
			r, g, b = r/9, g/9, b/9
			grey := (r*3 + g*6 + b) / 10 // glass reads better over richer colour
			rich := func(c int) byte { return byte(max(0, min(255, grey+(c-grey)*8/5))) }
			o[0], o[1], o[2], o[3] = rich(r), rich(g), rich(b), 255
		}
	}
	for i := 0; i < 2; i++ {
		blur(out.Pix, w, h, 4, out.Stride, 3)
		blur(out.Pix, h, w, out.Stride, 4, 3)
	}
	return out
}

// blur runs a box of the given radius along every line of n pixels.
func blur(pix []byte, n, lines, step, next, radius int) {
	tmp := make([]byte, n*3)
	for l := 0; l < lines; l++ {
		base := l * next
		for c := 0; c < 3; c++ {
			at := func(i int) int { return int(pix[base+max(0, min(n-1, i))*step+c]) }
			sum := 0
			for i := -radius; i <= radius; i++ {
				sum += at(i)
			}
			for i := 0; i < n; i++ {
				tmp[i*3+c] = byte(sum / (2*radius + 1))
				sum += at(i+radius+1) - at(i-radius)
			}
		}
		for i := 0; i < n; i++ {
			copy(pix[base+i*step:base+i*step+3], tmp[i*3:i*3+3])
		}
	}
}
