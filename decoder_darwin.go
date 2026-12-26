package main

/*
#include "mac_darwin.h"
*/
import "C"

import (
	"fmt"
	"unsafe"

	"github.com/AlexxIT/go2rtc/pkg/h264"
)

// H.264 decoding with the Mac's own hardware (VideoToolbox).
type decoder struct {
	ring     *reel
	full     bool
	sps, pps []byte
	state    unsafe.Pointer
}

func newDecoder(ring *reel, _, _ int, full bool) (*decoder, error) {
	return &decoder{ring: ring, full: full}, nil
}

func (d *decoder) close() {
	if d.state != nil {
		C.macDecoderFree(d.state)
		d.state = nil
	}
}

func bytesOf(b []byte) (*C.uint8_t, C.size_t) {
	return (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(b))), C.size_t(len(b))
}

// decode takes one picture's units, each with its length in front.
func (d *decoder) decode(avcc []byte, out func(*picture)) error {
	slices := make([]byte, 0, len(avcc))
	eachNAL(avcc, func(n []byte) {
		switch n[0] & 0x1F {
		case h264.NALUTypeSPS:
			if string(n) != string(d.sps) {
				d.sps = append([]byte(nil), n...)
				d.close()
			}
		case h264.NALUTypePPS:
			if string(n) != string(d.pps) {
				d.pps = append([]byte(nil), n...)
				d.close()
			}
		case h264.NALUTypePFrame, h264.NALUTypeIFrame:
			slices = append(append(slices, byte(len(n)>>24), byte(len(n)>>16), byte(len(n)>>8), byte(len(n))), n...)
		}
	})
	if len(slices) == 0 || d.sps == nil || d.pps == nil {
		return nil
	}
	if d.state == nil {
		s, sn := bytesOf(d.sps)
		p, pn := bytesOf(d.pps)
		var status C.int
		full := C.int(0)
		if d.full {
			full = 1
		}
		if d.state = C.macDecoderNew(s, sn, p, pn, full, &status); d.state == nil {
			return fmt.Errorf("%w (%d)", errNoDecoder, int(status))
		}
	}
	var img C.macPicture
	b, n := bytesOf(slices)
	if s := C.macDecode(d.state, b, n, &img); s != 0 {
		return fmt.Errorf("decoding: %d", int(s))
	}
	if img.image == nil {
		return nil
	}
	defer C.macPictureFree(&img)
	if d.ring.unseen.Load() {
		out(nil)
		return nil
	}
	w, h := int(img.width), int(img.height)
	pic := d.ring.take(w, h)
	nv12ToRGBA(pic.img, unsafe.Slice((*byte)(img.y), int(img.yStride)*h), unsafe.Slice((*byte)(img.uv), int(img.uvStride)*((h+1)/2)),
		int(img.yStride), int(img.uvStride), d.full)
	out(pic)
	return nil
}
