// Package vnet is a small make-believe network that lives inside the program.
//
// The demo and the tests use it so that pretend gadgets and pretend companies
// can talk over ordinary net.Conn connections, with ordinary addresses and
// ports, without touching the real network. A whole home, its router, and a
// company's data center fit in one process, and any of them can be switched
// off at will.
package vnet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Network holds the hosts and the public names of the make-believe internet.
type Network struct {
	mu    sync.Mutex
	hosts map[netip.Addr]*Host
	names map[string]netip.Addr
}

// New returns an empty network.
func New() *Network {
	return &Network{hosts: map[netip.Addr]*Host{}, names: map[string]netip.Addr{}}
}

// Host returns the machine with this address, creating it the first time.
func (n *Network) Host(ip string) *Host {
	addr := netip.MustParseAddr(ip)
	n.mu.Lock()
	defer n.mu.Unlock()
	if h, ok := n.hosts[addr]; ok {
		return h
	}
	h := &Host{
		net: n, IP: addr,
		doors: map[int]*listener{}, conns: map[*conn]struct{}{},
		packets: map[int]PacketHandler{}, nextPort: 49152,
	}
	n.hosts[addr] = h
	return h
}

// SetName publishes a name in the make-believe DNS. An empty address removes it.
func (n *Network) SetName(name, ip string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if ip == "" {
		delete(n.names, name)
		return
	}
	n.names[name] = netip.MustParseAddr(ip)
}

// Resolve looks a public name up.
func (n *Network) Resolve(name string) (netip.Addr, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	ip, ok := n.names[strings.ToLower(strings.TrimSuffix(name, "."))]
	return ip, ok
}

func (n *Network) find(ip netip.Addr) *Host {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.hosts[ip]
}

// PacketHandler answers one datagram. A nil answer means silence.
type PacketHandler func(from netip.AddrPort, packet []byte) []byte

// Host is one machine on the network.
type Host struct {
	net *Network
	IP  netip.Addr

	mu       sync.Mutex
	doors    map[int]*listener
	conns    map[*conn]struct{}
	packets  map[int]PacketHandler
	off      bool
	silent   bool
	nextPort int
}

// Power switches the machine on or off. Switching it off cuts every
// connection it has, the way pulling the plug on a server does.
func (h *Host) Power(on bool) {
	h.mu.Lock()
	h.off = !on
	var cut []*conn
	if !on {
		for c := range h.conns {
			cut = append(cut, c)
		}
	}
	h.mu.Unlock()
	for _, c := range cut {
		c.reset()
	}
}

// Silent makes a switched-off machine swallow connection attempts instead of
// refusing them, so callers have to wait for their own time limit.
func (h *Host) Silent(yes bool) {
	h.mu.Lock()
	h.silent = yes
	h.mu.Unlock()
}

// Listen opens a port.
func (h *Host) Listen(port int) (net.Listener, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, taken := h.doors[port]; taken {
		return nil, &net.OpError{Op: "listen", Net: "tcp", Err: syscall.EADDRINUSE}
	}
	l := &listener{host: h, port: port, queue: make(chan *conn, 128), done: make(chan struct{})}
	h.doors[port] = l
	return l, nil
}

// Dial connects to "ip:port".
func (h *Host) Dial(ctx context.Context, address string) (net.Conn, error) {
	to, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil, fmt.Errorf("vnet: %q is not an address and port", address)
	}
	fail := func(err error) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Addr: net.TCPAddrFromAddrPort(to), Err: err}
	}
	h.mu.Lock()
	ownOff := h.off
	h.nextPort++
	from := netip.AddrPortFrom(h.IP, uint16(h.nextPort))
	h.mu.Unlock()
	if ownOff {
		return fail(syscall.ENETDOWN)
	}

	target := h.net.find(to.Addr())
	if target == nil {
		<-ctx.Done() // nobody has this address: packets vanish
		return fail(os.ErrDeadlineExceeded)
	}
	target.mu.Lock()
	door, open := target.doors[int(to.Port())]
	off, silent := target.off, target.silent
	target.mu.Unlock()
	if off && silent {
		<-ctx.Done()
		return fail(os.ErrDeadlineExceeded)
	}
	if off || !open {
		return fail(syscall.ECONNREFUSED)
	}

	mine, theirs := pipe(from, to)
	mine.host, theirs.host = h, target
	h.keep(mine)
	target.keep(theirs)
	select {
	case door.queue <- theirs:
		return mine, nil
	case <-door.done:
		mine.reset()
		return fail(syscall.ECONNREFUSED)
	case <-ctx.Done():
		mine.reset()
		return fail(ctx.Err())
	}
}

func (h *Host) keep(c *conn) {
	h.mu.Lock()
	h.conns[c] = struct{}{}
	h.mu.Unlock()
}

func (h *Host) forget(c *conn) {
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

// HandlePackets serves datagrams on a port.
func (h *Host) HandlePackets(port int, f PacketHandler) {
	h.mu.Lock()
	h.packets[port] = f
	h.mu.Unlock()
}

// SendPacket sends one datagram and waits for the answer.
func (h *Host) SendPacket(ctx context.Context, to netip.AddrPort, packet []byte) ([]byte, error) {
	target := h.net.find(to.Addr())
	h.mu.Lock()
	h.nextPort++
	from := netip.AddrPortFrom(h.IP, uint16(h.nextPort))
	ownOff := h.off
	h.mu.Unlock()
	if ownOff {
		return nil, syscall.ENETDOWN
	}
	if target != nil {
		target.mu.Lock()
		f, off := target.packets[int(to.Port())], target.off
		target.mu.Unlock()
		if f != nil && !off {
			if answer := f(from, append([]byte(nil), packet...)); answer != nil {
				return answer, nil
			}
		}
	}
	<-ctx.Done()
	return nil, os.ErrDeadlineExceeded
}

type listener struct {
	host  *Host
	port  int
	queue chan *conn
	once  sync.Once
	done  chan struct{}
}

func (l *listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.queue:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *listener) Close() error {
	l.once.Do(func() {
		close(l.done)
		l.host.mu.Lock()
		if l.host.doors[l.port] == l {
			delete(l.host.doors, l.port)
		}
		l.host.mu.Unlock()
	})
	return nil
}

func (l *listener) Addr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(l.host.IP, uint16(l.port)))
}

// stream carries bytes one way.
type stream struct {
	mu     sync.Mutex
	buf    []byte
	ended  bool  // the writer finished: read what is left, then io.EOF
	broken error // the connection was cut
	wake   chan struct{}
}

func newStream() *stream { return &stream{wake: make(chan struct{})} }

func (s *stream) signal() {
	close(s.wake)
	s.wake = make(chan struct{})
}

func (s *stream) write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken != nil {
		return 0, s.broken
	}
	if s.ended {
		return 0, io.ErrClosedPipe
	}
	if len(s.buf) > 32<<20 {
		return 0, errors.New("vnet: the other side is not reading")
	}
	s.buf = append(s.buf, b...)
	s.signal()
	return len(b), nil
}

func (s *stream) read(b []byte, limit *deadline) (int, error) {
	for {
		s.mu.Lock()
		if len(s.buf) > 0 && s.broken == nil {
			n := copy(b, s.buf)
			s.buf = s.buf[n:]
			s.mu.Unlock()
			return n, nil
		}
		if s.broken != nil {
			s.mu.Unlock()
			return 0, s.broken
		}
		if s.ended {
			s.mu.Unlock()
			return 0, io.EOF
		}
		wake := s.wake
		s.mu.Unlock()
		select {
		case <-wake:
		case <-limit.passed():
			return 0, os.ErrDeadlineExceeded
		}
	}
}

func (s *stream) finish(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended || s.broken != nil {
		return
	}
	if err != nil {
		s.broken = err
	} else {
		s.ended = true
	}
	s.signal()
}

// deadline is a time limit that can be moved while someone waits for it.
type deadline struct {
	mu    sync.Mutex
	timer *time.Timer
	ch    chan struct{}
}

func newDeadline() *deadline { return &deadline{ch: make(chan struct{})} }

func (d *deadline) passed() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ch
}

func (d *deadline) set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	select {
	case <-d.ch:
		d.ch = make(chan struct{})
	default:
	}
	if t.IsZero() {
		return
	}
	ch := d.ch
	fire := func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.ch != ch {
			return
		}
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	if wait := time.Until(t); wait > 0 {
		d.timer = time.AfterFunc(wait, fire)
		return
	}
	close(ch)
}

type conn struct {
	host          *Host
	in, out       *stream
	local, remote netip.AddrPort
	limit         *deadline
	once          sync.Once
	peer          *conn
}

func pipe(a, b netip.AddrPort) (*conn, *conn) {
	ab, ba := newStream(), newStream()
	x := &conn{in: ba, out: ab, local: a, remote: b, limit: newDeadline()}
	y := &conn{in: ab, out: ba, local: b, remote: a, limit: newDeadline()}
	x.peer, y.peer = y, x
	return x, y
}

func (c *conn) Read(b []byte) (int, error)  { return c.in.read(b, c.limit) }
func (c *conn) Write(b []byte) (int, error) { return c.out.write(b) }

func (c *conn) Close() error {
	c.once.Do(func() {
		c.out.finish(nil)
		c.in.finish(net.ErrClosed)
		c.host.forget(c)
	})
	return nil
}

// reset cuts the connection for both sides at once.
func (c *conn) reset() {
	for _, side := range []*conn{c, c.peer} {
		side.once.Do(func() {
			side.out.finish(syscall.ECONNRESET)
			side.in.finish(syscall.ECONNRESET)
			if side.host != nil {
				side.host.forget(side)
			}
		})
	}
}

func (c *conn) LocalAddr() net.Addr                { return net.TCPAddrFromAddrPort(c.local) }
func (c *conn) RemoteAddr() net.Addr               { return net.TCPAddrFromAddrPort(c.remote) }
func (c *conn) SetDeadline(t time.Time) error      { c.limit.set(t); return nil }
func (c *conn) SetReadDeadline(t time.Time) error  { c.limit.set(t); return nil }
func (c *conn) SetWriteDeadline(_ time.Time) error { return nil }
