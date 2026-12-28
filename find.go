package main

import (
	"context"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"
)

type printer struct {
	ip     string
	serial string // the name on the printer's own certificate, which proves nothing
	keys   string // its public keys, see trust.go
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
	var got [2]printer
	for i, port := range []string{cameraPort, "8883"} {
		wg.Go(func() { got[i], _ = ask(ctx, host, port, 1500*time.Millisecond) })
	}
	wg.Wait()
	p := printer{ip: host}
	for _, g := range got {
		if g.serial == "" {
			continue
		}
		if p.serial == "" {
			p.serial = g.serial
		}
		if !knows(p.keys, g.keys) {
			p.keys = trimmed(p.keys + " " + g.keys)
		}
	}
	return p, p.serial != ""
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
