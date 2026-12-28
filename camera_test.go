package main

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"runtime"
	"testing"
	"time"
)

// Needs a printer, real or pretend: PORTHOLE_HOST and PORTHOLE_CODE.
func TestWatch(t *testing.T) {
	host := os.Getenv("PORTHOLE_HOST")
	if host == "" {
		t.Skip("no printer")
	}
	p, err := meet(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	to := target{host: host, serial: p.serial, keys: p.keys, code: "wrong123"}
	if err := watch(context.Background(), to, new(reel), func(*picture) {}); err != errCode {
		t.Fatalf("wrong code gave %v", err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 8*time.Second)
	defer stop()
	start, n := time.Now(), 0
	shot, enough := 60, 100
	if os.Getenv("PORTHOLE_PHOTOS") != "" { // one or two a second
		shot, enough = 3, 8
	}
	to.code = os.Getenv("PORTHOLE_CODE")
	err = watch(ctx, to, new(reel), func(p *picture) {
		if n++; n == 1 {
			t.Logf("first picture after %v, %v", time.Since(start), p.img.Rect)
		}
		if n == shot {
			f, _ := os.Create(os.Getenv("PORTHOLE_PNG"))
			png.Encode(f, p.img)
			f.Close()
			start = time.Now()
		}
	})
	t.Logf("%d pictures, %.1f per second, ended with %v", n, float64(n-shot)/time.Since(start).Seconds(), err)
	if n < enough {
		t.Fatal("too few pictures")
	}
	for _, p := range scan(context.Background(), []string{host, "127.0.0.9"}) {
		t.Logf("found %+v", p)
	}
}

// Decodes the same pictures over and over with a churning heap and stack, to shake
// out anything that only goes wrong now and then. PORTHOLE_PNG names an H.264 file.
func TestDecodeForLong(t *testing.T) {
	raw, err := os.ReadFile(os.Getenv("PORTHOLE_PNG"))
	if err != nil || os.Getenv("PORTHOLE_CODE") != "long" {
		t.Skip()
	}
	runtime.LockOSThread()
	units := bytes.Split(raw, []byte{0, 0, 0, 1, 9})[1:]
	end := time.Now().Add(40 * time.Second)
	var n, opened int
	var spent time.Duration
	for time.Now().Before(end) {
		d, err := newDecoder(new(reel), 1920, 1440, false)
		if err != nil {
			t.Fatal(err)
		}
		opened++
		for i, u := range units {
			start := time.Now()
			if err := d.decode(append([]byte{0, 0, 0, 1, 9}, u...), func(p *picture) { n++ }); err != nil {
				t.Fatal(err)
			}
			spent += time.Since(start)
			if i%7 == 0 {
				runtime.GC()
			}
		}
		d.close()
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	t.Logf("%d pictures from %d decoders, %v each, heap %d MB", n, opened, spent/time.Duration(n), m.HeapAlloc>>20)
}

func BenchmarkColours(b *testing.B) {
	y, uv := make([]byte, 1920*1440), make([]byte, 1920*720)
	for i := 0; i < b.N; i++ {
		nv12ToRGBA(new(reel).take(1920, 1440).img, y, uv, 1920, 1920, false)
	}
}

// Saves the pretend printer as this computer's printer, for the build's own checks.
// Saves the pretend printer as this computer's printer, for the build's own checks.
func TestSeed(t *testing.T) {
	host := os.Getenv("PORTHOLE_HOST")
	if host == "" || os.Getenv("CI") == "" {
		t.Skip()
	}
	s := loadSettings()
	s.remember(target{host: host, code: os.Getenv("PORTHOLE_CODE")})
	s.Widgets[0].Printer = host
	s.save()
	r := loadSettings()
	if k, ok := r.byID(host); !ok || k.code != os.Getenv("PORTHOLE_CODE") {
		t.Fatal("the code didn't survive being locked")
	}
}
