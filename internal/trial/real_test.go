package trial

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
	"github.com/Aujasyarajput18/afterlife/internal/vnet"
)

// street is the real network of this computer. Everything goes through real
// sockets; only the port numbers are moved, so that the test needs no special
// rights and disturbs nobody, and the pretend company's address on the
// internet leads back to this computer.
type street struct {
	relay.Real
	mu    sync.Mutex
	home  map[int]string // port → where Afterlife really listens
	cloud map[int]string // port → where the company really listens
	dns   string
}

const cloudIP = "203.0.113.7"

func freeUDP(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func (s *street) open(in map[int]string, port int) (net.Listener, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err == nil {
		s.mu.Lock()
		in[port] = l.Addr().String()
		s.mu.Unlock()
	}
	return l, err
}

func (s *street) Listen(port int) (net.Listener, error) { return s.open(s.home, port) }

func (s *street) Packets(port int, answer func(netip.AddrPort, []byte) []byte) (io.Closer, error) {
	if port != 53 {
		return nil, fmt.Errorf("port %d is not part of this test", port)
	}
	a, err := netip.ParseAddrPort(s.dns)
	if err != nil {
		return nil, err
	}
	return s.Real.Packets(int(a.Port()), answer)
}

func (s *street) find(in map[int]string, address string) (string, error) {
	a, err := netip.ParseAddrPort(address)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	to := in[int(a.Port())]
	if to == "" {
		return "", fmt.Errorf("nobody listens at %s", address)
	}
	return to, nil
}

// Dial is Afterlife calling the company.
func (s *street) Dial(ctx context.Context, address string) (net.Conn, error) {
	to, err := s.find(s.cloud, address)
	if err != nil {
		return nil, err
	}
	return s.Real.Dial(ctx, to)
}

type cloud struct{ *street }

func (c cloud) Listen(port int) (net.Listener, error) { return c.open(c.cloud, port) }

// wires is the gadget's own network: all it knows is the DNS server.
type wires struct{ *street }

func (w wires) Dial(ctx context.Context, address string) (net.Conn, error) {
	to, err := w.find(w.home, address)
	if err != nil {
		return nil, err
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp4", to)
}

func (w wires) Lookup(ctx context.Context, name string) (netip.Addr, error) {
	return pretend.LookupAt(ctx, name, func(q []byte) ([]byte, error) {
		return (&relay.Real{DNS: []string{w.dns}}).Ask(ctx, q)
	})
}

// TestRealNetwork rescues every rescuable brand over real sockets, in real
// time: the company is there, the company dies, Afterlife takes over.
func TestRealNetwork(t *testing.T) {
	if testing.Short() {
		t.Skip("this takes some seconds")
	}
	for _, s := range pretend.Brands() {
		if !s.Rescuable() {
			continue
		}
		t.Run(s.Brand, func(t *testing.T) {
			var p *pack.Pack
			t.Run("learn", func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					o := Run(t.Context(), s)
					time.Sleep(time.Minute)
					if o.Result == nil || o.Result.Pack == nil {
						t.Fatalf("failed to %s: %s", o.Failed, o.Why)
					}
					p = o.Result.Pack
				})
			})
			t.Run("rescue", func(t *testing.T) {
				t.Parallel()
				rescue(t, s, p)
			})
		})
	}
}

func rescue(t *testing.T, s *pretend.Spec, p *pack.Pack) {
	names := vnet.New()
	names.Host(cloudIP)
	for _, h := range s.Hosts() {
		names.SetName(h, cloudIP)
	}
	provider := freeUDP(t)
	st := &street{Real: relay.Real{Own: netip.MustParseAddr("127.0.0.1"), DNS: []string{fmt.Sprintf("127.0.0.1:%d", provider)}}, home: map[int]string{}, cloud: map[int]string{}}
	public, err := st.Real.Packets(provider, pretend.PublicDNS(names))
	if err != nil {
		t.Fatal(err)
	}
	defer public.Close()
	st.dns = fmt.Sprintf("127.0.0.1:%d", freeUDP(t))

	c := pretend.NewCompany(s, cloudIP)
	if err := c.Start(cloud{st}); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	r := relay.New(st, certs)
	if err := r.Serve(); err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Open(s.Port)
	if s.Boot != nil {
		r.Open(s.Boot.Port)
	}
	watch := r.Add(st.Own, nil)
	dice := rand.New(rand.NewPCG(s.Seed, 5))
	g := pretend.NewGadget(s, s.NewID(dice), s.NewKey(dice), wires{st})
	c.Sell(g)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { g.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	expect := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		if !until(limit, ok) {
			t.Fatalf("%s (state %v, online %v, it says %q)", what, g.State(), g.Online(), g.Trouble())
		}
	}
	expect("it does not reach its company through Afterlife", 20*time.Second, g.Online)
	if err := c.Set(g.ID, "power", "on"); err != nil {
		t.Fatal(err)
	}
	expect("it does not obey its company", 10*time.Second, func() bool { return g.State()["power"] == "on" })

	watch.Use(p)
	if err := watch.SetMode(relay.Standby); err != nil {
		t.Fatal(err)
	}
	expect("it does not come back", 20*time.Second, g.Online)
	c.Stop()
	for _, h := range s.Hosts() {
		names.SetName(h, "")
	}
	expect("Afterlife does not take over", 40*time.Second, func() bool { return g.Online() && watch.Status().Local })
	for _, v := range []string{"off", "on"} {
		var err error
		expect("Afterlife is not in charge", 20*time.Second, func() bool { err = watch.Set("power", v); return err == nil })
		expect("it does not obey Afterlife", 20*time.Second, func() bool { return g.State()["power"] == v && watch.Status().Is["power"] == v })
	}
	if s.Bright != nil {
		if err := watch.Set("brightness", "37"); err != nil {
			t.Fatal(err)
		}
		expect("it does not dim", 20*time.Second, func() bool { return pack.SameValue("brightness", g.State()["brightness"], "37") })
	}
}
