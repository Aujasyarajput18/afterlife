package relay

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/engine"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

const (
	patience  = 5 * time.Second // to reach the company
	handshake = 15 * time.Second
	silence   = 30 * time.Minute // a connection nobody uses is closed
)

// serve looks after one connection of a gadget from beginning to end.
func (g *Gadget) serve(conn net.Conn, port int) {
	defer conn.Close()
	first := readFirst(conn, nil, 3*time.Second)
	for len(first) > 0 && first[0] == 0x16 && wire.Sniff(first) == "" { // too little to tell
		more := readFirst(conn, first, time.Second)
		if len(more) == len(first) {
			break
		}
		first = more
	}
	name, protocols, secure := "", []string(nil), wire.Sniff(first) == "tls"
	for complete := false; secure && !complete; {
		if name, protocols, complete = readHello(first); !complete {
			more := readFirst(conn, first, 5*time.Second)
			if len(more) == len(first) || len(more) > 64<<10 {
				return
			}
			first = more
		}
	}
	if !secure {
		name = webHost(first)
	}
	s := g.begin(conn, name, port, secure)
	defer g.end(s)
	mode := g.Mode()

	g.mu.Lock()
	distrust, rec, h := g.distrust[s.host], g.rec, g.hosts[s.host]
	down := h != nil && h.down
	g.mu.Unlock()
	if secure && distrust != "" && rec != nil {
		rec.Refused(s.host, port)
	}
	here := net.Conn(&early{conn, first})
	if mode == Off || (secure && distrust != "" && mode != Local) {
		g.tunnel(s, here)
		return
	}
	if secure {
		t, err := g.unwrap(s, here, protocols)
		if err != nil {
			return
		}
		here = t
	}
	if mode == Local || mode == Standby && down {
		g.local(s, here)
		return
	}
	began := time.Now()
	up, err := g.reach(s, protocols)
	if time.Since(began) > time.Second {
		s.since = began
	}
	if err != nil {
		if g.lose(s, err.Error()) {
			g.local(s, here)
		}
		return
	}
	g.pass(s, here, up)
}

// said returns when the gadget said what was just read, after waiting for it
// since began. What comes at once may have been there all the time that
// Afterlife was looking for the company. Impatient gadgets have called again
// by then, and said something else.
func (s *session) said(began, now time.Time) time.Time {
	if !s.since.IsZero() && now.Sub(began) < 20*time.Millisecond {
		return s.since
	}
	s.since = time.Time{}
	return now
}

// readFirst waits for the gadget to say something. Some protocols let the
// server speak first, so silence is an answer too.
func readFirst(conn net.Conn, have []byte, limit time.Duration) []byte {
	conn.SetReadDeadline(time.Now().Add(limit))
	defer conn.SetReadDeadline(time.Time{})
	buf := make([]byte, 16<<10)
	n, _ := conn.Read(buf)
	return append(have, buf[:n]...)
}

var hostHeader = regexp.MustCompile(`(?i)\r?\nhost:[ \t]*([^\r\n]+)`)

func webHost(first []byte) string {
	if wire.Sniff(first) != "http" {
		return ""
	}
	m := hostHeader.FindSubmatch(first)
	if m == nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(string(m[1])))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host
}

// begin works out whom the gadget wants to talk to.
func (g *Gadget) begin(conn net.Conn, name string, port int, secure bool) *session {
	g.mu.Lock()
	defer g.mu.Unlock()
	if name == g.r.net.Address().String() {
		name = "" // it was given our address instead of the company's
	}
	if name == "" && g.pack != nil && (g.mode == Local || g.replaced()) {
		// Afterlife itself told it where to connect: no name, just a number.
		for _, s := range g.pack.Servers {
			if _, err := netip.ParseAddr(s.Host); err == nil && s.Port == port {
				name = s.Host
			}
		}
	}
	if name == "" {
		now := time.Now()
		for i := len(g.leads) - 1; i >= 0 && name == ""; i-- {
			if l := g.leads[i]; l.port == port || l.port == 0 && now.Sub(l.at) < 5*time.Second {
				name = l.host
			}
		}
		if name == "" {
			name = g.owners[port]
		}
		if name == "" && g.pack != nil {
			for _, s := range g.pack.Servers {
				if s.Port == port {
					name = s.Host
				}
			}
		}
		if name == "" && len(g.leads) > 0 {
			name = g.leads[len(g.leads)-1].host
		}
	}
	g.owners[port] = name
	g.last++
	s := &session{id: g.last, host: name, port: port, tls: secure, conn: conn}
	g.sessions[s.id] = s
	g.watch(Event{Kind: "open", Conn: s.id, Host: s.host, Port: port, TLS: secure, Local: g.mode == Local})
	return s
}

func (g *Gadget) end(s *session) {
	g.mu.Lock()
	delete(g.sessions, s.id)
	if g.engine != nil {
		g.engine.Close(s.id)
	}
	g.watch(Event{Kind: "close", Conn: s.id, Host: s.host, Port: s.port, Local: s.local, Dropped: s.dropped})
	g.mu.Unlock()
}

// unwrap takes the encryption off, if the gadget lets us.
func (g *Gadget) unwrap(s *session, conn net.Conn, protocols []string) (net.Conn, error) {
	name := s.host
	if name == "" {
		name = "afterlife.local"
	}
	conf, err := g.r.certs.config(name, protocols)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(g.ctx, handshake)
	defer cancel()
	t := tls.Server(conn, conf)
	if err = t.HandshakeContext(ctx); err == nil {
		return t, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if hungUp(err) {
		g.suspect[s.host]++
	}
	if refusal(err) || g.suspect[s.host] >= 3 {
		g.distrust[s.host] = "it checks certificates"
		if g.rec != nil {
			g.rec.Refused(s.host, s.port)
		}
		g.watch(Event{Kind: "refused", Conn: s.id, Host: s.host, Port: s.port})
	}
	return nil, err
}

var errOurselves = errors.New("the name leads back to this computer; check the DNS server Afterlife asks")

// reach connects to the company.
func (g *Gadget) reach(s *session, protocols []string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(g.ctx, patience)
	defer cancel()
	if s.host == "" {
		return nil, errors.New("the gadget did not say whom it wants to reach")
	}
	c, err := g.dial(ctx, s.host, s.port)
	if err != nil || !s.tls {
		return c, err
	}
	conf := &tls.Config{
		ServerName: s.host, MinVersion: tls.VersionTLS10, CipherSuites: allCiphers, NextProtos: protocols,
		// Many companies use certificates only their own gadgets know. The
		// gadget did not check either, or it would not be talking to us.
		InsecureSkipVerify: true,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			g.mu.Lock()
			g.distrust[s.host] = "the company wants to see the gadget's own certificate"
			g.mu.Unlock()
			return &tls.Certificate{}, nil
		},
	}
	t := tls.Client(c, conf)
	if err := t.HandshakeContext(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return t, nil
}

// dial calls a server of the company. Big companies have several addresses for
// the same name, and one of them being down does not mean much.
func (g *Gadget) dial(ctx context.Context, host string, port int) (net.Conn, error) {
	all, err := lookup(ctx, g.r.net, host)
	if err != nil {
		return nil, err
	}
	all = all[:min(len(all), 3)]
	for i, ip := range all {
		switch {
		case ip == g.r.net.Address():
			err = errOurselves
			continue
		case homely(ip) || ip.IsUnspecified() || ip.IsMulticast():
			err = fmt.Errorf("%s is not on the internet", ip)
			continue
		}
		limit, _ := ctx.Deadline()
		try, cancel := context.WithTimeout(ctx, time.Until(limit)/time.Duration(len(all)-i))
		c, wrong := g.r.net.Dial(try, netip.AddrPortFrom(ip, uint16(port)).String())
		cancel()
		if wrong == nil {
			return c, nil
		}
		err = wrong
	}
	return nil, err
}

// tunnel passes everything on without looking at it.
func (g *Gadget) tunnel(s *session, conn net.Conn) {
	plain := *s
	plain.tls = false
	up, err := g.reach(&plain, nil)
	if err != nil {
		g.lose(s, err.Error())
		return
	}
	defer up.Close()
	g.reached(s.host)
	g.join(s, up)
	done := make(chan struct{}, 2)
	for _, way := range [][2]net.Conn{{conn, up}, {up, conn}} {
		go func() {
			buf := make([]byte, 16<<10)
			for {
				n, err := way[0].Read(buf)
				if n > 0 {
					if _, err := way[1].Write(buf[:n]); err != nil {
						break
					}
				}
				if err != nil {
					break
				}
			}
			way[0].Close()
			way[1].Close()
			done <- struct{}{}
		}()
	}
	<-done
	<-done
}

func (g *Gadget) join(s *session, up net.Conn) {
	g.mu.Lock()
	defer g.mu.Unlock()
	s.up = up
	if s.dropped || g.ctx.Err() != nil {
		up.Close()
	}
}

// pass carries messages between the gadget and its company, and writes them
// down if somebody asked for that.
func (g *Gadget) pass(s *session, conn, up net.Conn) {
	defer up.Close()
	g.join(s, up)
	g.mu.Lock()
	rec, n := g.rec, 0
	g.attend(s) // it listens, to know the gadget when the day comes
	g.mu.Unlock()
	if rec != nil {
		n = rec.Open(s.host, s.port, s.tls)
	}
	edit := &editor{g: g}
	done := make(chan string, 2)
	go func() {
		buf := make([]byte, 16<<10)
		for {
			began := time.Now()
			conn.SetReadDeadline(began.Add(silence))
			k, err := conn.Read(buf)
			if k > 0 {
				b := bytes.Clone(buf[:k])
				if rec != nil {
					rec.Said(n, record.Up, b)
				}
				edit.up(b)
				g.listen(s, b, s.said(began, time.Now()))
				if _, err := up.Write(b); err != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		done <- "gadget"
		up.Close()
	}()
	go func() {
		buf := make([]byte, 16<<10)
		for {
			k, err := up.Read(buf)
			if k > 0 {
				b := bytes.Clone(buf[:k])
				if rec != nil {
					rec.Said(n, record.Down, b)
				}
				g.watch(Event{Kind: "down", Conn: s.id, Host: s.host, Port: s.port, Data: b})
				g.hear(s, b)
				if b = edit.down(b); len(b) > 0 {
					if _, err := conn.Write(b); err != nil {
						break
					}
				}
			}
			if err != nil {
				if b := edit.rest(); len(b) > 0 {
					conn.Write(b)
				}
				break
			}
		}
		done <- "company"
		conn.Close()
	}()
	by := <-done
	<-done
	g.finish(s, by)
	if rec != nil {
		rec.Closed(n, by)
	}
}

// listen shows the engine what the gadget says to its company.
func (g *Gadget) listen(s *session, b []byte, said time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	g.visits.note(now, false)
	g.watch(Event{Kind: "up", Conn: s.id, Host: s.host, Port: s.port, Data: b})
	if g.engine == nil {
		return
	}
	if s.witness != nil {
		s.witness.talk.Feed(wire.Up, b, now)
	}
	out, _ := g.engine.Late(s.id, b, said, now) // what the company should say now
	g.expect(s, out)
	g.wake() // and what it should say in a while
}

// serverName finds a connection's server in the pack.
func (g *Gadget) serverName(s *session) string {
	byPort := ""
	for name, v := range g.pack.Servers {
		if v.Port == s.port && v.Host == s.host {
			return name
		}
		if v.Port == s.port {
			byPort = name
		}
	}
	return byPort
}

// local answers the gadget in the company's place.
func (g *Gadget) local(s *session, conn net.Conn) {
	g.mu.Lock()
	if g.engine == nil {
		g.mu.Unlock()
		return
	}
	s.local = true
	err := g.engine.Open(s.id, g.serverName(s))
	if err != nil {
		g.watch(Event{Kind: "unknown", Conn: s.id, Host: s.host, Port: s.port, Name: "a connection to " + s.host + " on port " + strconv.Itoa(s.port), Local: true})
		g.mu.Unlock()
		return
	}
	s.out = make(chan []byte, 64)
	g.mu.Unlock()
	written := make(chan struct{})
	go func() {
		defer close(written)
		for b := range s.out {
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if _, err := conn.Write(b); err != nil {
				break
			}
		}
		conn.Close()
		for range s.out { // let nobody wait for a dead connection
		}
	}()
	buf := make([]byte, 16<<10)
	for {
		began := time.Now()
		conn.SetReadDeadline(began.Add(silence))
		n, err := conn.Read(buf)
		if n > 0 {
			b := bytes.Clone(buf[:n])
			now := time.Now()
			said := s.said(began, now)
			g.mu.Lock()
			g.visits.note(now, true)
			g.watch(Event{Kind: "up", Conn: s.id, Host: s.host, Port: s.port, Data: b, Local: true})
			out, bad := g.engine.Late(s.id, b, said, now)
			if len(out) > 0 {
				s.since = time.Time{} // from now on, it answers Afterlife
			}
			g.send(out)
			g.mu.Unlock()
			g.wake()
			if bad != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	g.mu.Lock()
	g.hangUp(s)
	g.mu.Unlock()
	<-written
}

// hangUp ends a local connection once everything is written. The lock is held.
func (g *Gadget) hangUp(s *session) {
	if !s.ending {
		s.ending = true
		close(s.out)
	}
}

// send delivers what the engine wants to say. The lock is held.
func (g *Gadget) send(out []engine.Out) {
	for _, o := range out {
		s := g.sessions[o.Conn]
		if s == nil || s.ending {
			continue
		}
		if !s.local {
			g.expect(s, []engine.Out{o}) // the company has to say it
			continue
		}
		if len(o.Data) > 0 {
			g.watch(Event{Kind: "down", Conn: s.id, Host: s.host, Port: s.port, Data: o.Data, Local: true, Name: o.Name})
			select {
			case s.out <- o.Data:
			default:
				g.hangUp(s) // it stopped reading long ago
				continue
			}
		}
		if o.Close {
			g.hangUp(s)
		}
	}
}
