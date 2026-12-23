package home

import (
	"net/netip"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// house is a home network whose devices have addresses built in.
type house struct {
	*pretend.Computer
	town *pretend.Town

	mu     sync.Mutex
	built  map[string]string // address → the address built into whoever has it
	router netip.Addr
	own    netip.Addr
}

func (n *house) Hardware(ip netip.Addr) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.built[ip.String()]
}

func (n *house) Router() netip.Addr { return n.router }

func (n *house) Address() netip.Addr {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.own.IsValid() {
		return n.own
	}
	return n.Computer.Address()
}

// is says who has which address from now on.
func (n *house) is(built map[string]string) {
	n.mu.Lock()
	n.built = built
	n.mu.Unlock()
}

// ask looks a name up, as the device at an address would.
func (n *house) ask(t *testing.T, from string, names ...string) (got string) {
	t.Helper()
	for _, name := range names {
		q := dnsmessage.Message{Header: dnsmessage.Header{ID: 7, RecursionDesired: true}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name + "."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
		b, err := q.Pack()
		if err != nil {
			t.Fatal(err)
		}
		out, err := n.town.Net.Host(from).SendPacket(t.Context(), netip.AddrPortFrom(n.Computer.Address(), 53), b)
		if err != nil {
			t.Fatal(err)
		}
		var m dnsmessage.Message
		if err := m.Unpack(out); err != nil {
			t.Fatal(err)
		}
		got = ""
		for _, a := range m.Answers {
			got = netip.AddrFrom4(a.Body.(*dnsmessage.AResource).A).String()
		}
	}
	return got
}

const (
	cloud = "203.0.113.50"
	web   = "203.0.113.60"
	mine  = "192.168.1.10" // where Afterlife runs
)

func newHouse() *house {
	town := pretend.NewTown()
	n := &house{Computer: town.NewHome().Computer(), town: town, router: netip.MustParseAddr("192.168.1.1")}
	for _, name := range []string{"start.lamp.example", "mq.lamp.example", "plug.example"} {
		town.Net.SetName(name, cloud)
	}
	for _, name := range []string{"news.example", "mail.example"} {
		town.Net.SetName(name, web)
	}
	return n
}

func open(t *testing.T, n *house, dir string) *Home {
	t.Helper()
	h, err := Open(Options{Net: n, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func add(t *testing.T, h *Home, name, address string) *Gadget {
	t.Helper()
	g, err := h.Add(Introduction{Name: name, Kind: "bulb", Address: address})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func where(g *Gadget) string {
	v := g.View()
	if v.Lost {
		return "lost"
	}
	return v.Address
}

func TestAddressesChangeHands(t *testing.T) {
	t.Run("the lamp moves and a phone gets its address", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n := newHouse()
			n.is(map[string]string{"192.168.1.20": "aa:aa"})
			h := open(t, n, "")
			defer h.Close()
			lamp := add(t, h, "Lamp", "192.168.1.20")
			if got := n.ask(t, "192.168.1.20", "start.lamp.example", "mq.lamp.example"); got != mine {
				t.Fatalf("the lamp is sent to %s", got)
			}
			time.Sleep(time.Minute)

			// Overnight, the router hands the addresses out again.
			n.is(map[string]string{"192.168.1.20": "bb:bb", "192.168.1.33": "aa:aa"})
			n.ask(t, "192.168.1.20", "news.example")
			time.Sleep(15 * time.Second)
			if got := n.ask(t, "192.168.1.20", "news.example"); got != web {
				t.Errorf("the phone is sent to %s", got)
			}
			if got := where(lamp); got != "lost" {
				t.Errorf("the lamp is said to be at %s", got)
			}
			n.ask(t, "192.168.1.33", "start.lamp.example")
			time.Sleep(15 * time.Second)
			if got := where(lamp); got != "192.168.1.33" {
				t.Errorf("the lamp was not recognized: %s", got)
			}
			if got := n.ask(t, "192.168.1.33", "mq.lamp.example"); got != mine {
				t.Errorf("the lamp is sent to %s", got)
			}
			if got := n.ask(t, "192.168.1.20", "mail.example", "start.lamp.example"); got != cloud {
				t.Errorf("the lamp's app on the phone is sent to %s", got)
			}
			if v := h.View(); len(v.Strangers) != 1 || v.Strangers[0].Address != "192.168.1.20" {
				t.Errorf("unknown devices: %+v", v.Strangers)
			}
		})
	})

	t.Run("two lamps of the same kind swap", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n := newHouse()
			n.is(map[string]string{"192.168.1.20": "aa:aa", "192.168.1.21": "bb:bb"})
			h := open(t, n, "")
			defer h.Close()
			a, b := add(t, h, "A", "192.168.1.20"), add(t, h, "B", "192.168.1.21")
			n.ask(t, "192.168.1.20", "start.lamp.example")
			n.ask(t, "192.168.1.21", "start.lamp.example")
			time.Sleep(time.Minute)
			n.is(map[string]string{"192.168.1.20": "bb:bb", "192.168.1.21": "aa:aa"})
			for range 4 {
				n.ask(t, "192.168.1.20", "start.lamp.example")
				n.ask(t, "192.168.1.21", "start.lamp.example")
				time.Sleep(15 * time.Second)
			}
			if where(a) != "192.168.1.21" || where(b) != "192.168.1.20" {
				t.Errorf("A is said to be at %s and B at %s", where(a), where(b))
			}
		})
	})

	t.Run("a repeater hides everybody", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n := newHouse()
			n.is(map[string]string{"192.168.1.20": "aa:aa"})
			h := open(t, n, "")
			defer h.Close()
			lamp := add(t, h, "Lamp", "192.168.1.20")
			n.ask(t, "192.168.1.20", "start.lamp.example")
			time.Sleep(time.Minute)
			// The lamp now comes through the repeater, just like a phone.
			n.is(map[string]string{"192.168.1.20": "cc:cc", "192.168.1.40": "cc:cc"})
			for range 4 {
				n.ask(t, "192.168.1.40", "news.example", "start.lamp.example")
				n.ask(t, "192.168.1.20", "start.lamp.example")
				time.Sleep(15 * time.Second)
			}
			if got := where(lamp); got != "192.168.1.20" {
				t.Errorf("the lamp is said to be at %s", got)
			}
			if got := n.ask(t, "192.168.1.40", "start.lamp.example"); got != cloud {
				t.Errorf("the phone is sent to %s", got)
			}
			// The lamp is switched off, and only the phone is left.
			n.is(map[string]string{"192.168.1.40": "cc:cc"})
			for range 4 {
				n.ask(t, "192.168.1.40", "mail.example", "start.lamp.example")
				time.Sleep(time.Minute)
			}
			if got := where(lamp); got != "192.168.1.20" {
				t.Errorf("the phone was taken for the lamp: %s", got)
			}
		})
	})

	t.Run("the owner knows better", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			n := newHouse()
			h := open(t, n, "")
			defer h.Close()
			a, b := add(t, h, "A", "192.168.1.20"), add(t, h, "B", "192.168.1.21")
			for _, bad := range []string{"", "lamp", "192.168.1.21", mine, "::1", "0.0.0.0", "239.1.1.1"} {
				if err := a.Relocate(bad); err == nil {
					t.Errorf("%q was accepted", bad)
				}
			}
			if err := a.Relocate(" 192.168.1.55 "); err != nil || where(a) != "192.168.1.55" {
				t.Errorf("%v, at %s", err, where(a))
			}
			if got := n.ask(t, "192.168.1.55", "start.lamp.example"); got != mine {
				t.Errorf("sent to %s", got)
			}
			if err := h.Remove(b.saved.ID); err != nil {
				t.Fatal(err)
			}
			if got := n.ask(t, "192.168.1.21", "start.lamp.example"); got != cloud {
				t.Errorf("a removed gadget is sent to %s", got)
			}
		})
	})
}

func TestRouterAsksForEverybody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newHouse()
		h := open(t, n, "")
		defer h.Close()
		n.ask(t, "192.168.1.1", "start.lamp.example", "news.example")
		if v := h.View(); !v.Detour || len(v.Strangers) != 0 || v.Asked != nil {
			t.Errorf("not noticed: %+v", v)
		}
		time.Sleep(time.Second)
		n.ask(t, "192.168.1.20", "start.lamp.example") // the setting has been corrected
		if v := h.View(); v.Detour || len(v.Strangers) != 1 || v.Asked == nil {
			t.Errorf("still complaining: %+v", v)
		}
	})
}

func TestThisComputerMoves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		n := newHouse()
		h := open(t, n, dir)
		n.ask(t, "192.168.1.20", "start.lamp.example")
		if v := h.View(); v.Was != "" || v.Address != mine {
			t.Errorf("before: %q, %q", v.Address, v.Was)
		}
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		n.own = netip.MustParseAddr("192.168.1.77")
		h = open(t, n, dir)
		defer h.Close()
		if v := h.View(); v.Was != mine || v.Address != "192.168.1.77" {
			t.Errorf("after: %q, was %q", v.Address, v.Was)
		}
		n.ask(t, "192.168.1.20", "start.lamp.example") // the router knows the new address now
		if v := h.View(); v.Was != "" {
			t.Errorf("still complaining about %q", v.Was)
		}
	})
}

func TestGadgetsAreRemembered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir := t.TempDir()
		n := newHouse()
		n.is(map[string]string{"192.168.1.20": "aa:aa"})
		h := open(t, n, dir)
		lamp := add(t, h, "Lamp", "192.168.1.20")
		n.ask(t, "192.168.1.20", "start.lamp.example")
		if err := lamp.SetMode(relay.Off); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if err := h.Close(); err != nil {
			t.Fatal(err)
		}
		// It moves while Afterlife is not running.
		n.is(map[string]string{"192.168.1.20": "bb:bb", "192.168.1.33": "aa:aa"})
		h = open(t, n, dir)
		defer h.Close()
		n.ask(t, "192.168.1.33", "start.lamp.example")
		n.ask(t, "192.168.1.20", "news.example")
		time.Sleep(2 * time.Minute)
		v := h.View()
		if len(v.Gadgets) != 1 || v.Gadgets[0].Address != "192.168.1.33" || v.Gadgets[0].Mode != relay.Off || !slices.Equal(v.Gadgets[0].Hosts, []string{"start.lamp.example"}) {
			t.Errorf("%+v", v.Gadgets)
		}
	})
}
