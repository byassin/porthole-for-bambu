package main

import (
	"image"
	"runtime"
	"sync"
	"sync/atomic"
)

// unseen is true while the window is hidden or minimised.
var unseen atomic.Bool

type picture struct{ img *image.RGBA }

// A few pictures go round and round, so memory stays flat at 30 per second.
var ring struct {
	sync.Mutex
	pics [6]*picture
	next int
}

// The newest picture and the one being drawn stay out of the ring's way.
var latest, drawn atomic.Pointer[picture]

func takePicture(w, h int) *picture {
	ring.Lock()
	defer ring.Unlock()
	i := ring.next
	for p := ring.pics[i]; p != nil && (p == latest.Load() || p == drawn.Load()); p = ring.pics[i] {
		i = (i + 1) % len(ring.pics)
	}
	ring.next = (i + 1) % len(ring.pics)
	if p := ring.pics[i]; p == nil || p.img.Rect.Dx() != w || p.img.Rect.Dy() != h {
		ring.pics[i] = &picture{image.NewRGBA(image.Rect(0, 0, w, h))}
	}
	return ring.pics[i]
}

// nv12ToRGBA converts BT.709 video to screen colours, split over a few cores.
func nv12ToRGBA(dst *image.RGBA, y, uv []byte, stride, uvStride int, full bool) {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	parts := min(4, runtime.NumCPU())
	var wg sync.WaitGroup
	for i := 0; i < parts; i++ {
		from, to := h*i/parts&^1, h*(i+1)/parts&^1
		if i == parts-1 {
			to = h
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for row := from; row < to; row++ {
				convertRow(dst.Pix[row*dst.Stride:row*dst.Stride+w*4], y[row*stride:], uv[row/2*uvStride:], full)
			}
		}()
	}
	wg.Wait()
}

func convertRow(dst, y, uv []byte, full bool) {
	ys, yo, rv, gu, gv, bu := int32(76309), int32(16), int32(117489), int32(13975), int32(34925), int32(138438)
	if full {
		ys, yo, rv, gu, gv, bu = 65536, 0, 103206, 12276, 30679, 121609
	}
	n := len(dst) / 4
	for x := 0; x < n; x += 2 {
		i := x
		u, v := int32(uv[i])-128, int32(uv[i+1])-128
		r, g, b := rv*v+32768, -gu*u-gv*v+32768, bu*u+32768
		for k := x; k < x+2 && k < n; k++ {
			l := (int32(y[k]) - yo) * ys
			p := dst[k*4 : k*4+4 : k*4+4]
			p[0], p[1], p[2], p[3] = clamp(l+r), clamp(l+g), clamp(l+b), 255
		}
	}
}

func clamp(v int32) byte {
	v >>= 16
	if uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return byte(v)
}
