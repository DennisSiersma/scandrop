package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

// Found is a scanner that answered on the network.
type Found struct {
	Address string
	Model   string
	UUID    string
	Walkup  bool
}

func (f Found) String() string {
	return fmt.Sprintf("%s (%s)", f.Model, f.Address)
}

// skipMDNS can be set at build time (-X main.skipMDNS=1) to test the
// fallback search without mDNS.
var skipMDNS = ""

var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// mdnsQuery builds a DNS query for the eSCL (AirScan) services. It is sent
// from a random port, so responders answer us directly (RFC 6762 legacy
// unicast) and we never need port 5353 ourselves.
func mdnsQuery() []byte {
	msg := make([]byte, 12)
	binary.BigEndian.PutUint16(msg[4:], 2) // two questions
	for _, name := range []string{"_uscan._tcp.local", "_uscans._tcp.local"} {
		for _, label := range strings.Split(name, ".") {
			msg = append(msg, byte(len(label)))
			msg = append(msg, label...)
		}
		msg = append(msg, 0)
		msg = binary.BigEndian.AppendUint16(msg, 12)     // PTR
		msg = binary.BigEndian.AppendUint16(msg, 0x8001) // IN, unicast response
	}
	return msg
}

// isMDNSAnswer checks for a DNS response that carries at least one answer.
func isMDNSAnswer(b []byte) bool {
	if len(b) < 12 {
		return false
	}
	flags := binary.BigEndian.Uint16(b[2:4])
	answers := binary.BigEndian.Uint16(b[6:8])
	return flags&0x8000 != 0 && answers > 0
}

// mdnsLookup returns the addresses of devices that answer the AirScan query.
func mdnsLookup(ctx context.Context, wait time.Duration) []string {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil
	}
	defer conn.Close()
	query := mdnsQuery()
	deadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	seen := map[string]bool{}
	buf := make([]byte, 9000)
	nextSend, sent := time.Now(), 0
	for time.Now().Before(deadline) && ctx.Err() == nil {
		if sent < 3 && !time.Now().Before(nextSend) {
			_, _ = conn.WriteToUDP(query, mdnsGroup)
			sent++
			nextSend = time.Now().Add(500 * time.Millisecond)
		}
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			continue
		}
		if isMDNSAnswer(buf[:n]) && src.IP.To4() != nil {
			seen[src.IP.String()] = true
		}
	}
	out := make([]string, 0, len(seen))
	for ip := range seen {
		out = append(out, ip)
	}
	sort.Strings(out)
	return out
}

// localSubnets returns the /24 networks this computer is on, limited to
// private address ranges.
func localSubnets() []string {
	var nets []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipn.IP.To4()
			if ip == nil || !ip.IsPrivate() {
				continue
			}
			nets = append(nets, fmt.Sprintf("%d.%d.%d", ip[0], ip[1], ip[2]))
		}
	}
	return dedupe(nets)
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// openPort80 tries a TCP connection to every host in the given /24 networks
// and returns the ones that accept on port 80.
func openPort80(ctx context.Context, subnets []string) []string {
	var hosts []string
	for _, s := range subnets {
		for i := 1; i < 255; i++ {
			hosts = append(hosts, fmt.Sprintf("%s.%d", s, i))
		}
	}
	var (
		mu   sync.Mutex
		open []string
		wg   sync.WaitGroup
	)
	sem := make(chan struct{}, 128)
	d := net.Dialer{Timeout: 600 * time.Millisecond}
	for _, h := range hosts {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(h string) {
			defer wg.Done()
			defer func() { <-sem }()
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(h, "80"))
			if err != nil {
				return
			}
			c.Close()
			mu.Lock()
			open = append(open, h)
			mu.Unlock()
		}(h)
	}
	wg.Wait()
	sort.Strings(open)
	return open
}

// identify asks every candidate for its eSCL capabilities.
func identify(ctx context.Context, candidates []string) []Found {
	var (
		mu    sync.Mutex
		found []Found
		wg    sync.WaitGroup
	)
	for _, addr := range dedupe(candidates) {
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			caps, err := NewClient(addr).Capabilities(cctx)
			if err != nil {
				return
			}
			mu.Lock()
			found = append(found, Found{Address: addr, Model: caps.Model, UUID: caps.UUID, Walkup: caps.Walkup})
			mu.Unlock()
		}(addr)
	}
	wg.Wait()
	sort.Slice(found, func(i, j int) bool {
		if found[i].Walkup != found[j].Walkup {
			return found[i].Walkup
		}
		return found[i].Address < found[j].Address
	})
	return found
}

// Discover looks for eSCL scanners. mDNS comes first; with scanSubnets set
// and nothing found, it also tries port 80 on this computer's own /24
// networks (only meant for an explicit search during installation).
func Discover(ctx context.Context, scanSubnets bool) []Found {
	var found []Found
	if skipMDNS == "" {
		found = identify(ctx, mdnsLookup(ctx, 2500*time.Millisecond))
	}
	if len(found) > 0 || !scanSubnets {
		return found
	}
	return identify(ctx, openPort80(ctx, localSubnets()))
}

// walkupOnly keeps the scanners that support scan to computer.
func walkupOnly(in []Found) []Found {
	var out []Found
	for _, f := range in {
		if f.Walkup {
			out = append(out, f)
		}
	}
	return out
}
