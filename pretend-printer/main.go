// A pretend X2D: RTSPS on 322 with digest login and a printer-style certificate,
// built from the published description of a real X2D, and a status feed on 8883.
// With -photos it is a P1S instead: JPEG photos on 6000, and a status feed that
// sends only what changes unless it is asked for everything.
// The file named by -ctl (JSON) changes the report while it runs; "freeze" stops the picture.
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"flag"
	"fmt"
	"log"
	"math/big"
	"os"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/auth"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/liberrors"
)

type srv struct {
	s      *gortsplib.Server
	stream *gortsplib.ServerStream
	code   string
}

func (h *srv) check(c *gortsplib.ServerConn, req *base.Request) *base.Response {
	if !c.VerifyCredentials(req, "bblp", h.code) {
		log.Printf("%s refused: login", req.Method)
		return &base.Response{StatusCode: base.StatusUnauthorized}
	}
	return nil
}
func (h *srv) OnDescribe(c *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
	if r := h.check(c.Conn, c.Request); r != nil {
		return r, nil, liberrors.ErrServerAuth{}
	}
	if c.Path != "/streaming/live/1" {
		return &base.Response{StatusCode: base.StatusNotFound}, nil, nil
	}
	return &base.Response{StatusCode: base.StatusOK}, h.stream, nil
}
func (h *srv) OnSetup(c *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	return &base.Response{StatusCode: base.StatusOK}, h.stream, nil
}
func (h *srv) OnPlay(c *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	log.Print("viewer watching")
	return &base.Response{StatusCode: base.StatusOK}, nil
}
func (h *srv) OnSessionClose(*gortsplib.ServerHandlerOnSessionCloseCtx) { log.Print("viewer gone") }

// cert makes a certificate with the same key every time, as a printer has. An
// impostor knows the serial number, but not the key.
func cert(serial string, impostor bool) tls.Certificate {
	ck, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "BBL Device CA N6-V2", Organization: []string{"BBL Technologies Co., Ltd"}}, NotAfter: time.Now().AddDate(9, 0, 0), IsCA: true, BasicConstraintsValid: true}
	seed := sha256.Sum256(fmt.Append(nil, serial, impostor))
	k := ed25519.NewKeyFromSeed(seed[:])
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: serial}, NotAfter: time.Now().AddDate(9, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, k.Public(), ck)
	if err != nil {
		log.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
}

func main() {
	addr := flag.String("ip", "127.0.0.1", "")
	code := flag.String("code", "a1b2c3d4", "")
	file := flag.String("h264", "", "")
	serial := flag.String("serial", "FAKEX2D00000001", "")
	off := flag.Bool("off", false, "camera switch off")
	flag.StringVar(&photoFiles, "photos", "", "JPEG files, as a pattern")
	flag.StringVar(&ctlFile, "ctl", "", "")
	impostor := flag.Bool("impostor", false, "say it's the printer with this serial number, with another key")
	flag.Parse()
	c := &tls.Config{Certificates: []tls.Certificate{cert(*serial, *impostor)}}
	l, err := tls.Listen("tcp", *addr+":8883", c)
	if err != nil {
		log.Fatal(err)
	}
	go status(l, *code)
	if *off {
		log.Print("camera switch off")
		select {}
	}
	if photoFiles != "" {
		photos(*addr, *code, c)
	}
	h := &srv{code: *code}
	h.s = &gortsplib.Server{Handler: h, RTSPAddress: *addr + ":322", TLSConfig: c, AuthMethods: []auth.VerifyMethod{auth.VerifyMethodDigestMD5}}
	if err := h.s.Start(); err != nil {
		log.Fatal(err)
	}
	f := &format.H264{PayloadTyp: 96, PacketizationMode: 1} // no parameter sets, like the printer
	h.stream = &gortsplib.ServerStream{Server: h.s, Desc: &description.Session{Medias: []*description.Media{{Type: description.MediaTypeVideo, Formats: []format.Format{f}}}}}
	if err := h.stream.Initialize(); err != nil {
		log.Fatal(err)
	}
	enc, _ := f.CreateEncoder()
	raw, err := os.ReadFile(*file)
	if err != nil {
		log.Fatal(err)
	}
	var aus [][][]byte
	var cur [][]byte
	for _, n := range bytes.Split(raw, []byte{0, 0, 1}) {
		n = bytes.TrimRight(n, "\x00")
		if len(n) == 0 {
			continue
		}
		if n[0]&31 == 9 {
			if cur != nil {
				aus = append(aus, cur)
			}
			cur = nil
			continue
		}
		cur = append(cur, n)
	}
	aus = append(aus, cur)
	log.Printf("ready, %d pictures", len(aus))
	t := time.NewTicker(time.Second / 30)
	for i := 0; ; i++ {
		<-t.C
		if ctl("freeze") != nil {
			continue
		}
		pk, err := enc.Encode(aus[i%len(aus)])
		if err != nil {
			log.Fatal(err)
		}
		for _, p := range pk {
			p.Timestamp = uint32(i * 3000)
			h.stream.WritePacketRTP(h.stream.Desc.Medias[0], p)
		}
	}
}
