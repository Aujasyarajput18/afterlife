package home

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Routers give addresses away again. One day the lamp has another one, and its
// old one belongs to a phone. A device also has an address that is built in,
// but repeaters hide it, so Afterlife looks at what a device asks for as well:
// a lamp only ever asks for its company, a phone asks for everything.

// checkAddresses has somebody look soon whether everything is where it was.
// Any lock may be held.
func (h *Home) checkAddresses() {
	select {
	case h.look <- struct{}{}:
	default:
	}
}

const (
	settling = 3 * time.Second  // a device asks for several names when it has a new address
	between  = 10 * time.Second // gadgets ask all the time; looking this often is enough
)

func (h *Home) track() {
	minute := time.NewTicker(time.Minute)
	defer minute.Stop()
	var last time.Time
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-minute.C:
		case <-h.look:
			select {
			case <-h.ctx.Done():
				return
			case <-time.After(max(settling, time.Until(last.Add(between)))):
			}
		}
		last = time.Now()
		h.follow()
	}
}

// hardware asks the network for the address that is built into a device.
func (h *Home) hardware(ip netip.Addr) string {
	if n, ok := h.o.Net.(interface{ Hardware(netip.Addr) string }); ok {
		return n.Hardware(ip)
	}
	return ""
}

// follow finds out which gadgets have moved. If something else has a gadget's
// address now, it is left alone until the gadget turns up again.
func (h *Home) follow() {
	h.hardware(h.o.Net.Address()) // can take a moment, so not while others wait
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, g := range h.gadgets {
		here := h.hardware(g.saved.Address)
		if g.saved.Hardware == "" && !g.saved.Lost {
			if here != "" {
				g.saved.Hardware = here
				h.touch()
			}
			continue
		}
		if ip, ok := h.find(g); ok {
			h.place(g, ip)
		} else if here != "" && here != g.saved.Hardware && !g.saved.Lost {
			g.saved.Lost = true
			h.relay.Move(g.relay, netip.Addr{})
			h.touch()
		}
	}
}

// find looks for a gadget among the devices that nobody knows.
func (h *Home) find(g *Gadget) (netip.Addr, bool) {
	back := netip.Addr{}
	for ip, s := range h.strangers {
		if !g.asksLike(s) {
			continue
		}
		mac := h.hardware(ip)
		if mac != "" && mac == g.saved.Hardware {
			return ip, true
		}
		// At its old address, but behind a repeater now, or no longer.
		if ip == g.saved.Address && !h.owned(mac) {
			back = ip
		}
	}
	return back, back.IsValid()
}

func (h *Home) owned(mac string) bool {
	for _, g := range h.gadgets {
		if mac != "" && g.saved.Hardware == mac {
			return true
		}
	}
	return false
}

// asksLike reports whether a device asks for nothing but what this gadget asks
// for too.
func (g *Gadget) asksLike(s *Stranger) bool {
	var known []string
	if g.pack != nil {
		for _, server := range g.pack.Servers {
			known = append(known, strings.ToLower(server.Host))
		}
	}
	g.live.Lock()
	defer g.live.Unlock()
	known = append(known, g.names...)
	return len(s.Names) > 0 && !slices.ContainsFunc(s.Names, func(n string) bool { return !slices.Contains(known, n) })
}

// place gives a gadget its new address. h.mu is held.
func (h *Home) place(g *Gadget, ip netip.Addr) {
	if mac := h.hardware(ip); mac != "" {
		g.saved.Hardware = mac
	}
	g.saved.Address, g.saved.Lost = ip, false
	delete(h.strangers, ip)
	h.relay.Move(g.relay, ip)
	h.touch()
}

// Relocate is for owners who know better where their gadget is.
func (g *Gadget) Relocate(address string) error {
	ip, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() {
		return errors.New("the address should look like 192.168.1.23")
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if ip == g.saved.Address && !g.saved.Lost {
		return nil
	}
	if ip == g.h.o.Net.Address() {
		return errors.New("that is the address of this computer")
	}
	for _, o := range g.h.gadgets {
		if o != g && o.saved.Address == ip && !o.saved.Lost {
			return fmt.Errorf("%s already has this address", o.saved.Name)
		}
	}
	g.saved.Hardware = ""
	g.h.place(g, ip)
	return nil
}
