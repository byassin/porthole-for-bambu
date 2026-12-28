package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image/draw"
	"image/jpeg"
	"io"
	"time"
)

// The P1 and A series send JPEG photos over TLS: 80 bytes of login, and then
// each photo after a header of 16 bytes that starts with its length.

const maxPhoto = 8 << 20

func photos(ctx context.Context, t target, ring *reel, show func(*picture)) error {
	c, err := dialKnown(ctx, t, stillsPort)
	if nobody(err) {
		return errAway
	}
	if err != nil {
		return err
	}
	defer c.NetConn().Close()
	defer context.AfterFunc(ctx, func() { c.NetConn().Close() })()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write(photoLogin(t.code)); err != nil {
		return err
	}
	r := bufio.NewReaderSize(c, 64<<10)
	for first := true; ; first = false {
		c.SetReadDeadline(time.Now().Add(12 * time.Second))
		data, err := nextPhoto(r)
		if err != nil {
			if first && ctx.Err() == nil {
				// A wrong code gets no answer here, but the status feed gives one.
				if s, _, err := signIn(ctx, t); errors.Is(err, errJobCode) {
					return errCode
				} else if err == nil {
					s.NetConn().Close()
				}
				return errNoVideo
			}
			return err
		}
		if ring.unseen.Load() {
			show(nil)
			continue
		}
		// A small file can claim to be a huge picture.
		if c, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || !sane(c.Width, c.Height) {
			continue
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			continue // one torn photo; the next will do
		}
		p := ring.take(img.Bounds().Dx(), img.Bounds().Dy())
		draw.Draw(p.img, p.img.Rect, img, img.Bounds().Min, draw.Src)
		show(p)
	}
}

func photoLogin(code string) []byte {
	b := make([]byte, 80)
	binary.LittleEndian.PutUint32(b, 0x40)
	binary.LittleEndian.PutUint32(b[4:], 0x3000)
	copy(b[16:48], "bblp")
	copy(b[48:80], code)
	return b
}

func nextPhoto(r io.Reader) ([]byte, error) {
	var head [16]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.LittleEndian.Uint32(head[:])
	if n == 0 || n > maxPhoto {
		return nil, errors.New("photo of an impossible size")
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}
