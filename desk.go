package main

import (
	"image"
	"image/draw"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
)

// desk is what the cards look through to: the wallpaper of the screen they are
// on, the way Windows 11's own glass does it. With none to be had it's a dark
// room with some light in it.
type desk struct {
	mu          sync.Mutex
	at          image.Rectangle // the screen
	soft, sharp *image.RGBA
	turn        int
	seen        string // which wallpaper
	checked     time.Time
	busy        bool
}

const deskWide = 320

func (d *desk) use(img image.Image) {
	size := d.at.Size()
	if size.X <= 0 || size.Y <= 0 {
		size = image.Pt(1920, 1080)
	}
	out := image.NewRGBA(image.Rect(0, 0, deskWide, max(1, deskWide*size.Y/size.X)))
	if img == nil {
		draw.Draw(out, out.Rect, aurora(out.Rect.Dx(), out.Rect.Dy(), 0), image.Point{}, draw.Src)
	} else {
		// Fill the screen with it, as Windows does unless told otherwise.
		b := img.Bounds()
		if _, plain := img.(*image.Uniform); plain {
			b = image.Rect(0, 0, 16, 9)
		}
		in := b
		if b.Dx()*size.Y > b.Dy()*size.X {
			w := b.Dy() * size.X / size.Y
			in.Min.X = b.Min.X + (b.Dx()-w)/2
			in.Max.X = in.Min.X + w
		} else {
			h := b.Dx() * size.Y / size.X
			in.Min.Y = b.Min.Y + (b.Dy()-h)/2
			in.Max.Y = in.Min.Y + h
		}
		xdraw.BiLinear.Scale(out, out.Rect, img, in, draw.Src, nil)
	}
	sharp := shrink(out, out.Rect.Dx(), out.Rect.Dy(), 1, 1.25)
	soft := shrink(out, out.Rect.Dx(), out.Rect.Dy(), 9, 1.5)
	d.mu.Lock()
	d.sharp, d.soft = sharp, soft
	d.turn++
	d.mu.Unlock()
}

// look finds the wallpaper of the screen at r, now and then, on its own time.
// done is called when there's something new to see.
func (d *desk) look(r image.Rectangle, done func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy || r == d.at && time.Since(d.checked) < 20*time.Second {
		return
	}
	moved := r != d.at
	d.at, d.checked, d.busy = r, time.Now(), true
	seen := d.seen
	go func() {
		name := wallpaperName()
		if moved || name != seen || seen == "" {
			d.use(wallpaper(name))
			done()
		}
		d.mu.Lock()
		d.seen, d.busy = name, false
		d.mu.Unlock()
	}()
}

// behind places it in a window whose corner is at org on the desktop.
func (d *desk) behind(org image.Point) (soft, sharp scene, turn int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.soft == nil {
		d.mu.Unlock()
		d.use(nil)
		d.mu.Lock()
	}
	at := d.at.Sub(org)
	if at.Empty() {
		at = image.Rect(0, 0, 1920, 1080).Sub(org)
	}
	return place(d.soft, at), place(d.sharp, at), d.turn
}

// again has the next look check the wallpaper at once.
func (d *desk) again() {
	d.mu.Lock()
	d.checked = time.Time{}
	d.mu.Unlock()
}
