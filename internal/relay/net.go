// Package relay stands between gadgets and their companies.
//
// A home's router sends the gadgets' DNS questions to Afterlife. For gadgets
// it looks after, Afterlife answers with its own address, so they connect to
// it instead. While the company is alive everything is passed on, and written
// down if the owner asked for that. When the company is gone, or when the
// owner says so, the engine answers in its place.
package relay

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// Net is the network as the relay needs it: the real one, or a pretend one.
type Net interface {
	// Listen opens a port on the home network.
	Listen(port int) (net.Listener, error)
	// Packets answers packets sent to a port.
	Packets(port int, answer func(from netip.AddrPort, packet []byte) []byte) (io.Closer, error)
	// Dial connects to an address on the internet.
	Dial(ctx context.Context, address string) (net.Conn, error)
	// Ask sends a DNS question to a server outside the home.
	Ask(ctx context.Context, question []byte) ([]byte, error)
	// Address is this computer's address on the home network.
	Address() netip.Addr
}

var errGone = errors.New("this name does not exist any more")

// lookup finds the addresses of a name without asking ourselves.
func lookup(ctx context.Context, n Net, name string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(name); err == nil {
		return []netip.Addr{ip}, nil
	}
	packet, err := question(name)
	if err != nil {
		return nil, err
	}
	reply, err := n.Ask(ctx, packet)
	if err != nil {
		return nil, err
	}
	var a dnsmessage.Message
	if err := a.Unpack(reply); err != nil || a.ID != uint16(packet[0])<<8|uint16(packet[1]) {
		return nil, errors.New("the DNS server sent nonsense")
	}
	var out []netip.Addr
	for _, r := range a.Answers {
		if r, ok := r.Body.(*dnsmessage.AResource); ok {
			out = append(out, netip.AddrFrom4(r.A))
		}
	}
	if len(out) == 0 {
		return nil, errGone
	}
	return out, nil
}

func question(name string) ([]byte, error) {
	q, err := dnsmessage.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return nil, err
	}
	m := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: uint16(rand.Uint32()), RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: q, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}
	return m.Pack()
}

// Real is the actual network.
type Real struct {
	Own netip.Addr // this computer's address at home; if it is not set, it is found out again and again
	DNS []string   // DNS servers outside Afterlife, such as 192.168.1.1:53; the first that answers is used

	own     cached[netip.Addr]
	router  cached[netip.Addr]
	devices cached[map[netip.Addr]string]
	using   atomic.Int32 // the DNS server that answered last
}

// Listen opens a TCP port on every address of this computer.
func (r *Real) Listen(port int) (net.Listener, error) {
	l, err := net.Listen("tcp4", ":"+strconv.Itoa(port))
	if err != nil && port == 53 {
		// Many Linux systems have a small DNS server for themselves at
		// 127.0.0.53. It leaves the address that others see free.
		if l, err := net.Listen("tcp4", netip.AddrPortFrom(r.Address(), 53).String()); err == nil {
			return l, nil
		}
	}
	return l, err
}

const maxPackets = 1024 // that are answered at the same time

// Packets opens a UDP port.
func (r *Real) Packets(port int, answer func(netip.AddrPort, []byte) []byte) (io.Closer, error) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{Port: port})
	if err != nil && port == 53 {
		if own, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(r.Address(), 53))); err == nil {
			c = own
		}
	}
	if c == nil {
		return nil, err
	}
	// A computer can have several addresses. Whoever asks one of them does not
	// accept an answer from another.
	p := ipv4.NewPacketConn(c)
	exact := p.SetControlMessage(ipv4.FlagDst, true) == nil
	busy := make(chan struct{}, maxPackets)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, about, from, err := p.ReadFrom(buf)
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				continue
			}
			sender, ok := from.(*net.UDPAddr)
			if !ok {
				continue
			}
			packet := append([]byte(nil), buf[:n]...)
			var back *ipv4.ControlMessage
			if exact && about != nil && (about.Dst.IsGlobalUnicast() || about.Dst.IsLoopback()) {
				back = &ipv4.ControlMessage{Src: about.Dst}
			}
			select {
			case busy <- struct{}{}:
			default:
				continue // too much at once: whoever asked will ask again
			}
			go func() {
				defer func() { <-busy }()
				a := sender.AddrPort()
				out := answer(netip.AddrPortFrom(a.Addr().Unmap(), a.Port()), packet)
				if out == nil {
					return
				}
				if _, err := p.WriteTo(out, back, sender); err != nil && back != nil {
					p.WriteTo(out, nil, sender)
				}
			}()
		}
	}()
	return c, nil
}

// Dial connects to the internet.
func (r *Real) Dial(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp4", address)
}

// Ask sends one DNS question.
func (r *Real) Ask(ctx context.Context, question []byte) ([]byte, error) {
	err := errors.New("no DNS server is known")
	first := int(r.using.Load())
	for i := range r.DNS {
		n := (first + i) % len(r.DNS)
		wait := 2 * time.Second
		if i < len(r.DNS)-1 {
			wait = time.Second // there is somebody else to ask
		}
		var out []byte
		if out, err = ask(ctx, r.DNS[n], question, wait); err == nil {
			r.using.Store(int32(n))
			return out, nil
		}
	}
	return nil, err
}

func ask(ctx context.Context, server string, question []byte, wait time.Duration) ([]byte, error) {
	out, err := exchange(ctx, "udp4", server, question, wait)
	if err == nil && out[2]&2 != 0 { // the answer did not fit into a packet
		if all, err := exchange(ctx, "tcp4", server, question, wait); err == nil {
			return all, nil
		}
	}
	return out, err
}

func exchange(ctx context.Context, network, server string, question []byte, wait time.Duration) ([]byte, error) {
	if len(question) < 12 || len(question) > 0xffff {
		return nil, errors.New("that is not a DNS question")
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	c, err := (&net.Dialer{}).DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	limit, _ := ctx.Deadline()
	c.SetDeadline(limit)
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if network == "tcp4" {
		if err := writeLong(c, question); err != nil {
			return nil, err
		}
		return readLong(c)
	}
	if _, err := c.Write(question); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return nil, err
		}
		if n >= 12 && bytes.Equal(buf[:2], question[:2]) && buf[2]&0x80 != 0 {
			return buf[:n], nil
		}
	}
}

// Over TCP, every DNS message comes after its length.
func writeLong(w io.Writer, m []byte) error {
	_, err := w.Write(append(binary.BigEndian.AppendUint16(make([]byte, 0, len(m)+2), uint16(len(m))), m...))
	return err
}

func readLong(r io.Reader) ([]byte, error) {
	var size [2]byte
	if _, err := io.ReadFull(r, size[:]); err != nil {
		return nil, err
	}
	m := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(r, m); err != nil {
		return nil, err
	}
	if len(m) < 12 {
		return nil, errors.New("that is not a DNS message")
	}
	return m, nil
}
