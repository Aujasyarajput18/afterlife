package pretend

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/vnet"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
	"golang.org/x/net/dns/dnsmessage"
)

// bit picks small habits of a company out of its Shuffle number.
func (s *Spec) bit(n uint) bool { return s.Shuffle>>n&1 == 1 }

// contents lists the fixed fields of a kind of message. Switches and levels
// come on top.
func (s *Spec) contents(kind string) (c []string) {
	add := func(yes bool, meaning string) {
		if yes {
			c = append(c, meaning)
		}
	}
	upID := s.bit(2) || s.Wire == "poll" && !strings.Contains(s.Path, "{id}")
	downID := s.bit(1)
	answersPoll := s.Wire == "poll" && kind == "set"
	switch kind {
	case "hello":
		add(true, "id")
		add(s.Echo, "seq")
	case "state", "ping":
		add(upID, "id")
		add(s.Echo, "seq")
		add(s.Token, "token")
	case "done":
		add(upID, "id")
		add(s.PushID != "", "seq")
		add(true, "code")
	case "alive":
		add(upID, "id")
	case "welcome":
		add(downID, "id")
		add(s.Echo, "seq")
		add(s.Stamp != "", "stamp")
		add(s.Token && (s.Boot == nil || !s.Boot.Token), "token")
		add(true, "code")
	case "noted", "none":
		add(downID, "id")
		add(s.Echo, "seq")
		add(s.Stamp != "", "stamp")
		add(true, "code")
	case "pong":
		add(downID, "id")
		add(s.Echo, "seq")
		add(s.Stamp != "", "stamp")
		add(s.Silent[kind], "code")
	case "set":
		add(downID, "id")
		add(answersPoll && s.Echo || !answersPoll && s.PushID != "", "seq")
		add(s.Stamp != "", "stamp")
		add(answersPoll, "code")
	case "beat":
		add(s.Stamp != "", "stamp")
	}
	return c
}

// link carries whole messages over one connection.
type link struct {
	spec    *Spec
	secret  string
	idLen   int
	conn    net.Conn
	r       *bufio.Reader
	gadget  bool // this end is the gadget
	mu      sync.Mutex
	raw     func([]byte) error             // websocket and mqtt framing on the way out
	next    func() (string, []byte, error) // …and on the way in; the first result is a kind known from outside
	topic   func(kind string) string       // mqtt
	pending []byte                         // frames
	dec     *json.Decoder                  // JSON documents with nothing in between
}

func (l *link) send(kind string, v values) error {
	data := l.spec.encodeFor(kind, v, l.secret)
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.topic != nil:
		p := &wire.Packet{Type: wire.Publish, Version: 4, Topic: l.topic(kind), Body: data}
		return l.write(p.Bytes())
	case l.raw != nil:
		return l.raw(data)
	case l.spec.Wire == "lines":
		return l.write(append(data, l.spec.End...))
	}
	return l.write(data)
}

func (l *link) write(b []byte) error {
	_, err := l.conn.Write(b)
	return err
}

// encodeFor adds the binary wrapping when the protocol has one.
func (s *Spec) encodeFor(kind string, v values, secret string) []byte {
	if s.Wire == "frames" && s.Style != "binary" {
		return s.frame(kind, v, s.encode(kind, v, secret))
	}
	return s.encode(kind, v, secret)
}

func (l *link) recv() (kind string, v values, err error) {
	switch {
	case l.next != nil:
		outside, data, err := l.next()
		if err != nil {
			return "", nil, err
		}
		kind, v, err = l.spec.decode(data, l.secret)
		if outside != "" {
			kind = outside
		}
		return kind, v, bad(err)
	case l.spec.Wire == "frames":
		for {
			used, kind, v, body, err := l.spec.unframe(l.pending, !l.gadget, l.idLen)
			if err != nil {
				return "", nil, err // nothing after this can be trusted
			}
			if used > 0 {
				body = append([]byte(nil), body...)
				l.pending = l.pending[used:]
				if l.spec.Style == "binary" {
					return kind, v, bad(l.spec.openBinary(kind, body, v, l.idLen))
				}
				_, inner, err := l.spec.decode(body, l.secret)
				for k, x := range v {
					if _, has := inner[k]; !has && inner != nil {
						inner[k] = x
					}
				}
				return kind, inner, bad(err)
			}
			buf := make([]byte, 2048)
			n, err := l.conn.Read(buf)
			if err != nil {
				return "", nil, err
			}
			l.pending = append(l.pending, buf[:n]...)
		}
	case l.spec.End == "":
		if l.dec == nil {
			l.dec = json.NewDecoder(l.r)
		}
		var raw json.RawMessage
		if err := l.dec.Decode(&raw); err != nil {
			return "", nil, err
		}
		kind, v, err = l.spec.decode(raw, l.secret)
		return kind, v, bad(err)
	}
	line, err := l.r.ReadBytes(l.spec.End[len(l.spec.End)-1])
	if err != nil {
		return "", nil, err
	}
	kind, v, err = l.spec.decode(bytes.TrimSuffix(line, []byte(l.spec.End)), l.secret)
	return kind, v, bad(err)
}

// badMessage is something the reader understood well enough to skip.
type badMessage struct{ error }

func bad(err error) error {
	if err == nil {
		return nil
	}
	return badMessage{err}
}

// webSocket adds WebSocket framing to a link.
func (l *link) webSocket() {
	var mask []byte
	if l.gadget {
		mask = []byte{0x12, 0x34, 0x56, 0x78}
	}
	l.raw = func(b []byte) error { return l.write(wire.WSFrame(wire.WSText, b, mask)) }
	l.next = func() (string, []byte, error) {
		for {
			var h [2]byte
			if _, err := io.ReadFull(l.r, h[:]); err != nil {
				return "", nil, err
			}
			n := int(h[1] & 127)
			if n == 126 {
				var x [2]byte
				if _, err := io.ReadFull(l.r, x[:]); err != nil {
					return "", nil, err
				}
				n = int(x[0])<<8 | int(x[1])
			}
			if n > 60000 || h[1]>>7 == 1 == l.gadget {
				return "", nil, errors.New("a WebSocket frame breaks the rules")
			}
			var m [4]byte
			if !l.gadget {
				if _, err := io.ReadFull(l.r, m[:]); err != nil {
					return "", nil, err
				}
			}
			b := make([]byte, n)
			if _, err := io.ReadFull(l.r, b); err != nil {
				return "", nil, err
			}
			for i := range b {
				b[i] ^= m[i&3]
			}
			switch h[0] & 15 {
			case wire.WSClose:
				return "", nil, io.EOF
			case wire.WSPing:
				l.mu.Lock()
				l.write(wire.WSFrame(wire.WSPong, b, mask))
				l.mu.Unlock()
			case wire.WSText:
				return "", b, nil
			}
		}
	}
}

// Network is how a pretend machine reaches others.
type Network interface {
	Dial(ctx context.Context, address string) (net.Conn, error)
	Lookup(ctx context.Context, name string) (netip.Addr, error)
}

// HomeNetwork is a pretend home's network: the router tells every device
// which DNS server to ask.
type HomeNetwork struct {
	Host *vnet.Host
	mu   sync.Mutex
	dns  netip.Addr
}

// UseDNS changes the router's DNS setting.
func (h *HomeNetwork) UseDNS(server string) {
	h.mu.Lock()
	h.dns = netip.MustParseAddr(server)
	h.mu.Unlock()
}

// Dial connects to an address.
func (h *HomeNetwork) Dial(ctx context.Context, address string) (net.Conn, error) {
	return h.Host.Dial(ctx, address)
}

// Lookup asks the router's DNS server.
func (h *HomeNetwork) Lookup(ctx context.Context, name string) (netip.Addr, error) {
	h.mu.Lock()
	server := h.dns
	h.mu.Unlock()
	return LookupAt(ctx, name, func(q []byte) ([]byte, error) {
		return h.Host.SendPacket(ctx, netip.AddrPortFrom(server, 53), q)
	})
}

// LookupAt asks one DNS question through any way of sending packets.
func LookupAt(_ context.Context, name string, ask func([]byte) ([]byte, error)) (netip.Addr, error) {
	n, err := dnsmessage.NewName(strings.TrimSuffix(name, ".") + ".")
	if err != nil {
		return netip.Addr{}, err
	}
	q := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: uint16(time.Now().UnixNano()), RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: n, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}
	packet, err := q.Pack()
	if err != nil {
		return netip.Addr{}, err
	}
	reply, err := ask(packet)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("no answer for %s: %w", name, err)
	}
	var m dnsmessage.Message
	if err := m.Unpack(reply); err != nil {
		return netip.Addr{}, err
	}
	if m.ID != q.ID {
		return netip.Addr{}, errors.New("the DNS answer belongs to another question")
	}
	for _, a := range m.Answers {
		if r, ok := a.Body.(*dnsmessage.AResource); ok {
			return netip.AddrFrom4(r.A), nil
		}
	}
	return netip.Addr{}, fmt.Errorf("%s does not exist", name)
}

// PublicDNS answers questions from the network's public names, the way a
// provider's DNS server would.
func PublicDNS(n *vnet.Network) vnet.PacketHandler {
	return func(_ netip.AddrPort, packet []byte) []byte {
		var m dnsmessage.Message
		if m.Unpack(packet) != nil || len(m.Questions) != 1 {
			return nil
		}
		m.Response, m.RecursionAvailable = true, true
		q := m.Questions[0]
		ip, ok := n.Resolve(q.Name.String())
		switch {
		case !ok:
			m.RCode = dnsmessage.RCodeNameError
		case q.Type == dnsmessage.TypeA:
			m.Answers = []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: 60},
				Body:   &dnsmessage.AResource{A: ip.As4()},
			}}
		}
		out, _ := m.Pack()
		return out
	}
}

func canonicalHost(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		return r.Host
	}
	return h
}
