package pretend

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Gadget is one pretend plug or bulb, running firmware that only knows how to
// talk to the company that sold it.
type Gadget struct {
	Spec *Spec
	ID   string
	Key  string

	net   Network
	roots *x509.CertPool
	press chan [2]string // a control and its new value
	plug  chan struct{}

	mu      sync.Mutex
	state   map[string]string
	online  bool
	trouble string
	logins  int
	obeyed  int
	seq     int
	last    string // what identified the last command
	watch   func()
}

// NewGadget takes one out of the box.
func NewGadget(s *Spec, id, key string, n Network) *Gadget {
	g := &Gadget{Spec: s, ID: id, Key: key, net: n, roots: Roots(), press: make(chan [2]string, 8), plug: make(chan struct{}, 1), state: map[string]string{"power": "off"}, seq: 1}
	if s.Bright != nil {
		g.state["brightness"] = "100"
	}
	if s.Temp != nil {
		g.state["temperature"] = "50"
	}
	if s.Color != "" {
		g.state["color"] = "#ffffff"
	}
	return g
}

// Preset says how somebody left the gadget. Call it before Run.
func (g *Gadget) Preset(state map[string]string) {
	g.mu.Lock()
	maps.Copy(g.state, state)
	g.mu.Unlock()
}

// Watch calls f whenever something visible changes.
func (g *Gadget) Watch(f func()) {
	g.mu.Lock()
	g.watch = f
	g.mu.Unlock()
}

func (g *Gadget) changed() {
	g.mu.Lock()
	f := g.watch
	g.mu.Unlock()
	if f != nil {
		f()
	}
}

// State is what the gadget is physically doing.
func (g *Gadget) State() map[string]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return maps.Clone(g.state)
}

// Online reports whether its light says "connected".
func (g *Gadget) Online() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.online
}

// Trouble is the last thing it complained about.
func (g *Gadget) Trouble() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.trouble
}

// Logins counts how often it has connected.
func (g *Gadget) Logins() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.logins
}

// Press pushes the button on the gadget itself.
func (g *Gadget) Press() { g.Tell("power", "") }

// Tell changes the gadget past its company, as many apps do when the phone is
// in the same Wi-Fi. Without a value, it switches the power over.
func (g *Gadget) Tell(control, value string) {
	select {
	case g.press <- [2]string{control, value}:
	default:
	}
}

// Replug pulls the plug and puts it back in. The gadget starts afresh, but
// remembers whether it was on.
func (g *Gadget) Replug() {
	select {
	case g.plug <- struct{}{}:
	default:
	}
}

func (g *Gadget) byHand(control, value string) {
	g.mu.Lock()
	if value == "" {
		value = "on"
		if g.state["power"] == "on" {
			value = "off"
		}
	}
	g.state[control] = value
	g.mu.Unlock()
	g.changed()
}

// Run plugs it in. It keeps trying to reach its company until ctx ends.
func (g *Gadget) Run(ctx context.Context) {
	wait := 2 * time.Second
	for ctx.Err() == nil {
		began := time.Now()
		power, off := context.WithCancel(ctx)
		over := make(chan struct{})
		go func() {
			select {
			case <-g.plug:
				off()
			case <-over:
			}
		}()
		err := g.session(power)
		close(over)
		if power.Err() != nil && ctx.Err() == nil {
			err, wait = errors.New("somebody pulled the plug"), 2*time.Second
		}
		off()
		if ctx.Err() != nil {
			break
		}
		g.mu.Lock()
		g.online = false
		if err != nil {
			g.trouble = err.Error()
		}
		g.mu.Unlock()
		g.changed()
		if time.Since(began) > 30*time.Second {
			wait = 2 * time.Second
		}
		for deadline := time.After(wait); ; {
			select {
			case <-ctx.Done():
				return
			case p := <-g.press: // the button works even without the internet
				g.byHand(p[0], p[1])
				continue
			case <-deadline:
			}
			break
		}
		wait = min(wait*2, 16*time.Second)
	}
	g.mu.Lock()
	g.online = false
	g.mu.Unlock()
	g.changed()
}

func (g *Gadget) connected() {
	g.mu.Lock()
	was := g.online
	g.online = true
	if !was {
		g.logins++
	}
	g.mu.Unlock()
	if !was {
		g.changed()
	}
}

func (g *Gadget) dial(ctx context.Context, host string, port int, secure bool) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ip, err := netip.ParseAddr(host)
	if err != nil {
		if ip, err = g.net.Lookup(ctx, host); err != nil {
			return nil, err
		}
	}
	c, err := g.net.Dial(ctx, netip.AddrPortFrom(ip, uint16(port)).String())
	if err != nil || !secure {
		return c, err
	}
	conf := &tls.Config{ServerName: host, MaxVersion: tls.VersionTLS12}
	if g.Spec.ChecksCert {
		conf.RootCAs = g.roots
	} else {
		conf.InsecureSkipVerify = true // as so many real gadgets do
	}
	t := tls.Client(c, conf)
	if err := t.HandshakeContext(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return t, nil
}

// next returns a new message number.
func (g *Gadget) next() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seq++
	if g.Spec.Wire == "frames" && g.Spec.Frame.Seq == 1 {
		g.seq &= 0x7f
	}
	return strconv.Itoa(g.seq)
}

func (g *Gadget) message(kind, token, seq string) values {
	v := values{}
	for _, m := range g.Spec.contents(kind) {
		switch m {
		case "id":
			v[m] = g.ID
		case "seq":
			v[m] = seq
		case "token":
			v[m] = token
		case "code":
			v[m] = "0"
		}
	}
	v["#seq"], v["#id"] = seq, g.ID
	switch kind {
	case "hello":
		v["secret"], v["fw"] = g.Key, "1.4."+strconv.Itoa(len(g.ID))
	case "state":
		maps.Copy(v, g.State())
		v["rssi"] = strconv.Itoa(-40 - time.Now().Second()%25)
		v["up"] = strconv.Itoa(int(time.Now().Unix() % 100000))
	}
	return v
}

// check is what firmware does with every message before believing it.
func (g *Gadget) check(kind string, v values, seq string) error {
	s := g.Spec
	for _, k := range []string{"id", "#id"} {
		if id, ok := v[k]; ok && id != g.ID {
			return fmt.Errorf("a message is for %s, not for me", id)
		}
	}
	if t, ok := v["stamp"]; ok && !s.stampOK(t, time.Now()) {
		return fmt.Errorf("a message is dated %s", t)
	}
	if c, ok := v["code"]; ok && c != "0" {
		return fmt.Errorf("the server answered with error %s", c)
	}
	if seq != "" && s.Echo {
		inBody, inWrap := v["seq"], v["#seq"]
		if slices.Contains(s.contents(kind), "seq") && s.Style != "binary" && inBody != seq || s.Wire == "frames" && s.Frame.Seq > 0 && inWrap != seq {
			return fmt.Errorf("an answer has number %q instead of %q", inBody+inWrap, seq)
		}
	}
	if s.Signed && (v["sign"] == "" || v["sign"] != v["#sum"]) {
		return errors.New("a message is not signed properly")
	}
	return nil
}

func hasControl(v values) bool {
	for _, c := range controlKeys {
		if v[c] != "" {
			return true
		}
	}
	return false
}

// obey applies a command.
func (g *Gadget) obey(v values) {
	g.mu.Lock()
	if mark := v["nonce"] + v["seq"]; g.Spec.Once && mark != "" && g.Spec.Wire != "poll" {
		if mark == g.last {
			g.trouble = "I have seen this command before"
			g.mu.Unlock()
			return
		}
		g.last = mark
	}
	different := false
	for _, c := range controlKeys {
		if t := v[c]; t != "" && g.state[c] != "" && g.state[c] != t {
			g.state[c] = t
			different = true
		}
	}
	g.obeyed++
	g.mu.Unlock()
	if different {
		g.changed()
	}
}

// Obeyed counts the commands it accepted.
func (g *Gadget) Obeyed() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.obeyed
}

func (g *Gadget) session(ctx context.Context) error {
	s := g.Spec
	g.mu.Lock()
	g.last = ""
	g.mu.Unlock()
	host, port, token := s.Host, s.Port, ""
	if s.Boot != nil {
		var err error
		if host, port, token, err = g.boot(ctx); err != nil {
			return fmt.Errorf("asking where to connect: %w", err)
		}
	}
	if s.Wire == "poll" {
		return g.poll(ctx, host, port, token)
	}
	conn, err := g.dial(ctx, host, port, s.TLS)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	l := &link{spec: s, secret: g.Key, idLen: len(g.ID), conn: conn, r: bufio.NewReader(conn), gadget: true}
	conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	pings := make(chan struct{}, 8)
	switch s.Wire {
	case "websocket":
		if err := g.openWebSocket(l, host); err != nil {
			return err
		}
	case "mqtt":
		if err := g.openMQTT(l, pings); err != nil {
			return err
		}
	}
	conn.SetReadDeadline(time.Time{})
	return g.live(ctx, l, token, pings)
}

type incoming struct {
	kind string
	v    values
	err  error
}

// live is the main loop on a connection that stays open.
func (g *Gadget) live(ctx context.Context, l *link, token string, pings chan struct{}) error {
	s := g.Spec
	in := make(chan incoming)
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			kind, v, err := l.recv()
			select {
			case in <- incoming{kind, v, err}:
			case <-done:
				return
			}
			var soft badMessage
			if err != nil && !errors.As(err, &soft) {
				return
			}
		}
	}()

	type wait struct {
		seq   string
		until time.Time
	}
	waiting := map[string]wait{}
	ask := func(kind, answer string, expect bool) error {
		seq := ""
		numbered := s.Echo || s.Wire == "frames" && s.Frame.Seq > 0
		if numbered {
			seq = g.next()
		}
		if err := l.send(kind, g.message(kind, token, seq)); err != nil {
			return err
		}
		if expect {
			if !s.Echo {
				seq = ""
			}
			waiting[answer] = wait{seq, time.Now().Add(10 * time.Second)}
		}
		return nil
	}
	welcomed := !s.Welcome
	if s.Wire != "mqtt" || s.Welcome {
		if err := ask("hello", "welcome", s.Welcome); err != nil {
			return err
		}
	}
	report := func() error { return ask("state", "noted", s.Acks) }
	if welcomed {
		g.connected()
		if err := report(); err != nil {
			return err
		}
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	nextPing, heard, wrong := time.Now().Add(s.Every), time.Now(), 0
	var pong time.Time
	complain := func(err error) error {
		wrong++
		g.mu.Lock()
		g.trouble = err.Error()
		g.mu.Unlock()
		if wrong >= 3 {
			return err
		}
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pings:
			pong = time.Time{}
		case p := <-g.press:
			g.byHand(p[0], p[1])
			if welcomed {
				if err := report(); err != nil {
					return err
				}
			}
		case now := <-tick.C:
			for what, w := range waiting {
				if now.After(w.until) {
					return fmt.Errorf("the server did not answer (%s)", what)
				}
			}
			if !pong.IsZero() && now.After(pong) {
				return errors.New("the server stopped answering")
			}
			if s.PingBy == "company" && now.Sub(heard) > 3*s.Every {
				return errors.New("the server went quiet")
			}
			if now.After(nextPing) && welcomed {
				nextPing = now.Add(s.Every)
				if s.Wire == "mqtt" {
					l.mu.Lock()
					err := l.write((&wire.Packet{Type: wire.Pingreq}).Bytes())
					l.mu.Unlock()
					if err != nil {
						return err
					}
					pong = now.Add(10 * time.Second)
				}
				if s.PingBy == "gadget" {
					if err := ask("ping", "pong", true); err != nil {
						return err
					}
				}
			}
		case m := <-in:
			var soft badMessage
			if m.err != nil && !errors.As(m.err, &soft) {
				return m.err
			}
			if m.err != nil {
				if err := complain(m.err); err != nil {
					return err
				}
				continue
			}
			kind := m.kind
			if kind == "" { // it does not say what it is
				switch {
				case hasControl(m.v):
					kind = "set"
				case len(waiting) > 0:
					for _, what := range []string{"welcome", "pong", "noted"} {
						if w, ok := waiting[what]; ok && (w.seq == "" || m.v["seq"] == "" || m.v["seq"] == w.seq) {
							kind = what
							break
						}
					}
				}
			}
			switch kind {
			case "welcome", "pong", "noted":
				w, expected := waiting[kind]
				if !expected {
					continue
				}
				if err := g.check(kind, m.v, w.seq); err != nil {
					if err := complain(err); err != nil {
						return err
					}
					continue
				}
				delete(waiting, kind)
				if kind == "welcome" {
					welcomed = true
					if t := m.v["token"]; t != "" {
						token = t
					} else if s.Token && token == "" {
						return errors.New("the server gave me no token")
					}
					g.connected()
					if err := report(); err != nil {
						return err
					}
				}
			case "beat":
				if err := g.check(kind, m.v, ""); err != nil {
					if err := complain(err); err != nil {
						return err
					}
					continue
				}
				heard = time.Now()
				if err := l.send("alive", g.message("alive", token, "0")); err != nil {
					return err
				}
			case "set":
				err := g.check(kind, m.v, "")
				if err == nil && !hasControl(m.v) {
					err = errors.New("a command says nothing")
				}
				if err != nil {
					if err := complain(err); err != nil {
						return err
					}
					continue
				}
				g.obey(m.v)
				if s.bit(3) {
					if err := l.send("done", g.message("done", token, m.v["seq"])); err != nil {
						return err
					}
				}
				if err := report(); err != nil {
					return err
				}
			default:
				if err := complain(fmt.Errorf("I do not understand %q", m.kind)); err != nil {
					return err
				}
			}
		}
	}
}

func (g *Gadget) openWebSocket(l *link, host string) error {
	key := "dGhlIHNhbXBsZSBub25jZQ=="
	fmt.Fprintf(l.conn, "GET %s HTTP/1.1\r\nHost: %s:%d\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		fill(g.Spec.Path, g.ID), host, g.Spec.Port, key)
	head, err := readHead(l.r)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(head, "HTTP/1.1 101") || !strings.Contains(head, "Sec-WebSocket-Accept: "+wire.WSAccept(key)) {
		return errors.New("the server refused the WebSocket")
	}
	l.webSocket()
	return nil
}

func (g *Gadget) openMQTT(l *link, pings chan struct{}) error {
	s := g.Spec
	c := &wire.Packet{Type: wire.Connect, Version: 4, Client: fill(s.Client, g.ID), User: g.ID, Pass: g.Key, Keep: 60, Clean: true}
	if err := l.write(c.Bytes()); err != nil {
		return err
	}
	var talk wire.Talk
	talk.Feed(wire.Up, c.Bytes(), time.Now())
	var queue []*wire.Packet
	read := func() (*wire.Packet, error) {
		for len(queue) == 0 {
			buf := make([]byte, 4096)
			n, err := l.r.Read(buf)
			if err != nil {
				return nil, err
			}
			ms, err := talk.Feed(wire.Down, buf[:n], time.Now())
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
	if err != nil {
		return err
	}
	if p.Type != wire.Connack || p.Codes[0] != 0 {
		return errors.New("the MQTT server refused me")
	}
	filter := strings.ReplaceAll(s.Topics["down"], "{id}", g.ID)
	if s.VerbPath {
		filter += "/+"
	}
	if err := l.write((&wire.Packet{Type: wire.Subscribe, Version: 4, ID: 1, Filters: []string{filter}, Asked: []byte{byte(s.Seed % 2)}}).Bytes()); err != nil {
		return err
	}
	if p, err = read(); err != nil {
		return err
	}
	if p.Type != wire.Suback || p.Codes[0] > 2 {
		return errors.New("the MQTT server refused my subscription")
	}
	l.topic = func(kind string) string { return s.Topic("up", kind, g.ID) }
	l.next = func() (string, []byte, error) {
		for {
			p, err := read()
			if err != nil {
				return "", nil, err
			}
			switch p.Type {
			case wire.Pingresp:
				select {
				case pings <- struct{}{}:
				default:
				}
			case wire.Publish:
				if !wire.TopicMatches(filter, p.Topic) {
					return "", nil, fmt.Errorf("a message on %s, which I never asked for", p.Topic)
				}
				if p.QoS == 1 {
					l.mu.Lock()
					l.write((&wire.Packet{Type: wire.Puback, ID: p.ID}).Bytes())
					l.mu.Unlock()
				}
				kind := ""
				if s.VerbPath {
					kind = s.kindOf(p.Topic[strings.LastIndexByte(p.Topic, '/')+1:])
				}
				return kind, p.Body, nil
			}
		}
	}
	return nil
}

// readHead reads an HTTP head the way small firmware does.
func readHead(r *bufio.Reader) (string, error) {
	var b strings.Builder
	for !strings.HasSuffix(b.String(), "\r\n\r\n") {
		c, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		if b.WriteByte(c); b.Len() > 4096 {
			return "", errors.New("the answer is too long for my memory")
		}
	}
	return b.String(), nil
}

// ask sends one web request and reads the answer.
func ask(conn net.Conn, r *bufio.Reader, method, path, host, token, contentType string, body []byte) ([]byte, bool, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: gadget/1.0\r\n", method, path, host)
	if token != "" {
		fmt.Fprintf(&b, "Authorization: Bearer %s\r\n", token)
	}
	if body != nil {
		fmt.Fprintf(&b, "Content-Type: %s\r\nContent-Length: %d\r\n", contentType, len(body))
	}
	b.WriteString("\r\n")
	b.Write(body)
	if _, err := conn.Write(b.Bytes()); err != nil {
		return nil, false, err
	}
	head, err := readHead(r)
	if err != nil {
		return nil, false, err
	}
	if !strings.HasPrefix(head, "HTTP/1.1 200") {
		line, _, _ := strings.Cut(head, "\r\n")
		return nil, false, fmt.Errorf("the server answered %q", line)
	}
	open := !strings.Contains(head, "Connection: close")
	if _, rest, ok := strings.Cut(head, "\r\nContent-Length: "); ok { // exactly these letters
		text, _, _ := strings.Cut(rest, "\r\n")
		n, err := strconv.Atoi(text)
		if err != nil || n > 8192 {
			return nil, false, errors.New("the answer has a strange length")
		}
		out := make([]byte, n)
		_, err = io.ReadFull(r, out)
		return out, open, err
	}
	if strings.Contains(head, "Transfer-Encoding: chunked") {
		var out []byte
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return nil, false, err
			}
			n, err := strconv.ParseInt(strings.TrimSpace(line), 16, 32)
			if err != nil {
				return nil, false, err
			}
			part := make([]byte, n+2)
			if _, err := io.ReadFull(r, part); err != nil {
				return nil, false, err
			}
			if n == 0 {
				return out, open, nil
			}
			out = append(out, part[:n]...)
		}
	}
	out, err := io.ReadAll(r)
	return out, false, err
}

func (g *Gadget) boot(ctx context.Context) (host string, port int, token string, err error) {
	b := g.Spec.Boot
	conn, err := g.dial(ctx, b.Host, b.Port, b.TLS)
	if err != nil {
		return "", 0, "", err
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	method, path, body := "GET", b.Path+"?"+g.Spec.Keys["id"]+"="+g.ID+"&fw=1.4", []byte(nil)
	if b.Post {
		method, path = "POST", b.Path
		body = g.Spec.json([]item{{key: g.Spec.Keys["id"], text: g.ID, quoted: true}, {key: "model", text: g.Spec.Model, quoted: true}})
	}
	out, _, err := ask(conn, bufio.NewReader(conn), method, path, b.Host, "", "application/json", body)
	if err != nil {
		return "", 0, "", err
	}
	var a struct {
		Code  int    `json:"code"`
		Host  string `json:"host"`
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(out, &a); err != nil {
		return "", 0, "", err
	}
	if a.Code != 0 || a.Host == "" || a.Port == 0 || b.Token && a.Token == "" {
		return "", 0, "", fmt.Errorf("a useless answer: %s", out)
	}
	return a.Host, a.Port, a.Token, nil
}

// poll is the main loop of a gadget that asks again and again.
func (g *Gadget) poll(ctx context.Context, host string, port int, token string) error {
	s := g.Spec
	var conn net.Conn
	var r *bufio.Reader
	defer func() {
		if conn != nil {
			conn.Close()
		}
	}()
	contentType := "application/json"
	if s.Style == "form" {
		contentType = "application/x-www-form-urlencoded"
	}
	turn := func(kind string) (string, values, error) {
		if conn == nil {
			var err error
			if conn, err = g.dial(ctx, host, port, s.TLS); err != nil {
				conn = nil
				return "", nil, err
			}
			r = bufio.NewReader(conn)
		}
		c := conn
		stop := context.AfterFunc(ctx, func() { c.Close() })
		defer stop()
		seq := ""
		if s.Echo {
			seq = g.next()
		}
		path := fill(s.Path, g.ID)
		if s.VerbPath {
			path += "/" + s.Words[kind]
		}
		header := ""
		v := g.message(kind, token, seq)
		if s.Token && s.bit(5) { // some send the token as a header instead
			header = v["token"]
			delete(v, "token")
		}
		conn.SetReadDeadline(time.Now().Add(40 * time.Second))
		out, open, err := ask(conn, r, "POST", path, s.Host, header, contentType, s.encode(kind, v, g.Key))
		if err != nil || !open || s.bit(4) {
			conn.Close()
			conn = nil
		}
		if err != nil {
			return "", nil, err
		}
		kind, got, err := s.decode(out, g.Key)
		if err == nil {
			err = g.check(cmp.Or(kind, "noted"), got, seq)
		}
		return kind, got, err
	}
	if s.Welcome || s.Token {
		_, v, err := turn("hello")
		if err != nil {
			return err
		}
		if t := v["token"]; t != "" {
			token = t
		} else if s.Token && token == "" {
			return errors.New("the server gave me no token")
		}
	}
	pressed, done := make(chan struct{}, 1), make(chan struct{})
	defer close(done)
	go func() { // the button works even while the gadget waits for an answer
		for {
			select {
			case p := <-g.press:
				g.byHand(p[0], p[1])
				select {
				case pressed <- struct{}{}:
				default:
				}
			case <-done:
				return
			}
		}
	}()
	for wrong := 0; ; {
		_, v, err := turn("state")
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pause := s.Every
		if err != nil {
			g.mu.Lock()
			g.trouble = err.Error()
			g.mu.Unlock()
			if wrong++; wrong >= 2 {
				return err
			}
		} else {
			wrong = 0
			g.connected()
			if hasControl(v) {
				before := g.State()
				g.obey(v)
				if !maps.Equal(before, g.State()) {
					pause = 300 * time.Millisecond
				}
			}
			if s.Poll == "hold" {
				pause = 300 * time.Millisecond
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-pressed:
		case <-time.After(pause):
		}
	}
}
