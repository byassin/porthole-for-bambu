package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Bambu Lab signs its printers' certificates itself, so a computer can't check
// them the way it checks a website's. Porthole does what SSH does instead: it
// notes the printer's public keys when the printer is added, and from then on
// sends the access code only to something that proves it holds one of them. A
// serial number is no proof, since anyone on the network can read it.

var (
	errStranger = errors.New("not the certificate this printer had before, so the access code was not sent")
	errOther    = errors.New("another device has the printer's address")
)

func keyOf(c *x509.Certificate) string {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return base64.RawStdEncoding.EncodeToString(sum[:])
}

// knows compares two lists of keys, written with spaces between them.
func knows(known, shown string) bool {
	return slices.ContainsFunc(strings.Fields(shown), func(k string) bool { return slices.Contains(strings.Fields(known), k) })
}

// dial opens a TLS line to a printer. With no known keys anyone may answer, so
// nothing secret can go over such a line; see dialKnown.
func dial(ctx context.Context, host, port, keys string, knock time.Duration) (*tls.Conn, error) {
	raw, err := (&net.Dialer{Timeout: knock}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	c := tls.Client(raw, &tls.Config{
		InsecureSkipVerify: true, // no public authority vouches for it: its key is checked below
		VerifyConnection: func(s tls.ConnectionState) error {
			if keys != "" && (len(s.PeerCertificates) == 0 || !knows(keys, keyOf(s.PeerCertificates[0]))) {
				return errStranger
			}
			return nil
		},
	})
	if err := c.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return c, nil
}

// dialKnown is the only way to a line that the access code may go over.
func dialKnown(ctx context.Context, t target, port string) (*tls.Conn, error) {
	if t.keys == "" {
		return nil, errStranger
	}
	return dial(ctx, t.host, port, t.keys, 4*time.Second)
}

// nobody says whether a line failed because nothing answers at that address and port.
func nobody(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// meet asks whatever is at an address who it is. It sends no code.
func meet(ctx context.Context, host string) (printer, error) {
	ports := []string{"8883", cameraPort, stillsPort}
	got := make([]printer, len(ports))
	var wg sync.WaitGroup
	for i, port := range ports {
		wg.Go(func() { got[i], _ = ask(ctx, host, port, 4*time.Second) })
	}
	wg.Wait()
	p := printer{ip: host}
	var keys []string
	for _, g := range got {
		if p.serial == "" {
			p.serial = g.serial
		}
		if g.keys != "" && !slices.Contains(keys, g.keys) {
			keys = append(keys, g.keys)
		}
	}
	if p.keys = strings.Join(keys, " "); p.keys == "" {
		return p, errAway
	}
	return p, nil
}

// ask reads the certificate on one port. The serial number is only a claim.
func ask(ctx context.Context, host, port string, knock time.Duration) (printer, error) {
	c, err := dial(ctx, host, port, "", knock)
	if err != nil {
		return printer{}, err
	}
	defer c.NetConn().Close()
	certs := c.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return printer{}, errors.New("no certificate")
	}
	p := printer{ip: host, keys: keyOf(certs[0])}
	by := certs[0].Issuer
	if strings.HasPrefix(by.CommonName, "BBL") || strings.Contains(strings.Join(by.Organization, " "), "BBL") {
		p.serial = tidySerial(certs[0].Subject.CommonName)
	}
	return p, nil
}

// tidySerial takes only what a serial number is made of: it ends up in the
// status feed's address, in the settings and in the log.
func tidySerial(s string) string {
	if len(s) > 40 || strings.ContainsFunc(s, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '-')
	}) {
		return ""
	}
	return s
}

// introduce makes sure the printer's keys are known before anything is said to
// it. It notes them the first time, for a printer that was just added or was
// saved by a version before 3.4.1.
func (e *engine) introduce(ctx context.Context) (target, error) {
	e.meeting.Lock()
	defer e.meeting.Unlock()
	t := e.target()
	if t.keys != "" {
		return t, nil
	}
	p, err := meet(ctx, t.host)
	if err != nil {
		return t, err
	}
	if t.serial != "" && p.serial != t.serial {
		return t, errOther
	}
	t.serial, t.keys = p.serial, p.keys
	if ctx.Err() != nil {
		return t, ctx.Err()
	}
	e.change(func() { e.t.serial, e.t.keys = t.serial, t.keys })
	e.hub.learnt(e, t)
	poke(e.jobWake)
	return t, nil
}

// doubt looks into an address where the printer's certificate isn't what it
// was. If it claims to be the same printer, only its owner can tell.
func (e *engine) doubt(ctx context.Context, t target) error {
	p, err := meet(ctx, t.host)
	switch {
	case err != nil:
		return errAway
	case p.serial == "" || p.serial != t.serial:
		return errOther
	}
	e.wonder(p)
	return errStranger
}

func (e *engine) wonder(p printer) {
	log.Printf("%s shows the printer's serial number but not a certificate it had before: waiting for a yes", p.ip)
	e.change(func() { e.phase, e.claim = phaseStranger, p })
}

// accept is the owner's yes to what the help card asked: that this is the printer.
func (e *engine) accept(p printer) {
	e.mu.Lock()
	if e.phase != phaseStranger || p.ip == "" {
		e.mu.Unlock()
		return
	}
	e.t.host, e.t.keys = p.ip, p.keys
	e.phase, e.claim = phaseOpening, printer{}
	t := e.t
	e.mu.Unlock()
	log.Printf("%s accepted as the printer", p.ip)
	e.hub.learnt(e, t)
	e.nudge()
}

// settled takes the question back once the printer itself is there again.
func (e *engine) settled() {
	e.change(func() {
		if e.phase == phaseStranger {
			e.phase = phaseOpening
		}
	})
}

// tame reads the camera's side of an RTSP line for go2rtc, which believes any
// length it is told and follows any redirect. It hands on whole, sane messages.
type tame struct {
	net.Conn
	r    *bufio.Reader
	head []byte // checked, and not handed on yet
	left int    // of the body after it
}

const (
	maxHead = 64 << 10
	maxBody = 1 << 20
)

func newTame(c net.Conn) *tame { return &tame{Conn: c, r: bufio.NewReaderSize(c, maxHead)} }

func (t *tame) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if len(t.head) == 0 && t.left == 0 {
		if err := t.next(); err != nil {
			return 0, err
		}
	}
	if len(t.head) > 0 {
		n := copy(b, t.head)
		t.head = t.head[n:]
		return n, nil
	}
	n, err := t.r.Read(b[:min(len(b), t.left)])
	t.left -= n
	return n, err
}

func (t *tame) next() error {
	for {
		b, err := t.r.Peek(4)
		if err != nil {
			return err
		}
		if b[0] == '$' { // a packet: channel, length, data
			t.left = 4 + int(b[2])<<8 + int(b[3])
			return nil
		}
		if !slices.ContainsFunc(b, func(c byte) bool { return (c < 'A' || c > 'Z') && c != '_' }) {
			break
		}
		t.r.Discard(1) // noise between messages
	}
	var head []byte
	for {
		line, err := t.r.ReadSlice('\n')
		if err != nil {
			return err
		}
		if head = append(head, line...); len(head) > maxHead {
			return errors.New("camera sent an endless header")
		}
		if line[0] == ' ' || line[0] == '\t' {
			return errors.New("camera sent a folded header")
		}
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			break
		}
	}
	r := textproto.NewReader(bufio.NewReader(bytes.NewReader(head)))
	first, err := r.ReadLine()
	if err != nil {
		return err
	}
	if f := strings.Fields(first); len(f) > 1 && strings.HasPrefix(f[0], "RTSP") && strings.HasPrefix(f[1], "3") {
		return errors.New("camera wants to send us elsewhere")
	}
	h, err := r.ReadMIMEHeader()
	if err != nil && err != io.EOF {
		return err
	}
	n := 0
	if v := h.Get("Content-Length"); v != "" {
		if n, err = strconv.Atoi(v); err != nil || n < 0 || n > maxBody {
			return errors.New("camera sent an impossible length")
		}
	}
	t.head, t.left = head, n
	return nil
}
