package main

import (
	"context"
	"crypto/tls"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

type printer struct {
	ip     string
	serial string // the name on the printer's own certificate
	camera bool   // the camera port is open
}

// findPrinters knocks on the two Bambu ports of every address on this PC's own
// network. It only opens outgoing connections, so Windows asks no firewall question.
func findPrinters(ctx context.Context) []printer {
	return scan(ctx, localHosts())
}

func scan(ctx context.Context, hosts []string) []printer {
	var mu sync.Mutex
	var found []printer
	var wg sync.WaitGroup
	slots := make(chan struct{}, 256)
	for _, h := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if p, ok := probe(ctx, h); ok {
				mu.Lock()
				found = append(found, p)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	sort.Slice(found, func(i, j int) bool { return found[i].ip < found[j].ip })
	return found
}

func probe(ctx context.Context, host string) (printer, bool) {
	var wg sync.WaitGroup
	var cam, status bool
	var a, b string
	wg.Add(2)
	go func() { defer wg.Done(); cam, a = bambuPort(ctx, host, cameraPort) }()
	go func() { defer wg.Done(); status, b = bambuPort(ctx, host, "8883") }()
	wg.Wait()
	if !cam && !status {
		return printer{}, false
	}
	if a == "" {
		a = b
	}
	return printer{ip: host, serial: a, camera: cam}, true
}

// bambuPort reports whether a Bambu Lab device answers there, and its serial number.
func bambuPort(ctx context.Context, host, port string) (bool, string) {
	c, err := (&net.Dialer{Timeout: 1500 * time.Millisecond}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return false, ""
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	// The certificate is signed by Bambu Lab's own authority, which no PC knows,
	// so it is read here and not verified.
	t := tls.Client(c, &tls.Config{InsecureSkipVerify: true})
	if t.HandshakeContext(ctx) != nil {
		return false, ""
	}
	certs := t.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return false, ""
	}
	issuer := certs[0].Issuer
	if !strings.HasPrefix(issuer.CommonName, "BBL") && !strings.Contains(strings.Join(issuer.Organization, " "), "BBL") {
		return false, ""
	}
	return true, certs[0].Subject.CommonName
}

func localHosts() []string {
	seen := map[netip.Addr]bool{}
	var out []string
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if ip = ip.Unmap(); !ok || !ip.Is4() || !ip.IsPrivate() {
				continue
			}
			bits, _ := n.Mask.Size()
			pre, _ := ip.Prefix(max(bits, 24)) // at most the 254 neighbours
			for x := pre.Addr(); pre.Contains(x); x = x.Next() {
				if x != ip && !seen[x] {
					seen[x] = true
					out = append(out, x.String())
				}
			}
		}
	}
	return out
}
