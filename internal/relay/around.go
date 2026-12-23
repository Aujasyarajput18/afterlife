package relay

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// This file finds out what is around this computer: its own address, the
// router, the DNS server that this home has used so far, and the addresses
// built into the devices. Only questions to this computer's own system are
// needed for that, except for a test of the DNS servers.

// notHome matches network cards that lead somewhere else than into the home:
// tunnels, containers and virtual machines.
var notHome = regexp.MustCompile(`^(utun|tun|tap|wg|ppp|ipsec|tailscale|zt|docker|br-|veth|virbr|bridge|vmnet|vboxnet|vEthernet|cni|flannel|cali|lxc|awdl|llw|anpi)`)

// OwnAddress finds the address at which gadgets can reach this computer.
func OwnAddress() (netip.Addr, error) {
	cards, err := net.Interfaces()
	if err != nil {
		return netip.Addr{}, err
	}
	var all []netip.Addr
	for _, c := range cards {
		if c.Flags&net.FlagUp == 0 || c.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || notHome.MatchString(c.Name) {
			continue
		}
		list, _ := c.Addrs()
		for _, a := range list {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				all = append(all, p.Addr())
			}
		}
	}
	if len(all) == 0 {
		return netip.Addr{}, errors.New("this computer has no address on a home network")
	}
	// No packet is sent: this only asks the system which way it would go.
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		defer c.Close()
		if a, err := netip.ParseAddrPort(c.LocalAddr().String()); err == nil && slices.Contains(all, a.Addr()) {
			return a.Addr(), nil
		}
	}
	return all[0], nil
}

// cached is something that is found out again when it has become too old.
type cached[T any] struct {
	mu sync.Mutex
	at time.Time
	v  T
}

func (c *cached[T]) get(age time.Duration, find func(old T) T) T {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.IsZero() || time.Since(c.at) > age {
		c.v, c.at = find(c.v), time.Now()
	}
	return c.v
}

// Address returns this computer's address at home.
func (r *Real) Address() netip.Addr {
	if r.Own.IsValid() {
		return r.Own
	}
	return r.own.get(10*time.Second, func(old netip.Addr) netip.Addr {
		if a, err := OwnAddress(); err == nil {
			return a
		}
		return old
	})
}

// Router returns the address of the home's router, if it is known.
func (r *Real) Router() netip.Addr {
	return r.router.get(time.Minute, func(old netip.Addr) netip.Addr {
		if a := systemRouter(); a.IsValid() {
			return a
		}
		return old
	})
}

// Hardware returns the address built into a device, if this computer has
// talked to it lately.
func (r *Real) Hardware(ip netip.Addr) string {
	return r.devices.get(5*time.Second, func(map[netip.Addr]string) map[netip.Addr]string { return systemDevices() })[ip]
}

// asksUs reports whether a question comes from the very server that Afterlife
// would pass it on to. Passing it on would send it round in circles.
func (r *Real) asksUs(from netip.Addr) bool {
	return !from.IsLoopback() && slices.ContainsFunc(r.DNS, func(s string) bool {
		a, err := netip.ParseAddrPort(s)
		return err == nil && a.Addr() == from
	})
}

// linuxRouter reads /proc/net/route.
func linuxRouter(table string) netip.Addr {
	for line := range strings.Lines(table) {
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" || notHome.MatchString(f[0]) {
			continue
		}
		if b, err := hex.DecodeString(f[2]); err == nil && len(b) == 4 {
			if a := netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]}); !a.IsUnspecified() {
				return a
			}
		}
	}
	return netip.Addr{}
}

// bsdRouter reads what "route -n get default" prints.
func bsdRouter(text string) netip.Addr {
	var router netip.Addr
	for line := range strings.Lines(text) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
		switch name {
		case "gateway":
			router, _ = netip.ParseAddr(value)
		case "interface":
			if notHome.MatchString(value) {
				return netip.Addr{}
			}
		}
	}
	return router
}

var (
	ipText  = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	macText = regexp.MustCompile(`(?i)\b[0-9a-f]{1,2}(?:[:-][0-9a-f]{1,2}){5}\b`)
)

// neighbors reads the table of nearby devices, however the system writes it.
func neighbors(table string) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	for line := range strings.Lines(table) {
		ip, err := netip.ParseAddr(ipText.FindString(line))
		mac := macText.FindString(line)
		if err != nil || mac == "" {
			continue
		}
		parts := strings.FieldsFunc(strings.ToLower(mac), func(r rune) bool { return r == ':' || r == '-' })
		for i, p := range parts {
			if len(p) == 1 {
				parts[i] = "0" + p
			}
		}
		if mac = strings.Join(parts, ":"); mac != "00:00:00:00:00:00" && mac != "ff:ff:ff:ff:ff:ff" {
			out[ip] = mac
		}
	}
	return out
}

// FindDNS finds the DNS servers that this home has used so far: the router,
// and those that this computer was told to use. If any of them answers now,
// only those that do are returned.
func FindDNS(ctx context.Context, own, router netip.Addr) (servers []string, answered bool) {
	var all []string
	add := func(a netip.Addr) {
		if s := netip.AddrPortFrom(a, 53).String(); a.Is4() && !a.IsLoopback() && !a.IsUnspecified() && a != own && !slices.Contains(all, s) {
			all = append(all, s)
		}
	}
	add(router)
	for _, name := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		if f, err := os.Open(name); err == nil {
			for lines := bufio.NewScanner(f); lines.Scan(); {
				if x := strings.Fields(lines.Text()); len(x) > 1 && x[0] == "nameserver" {
					if a, err := netip.ParseAddr(x[1]); err == nil {
						add(a)
					}
				}
			}
			f.Close()
		}
	}
	good := make([]bool, len(all))
	done := make(chan struct{})
	for i, s := range all {
		go func() {
			good[i] = Answers(ctx, s) == nil
			done <- struct{}{}
		}()
	}
	for range all {
		<-done
	}
	var alive []string
	for i, s := range all {
		if good[i] {
			alive = append(alive, s)
		}
	}
	if len(alive) == 0 {
		return all, false
	}
	return alive, true
}

// Answers tests a DNS server with a name that always exists.
func Answers(ctx context.Context, server string) error {
	_, err := lookup(ctx, &Real{DNS: []string{server}}, "example.com")
	return err
}
