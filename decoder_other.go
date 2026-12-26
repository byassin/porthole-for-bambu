//go:build !windows && !darwin

package main

import (
	"io"
	"os/exec"
	"strconv"
)

// Development build only: pictures come from an ffmpeg process.
type decoder struct {
	ring *reel
	in   io.WriteCloser
	cmd  *exec.Cmd
	ch   chan *picture
}

func newDecoder(ring *reel, width, height int, full bool) (*decoder, error) {
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-probesize", "32", "-flags", "low_delay", "-f", "h264", "-i", "-",
		"-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "nv12", "-s", strconv.Itoa(width)+"x"+strconv.Itoa(height), "-")
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	d := &decoder{ring: ring, in: in, cmd: cmd, ch: make(chan *picture, 8)}
	go func() {
		defer close(d.ch)
		buf := make([]byte, width*height*3/2)
		for {
			if _, err := io.ReadFull(out, buf); err != nil {
				return
			}
			pic := d.ring.take(width, height)
			nv12ToRGBA(pic.img, buf[:width*height], buf[width*height:], width, width, full)
			select {
			case d.ch <- pic:
			default: // never let a slow screen block ffmpeg
			}
		}
	}()
	return d, nil
}

func (d *decoder) decode(avcc []byte, out func(*picture)) error {
	if _, err := d.in.Write(toAnnexB(avcc)); err != nil {
		return err
	}
	for {
		select {
		case p, ok := <-d.ch:
			if !ok {
				return io.EOF
			}
			if d.ring.unseen.Load() {
				p = nil
			}
			out(p)
		default:
			return nil
		}
	}
}

func (d *decoder) close() {
	d.in.Close()
	d.cmd.Process.Kill()
	go d.cmd.Wait()
}
