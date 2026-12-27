package main

import (
	"image"
	"runtime"
	"sync"
	"sync/atomic"
)

type picture struct{ img *image.RGBA }

// reel lets a few pictures go round and round, so memory stays flat at 30 per
// second. Each printer has its own.
type reel struct {
	mu   sync.Mutex
	pics [6]*picture
	next int

	latest, drawn atomic.Pointer[picture] // these stay out of the way
	unseen        atomic.Bool             // nobody is looking: decode, but skip the colours
	stills        atomic.Bool             // this printer sends photos, not video
}

func (r *reel) take(w, h int) *picture {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.next
	for p := r.pics[i]; p != nil && (p == r.latest.Load() || p == r.drawn.Load()); p = r.pics[i] {
		i = (i + 1) % len(r.pics)
	}
	r.next = (i + 1) % len(r.pics)
	if p := r.pics[i]; p == nil || p.img.Rect.Dx() != w || p.img.Rect.Dy() != h {
		r.pics[i] = &picture{image.NewRGBA(image.Rect(0, 0, w, h))}
	}
	return r.pics[i]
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
