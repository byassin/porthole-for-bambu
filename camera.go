package main

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/AlexxIT/go2rtc/pkg/core"
	"github.com/AlexxIT/go2rtc/pkg/h264"
	"github.com/AlexxIT/go2rtc/pkg/rtsp"
	"github.com/pion/rtp"
)

// Bambu Lab printers have one of two cameras. The X, H and P2 series serve
// H.264 over RTSPS on port 322, but only while "LAN Only Liveview" is on. The
// P1 and A series send a photo or two a second on port 6000; see stills.go.
// The login is "bblp" plus the access code for both.

const (
	cameraPort = "322"
	stillsPort = "6000"
)

var (
	errCode      = errors.New("access code refused")
	errSwitch    = errors.New("camera switch is off")
	errAway      = errors.New("printer not answering")
	errNoVideo   = errors.New("no picture arriving")
	errNoStream  = errors.New("no H.264 camera stream offered")
	errNoDecoder = errors.New("this computer has no H.264 decoder")
	errBusy      = errors.New("printer reachable, camera not handing out a picture")
)

// watch shows the camera until ctx ends or something breaks.
func watch(ctx context.Context, host, code string, ring *reel, show func(*picture)) error {
	seen := false
	err := stream(ctx, host, code, ring, func(p *picture) { seen = true; show(p) })
	if seen || err == nil || errors.Is(err, errCode) || errors.Is(err, errSwitch) || errors.Is(err, errAway) || errors.Is(err, errNoDecoder) {
		return err
	}
	// The camera port answered but no picture came: usually another viewer has it.
	return fmt.Errorf("%w (%w)", errBusy, err)
}

// whichCamera finds out how this printer shows its camera.
func whichCamera(ctx context.Context, host string) (stills bool, err error) {
	video, photos := make(chan error, 1), make(chan bool, 1)
	go func() {
		c, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, cameraPort))
		if err != nil {
			video <- err
			return
		}
		defer c.Close()
		// Some printers with the switch off do answer, only to hang up at once.
		c.SetDeadline(time.Now().Add(5 * time.Second))
		err = tls.Client(c, &tls.Config{InsecureSkipVerify: true}).HandshakeContext(ctx) // Bambu's own certificate, see find.go
		if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) {
			video <- errSwitch
			return
		}
		video <- nil
	}()
	go func() { photos <- portOpen(ctx, net.JoinHostPort(host, stillsPort)) }()
	err = <-video
	switch {
	case err == nil:
		return false, nil
	case <-photos:
		return true, nil
	case errors.Is(err, errSwitch), portOpen(ctx, net.JoinHostPort(host, "8883")):
		return false, errSwitch
	}
	return false, errAway
}

func stream(ctx context.Context, host, code string, ring *reel, show func(*picture)) error {
	addr := net.JoinHostPort(host, cameraPort)
	stills, err := whichCamera(ctx, host)
	if err != nil {
		return err
	}
	ring.stills.Store(stills)
	if stills {
		return photos(ctx, host, code, ring, show)
	}

	u := url.URL{Scheme: "rtsps", User: url.UserPassword("bblp", code), Host: addr, Path: "/streaming/live/1"}
	conn := rtsp.NewClient(u.String())
	conn.Timeout = 8
	if err := conn.Dial(); err != nil {
		return err
	}
	// Hang up once, and let the reading side finish before tidying up after it.
	var once sync.Once
	hangUp := func() { once.Do(func() { conn.Close() }) }
	var reading chan struct{}
	defer func() {
		hangUp()
		if reading != nil {
			<-reading
		}
		conn.Stop()
	}()
	defer context.AfterFunc(ctx, hangUp)()

	if err := conn.Describe(); err != nil {
		if strings.Contains(err.Error(), "wrong user/pass") {
			return errCode
		}
		return err
	}
	var track *core.Receiver
	for _, m := range conn.Medias {
		if m.Kind != core.KindVideo || m.Direction != core.DirectionRecvonly {
			continue
		}
		for _, c := range m.Codecs {
			if c.Name == core.CodecH264 {
				t, err := conn.GetTrack(m, c)
				if err != nil {
					return err
				}
				track = t
				break
			}
		}
		if track != nil {
			break
		}
	}
	if track == nil {
		return errNoStream
	}

	units := make(chan []byte, 90)
	lost := false
	sender := core.NewSender(track.Media, track.Codec)
	sender.Handler = h264.RTPDepay(track.Codec, func(p *rtp.Packet) {
		key := h264.IsKeyframe(p.Payload)
		if lost && !key {
			return // skip to the next whole picture after falling behind
		}
		select {
		case units <- append([]byte(nil), p.Payload...): // the reader reuses its buffer
			lost = false
		default:
			lost = true
		}
	})
	sender.HandleRTP(track)

	ended := make(chan error, 1)
	reading = make(chan struct{})
	go func() {
		defer close(reading)
		ended <- conn.Start()
	}()
	return decodeLoop(ctx, units, ended, ring, show)
}

func decodeLoop(ctx context.Context, units <-chan []byte, ended <-chan error, ring *reel, show func(*picture)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var dec *decoder
	defer func() {
		if dec != nil {
			dec.close()
		}
	}()
	var sps []byte
	quiet := time.NewTimer(8 * time.Second)
	defer quiet.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-ended:
			if err == nil {
				err = errNoVideo
			}
			return err
		case <-quiet.C:
			return errNoVideo
		case avcc := <-units:
			if h264.IsKeyframe(avcc) {
				if s := findSPS(avcc); s != nil && string(s) != string(sps) {
					info := h264.DecodeSPS(s)
					if info == nil {
						continue
					}
					if dec != nil {
						dec.close()
						dec = nil
					}
					d, err := newDecoder(ring, int(info.Width()), int(info.Height()), info.PixFmt() == "yuvj420p")
					if err != nil {
						return err
					}
					dec, sps = d, append([]byte(nil), s...)
				}
			}
			if dec == nil {
				continue // wait for the first complete picture
			}
			if err := dec.decode(avcc, func(p *picture) {
				quiet.Reset(8 * time.Second)
				show(p)
			}); err != nil {
				return err
			}
		}
	}
}

// eachNAL walks length-prefixed H.264 units.
func eachNAL(avcc []byte, f func([]byte)) {
	for len(avcc) > 4 {
		n := int(binary.BigEndian.Uint32(avcc))
		if n <= 0 || n > len(avcc)-4 {
			return
		}
		f(avcc[4 : 4+n])
		avcc = avcc[4+n:]
	}
}

func findSPS(avcc []byte) (sps []byte) {
	eachNAL(avcc, func(n []byte) {
		if sps == nil && n[0]&0x1F == h264.NALUTypeSPS {
			sps = n
		}
	})
	return
}

func toAnnexB(avcc []byte) []byte {
	out := make([]byte, 0, len(avcc)+16)
	eachNAL(avcc, func(n []byte) {
		out = append(append(out, 0, 0, 0, 1), n...)
	})
	return out
}

func portOpen(ctx context.Context, addr string) bool {
	c, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	c.Close()
	return true
}
