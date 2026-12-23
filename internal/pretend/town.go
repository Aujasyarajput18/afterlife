package pretend

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net/netip"
	"sync"

	"github.com/Aujasyarajput18/afterlife/internal/vnet"
)

// PublicDNSAddress is where a pretend home finds DNS before anyone changes
// the router.
const PublicDNSAddress = "198.51.100.53"

// Town is a whole pretend world: companies on the internet and homes with
// gadgets in them.
type Town struct {
	Net *vnet.Network

	mu    sync.Mutex
	next  int
	homes int
}

// NewTown builds an empty one.
func NewTown() *Town {
	t := &Town{Net: vnet.New()}
	t.Net.Host(PublicDNSAddress).HandlePackets(53, PublicDNS(t.Net))
	return t
}

// Found starts a company and puts its names in the DNS.
func (t *Town) Found(s *Spec) (*Company, *vnet.Host, error) {
	t.mu.Lock()
	t.next++
	ip := fmt.Sprintf("203.0.113.%d", t.next)
	t.mu.Unlock()
	host := t.Net.Host(ip)
	for _, name := range s.Hosts() {
		t.Net.SetName(name, ip)
	}
	c := NewCompany(s, ip)
	return c, host, c.Start(host)
}

// Home is one pretend household.
type Home struct {
	town    *Town
	prefix  string
	devices int
	nets    []*HomeNetwork
	DNS     string
}

// NewHome builds a house with its own little network.
func (t *Town) NewHome() *Home {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.homes++
	return &Home{town: t, prefix: fmt.Sprintf("192.168.%d.", t.homes), devices: 20, DNS: PublicDNSAddress}
}

// Join connects a gadget from this company to the Wi-Fi. It still has to be
// started with Run.
func (h *Home) Join(c *Company, r *rand.Rand) *Gadget {
	h.devices++
	n := &HomeNetwork{Host: h.town.Net.Host(fmt.Sprintf("%s%d", h.prefix, h.devices))}
	n.UseDNS(h.DNS)
	h.nets = append(h.nets, n)
	g := NewGadget(c.Spec, c.Spec.NewID(r), c.Spec.NewKey(r), n)
	c.Sell(g)
	return g
}

// UseDNS changes the setting in the router, for everything in the house.
func (h *Home) UseDNS(ip string) {
	h.DNS = ip
	for _, n := range h.nets {
		n.UseDNS(ip)
	}
}

// Address is the gadget's address on the home network.
func (g *Gadget) Address() string {
	if n, ok := g.net.(*HomeNetwork); ok {
		return n.Host.IP.String()
	}
	return ""
}

// Computer is a home computer as Afterlife sees it.
type Computer struct {
	*vnet.Host
	DNS string // the server outside the home that it asks
}

// Computer returns the family's computer, where Afterlife can run.
func (h *Home) Computer() *Computer {
	return &Computer{h.town.Net.Host(h.prefix + "10"), PublicDNSAddress}
}

// Packets answers packets sent to a port.
func (c *Computer) Packets(port int, answer func(netip.AddrPort, []byte) []byte) (io.Closer, error) {
	c.HandlePackets(port, answer)
	return closer(func() { c.HandlePackets(port, nil) }), nil
}

type closer func()

func (c closer) Close() error { c(); return nil }

// Ask sends a DNS question out of the home.
func (c *Computer) Ask(ctx context.Context, question []byte) ([]byte, error) {
	return c.SendPacket(ctx, netip.AddrPortFrom(netip.MustParseAddr(c.DNS), 53), question)
}

// Address is the computer's address at home.
func (c *Computer) Address() netip.Addr { return c.IP }
