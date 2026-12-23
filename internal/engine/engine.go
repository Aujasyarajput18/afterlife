// Package engine stands in for a gadget's company, following a rescue pack.
//
// It never looks at the clock or the network itself: it is told what arrived
// and what time it is, and returns what to send. That makes it possible to
// replay a recording from last week, or to test a day in a millisecond.
package engine

import (
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

const (
	tries     = 3                      // how often a command is sent before giving up
	patience  = 5 * time.Second        // between two tries
	settle    = 2 * time.Second        // from a gadget's first message to the first command
	spacing   = 200 * time.Millisecond // between two commands: gadgets are small computers
	maxMemory = 4096                   // bytes of any one value that is remembered
)

// Out is something to send.
type Out struct {
	Conn  int
	Name  string        // what it is, for people
	Data  []byte        // exactly what goes on the wire; empty when there is nothing to send yet
	Close bool          // hang up afterwards
	Reply Reply         // whether the gadget is waiting for it…
	Wait  time.Duration // …and how much longer it can take, compared with an answer

	Holes map[string]pack.Hole // where the holes of the pack's message ended up
}

// Note is something worth showing the owner.
type Note struct {
	Conn    int
	Kind    string // said, unknown, state, done, failed
	Name    string // what the message is called in the pack
	Control string
	Value   string
	Proof   bool // done: the gadget itself said so, and it was different before
}

// Engine plays the company for one gadget. It is not safe for use from
// several goroutines at once.
type Engine struct {
	pack    *pack.Pack
	address func() string
	notes   func(Note)

	want    map[string]string
	is      map[string]string
	since   map[string]time.Time // when a control was last heard of, or changed by the owner
	pending map[string]*pending
	conns   map[int]*conn
	order   []int     // open connections, oldest first
	calm    time.Time // no command before this moment
	kept    map[string]string
	counts  map[string]int64
	said    memory
	recalls map[string][]string // name of a message → fields worth remembering
	reports map[string]bool
	forms   map[*pack.Message]form
	looks   map[string][]*look // server → what it is known to say
}

type memory map[string]map[string]string

type pending struct {
	value string
	was   string // before
	tries int
	next  time.Time
}

type conn struct {
	id      int
	name    string // of the server it wanted
	server  *pack.Server
	talk    *wire.Talk
	first   time.Time // when the gadget first said something the pack knows
	ready   bool      // it can take commands
	socket  bool      // a WebSocket now
	said    memory
	filters []string
	version byte
	packets uint16
	counts  map[string]int64
	held    *held
	beats   []time.Time
}

type held struct {
	say   *pack.Say
	msg   *wire.Message
	until time.Time
}

// New starts an engine. address tells the gadget where Afterlife is, for
// protocols that need it.
func New(p *pack.Pack, address func() string, notes func(Note)) *Engine {
	if notes == nil {
		notes = func(Note) {}
	}
	e := &Engine{
		pack: p, address: address, notes: notes,
		want: map[string]string{}, is: map[string]string{}, since: map[string]time.Time{}, pending: map[string]*pending{},
		conns: map[int]*conn{}, kept: map[string]string{}, counts: map[string]int64{},
		said: memory{}, recalls: map[string][]string{}, reports: map[string]bool{},
		forms: map[*pack.Message]form{}, looks: map[string][]*look{},
	}
	learn := func(server string, m *pack.Message) {
		if m == nil {
			return
		}
		text, marks := marked(m.Text)
		fields := wire.NewBody("body", []byte(text)).Fields
		e.forms[m] = newForm(fields, marks)
		e.looks[server] = append(e.looks[server], newLook(p.Servers[server], m, fields, marks))
		for _, h := range m.Holes {
			if h.Recall != "" && !slices.Contains(e.recalls[h.From], h.Recall) {
				e.recalls[h.From] = append(e.recalls[h.From], h.Recall)
			}
		}
	}
	for _, s := range p.Says {
		learn(s.To, s.Answer)
		for _, m := range s.Then {
			learn(s.To, m)
		}
		for _, r := range s.Reports {
			e.reports[r.Control] = true
		}
	}
	for _, c := range p.Commands {
		learn(c.To, c.Message)
	}
	for _, b := range p.Beats {
		learn(b.To, b.Message)
	}
	return e
}

// State returns what the owner wants and what the gadget last reported.
func (e *Engine) State() (want, is map[string]string) { return maps.Clone(e.want), maps.Clone(e.is) }

// Assume tells the engine how the gadget is, from what was seen while its
// company was still there.
func (e *Engine) Assume(state map[string]string) {
	for control, value := range state {
		if pack.Valid(control, value) && e.pending[control] == nil {
			e.want[control], e.is[control] = value, value
		}
	}
}

// Online reports whether the gadget is connected and has said something.
func (e *Engine) Online() bool {
	for _, c := range e.conns {
		if !c.first.IsZero() {
			return true
		}
	}
	return false
}

// Busy reports whether a command has not been confirmed yet.
func (e *Engine) Busy(control string) bool { return e.pending[control] != nil }

// Open is called when the gadget connects to one of its servers.
func (e *Engine) Open(id int, server string) error {
	s := e.pack.Servers[server]
	if s == nil {
		return fmt.Errorf("the pack has no server %q", server)
	}
	e.conns[id] = &conn{id: id, name: server, server: s, talk: &wire.Talk{Split: s.Split}, said: memory{}, counts: map[string]int64{}, version: 4}
	e.order = append(e.order, id)
	return nil
}

// Close is called when a connection ends.
func (e *Engine) Close(id int) {
	delete(e.conns, id)
	e.order = slices.DeleteFunc(e.order, func(x int) bool { return x == id })
}

// Data is called with what the gadget sent. An error means the connection is
// of no more use.
func (e *Engine) Data(id int, data []byte, now time.Time) ([]Out, error) {
	return e.Late(id, data, now, now)
}

// Late is Data for what the gadget said a while ago, when nobody had time for
// it. It may have changed since then, and said so on another connection.
func (e *Engine) Late(id int, data []byte, said, now time.Time) ([]Out, error) {
	c := e.conns[id]
	if c == nil {
		return nil, errors.New("this connection is closed")
	}
	msgs, err := c.talk.Feed(wire.Up, data, said)
	var out []Out
	for _, m := range msgs {
		out = append(out, e.message(c, m, now)...)
	}
	return append(out, e.flush(now)...), err
}

// Set changes something on the gadget.
func (e *Engine) Set(control, value string, now time.Time) ([]Out, error) {
	if !pack.Valid(control, value) {
		return nil, fmt.Errorf("%s cannot be %q", control, value)
	}
	if !slices.Contains(e.pack.Can(), control) {
		return nil, fmt.Errorf("this gadget has no %s that Afterlife can change", control)
	}
	e.want[control], e.since[control] = value, now
	e.pending[control] = &pending{value: value, was: e.is[control]}
	return e.flush(now), nil
}

// Next says when Tick has to be called at the latest.
func (e *Engine) Next(now time.Time) time.Time {
	next := now.Add(time.Minute)
	sooner := func(t time.Time) {
		if !t.IsZero() && t.Before(next) {
			next = t
		}
	}
	for _, c := range e.conns {
		if c.held != nil {
			sooner(c.held.until)
		}
		if !c.ready && !c.first.IsZero() {
			sooner(c.first.Add(settle))
		}
		for _, t := range c.beats {
			sooner(t)
		}
	}
	for _, p := range e.pending {
		switch { // others wait for the gadget, not for the clock
		case p.next.After(now):
			sooner(p.next)
		case e.calm.After(now):
			sooner(e.calm)
		}
	}
	if next.Before(now) {
		return now
	}
	return next
}

// Tick does what is due.
func (e *Engine) Tick(now time.Time) (out []Out) {
	for _, id := range slices.Clone(e.order) {
		c := e.conns[id]
		if c.held != nil && !now.Before(c.held.until) {
			h := c.held
			c.held = nil
			out = append(out, e.answer(c, h.say, h.msg, now)...)
		}
		if !c.ready && !c.first.IsZero() && !now.Before(c.first.Add(settle)) {
			c.ready = true
		}
		n := 0
		for _, b := range e.pack.Beats {
			if b.To != c.name || n >= len(c.beats) {
				continue
			}
			if !now.Before(c.beats[n]) {
				c.beats[n] = now.Add(time.Duration(b.Every))
				o := e.send(c, b.Message, nil, "regular message", now)
				o.Reply, o.Wait = Answer, time.Duration(b.Every)
				out = append(out, o)
			}
			n++
		}
	}
	return append(out, e.flush(now)...)
}

func (e *Engine) message(c *conn, m *wire.Message, now time.Time) (out []Out) {
	if p := m.Packet; p != nil {
		out = e.broker(c, p)
	} else if m.Type == "request" {
		if up, _ := m.Get("header.upgrade"); strings.EqualFold(up, "websocket") {
			c.talk.Upgrade()
			c.socket = true
			return []Out{{Conn: c.id, Name: "WebSocket opened", Data: acceptWebSocket(m), Reply: Routine}}
		}
	}
	switch m.Type {
	case "ws-ping":
		return []Out{{Conn: c.id, Name: "pong", Data: wire.WSFrame(wire.WSPong, m.Parts[0].Data, nil), Reply: Routine}}
	case "ws-pong", "mqtt":
		return out
	case "ws-close":
		return []Out{{Conn: c.id, Name: "goodbye", Data: wire.WSFrame(wire.WSClose, nil, nil), Close: true}}
	}
	say := e.recognize(c.name, m)
	if say == nil {
		e.notes(Note{Conn: c.id, Kind: "unknown", Name: strings.TrimSpace(m.Type + " " + m.Head())})
		if m.Type == "request" {
			out = append(out, Out{Conn: c.id, Name: "nothing known", Data: []byte("HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n"), Close: m.Close})
		}
		return out
	}
	e.notes(Note{Conn: c.id, Kind: "said", Name: say.Name})
	for _, path := range e.recalls[say.Name] {
		if v, ok := m.Get(path); ok && len(v) <= maxMemory {
			c.said.put(say.Name, path, v)
			e.said.put(say.Name, path, v)
		}
	}
	if c.first.IsZero() {
		c.first = now
		for _, b := range e.pack.Beats {
			if b.To == c.name {
				c.beats = append(c.beats, now.Add(time.Duration(b.Every)))
			}
		}
	}
	e.hear(c, say, m)
	if say.Delivers {
		if cmd := e.due(c.name, now); cmd != nil {
			return append(out, e.deliver(c, cmd, m, now))
		}
		if say.Hold > 0 {
			if h := c.held; h != nil { // it did not wait for the last answer
				out = append(out, e.answer(c, h.say, h.msg, now)...)
			}
			c.held = &held{say, m, now.Add(time.Duration(say.Hold))}
			return append(out, Out{Conn: c.id, Name: "holding the line", Reply: Answer, Wait: time.Duration(say.Hold)})
		}
	}
	return append(out, e.answer(c, say, m, now)...)
}

func (m memory) put(name, path, value string) {
	if m[name] == nil {
		m[name] = map[string]string{}
	}
	m[name][path] = value
}

// recognize finds what the pack calls this message.
func (e *Engine) recognize(server string, m *wire.Message) *pack.Say {
	for _, s := range e.pack.Says {
		if s.To == server && Matches(s, m) {
			return s
		}
	}
	return nil
}

// Matches reports whether a message is the one a pack describes.
func Matches(s *pack.Say, m *wire.Message) bool {
	if s.Type != m.Type || (s.Head != "" && !wire.Match(s.Head, m.Head())) {
		return false
	}
	for path, value := range s.With {
		if got, ok := m.Get(path); !ok || got != value {
			return false
		}
	}
	for _, path := range s.Has {
		if _, ok := m.Get(path); !ok {
			return false
		}
	}
	return true
}

// Reported reads what a message says about the gadget.
func Reported(s *pack.Say, m *wire.Message) map[string]string {
	out := map[string]string{}
	parts, codecs := map[string]string{}, map[string]*pack.Codec{}
	for i := range s.Reports {
		r := &s.Reports[i]
		text, ok := m.Get(r.At)
		if !ok {
			continue
		}
		if r.Scale != nil {
			text = wire.Decimal(r.At, text, r.Little)
		}
		if r.Control == "color" && r.Scale != nil {
			parts[r.Color], codecs[r.Color] = text, &r.Codec
			continue
		}
		if v, ok := r.Decode(text); ok {
			out[r.Control] = v
		}
	}
	if v, ok := pack.DecodeParts(parts, codecs); ok {
		out["color"] = v
	}
	return out
}

func (e *Engine) hear(c *conn, s *pack.Say, m *wire.Message) {
	if len(s.Reports) == 0 {
		return
	}
	c.ready = true
	got := Reported(s, m)
	for _, control := range pack.Controls {
		v, ok := got[control]
		if !ok || m.At.Before(e.since[control]) {
			continue
		}
		e.since[control] = m.At
		if e.is[control] != v {
			e.is[control] = v
			e.notes(Note{Conn: c.id, Kind: "state", Name: s.Name, Control: control, Value: v})
		}
		if p := e.pending[control]; p != nil {
			if pack.SameValue(control, v, p.value) {
				delete(e.pending, control)
				e.notes(Note{Conn: c.id, Kind: "done", Control: control, Value: p.value, Proof: p.tries > 0 && p.was != "" && !pack.SameValue(control, v, p.was)})
			} else {
				p.was = v // it has not heard about the change yet
			}
			continue
		}
		if !pack.SameValue(control, v, e.want[control]) {
			e.want[control] = v // someone used the button on the gadget itself
		}
	}
}

// answer says what the company would say to a message.
func (e *Engine) answer(c *conn, s *pack.Say, m *wire.Message, now time.Time) (out []Out) {
	if s.Answer != nil {
		for _, control := range pack.Controls {
			if p := e.pending[control]; p != nil && s.Answer.Mentions(control) && !now.Before(p.next) {
				e.sent(control, now)
			}
		}
		o := e.send(c, s.Answer, m, "answer to "+s.Name, now)
		o.Close, o.Reply = o.Close || m.Close, Answer
		out = append(out, o)
	} else if m.Type == "request" {
		out = append(out, Out{Conn: c.id, Name: "nothing known", Data: []byte("HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n"), Close: m.Close})
	}
	for _, t := range s.Then {
		if e.knows(t) {
			out = append(out, e.send(c, t, m, "after "+s.Name, now))
		}
	}
	return out
}

// knows reports whether everything a message says about the gadget is known.
// Afterlife does not switch things on or off because it had to guess.
func (e *Engine) knows(m *pack.Message) bool {
	for _, h := range m.Holes {
		if h.Control != "" && e.want[h.Control] == "" {
			return false
		}
	}
	return true
}

// sent notes that a control's new value was given to the gadget.
func (e *Engine) sent(control string, now time.Time) {
	p := e.pending[control]
	if p == nil {
		return
	}
	p.tries++
	p.next = now.Add(patience)
	if !e.reports[control] { // nobody will ever confirm it
		delete(e.pending, control)
		e.is[control] = p.value
		e.notes(Note{Kind: "done", Control: control, Value: p.value})
	}
}

// due picks the next command for a server.
func (e *Engine) due(server string, now time.Time) *pack.Command {
	for _, control := range pack.Controls {
		p := e.pending[control]
		if p == nil || now.Before(p.next) || p.tries >= tries {
			continue
		}
		if cmd := e.command(control, server); cmd != nil {
			return cmd
		}
	}
	return nil
}

// command finds the smallest command that changes a control.
func (e *Engine) command(control, server string) (best *pack.Command) {
	for _, c := range e.pack.Commands {
		if c.To == server && slices.Contains(c.Sets, control) && (best == nil || len(c.Sets) < len(best.Sets)) {
			best = c
		}
	}
	return best
}

func (e *Engine) deliver(c *conn, cmd *pack.Command, m *wire.Message, now time.Time) Out {
	for _, control := range cmd.Sets {
		if e.want[control] == "" {
			e.want[control] = e.fallback(control)
		}
	}
	o := e.send(c, cmd.Message, m, "command: "+strings.Join(cmd.Sets, ", "), now)
	if m != nil {
		o.Close, o.Reply = o.Close || m.Close, Answer
	}
	for _, control := range cmd.Sets {
		e.sent(control, now)
	}
	return o
}

// fallback is used when a command has to mention something nobody knows.
func (e *Engine) fallback(control string) string {
	if v := e.is[control]; v != "" {
		return v
	}
	switch control {
	case "power":
		if e.pack.Gadget.Kind == "bulb" {
			return "on"
		}
		return "off"
	case "color":
		return "#ffffff"
	case "temperature":
		return "50"
	}
	return "100"
}

// flush sends commands that are due on connections that can take them.
func (e *Engine) flush(now time.Time) (out []Out) {
	for _, control := range pack.Controls {
		p := e.pending[control]
		if p == nil || now.Before(p.next) {
			continue
		}
		if p.tries >= tries {
			delete(e.pending, control)
			if v := e.is[control]; v != "" {
				e.want[control] = v
			}
			e.notes(Note{Kind: "failed", Control: control, Value: p.value})
			continue
		}
		for _, id := range slices.Backward(e.order) {
			c := e.conns[id]
			if c.held != nil {
				if cmd := e.due(c.name, now); cmd != nil {
					h := c.held
					c.held = nil
					out = append(out, e.deliver(c, cmd, h.msg, now))
					break
				}
			}
			if !c.ready || (c.server.Speaks == "http" || c.server.Speaks == "websocket") && !c.socket || now.Before(e.calm) {
				continue
			}
			if cmd := e.command(control, c.name); cmd != nil && e.listens(c, cmd) {
				out = append(out, e.deliver(c, cmd, nil, now))
				e.calm = now.Add(spacing)
				break
			}
		}
	}
	return out
}

// listens reports whether an MQTT gadget has asked for the topic of a command.
func (e *Engine) listens(c *conn, cmd *pack.Command) bool {
	if c.server.Speaks != "mqtt" {
		return true
	}
	f := &filler{e: e, c: c, m: cmd.Message, form: e.forms[cmd.Message]}
	topic := f.text(cmd.Message.Topic, false)
	return slices.ContainsFunc(c.filters, func(filter string) bool { return wire.TopicMatches(filter, topic) })
}

// broker does what every MQTT server does.
func (e *Engine) broker(c *conn, p *wire.Packet) []Out {
	say := func(name string, a *wire.Packet) []Out {
		a.Version = c.version
		return []Out{{Conn: c.id, Name: name, Data: a.Bytes(), Reply: Routine}}
	}
	switch p.Type {
	case wire.Connect:
		c.version = p.Version
		return say("connection accepted", &wire.Packet{Type: wire.Connack})
	case wire.Subscribe:
		codes := make([]byte, len(p.Filters))
		for i, f := range p.Filters {
			if i < len(p.Asked) {
				codes[i] = min(p.Asked[i]&3, 1)
			}
			if len(c.filters) < 100 {
				c.filters = append(c.filters, f)
			}
		}
		return say("subscription accepted", &wire.Packet{Type: wire.Suback, ID: p.ID, Codes: codes})
	case wire.Unsubscribe:
		c.filters = slices.DeleteFunc(c.filters, func(f string) bool { return slices.Contains(p.Filters, f) })
		return say("unsubscribed", &wire.Packet{Type: wire.Unsuback, ID: p.ID, Filters: p.Filters})
	case wire.Pingreq:
		return say("pong", &wire.Packet{Type: wire.Pingresp})
	case wire.Publish:
		switch p.QoS {
		case 1:
			return say("received", &wire.Packet{Type: wire.Puback, ID: p.ID})
		case 2:
			return say("received", &wire.Packet{Type: wire.Pubrec, ID: p.ID})
		}
	case wire.Pubrel:
		return say("complete", &wire.Packet{Type: wire.Pubcomp, ID: p.ID})
	case wire.Disconnect:
		return []Out{{Conn: c.id, Name: "goodbye", Close: true}}
	}
	return nil
}

func acceptWebSocket(m *wire.Message) []byte {
	key, _ := m.Get("header.sec-websocket-key")
	head := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + wire.WSAccept(key) + "\r\n"
	if p, ok := m.Get("header.sec-websocket-protocol"); ok {
		first, _, _ := strings.Cut(p, ",")
		head += "Sec-WebSocket-Protocol: " + strings.TrimSpace(first) + "\r\n"
	}
	return []byte(head + "\r\n")
}

func random(letters string, n int) string {
	if letters == pack.UUID {
		h := random("0123456789abcdef", 32)
		return h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-a" + h[17:20] + "-" + h[20:]
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rand.IntN(len(letters))]
	}
	return string(b)
}
