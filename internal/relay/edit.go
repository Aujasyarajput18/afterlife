package relay

import (
	"bytes"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Some gadgets first ask a web server where to connect, and are told a number
// instead of a name. A number never shows up in the DNS, so the gadget would
// go straight past Afterlife. The editor puts Afterlife's address there.
type editor struct {
	g    *Gadget
	mu   sync.Mutex
	talk wire.Talk
	buf  []byte
	off  bool
}

const maxEdit = 256 << 10

func (e *editor) up(b []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.off {
		return
	}
	if _, err := e.talk.Feed(wire.Up, b, time.Now()); err != nil {
		e.off = true
	}
	if p := e.talk.Proto; p != "http" && p != "" {
		e.off = true
	}
}

// down takes what the company sent and returns what the gadget should get.
func (e *editor) down(b []byte) []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.off {
		return append(e.rest(), b...)
	}
	e.buf = append(e.buf, b...)
	list, err := e.talk.Feed(wire.Down, b, time.Now())
	if err != nil || e.talk.Proto != "http" || len(e.buf) > maxEdit {
		e.off = true
		return e.rest()
	}
	if len(list) == 0 {
		return nil
	}
	rest := e.talk.Rest(wire.Down)
	done := e.buf[:len(e.buf)-len(rest)]
	if m := list[0]; len(list) == 1 && len(done) < maxEdit {
		done = e.g.redirect(m, done)
	}
	e.buf = bytes.Clone(rest)
	return done
}

func (e *editor) rest() []byte {
	b := e.buf
	e.buf = nil
	return b
}

var (
	number    = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	saysWhere = regexp.MustCompile(`(?i)ip|host|addr|serv|url|domain|broker|mqtt|gate|node|endpoint|dest|remote`)
	saysPort  = regexp.MustCompile(`(?i)port`)
)

// redirect replaces the company's numeric addresses in a web answer, and
// makes sure the port that goes with them is open.
func (g *Gadget) redirect(m *wire.Message, raw []byte) []byte {
	body := m.Part("body")
	if body == nil || body.Binary || len(body.Data) == 0 {
		return raw
	}
	port := 0
	var hosts []string
	type change struct{ from, to int }
	var changes []change
	for _, f := range body.Fields {
		key := f.Path[strings.LastIndexByte(f.Path, '.')+1:]
		if n, err := strconv.Atoi(f.Value); err == nil && n > 0 && n < 65536 && saysPort.MatchString(key) {
			port = n
			continue
		}
		if f.End-f.Start != len(f.Value) || !saysWhere.MatchString(key) {
			continue
		}
		for _, at := range number.FindAllStringIndex(f.Value, -1) {
			ip, err := netip.ParseAddr(f.Value[at[0]:at[1]])
			if err != nil || homely(ip) || ip.IsUnspecified() {
				continue
			}
			changes = append(changes, change{f.Start + at[0], f.Start + at[1]})
			hosts = append(hosts, ip.String())
		}
	}
	if port > 0 {
		g.r.Open(port)
	}
	if len(changes) == 0 {
		return raw
	}
	g.mu.Lock()
	for _, h := range hosts {
		g.lead(lead{host: h, port: port, at: time.Now()})
	}
	g.mu.Unlock()
	own := []byte(g.r.net.Address().String())
	text := bytes.Clone(body.Data)
	for _, c := range slices.Backward(changes) {
		text = slices.Concat(text[:c.from], own, text[c.to:])
	}
	// The same head again, with the new length.
	head, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	var out bytes.Buffer
	sized := false
	for i, line := range strings.Split(string(head), "\r\n") {
		name, _, _ := strings.Cut(line, ":")
		if i > 0 && (strings.EqualFold(name, "Content-Length") || strings.EqualFold(name, "Transfer-Encoding")) {
			if sized {
				continue
			}
			sized = true
			if strings.EqualFold(name, "Transfer-Encoding") {
				name = "Content-Length"
			}
			line = name + ": " + strconv.Itoa(len(text))
		}
		out.WriteString(line + "\r\n")
	}
	out.WriteString("\r\n")
	out.Write(text)
	return out.Bytes()
}
