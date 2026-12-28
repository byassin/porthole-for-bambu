package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

func printerCert(t *testing.T, serial string) tls.Certificate {
	ck, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "BBL CA"}}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: serial}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &k.PublicKey, ck)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

// serve answers with a certificate and gives whatever it is told to heard.
func serve(t *testing.T, cert tls.Certificate) (port string, heard chan []byte) {
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	heard = make(chan []byte, 9)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(2 * time.Second))
				b := make([]byte, 999)
				n, _ := c.Read(b)
				heard <- b[:n]
			}()
		}
	}()
	_, port, _ = net.SplitHostPort(l.Addr().String())
	return port, heard
}

// The access code goes to the printer that was added, and not to something else
// with its serial number.
func TestCodeStaysHome(t *testing.T) {
	ctx := context.Background()
	real, impostor := printerCert(t, "SERIAL1"), printerCert(t, "SERIAL1")
	port, heard := serve(t, real)
	p, err := ask(ctx, "127.0.0.1", port, time.Second)
	if err != nil || p.serial != "SERIAL1" || p.keys == "" {
		t.Fatal(p, err)
	}
	if b := <-heard; len(b) > 0 {
		t.Fatalf("said %q while only asking who it is", b)
	}
	to := target{host: "127.0.0.1", serial: p.serial, code: "secret12", keys: "another " + p.keys}
	c, err := dialKnown(ctx, to, port)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte(to.code))
	c.Close()
	if string(<-heard) != to.code {
		t.Fatal("the printer itself didn't get the code")
	}

	port, heard = serve(t, impostor)
	if _, err := dialKnown(ctx, to, port); !errors.Is(err, errStranger) {
		t.Fatal(err)
	}
	if b := <-heard; len(b) > 0 {
		t.Fatalf("an impostor heard %q", b)
	}
	to.keys = ""
	if _, err := dialKnown(ctx, to, port); !errors.Is(err, errStranger) {
		t.Fatal("a line with no known keys: ", err)
	}
}

func TestSerials(t *testing.T) {
	for s, want := range map[string]string{"01P00A123456789": "01P00A123456789", "a/#": "", "a\nb": "", strings.Repeat("A", 99): ""} {
		if got := tidySerial(s); got != want {
			t.Errorf("%q gave %q", s, got)
		}
	}
}

func TestTame(t *testing.T) {
	read := func(s string) (string, error) {
		a, b := net.Pipe()
		go func() { io.WriteString(b, s); b.Close() }()
		var out bytes.Buffer
		_, err := io.Copy(&out, bufio.NewReaderSize(newTame(a), 16))
		return out.String(), err
	}
	ok := "RTSP/1.0 200 OK\r\nCSeq: 1\r\nContent-Length: 5\r\n\r\nhello$\x00\x00\x03abc$\x01\x00\x00RTSP/1.0 200 OK\r\n\r\n"
	if got, err := read(ok); got != ok || err != nil {
		t.Errorf("%q %v", got, err)
	}
	if got, err := read("\r\n\x00.." + ok); got != ok || err != nil {
		t.Errorf("after noise: %q %v", got, err)
	}
	for _, bad := range []string{
		"RTSP/1.0 200 OK\r\nContent-Length: -1\r\n\r\n",
		"RTSP/1.0 200 OK\r\ncontent-length: 99999999999\r\n\r\n",
		"RTSP/1.0 200 OK\r\nContent-Length:\r\n -7\r\n\r\n",
		"RTSP/1.0 200 OK\r\nContent-Length: x\r\n\r\n",
		"OPTIONS * RTSP/1.0\r\nContent-Length: -1\r\n\r\n",
		"RTSP/1.0 302 Found\r\nLocation: rtsp://10.0.0.9/\r\n\r\n",
		"RTSP/1.0 200 OK\r\nX: " + strings.Repeat("x", 2*maxHead) + "\r\n\r\n",
		"RTSP/1.0 200 OK\r\n" + strings.Repeat("X: x\r\n", maxHead) + "\r\n",
	} {
		if got, err := read(bad); got != "" || err == nil {
			t.Errorf("%.60q passed as %.60q", bad, got)
		}
	}
}

// Reports that no printer sends, but something else might.
func TestHostileReports(t *testing.T) {
	many := strings.Repeat(`{"id":"-3","attr":1,"code":65537,"tray":[{"id":"-9"}]},`, 5000)
	many = many[:len(many)-1]
	for _, s := range []string{
		`{"print":{"gcode_state":"RUNNING","ams":{"ams_exist_bits":"1","tray_exist_bits":"f","ams":[{"id":"-1","tray":[{"id":"0"}]},{"id":"0","tray":[{"id":"-5"},{"id":"-99999999999999"}]}]}}}`,
		`{"print":{"gcode_state":"RUNNING","subtask_name":"` + strings.Repeat("x", 9999) + `","hms":[` + many + `],"ams":{"ams":[` + many + `]}}}`,
		`{"print":{"mc_remaining_time":1e14,"layer_num":-1e14,"device":{"extruder":{"state":-1,"info":[{"id":-1,"temp":-1},{"id":9}]}}}}`,
	} {
		var f feed
		f.add([]byte(s))
		f.add([]byte(s))
		j := f.job(time.Now())
		if len(j.name) > 200 || len(j.problems) > maxItems || len(j.ams) > maxItems || j.minutes < 0 {
			t.Errorf("%.80s: too much got through", s)
		}
		j.line(time.Now())
	}
}

func TestHugePhoto(t *testing.T) {
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 8, 8)), nil)
	p := b.Bytes()
	i := bytes.Index(p, []byte{0xFF, 0xC0})
	binary.BigEndian.PutUint16(p[i+5:], 65000)
	binary.BigEndian.PutUint16(p[i+7:], 65000)
	c, err := jpeg.DecodeConfig(bytes.NewReader(p))
	if err != nil || c.Width != 65000 {
		t.Fatal(c, err)
	}
	if sane(c.Width, c.Height) || !sane(1920, 1440) || !sane(3840, 2160) {
		t.Fatal("wrong sizes let through")
	}
}
