package relay

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// provider is a DNS server as an internet provider would run it.
type provider struct {
	address string
	asked   chan string
}

// newProvider answers every question with some addresses; long. gets so many
// that they do not fit into one packet.
func newProvider(t *testing.T) *provider {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.ListenPacket("udp4", l.Addr().String())
	if err != nil {
		l.Close()
		t.Skip("the port is taken")
	}
	t.Cleanup(func() { l.Close(); c.Close() })
	p := &provider{l.Addr().String(), make(chan string, 100)}
	answer := func(q []byte, tcp bool) []byte {
		var m dnsmessage.Message
		if m.Unpack(q) != nil {
			return nil
		}
		m.Response = true
		n := 1
		name := m.Questions[0].Name.String()
		switch {
		case strings.HasPrefix(name, "long."):
			n = 100
		case strings.HasPrefix(name, "missing."):
			m.RCode, n = dnsmessage.RCodeNameError, 0
		case strings.HasPrefix(name, "empty."):
			n = 0
		}
		for i := range n {
			m.Answers = append(m.Answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.AResource{A: [4]byte{203, 0, 113, byte(i + 1)}}})
		}
		if n == 100 && !tcp {
			m.Truncated, m.Answers = true, nil
		}
		how := "udp "
		if tcp {
			how = "tcp "
		}
		p.asked <- how + name
		out, _ := m.Pack()
		return out
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			c.WriteTo([]byte("not an answer at all"), from) // noise that has to be ignored
			c.WriteTo(answer(buf[:n], false), from)
		}
	}()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if q, err := readLong(c); err == nil {
				writeLong(c, answer(q, true))
			}
			c.Close()
		}
	}()
	return p
}

// little is a home network on this computer, with other port numbers.
type little struct {
	Real
	udp, tcp string
}

func (l *little) Listen(port int) (net.Listener, error) {
	s, err := net.Listen("tcp4", "127.0.0.1:0")
	if err == nil && port == 53 {
		l.tcp = s.Addr().String()
	}
	return s, err
}

func (l *little) Packets(port int, answer func(netip.AddrPort, []byte) []byte) (io.Closer, error) {
	if port != 53 {
		return nil, errors.New("not here")
	}
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	a := netip.MustParseAddrPort(c.LocalAddr().String())
	c.Close()
	l.udp = a.String()
	return l.Real.Packets(int(a.Port()), answer)
}

func startLittle(t *testing.T, dns ...string) (*little, *Relay) {
	t.Helper()
	certs, err := NewCerts("")
	if err != nil {
		t.Fatal(err)
	}
	n := &little{Real: Real{Own: netip.MustParseAddr("192.168.7.7"), DNS: dns}}
	r := New(n, certs)
	if err := r.Serve(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return n, r
}

func ask1(t *testing.T, network, server, name string) dnsmessage.Message {
	t.Helper()
	q, err := question(name)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exchange(t.Context(), network, server, q, 3*time.Second)
	if err != nil {
		t.Fatalf("%s over %s: %v", name, network, err)
	}
	var m dnsmessage.Message
	if err := m.Unpack(out); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDNSForEveryone(t *testing.T) {
	p := newProvider(t)
	n, r := startLittle(t, p.address)

	if m := ask1(t, "udp4", n.udp, "news.example"); len(m.Answers) != 1 || m.RCode != 0 {
		t.Errorf("an ordinary question: %+v", m)
	}
	// Too long for a packet: whoever asks is told to come back over TCP.
	if m := ask1(t, "udp4", n.udp, "long.example"); !m.Truncated || len(m.Answers) != 0 || len(m.Questions) != 1 {
		t.Errorf("a long answer in a packet: truncated %v, %d answers", m.Truncated, len(m.Answers))
	}
	if m := ask1(t, "tcp4", n.tcp, "long.example"); m.Truncated || len(m.Answers) != 100 {
		t.Errorf("a long answer over TCP: truncated %v, %d answers", m.Truncated, len(m.Answers))
	}
	if m := ask1(t, "udp4", n.udp, "missing.example"); m.RCode != dnsmessage.RCodeNameError {
		t.Errorf("a name that does not exist: %v", m.RCode)
	}

	// The gadget gets this computer's address, but only for what exists.
	g := r.Add(netip.MustParseAddr("127.0.0.1"), nil)
	if m := ask1(t, "udp4", n.udp, "cloud.example"); len(m.Answers) != 1 || m.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{192, 168, 7, 7} {
		t.Errorf("the gadget was told %+v", m.Answers)
	}
	for _, name := range []string{"missing.example", "empty.example"} {
		if m := ask1(t, "udp4", n.udp, name); len(m.Answers) != 0 {
			t.Errorf("%s was invented: %+v", name, m.Answers)
		}
	}
	if err := g.SetMode(Off); err != nil {
		t.Fatal(err)
	}
	if m := ask1(t, "udp4", n.udp, "cloud.example"); len(m.Answers) != 1 || m.Answers[0].Body.(*dnsmessage.AResource).A != [4]byte{203, 0, 113, 1} {
		t.Errorf("a gadget that should be left alone was told %+v", m.Answers)
	}
}

func TestDNSWhenServersFail(t *testing.T) {
	dead, err := net.ListenPacket("udp4", "127.0.0.1:0") // takes questions but never answers
	if err != nil {
		t.Fatal(err)
	}
	defer dead.Close()
	p := newProvider(t)

	n, _ := startLittle(t, dead.LocalAddr().String(), p.address)
	if m := ask1(t, "tcp4", n.tcp, "news.example"); len(m.Answers) != 1 {
		t.Errorf("the second server was not asked: %+v", m)
	}
	start := time.Now()
	if m := ask1(t, "udp4", n.udp, "news.example"); len(m.Answers) != 1 || time.Since(start) > time.Second {
		t.Errorf("the server that works is not remembered: %+v after %v", m, time.Since(start))
	}

	n, _ = startLittle(t, "127.0.0.1:1")
	if m := ask1(t, "udp4", n.udp, "news.example"); m.RCode != dnsmessage.RCodeServerFailure {
		t.Errorf("without any server the answer is %v", m.RCode)
	}
}

func TestDNSDoesNotGoRoundInCircles(t *testing.T) {
	// The router asks Afterlife, and Afterlife asks the router.
	router := netip.MustParseAddr("192.168.1.1")
	_, r := startLittle(t, "192.168.1.1:53")
	met := make(chan netip.Addr, 1)
	r.Meet(func(ip netip.Addr, _ string) { met <- ip })
	q, _ := question("news.example")
	var m dnsmessage.Message
	if err := m.Unpack(r.answerPacket(netip.AddrPortFrom(router, 5000), q)); err != nil || m.RCode != dnsmessage.RCodeRefused {
		t.Errorf("the answer is %v, %v", m.RCode, err)
	}
	select {
	case ip := <-met:
		if ip != router {
			t.Errorf("it was %v", ip)
		}
	default:
		t.Error("nobody was told about it")
	}
}

func TestDNSOnlyAtHome(t *testing.T) {
	_, r := startLittle(t, "127.0.0.1:1")
	q, _ := question("news.example")
	for from, want := range map[string]bool{"198.51.100.9:4000": false, "[2001:db8::1]:4000": false, "192.168.1.9:4000": true, "10.1.2.3:4000": true} {
		if got := r.answerPacket(netip.MustParseAddrPort(from), q) != nil; got != want {
			t.Errorf("%s got an answer: %v", from, got)
		}
	}
	for _, bad := range [][]byte{nil, {1, 2, 3}, make([]byte, 12), []byte(strings.Repeat("x", 300))} {
		r.answerPacket(netip.MustParseAddrPort("192.168.1.9:4000"), bad) // must not crash
	}
}

func TestRoom(t *testing.T) {
	m := dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("a.example."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	q, _ := m.Pack()
	if got := room(q); got != 512 {
		t.Errorf("without a wish: %d", got)
	}
	for wish, want := range map[int]int{100: 512, 1232: 1232, 65000: 4096} {
		h := dnsmessage.ResourceHeader{}
		if err := h.SetEDNS0(wish, 0, false); err != nil {
			t.Fatal(err)
		}
		m.Additionals = []dnsmessage.Resource{{Header: h, Body: &dnsmessage.OPTResource{}}}
		q, err := m.Pack()
		if err != nil {
			t.Fatal(err)
		}
		if got := room(q); got != want {
			t.Errorf("wish %d: %d", wish, got)
		}
	}
}

// pair is an internet where a name has several addresses.
type pair struct {
	little
	answer []byte
	dialed []string
}

func (p *pair) Ask(_ context.Context, q []byte) ([]byte, error) {
	var m dnsmessage.Message
	m.Unpack(q)
	m.Response = true
	for _, last := range p.answer {
		a := [4]byte{203, 0, 113, last}
		if last == 0 {
			a = [4]byte{192, 168, 1, 1}
		}
		m.Answers = append(m.Answers, dnsmessage.Resource{Header: dnsmessage.ResourceHeader{Name: m.Questions[0].Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}, Body: &dnsmessage.AResource{A: a}})
	}
	return m.Pack()
}

func (p *pair) Dial(ctx context.Context, address string) (net.Conn, error) {
	p.dialed = append(p.dialed, address)
	if strings.HasPrefix(address, "203.0.113.1:") {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	a, b := net.Pipe()
	b.Close()
	return a, nil
}

func TestSeveralAddresses(t *testing.T) {
	n := &pair{answer: []byte{1, 0, 2}}
	r := New(n, nil)
	defer r.Close()
	g := r.Add(netip.MustParseAddr("192.168.1.20"), nil)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	c, err := g.dial(ctx, "cloud.example", 1883)
	if err != nil {
		t.Fatalf("the second address was not used: %v", err)
	}
	c.Close()
	if got := strings.Join(n.dialed, " "); got != "203.0.113.1:1883 203.0.113.2:1883" {
		t.Errorf("called %s", got)
	}
}

func TestLookingAround(t *testing.T) {
	linux := "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n" +
		"wg0\t00000000\t0100000A\t0003\t0\t0\t50\t00000000\t0\t0\t0\n" +
		"wlan0\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
		"wlan0\t0001A8C0\t00000000\t0001\t0\t0\t600\t00FFFFFF\t0\t0\t0\n"
	if got := linuxRouter(linux); got != netip.MustParseAddr("192.168.1.1") {
		t.Errorf("Linux: %v", got)
	}
	mac := "   route to: default\ndestination: default\n       mask: default\n    gateway: 192.168.1.254\n  interface: en0\n      flags: <UP,GATEWAY,DONE,STATIC,PRCLONING,GLOBAL>\n"
	if got := bsdRouter(mac); got != netip.MustParseAddr("192.168.1.254") {
		t.Errorf("macOS: %v", got)
	}
	if got := bsdRouter(strings.Replace(mac, "en0", "utun4", 1)); got.IsValid() {
		t.Errorf("a tunnel was taken for the router: %v", got)
	}
	for name, table := range map[string]string{
		"Linux":   "IP address       HW type     Flags       HW address            Mask     Device\n192.168.1.23     0x1         0x2         a4:cf:12:0b:0c:0d     *        wlan0\n192.168.1.99     0x1         0x0         00:00:00:00:00:00     *        wlan0\n",
		"macOS":   "? (192.168.1.23) at a4:cf:12:b:c:d on en0 ifscope [ethernet]\n? (192.168.1.99) at (incomplete) on en0 ifscope [ethernet]\n? (192.168.1.255) at ff:ff:ff:ff:ff:ff on en0 ifscope [ethernet]\n",
		"Windows": "Interface: 192.168.1.10 --- 0x5\n  Internet Address      Physical Address      Type\n  192.168.1.23          a4-cf-12-0b-0c-0d     dynamic\n",
	} {
		got := neighbors(table)
		if len(got) != 1 || got[netip.MustParseAddr("192.168.1.23")] != "a4:cf:12:0b:0c:0d" {
			t.Errorf("%s: %v", name, got)
		}
	}
	// On the computer that runs this test, just look.
	if a, err := OwnAddress(); err == nil && !a.IsPrivate() {
		t.Errorf("own address: %v", a)
	}
}
