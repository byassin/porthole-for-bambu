//go:build windows

package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// H.264 decoding with the decoder that ships inside Windows 10 and 11
// (Media Foundation), so there is nothing extra to install.

var (
	mfplat                       = windows.NewLazySystemDLL("mfplat.dll")
	ole32                        = windows.NewLazySystemDLL("ole32.dll")
	procMFStartup                = mfplat.NewProc("MFStartup")
	procMFCreateMediaType        = mfplat.NewProc("MFCreateMediaType")
	procMFCreateSample           = mfplat.NewProc("MFCreateSample")
	procMFCreateAlignedMemBuffer = mfplat.NewProc("MFCreateAlignedMemoryBuffer")
	procCoCreateInstance         = ole32.NewProc("CoCreateInstance")
)

func guid(s string) *windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return &g
}

var (
	clsidH264Decoder = guid("62CE7E72-4C71-4D20-B15D-452831A87D9D")
	iidTransform     = guid("BF94C121-5B05-4E6F-8000-BA598961414D")
	mtMajorType      = guid("48EBA18E-F8C9-4687-BF11-0A74C9F96A8F")
	mtSubtype        = guid("F7E34C9A-42E8-4714-B74B-CB29D72C35E5")
	mtFrameSize      = guid("1652C33D-D6B2-4012-B834-72030849A37D")
	mtDefaultStride  = guid("644B4E48-1E02-4516-B0EB-C01CA9D49AC6")
	attrLowLatency   = guid("9C27891A-ED7A-40E1-88E8-B22727A024EE")
	mediaTypeVideo   = guid("73646976-0000-0010-8000-00AA00389B71")
	videoFormatH264  = guid("34363248-0000-0010-8000-00AA00389B71")
	videoFormatNV12  = guid("3231564E-0000-0010-8000-00AA00389B71")
)

const (
	hrNeedMoreInput = 0xC00D6D72
	hrStreamChange  = 0xC00D6D61
	hrNotAccepting  = 0xC00D36B5
)

// comObj is a pointer to a COM object; calls go through its method table.
type comObj struct{ vtbl *[64]uintptr }

// call hands pointers to Windows as plain numbers. The line below keeps what they
// point at in one place meanwhile; without it Go may move it mid-call.
//
//go:uintptrescapes
func (o *comObj) call(method int, args ...uintptr) uintptr {
	all := append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[method], all...)
	runtime.KeepAlive(o)
	return r
}

func (o *comObj) release() {
	if o != nil {
		o.call(2)
	}
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func hrErr(what string, hr uintptr) error {
	return fmt.Errorf("%s: 0x%08X", what, uint32(hr))
}

type outputStreamInfo struct{ flags, size, align uint32 }

type outputDataBuffer struct {
	streamID uint32
	sample   *comObj
	status   uint32
	events   *comObj
}

type decoder struct {
	ring   *reel
	mft    *comObj
	stride int
	planeH int
	width  int
	height int
	full   bool
	info   outputStreamInfo
	clock  int64
}

// newDecoder must be called, used and closed on one locked OS thread.
func newDecoder(ring *reel, width, height int, full bool) (*decoder, error) {
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(1) {
		return nil, err
	}
	if procMFStartup.Find() != nil {
		return nil, errNoDecoder
	}
	if hr, _, _ := procMFStartup.Call(0x00020070, 0); failed(hr) {
		return nil, hrErr("MFStartup", hr)
	}
	d := &decoder{ring: ring, width: width, height: height, full: full}
	hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsidH264Decoder)), 0, 1,
		uintptr(unsafe.Pointer(iidTransform)), uintptr(unsafe.Pointer(&d.mft)))
	if failed(hr) || d.mft == nil {
		return nil, fmt.Errorf("%w (0x%08X)", errNoDecoder, uint32(hr))
	}

	// Low latency: hand each picture back as soon as it is decoded.
	var attrs *comObj
	if hr := d.mft.call(8, uintptr(unsafe.Pointer(&attrs))); !failed(hr) && attrs != nil {
		attrs.call(21, uintptr(unsafe.Pointer(attrLowLatency)), 1)
		attrs.release()
	}

	var in *comObj
	if hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&in))); failed(hr) {
		d.close()
		return nil, hrErr("MFCreateMediaType", hr)
	}
	defer in.release()
	in.call(24, uintptr(unsafe.Pointer(mtMajorType)), uintptr(unsafe.Pointer(mediaTypeVideo)))
	in.call(24, uintptr(unsafe.Pointer(mtSubtype)), uintptr(unsafe.Pointer(videoFormatH264)))
	in.call(22, uintptr(unsafe.Pointer(mtFrameSize)), uintptr(uint64(width)<<32|uint64(height)))
	if hr := d.mft.call(15, 0, uintptr(unsafe.Pointer(in)), 0); failed(hr) {
		d.close()
		return nil, hrErr("SetInputType", hr)
	}
	if err := d.setOutput(); err != nil {
		d.close()
		return nil, err
	}
	d.mft.call(23, 0x10000000, 0) // begin streaming
	d.mft.call(23, 0x10000003, 0) // start of stream
	return d, nil
}

func (d *decoder) setOutput() error {
	for i := uintptr(0); ; i++ {
		var t *comObj
		if hr := d.mft.call(14, 0, i, uintptr(unsafe.Pointer(&t))); failed(hr) || t == nil {
			return hrErr("no NV12 output", hr)
		}
		var sub windows.GUID
		t.call(10, uintptr(unsafe.Pointer(mtSubtype)), uintptr(unsafe.Pointer(&sub)))
		if sub != *videoFormatNV12 {
			t.release()
			continue
		}
		hr := d.mft.call(16, 0, uintptr(unsafe.Pointer(t)), 0)
		if failed(hr) {
			t.release()
			return hrErr("SetOutputType", hr)
		}
		var size uint64
		t.call(8, uintptr(unsafe.Pointer(mtFrameSize)), uintptr(unsafe.Pointer(&size)))
		d.stride, d.planeH = int(size>>32), int(uint32(size))
		var stride uint32
		if !failed(t.call(7, uintptr(unsafe.Pointer(mtDefaultStride)), uintptr(unsafe.Pointer(&stride)))) && int32(stride) > 0 {
			d.stride = int(stride)
		}
		t.release()
		if hr := d.mft.call(7, 0, uintptr(unsafe.Pointer(&d.info))); failed(hr) {
			return hrErr("GetOutputStreamInfo", hr)
		}
		return nil
	}
}

func newSample(size, align uint32) (sample, buf *comObj, err error) {
	if hr, _, _ := procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample))); failed(hr) {
		return nil, nil, hrErr("MFCreateSample", hr)
	}
	if align < 16 {
		align = 16
	}
	hr, _, _ := procMFCreateAlignedMemBuffer.Call(uintptr(size), uintptr(align-1), uintptr(unsafe.Pointer(&buf)))
	if failed(hr) {
		sample.release()
		return nil, nil, hrErr("MFCreateAlignedMemoryBuffer", hr)
	}
	sample.call(42, uintptr(unsafe.Pointer(buf)))
	return sample, buf, nil
}

// decode takes one Annex B access unit and calls out for every finished picture.
func (d *decoder) decode(avcc []byte, out func(*picture)) error {
	au := toAnnexB(avcc)
	if len(au) == 0 {
		return nil
	}
	sample, buf, err := newSample(uint32(len(au)), 16)
	if err != nil {
		return err
	}
	defer sample.release()
	defer buf.release()
	var p *byte
	if hr := buf.call(3, uintptr(unsafe.Pointer(&p)), 0, 0); failed(hr) || p == nil {
		return hrErr("Lock", hr)
	}
	copy(unsafe.Slice(p, len(au)), au)
	buf.call(4)
	buf.call(6, uintptr(len(au)))
	sample.call(36, uintptr(d.clock))
	sample.call(38, 333333)
	d.clock += 333333

	for try := 0; ; try++ {
		hr := d.mft.call(24, 0, uintptr(unsafe.Pointer(sample)), 0)
		if uint32(hr) == hrNotAccepting && try < 4 {
			if err := d.drain(out); err != nil {
				return err
			}
			continue
		}
		if failed(hr) {
			return hrErr("ProcessInput", hr)
		}
		break
	}
	return d.drain(out)
}

func (d *decoder) drain(out func(*picture)) error {
	for {
		var ob outputDataBuffer
		var sample, buf *comObj
		if d.info.flags&0x100 == 0 { // the decoder wants us to bring the buffer
			size := d.info.size
			if min := uint32(d.stride * d.planeH * 3 / 2); size < min {
				size = min
			}
			var err error
			if sample, buf, err = newSample(size, d.info.align); err != nil {
				return err
			}
			ob.sample = sample
		}
		var status uint32
		hr := d.mft.call(25, 0, 1, uintptr(unsafe.Pointer(&ob)), uintptr(unsafe.Pointer(&status)))
		ob.events.release()
		var err error
		done := false
		switch {
		case uint32(hr) == hrNeedMoreInput:
			done = true
		case uint32(hr) == hrStreamChange:
			err = d.setOutput()
		case failed(hr):
			err = hrErr("ProcessOutput", hr)
		case ob.sample != nil:
			err = d.emit(ob.sample, out)
		}
		buf.release()
		ob.sample.release()
		if done || err != nil {
			return err
		}
	}
}

func (d *decoder) emit(sample *comObj, out func(*picture)) error {
	if d.ring.unseen.Load() {
		out(nil) // keep decoding, so the picture is there at once, but skip the colour work
		return nil
	}
	var b *comObj
	if hr := sample.call(41, uintptr(unsafe.Pointer(&b))); failed(hr) || b == nil {
		return hrErr("ConvertToContiguousBuffer", hr)
	}
	defer b.release()
	var p *byte
	var max, cur uint32
	if hr := b.call(3, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&max)), uintptr(unsafe.Pointer(&cur))); failed(hr) || p == nil {
		return hrErr("Lock", hr)
	}
	defer b.call(4)
	need := d.stride * d.planeH * 3 / 2
	if int(cur) < need {
		return nil
	}
	w, h := d.width, d.height
	if w <= 0 || w > d.stride {
		w = d.stride
	}
	if h <= 0 || h > d.planeH {
		h = d.planeH
	}
	data := unsafe.Slice(p, need)
	pic := d.ring.take(w, h)
	nv12ToRGBA(pic.img, data[:d.stride*d.planeH], data[d.stride*d.planeH:], d.stride, d.stride, d.full)
	out(pic)
	return nil
}

func (d *decoder) close() {
	if d.mft != nil {
		d.mft.release()
		d.mft = nil
	}
}
