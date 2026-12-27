package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"image/draw"
	"image/jpeg"
	"io"
	"net"
	"time"
)

// The P1 and A series send JPEG photos over TLS: 80 bytes of login, and then
// each photo after a header of 16 bytes that starts with its length.

const maxPhoto = 8 << 20

func photos(ctx context.Context, host, code string, ring *reel, show func(*picture)) error {
	raw, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, stillsPort))
	if err != nil {
		return errAway
	}
	defer raw.Close()
	defer context.AfterFunc(ctx, func() { raw.Close() })()
	c := tls.Client(raw, &tls.Config{InsecureSkipVerify: true}) // Bambu's own certificate, see find.go
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if err := c.HandshakeContext(ctx); err != nil {
		return err
	}
	if _, err := c.Write(photoLogin(code)); err != nil {
		return err
	}
	r := bufio.NewReaderSize(c, 64<<10)
	for first := true; ; first = false {
		c.SetReadDeadline(time.Now().Add(12 * time.Second))
		data, err := nextPhoto(r)
		if err != nil {
			if first && ctx.Err() == nil {
				// A wrong code gets no answer here, but the status feed gives one.
				if s, _, err := signIn(ctx, host, code); errors.Is(err, errJobCode) {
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
