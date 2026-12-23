package pretend

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	crand "crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Listener opens ports: a pretend data center, or the real machine.
type Listener interface {
	Listen(port int) (net.Listener, error)
}

// Company is a pretend maker of gadgets: its servers and its phone app.
type Company struct {
	Spec *Spec
	IP   string // where its main server lives, for answers that give a number

	mu       sync.Mutex
	accounts map[string]*account
	r        *rand.Rand
	count    int
	conns    map[net.Conn]struct{}
	doors    []net.Listener
	watch    func()
	fate     string // how it ended, if anything is left of it
}

type account struct {
	id, key, token string
	want, told     map[string]string
	fresh          []string // changes a polling gadget has not collected yet
	wake           chan struct{}
	push           func(values) error
	seen           time.Time
	turn           int // counts the questions of a polling gadget
}

// NewCompany founds one.
func NewCompany(s *Spec, ip string) *Company {
	return &Company{
		Spec: s, IP: ip, accounts: map[string]*account{}, conns: map[net.Conn]struct{}{},
		r: rand.New(rand.NewPCG(s.Seed, 77)), count: 100 + int(s.Shuffle%900),
	}
}

// Sell registers a gadget that left the factory.
func (c *Company) Sell(g *Gadget) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.accounts[g.ID] = &account{id: g.ID, key: g.Key, want: g.State(), told: g.State(), wake: make(chan struct{}, 1)}
}

// Seen says when a gadget was last in touch, and what the app shows for it.
func (c *Company) Seen(id string) (time.Time, map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if a := c.accounts[id]; a != nil {
		return a.seen, maps.Clone(a.told)
	}
	return time.Time{}, nil
}

// Connected reports whether the app would show a gadget as online.
func (c *Company) Connected(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.accounts[id]
	if a == nil {
		return false
	}
	if c.Spec.Wire == "poll" {
		return time.Since(a.seen) < 3*c.Spec.Every+2*time.Second
	}
	return a.push != nil
}

// Watch calls f whenever the app would show something new.
func (c *Company) Watch(f func()) {
	c.mu.Lock()
	c.watch = f
	c.mu.Unlock()
}

// Set is the owner pressing something in the company's phone app.
func (c *Company) Set(id, control, value string) error {
	c.mu.Lock()
	a := c.accounts[id]
	if a == nil {
		c.mu.Unlock()
		return errors.New("the app does not know this gadget")
	}
	if len(c.doors) == 0 || c.fate != "" {
		c.mu.Unlock()
		return errors.New("the app cannot reach the company")
	}
	a.want[control] = value
	a.fresh = append(slices.DeleteFunc(a.fresh, func(s string) bool { return s == control }), control)
	push := a.push
	v := values{control: value}
	if c.Spec.Full || c.Spec.Style == "binary" && !c.Spec.Frame.TLV {
		v = values(maps.Clone(a.want))
	}
	c.mu.Unlock()
	if c.Spec.Wire == "poll" {
		select {
		case a.wake <- struct{}{}:
		default:
		}
		return nil
	}
	if push == nil {
		return errors.New("the gadget is offline")
	}
	return push(v)
}

// Start opens the company's servers.
func (c *Company) Start(where Listener) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	open := func(port int, secure, web bool, serve func(net.Conn)) error {
		l, err := where.Listen(port)
		if err != nil {
			return err
		}
		c.doors = append(c.doors, l)
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				if secure {
					conn = tls.Server(conn, &tls.Config{GetCertificate: certificate})
				}
				c.mu.Lock()
				c.conns[conn] = struct{}{}
				fate := c.fate
				c.mu.Unlock()
				go func() {
					defer func() {
						conn.Close()
						c.mu.Lock()
						delete(c.conns, conn)
						c.mu.Unlock()
					}()
					if fate != "" {
						c.ghost(conn, fate, web)
					} else {
						serve(conn)
					}
				}()
			}
		}()
		return nil
	}
	s := c.Spec
	main, web := c.stream, s.Wire == "poll" || s.Wire == "websocket"
	if web {
		main = c.web
	}
	if err := open(s.Port, s.TLS, web, main); err != nil {
		return err
	}
	if b := s.Boot; b != nil && b.Port != s.Port {
		return open(b.Port, b.TLS, true, c.web)
	}
	return nil
}

// Stop shuts the servers down.
func (c *Company) Stop() {
	c.mu.Lock()
	doors, conns := c.doors, slices.Collect(maps.Keys(c.conns))
	c.doors = nil
	c.mu.Unlock()
	for _, d := range doors {
		d.Close()
	}
	for _, conn := range conns {
		conn.Close()
	}
}

func (c *Company) think() {
	c.mu.Lock()
	d := time.Duration(20+c.r.IntN(100)) * time.Millisecond
	c.mu.Unlock()
	time.Sleep(d)
}

// answer fills in the fixed fields of a message.
func (c *Company) answer(kind string, a *account, seq string, n int) values {
	s, v := c.Spec, values{}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range s.contents(kind) {
		switch m {
		case "id":
			v[m] = a.id
		case "seq":
			v[m] = seq
		case "stamp":
			v[m] = s.stamp(time.Now())
		case "token":
			v[m] = a.token
		case "code":
			v[m] = "0"
		}
	}
	if s.Style == "binary" && s.Stamp != "" && (kind == "welcome" || kind == "pong") {
		v["stamp"] = s.stamp(time.Now())
	}
	if s.Noise && kind != "set" && kind != "beat" {
		v["load"], v["trace"] = strconv.Itoa(c.r.IntN(100)), letters(c.r, "0123456789abcdef", 12)
	}
	if s.Nonce != "" && kind == "set" {
		v["nonce"] = letters(c.r, "0123456789abcdef", 32)
		if h := v["nonce"]; s.Nonce == "uuid" {
			v["nonce"] = h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-a" + h[17:20] + "-" + h[20:]
		}
	}
	v["#id"], v["#seq"] = a.id, seq
	if !s.Echo || kind == "set" || kind == "beat" {
		v["#seq"] = "0"
		if s.bit(6) {
			v["#seq"] = strconv.Itoa(n & 0x7f)
		}
	}
	return v
}

// commandNumber numbers a message the company starts itself.
func (c *Company) commandNumber(n *int) string {
	switch c.Spec.PushID {
	case "count":
		if c.Spec.bit(7) {
			*n++
			return strconv.Itoa(*n)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.count++
		return strconv.Itoa(c.count)
	case "ms":
		return strconv.FormatInt(time.Now().UnixMilli(), 10)
	}
	return ""
}

func (c *Company) login(id, key string) (*account, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.accounts[id]
	if a == nil || !strings.HasPrefix(a.key, key) || key == "" {
		return nil, fmt.Errorf("unknown gadget %q", id)
	}
	if a.token == "" || c.Spec.Boot == nil || !c.Spec.Boot.Token {
		a.token = letters(c.r, "0123456789abcdefghijklmnopqrstuvwxyzABCDEF", 24)
	}
	return a, nil
}

// heard records a state report.
func (c *Company) heard(a *account, v values) {
	c.mu.Lock()
	a.seen = time.Now()
	for _, k := range controlKeys {
		if t := v[k]; t != "" && a.told[k] != t {
			a.told[k] = t
			if !slices.Contains(a.fresh, k) {
				a.want[k] = t // someone pressed the button on the gadget
			}
		}
	}
	f := c.watch
	c.mu.Unlock()
	if f != nil {
		f()
	}
}

// stream serves a gadget on a connection that stays open.
func (c *Company) stream(conn net.Conn) {
	s := c.Spec
	l := &link{spec: s, conn: conn, r: bufio.NewReader(conn)}
	var a *account
	if s.Wire == "mqtt" {
		var err error
		if a, err = c.openMQTT(l); err != nil {
			return
		}
	} else {
		l.idLen, l.secret = c.customer()
	}
	c.talk(l, a)
}

func (c *Company) talk(l *link, a *account) {
	s := c.Spec
	var mine atomic.Pointer[account] // whose connection this is, once it has logged in
	number, sent := 0, 0
	var mu sync.Mutex
	say := func(kind string, v values) error {
		mu.Lock()
		sent++
		mu.Unlock()
		return l.send(kind, v)
	}
	push := func(v values) error {
		mu.Lock()
		seq, n := c.commandNumber(&number), sent+1
		mu.Unlock()
		a := mine.Load()
		m := c.answer("set", a, seq, n)
		maps.Copy(m, v)
		c.mu.Lock()
		a.fresh = nil
		c.mu.Unlock()
		return say("set", m)
	}
	attach := func() {
		c.mu.Lock()
		a.push = push
		a.seen = time.Now()
		l.secret = a.key
		c.mu.Unlock()
	}
	defer func() {
		c.mu.Lock()
		if a := mine.Load(); a != nil {
			a.push = nil
		}
		c.mu.Unlock()
	}()
	if a != nil {
		mine.Store(a)
		attach()
	}
	stop := make(chan struct{})
	defer close(stop)
	if s.PingBy == "company" {
		go func() {
			t := time.NewTicker(s.Every)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					if a := mine.Load(); a != nil {
						mu.Lock()
						n := sent + 1
						mu.Unlock()
						say("beat", c.answer("beat", a, "", n))
					}
				}
			}
		}()
	}
	for {
		kind, v, err := l.recv()
		if err != nil {
			return
		}
		if kind == "" && s.VerbKey == "" && v["secret"] != "" {
			kind = "hello"
		}
		seq := v["seq"]
		if s.Wire == "frames" && s.Frame.Seq > 0 {
			seq = v["#seq"]
		}
		reply := func(k string) {
			c.think()
			mu.Lock()
			n := sent + 1
			mu.Unlock()
			say(k, c.answer(k, a, seq, n))
		}
		if kind == "hello" {
			id := v["id"]
			if id == "" {
				id = v["#id"]
			}
			if a == nil || s.Wire != "mqtt" {
				if a, err = c.login(id, v["secret"]); err != nil {
					return
				}
				mine.Store(a)
				attach()
			}
			if s.Welcome {
				reply("welcome")
			}
			if s.Sync {
				c.think()
				c.mu.Lock()
				want := values(maps.Clone(a.want))
				c.mu.Unlock()
				push(want)
			}
			continue
		}
		if a == nil {
			return // it has to log in first
		}
		if s.Token && slices.Contains(s.contents(kind), "token") && v["token"] != a.token {
			return
		}
		switch kind {
		case "state":
			c.heard(a, v)
			if s.Acks {
				reply("noted")
			}
		case "ping":
			reply("pong")
		}
	}
}

func (c *Company) openMQTT(l *link) (*account, error) {
	s := c.Spec
	var talk wire.Talk
	var queue []*wire.Packet
	read := func() (*wire.Packet, error) {
		for len(queue) == 0 {
			buf := make([]byte, 4096)
			n, err := l.r.Read(buf)
			if err != nil {
				return nil, err
			}
			ms, err := talk.Feed(wire.Up, buf[:n], time.Now())
			if err != nil {
				return nil, err
			}
			for _, m := range ms {
				queue = append(queue, m.Packet)
			}
		}
		p := queue[0]
		queue = queue[1:]
		return p, nil
	}
	p, err := read()
	if err != nil || p.Type != wire.Connect {
		return nil, errors.New("not a login")
	}
	a, err := c.login(p.User, p.Pass)
	if err != nil {
		return nil, err
	}
	l.write((&wire.Packet{Type: wire.Connack}).Bytes())
	l.topic = func(kind string) string { return s.Topic("down", kind, a.id) }
	l.next = func() (string, []byte, error) {
		for {
			p, err := read()
			if err != nil {
				return "", nil, err
			}
			l.mu.Lock()
			switch p.Type {
			case wire.Pingreq:
				l.write((&wire.Packet{Type: wire.Pingresp}).Bytes())
			case wire.Subscribe:
				l.write((&wire.Packet{Type: wire.Suback, ID: p.ID, Codes: p.Asked}).Bytes())
			}
			l.mu.Unlock()
			if p.Type == wire.Publish {
				kind := ""
				if s.VerbPath {
					kind = s.kindOf(p.Topic[strings.LastIndexByte(p.Topic, '/')+1:])
				}
				return kind, p.Body, nil
			}
		}
	}
	return a, nil
}

// web serves HTTP: the first call some gadgets make, polling, and the start
// of a WebSocket.
func (c *Company) web(conn net.Conn) {
	s := c.Spec
	r := bufio.NewReader(conn)
	for {
		req, err := http.ReadRequest(r)
		if err != nil {
			return
		}
		body, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
		if err != nil {
			return
		}
		host := canonicalHost(req)
		switch {
		case s.Boot != nil && host == s.Boot.Host && req.URL.Path == s.Boot.Path:
			c.think()
			c.respond(conn, 200, c.bootAnswer(req, body))
		case s.Wire == "websocket" && req.Header.Get("Upgrade") != "":
			id := ""
			c.mu.Lock()
			for _, a := range c.accounts {
				if req.URL.Path == fill(s.Path, a.id) {
					id = a.id
				}
			}
			c.mu.Unlock()
			if id == "" {
				c.respond(conn, 404, nil)
				return
			}
			fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", wire.WSAccept(req.Header.Get("Sec-WebSocket-Key")))
			l := &link{spec: s, conn: conn, r: r}
			_, l.secret = c.customer()
			l.webSocket()
			c.talk(l, nil)
			return
		case s.Wire == "poll":
			out, code := c.polled(req, body)
			c.respond(conn, code, out)
			if code != 200 {
				return
			}
		default:
			c.respond(conn, 404, nil)
			return
		}
		if s.bit(8) {
			return // this company closes after every answer
		}
	}
}

// customer gives the length of the company's serial numbers, and one
// customer's secret. Companies that encrypt or sign only ever have one here.
func (c *Company) customer() (int, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.accounts {
		return len(a.id), a.key
	}
	return 0, ""
}

// respond writes an answer with this company's own set of headers.
func (c *Company) respond(conn net.Conn, code int, body []byte) {
	s := c.Spec
	var b bytes.Buffer
	fmt.Fprintf(&b, "HTTP/1.1 %d %s\r\n", code, http.StatusText(code))
	if s.bit(9) {
		b.WriteString("Server: nginx/1.18.0\r\n")
	}
	fmt.Fprintf(&b, "Date: %s\r\n", time.Now().Add(s.Drift).UTC().Format(http.TimeFormat))
	b.WriteString("Content-Type: application/json\r\n")
	if s.bit(10) {
		c.mu.Lock()
		fmt.Fprintf(&b, "X-Request-Id: %s\r\n", letters(c.r, "0123456789abcdef", 32))
		c.mu.Unlock()
	}
	if s.bit(8) {
		b.WriteString("Connection: close\r\n")
	}
	if s.bit(11) && len(body) > 4 {
		half := len(body) / 2
		fmt.Fprintf(&b, "Transfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n%x\r\n%s\r\n0\r\n\r\n", half, body[:half], len(body)-half, body[half:])
	} else {
		fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	conn.Write(b.Bytes())
}

func (c *Company) bootAnswer(req *http.Request, body []byte) []byte {
	s := c.Spec
	id := req.URL.Query().Get(s.Keys["id"])
	if s.Boot.Post {
		flat := map[string]string{}
		flatten(body, "", flat)
		id = flat[s.Keys["id"]]
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.accounts[id]
	if a == nil {
		return []byte(`{"code":404}`)
	}
	host := s.Host
	if s.Boot.GivesIP {
		host = c.IP
	}
	items := []item{{key: "code", text: "0"}, {key: "host", text: host, quoted: true}, {key: "port", text: strconv.Itoa(s.Port)}}
	if s.Boot.Token {
		a.token = letters(c.r, "0123456789abcdef", 32)
		items = append(items, item{key: "token", text: a.token, quoted: true})
	}
	return s.json(items)
}

// polled answers one question of a gadget that asks again and again.
func (c *Company) polled(req *http.Request, body []byte) ([]byte, int) {
	s := c.Spec
	_, secret := c.customer()
	kind, v, err := s.decode(body, secret)
	if err != nil {
		return nil, 400
	}
	if s.VerbPath {
		kind = s.kindOf(req.URL.Path[strings.LastIndexByte(req.URL.Path, '/')+1:])
	}
	var a *account
	c.mu.Lock()
	for _, x := range c.accounts {
		path := fill(s.Path, x.id)
		if s.VerbPath {
			path += "/" + s.Words[kind]
		}
		if path == req.URL.Path && (v["id"] == "" || v["id"] == x.id) {
			a = x
		}
	}
	c.mu.Unlock()
	if a == nil {
		return nil, 404
	}
	say := func(k string, more values) []byte {
		m := c.answer(k, a, v["seq"], 0)
		maps.Copy(m, more)
		return s.encode(k, m, a.key)
	}
	if kind == "hello" {
		if a, err = c.login(a.id, v["secret"]); err != nil {
			return nil, 403
		}
		c.think()
		return say("welcome", nil), 200
	}
	if s.Token && v["token"] != a.token && req.Header.Get("Authorization") != "Bearer "+a.token {
		return nil, 401
	}
	c.heard(a, v)
	c.mu.Lock()
	a.turn++
	turn := a.turn
	c.mu.Unlock()
	take := func() values {
		c.mu.Lock()
		defer c.mu.Unlock()
		if a.turn != turn { // it has hung up and asked again since
			select {
			case a.wake <- struct{}{}:
			default:
			}
			return nil
		}
		if len(a.fresh) == 0 {
			return nil
		}
		out := values{}
		for _, k := range a.fresh {
			out[k] = a.want[k]
		}
		if s.Full {
			out = values(maps.Clone(a.want))
		}
		a.fresh = nil
		return out
	}
	switch s.Poll {
	case "level":
		c.think()
		c.mu.Lock()
		want := values(maps.Clone(a.want))
		a.fresh = nil
		c.mu.Unlock()
		return say("set", want), 200
	case "hold":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for {
			if m := take(); m != nil {
				c.think()
				return say("set", m), 200
			}
			c.mu.Lock()
			old := a.turn != turn
			c.mu.Unlock()
			if old {
				break
			}
			select {
			case <-a.wake:
				continue
			case <-ctx.Done():
			}
			break
		}
	default:
		if m := take(); m != nil {
			c.think()
			return say("set", m), 200
		}
		c.think()
	}
	if s.Shifty {
		return say("none", nil), 200
	}
	return say("noted", nil), 200
}

// The pretend industry's own certificate authority.
var authority = sync.OnceValue(func() *tls.Certificate {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	t := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Pretend Certificates Inc."},
		NotBefore: time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2049, 1, 1, 0, 0, 0, 0, time.UTC),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, _ := x509.CreateCertificate(crand.Reader, t, t, &key.PublicKey, key)
	leaf, _ := x509.ParseCertificate(der)
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
})

// Roots is what a careful pretend gadget trusts.
func Roots() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(authority().Leaf)
	return p
}

var (
	certMu sync.Mutex
	certs  = map[string]*tls.Certificate{}
)

func certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := hello.ServerName
	if name == "" {
		name = "server.example"
	}
	certMu.Lock()
	defer certMu.Unlock()
	if c := certs[name]; c != nil {
		return c, nil
	}
	ca := authority()
	key, err := ecdsa.GenerateKey(elliptic.P256(), crand.Reader)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: ca.Leaf.NotBefore, NotAfter: ca.Leaf.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(crand.Reader, t, ca.Leaf, &key.PublicKey, ca.PrivateKey)
	if err != nil {
		return nil, err
	}
	c := &tls.Certificate{Certificate: [][]byte{der, ca.Certificate[0]}, PrivateKey: key}
	certs[name] = c
	return c, nil
}
