package relay

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const keepNames = 20 // DNS answers are short-lived so that changes work soon

// timeServer reports whether a name belongs to one of the public clocks.
// Those have nothing to do with the company and stay reachable.
func timeServer(name string) bool {
	return strings.HasSuffix(name, ".ntp.org") || strings.HasPrefix(name, "ntp") || strings.HasPrefix(name, "time.") || strings.HasPrefix(name, "time1.") || strings.HasPrefix(name, "time2.")
}

// answerPacket answers a question that came in a single packet. What does not
// fit into one is cut short, so that whoever asks comes again over TCP.
func (r *Relay) answerPacket(from netip.AddrPort, packet []byte) []byte {
	out := r.answerDNS(from, packet)
	if len(out) <= room(packet) {
		return out
	}
	var m dnsmessage.Message
	if m.Unpack(out) != nil {
		return nil
	}
	m.Truncated, m.Answers, m.Authorities, m.Additionals = true, nil, nil, nil
	short, _ := m.Pack()
	return short
}

// room is how long an answer may be, according to whoever asks.
func room(packet []byte) int {
	var p dnsmessage.Parser
	if _, err := p.Start(packet); err != nil || p.SkipAllQuestions() != nil || p.SkipAllAnswers() != nil || p.SkipAllAuthorities() != nil {
		return 512
	}
	for {
		h, err := p.AdditionalHeader()
		if err != nil {
			return 512
		}
		if h.Type == dnsmessage.TypeOPT {
			return min(max(int(h.Class), 512), 4096)
		}
		if p.SkipAdditional() != nil {
			return 512
		}
	}
}

const maxCallers = 100 // that ask over TCP at the same time

// takeDNS answers questions that come over TCP.
func (r *Relay) takeDNS(l net.Listener) {
	busy := make(chan struct{}, maxCallers)
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || r.ctx.Err() != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		from, err := netip.ParseAddrPort(c.RemoteAddr().String())
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		if err != nil || !homely(from.Addr()) {
			c.Close()
			continue
		}
		select {
		case busy <- struct{}{}:
		default:
			c.Close()
			continue
		}
		r.busy.Go(func() {
			defer func() { <-busy }()
			defer c.Close()
			defer context.AfterFunc(r.ctx, func() { c.Close() })()
			for {
				c.SetReadDeadline(time.Now().Add(10 * time.Second))
				q, err := readLong(c)
				if err != nil {
					return
				}
				out := r.answerDNS(from, q)
				if out == nil {
					return
				}
				c.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if writeLong(c, out) != nil {
					return
				}
			}
		})
	}
}

// answerDNS answers one DNS question. Only gadgets that Afterlife looks after
// get its own address; for everyone else it is an ordinary DNS server.
func (r *Relay) answerDNS(from netip.AddrPort, packet []byte) []byte {
	if !homely(from.Addr()) {
		return nil // never serve strangers on the internet
	}
	var p dnsmessage.Parser
	head, err := p.Start(packet)
	if err != nil || head.Response {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	name := strings.ToLower(strings.TrimSuffix(q.Name.String(), "."))
	if n, ok := r.net.(interface{ asksUs(netip.Addr) bool }); ok && n.asksUs(from.Addr()) {
		r.met(from.Addr(), name)
		return refuse(packet, dnsmessage.RCodeRefused)
	}
	g := r.gadget(from.Addr())
	if g == nil && q.Type == dnsmessage.TypeA {
		r.met(from.Addr(), name)
	}
	if g == nil || q.Class != dnsmessage.ClassINET || !strings.Contains(name, ".") || strings.HasSuffix(name, ".arpa") || strings.HasSuffix(name, ".local") {
		return r.forward(packet)
	}
	mode := g.Mode()
	if mode == Off {
		return r.forward(packet)
	}
	if timeServer(name) && !(mode == Local && g.ownName(name)) {
		if out := r.forward(packet); found(out) || mode == Watch {
			return out
		}
	}
	reply := dnsmessage.Message{
		Header: dnsmessage.Header{ID: head.ID, Response: true, RecursionDesired: head.RecursionDesired, RecursionAvailable: true},
		// Addresses other than IPv4 do not exist here, so gadgets do not try
		// to go around Afterlife.
		Questions: []dnsmessage.Question{q},
	}
	if q.Type == dnsmessage.TypeA {
		if mode == Watch || (mode == Standby && !g.knows(name)) {
			// Do not invent servers that are not there.
			if out := r.forward(packet); !found(out) {
				g.noteLookup(name, false)
				return out
			}
		}
		g.noteLookup(name, true)
		reply.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class, TTL: keepNames},
			Body:   &dnsmessage.AResource{A: r.net.Address().As4()},
		}}
	}
	out, _ := reply.Pack()
	return out
}

// met tells whoever wants to know about a device that nobody looks after.
func (r *Relay) met(ip netip.Addr, name string) {
	r.mu.Lock()
	meet := r.meet
	r.mu.Unlock()
	if meet != nil {
		meet(ip, name)
	}
}

// found reports whether an answer holds an address.
func found(reply []byte) bool {
	var p dnsmessage.Parser
	if h, err := p.Start(reply); err != nil || h.RCode != dnsmessage.RCodeSuccess || p.SkipAllQuestions() != nil {
		return false
	}
	for {
		h, err := p.AnswerHeader()
		if err != nil {
			return false
		}
		if h.Type == dnsmessage.TypeA {
			return true
		}
		if p.SkipAnswer() != nil {
			return false
		}
	}
}

// forward asks the DNS server that this home used before.
func (r *Relay) forward(packet []byte) []byte {
	ctx, cancel := context.WithTimeout(r.ctx, 4*time.Second)
	defer cancel()
	out, err := r.net.Ask(ctx, packet)
	if err != nil {
		return refuse(packet, dnsmessage.RCodeServerFailure)
	}
	return out
}

// refuse says no right away, so that nobody has to wait for nothing.
func refuse(packet []byte, why dnsmessage.RCode) []byte {
	var p dnsmessage.Parser
	h, err := p.Start(packet)
	if err != nil {
		return nil
	}
	q, err := p.AllQuestions()
	if err != nil {
		return nil
	}
	m := dnsmessage.Message{Header: dnsmessage.Header{ID: h.ID, Response: true, OpCode: h.OpCode, RecursionDesired: h.RecursionDesired, RecursionAvailable: true, RCode: why}, Questions: q}
	out, _ := m.Pack()
	return out
}

// homely reports whether an address belongs to a home network.
func homely(a netip.Addr) bool { return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() }

// answerTime is a small clock for gadgets whose company also ran the clock.
func (r *Relay) answerTime(from netip.AddrPort, q []byte) []byte {
	if len(q) < 48 || q[0]&7 != 3 || r.gadget(from.Addr()) == nil {
		return nil
	}
	stamp := func(b []byte, t time.Time) {
		binary.BigEndian.PutUint32(b, uint32(t.Unix()+2208988800))
		binary.BigEndian.PutUint32(b[4:], uint32(uint64(t.Nanosecond())<<32/1_000_000_000))
	}
	now := time.Now()
	a := make([]byte, 48)
	a[0], a[1], a[2], a[3] = q[0]&0x38|4, 3, 6, 0xec
	copy(a[12:16], "LOCL")
	stamp(a[16:], now)
	copy(a[24:32], q[40:48])
	stamp(a[32:], now)
	stamp(a[40:], now)
	return a
}
