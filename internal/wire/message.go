// Package wire takes apart what gadgets and companies say to each other.
//
// Everything on the wire, whatever the protocol, becomes a list of messages,
// and every message a list of named fields that know where they sit in the
// original bytes. The learner compares fields; the engine later puts new
// values in the same places. Nothing here knows about any brand.
package wire

import (
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// Dir says who is speaking.
type Dir uint8

const (
	Up   Dir = iota // the gadget to its company
	Down            // the company to its gadget
)

func (d Dir) String() string {
	if d == Up {
		return "gadget"
	}
	return "company"
}

// Kind is the type of a field's value.
type Kind uint8

const (
	Text Kind = iota
	Number
	Bool
	Null
	Hex // raw bytes, written as hex
)

// Field is one value inside a message.
type Field struct {
	Path  string // for example "body.params.switch" or "topic.1"
	Kind  Kind
	Value string // decoded: no quotes, no escapes

	Start, End int // where it sits in its part's data
	Quotes     int // how many layers of JSON string wrap it
	URL        bool
}

// Part is a stretch of a message: a header block, a topic, a body.
type Part struct {
	Name   string
	Data   []byte
	Binary bool
	Fields []Field
}

// Message is one thing said by one side.
type Message struct {
	Dir   Dir
	At    time.Time
	Conn  int
	Type  string // request, response, connect, subscribe, publish, text, binary, line, frame
	Parts []Part

	Packet *Packet // the MQTT packet, when there is one
	Close  bool    // HTTP: the sender will close the connection afterwards

	index map[string]int // path → part<<16 | field
}

// Part returns the named part, or nil.
func (m *Message) Part(name string) *Part {
	for i := range m.Parts {
		if m.Parts[i].Name == name {
			return &m.Parts[i]
		}
	}
	return nil
}

// Field returns the field with this path.
func (m *Message) Field(path string) (*Field, bool) {
	if m == nil {
		return nil, false
	}
	if m.index == nil {
		m.index = map[string]int{}
		for p := range m.Parts {
			for f := range m.Parts[p].Fields {
				if _, dup := m.index[m.Parts[p].Fields[f].Path]; !dup {
					m.index[m.Parts[p].Fields[f].Path] = p<<16 | f
				}
			}
		}
	}
	at, ok := m.index[path]
	if !ok {
		return nil, false
	}
	return &m.Parts[at>>16].Fields[at&0xffff], true
}

// Get returns a field's value. Paths like "b4-8" name bytes 4 to 8 of a
// binary message.
func (m *Message) Get(path string) (string, bool) {
	if f, ok := m.Field(path); ok {
		return f.Value, true
	}
	if from, to, ok := ByteRange(path); ok && m != nil && len(m.Parts) > 0 {
		if data := m.Parts[0].Data; m.Parts[0].Binary && to <= len(data) {
			return hex.EncodeToString(data[from:to]), true
		}
	}
	return "", false
}

// Each calls f for every field.
func (m *Message) Each(f func(*Field)) {
	for p := range m.Parts {
		for i := range m.Parts[p].Fields {
			f(&m.Parts[p].Fields[i])
		}
	}
}

// Head is the short name of what kind of message this is: "POST /v1/poll",
// a topic, or nothing for protocols that have no such thing.
func (m *Message) Head() string {
	switch m.Type {
	case "request":
		start := string(m.Part("start").Data)
		if i := strings.LastIndex(start, " "); i > 0 {
			start = start[:i]
		}
		if i := strings.IndexByte(start, '?'); i >= 0 {
			start = start[:i]
		}
		return start
	case "publish":
		return string(m.Part("topic").Data)
	case "subscribe", "connect":
		v, _ := m.Get(m.Type)
		return v
	}
	return ""
}

// BytePath names a range of bytes.
func BytePath(from, to int) string {
	return "b" + strconv.Itoa(from) + "-" + strconv.Itoa(to)
}

// ByteRange reads a name made by BytePath.
func ByteRange(path string) (from, to int, ok bool) {
	if len(path) < 4 || path[0] != 'b' {
		return 0, 0, false
	}
	a, b, found := strings.Cut(path[1:], "-")
	if !found {
		return 0, 0, false
	}
	from, err1 := strconv.Atoi(a)
	to, err2 := strconv.Atoi(b)
	return from, to, err1 == nil && err2 == nil && from >= 0 && from < to
}

// Match compares a head with a pattern in which "*" stands for one segment
// and a last "#" for everything that follows.
func Match(pattern, head string) bool {
	if pattern == "*" {
		return head != ""
	}
	p, h := strings.Split(pattern, "/"), strings.Split(head, "/")
	for i, seg := range p {
		if seg == "#" {
			return true
		}
		if i >= len(h) || (seg != "*" && seg != h[i]) {
			return false
		}
	}
	return len(p) == len(h)
}

// NewBody makes a part out of a message body, finding the fields in it.
func NewBody(name string, data []byte) Part {
	p := Part{Name: name, Data: data}
	if len(data) == 0 {
		return p
	}
	if fields, ok := jsonFields(data, name); ok {
		p.Fields = fields
		return p
	}
	if !printable(data) {
		p.Binary = true
		p.Fields = []Field{{Path: name, Kind: Hex, Value: hex.EncodeToString(data), End: len(data)}}
		return p
	}
	if fields, ok := formFields(data, 0, name); ok {
		p.Fields = fields
		return p
	}
	p.Fields = tokenFields(data, name)
	return p
}

func printable(b []byte) bool {
	s := string(b)
	for _, r := range s {
		if r == '�' || (r < ' ' && r != '\n' && r != '\r' && r != '\t' && r != 0) {
			return false
		}
	}
	return true
}

// Decimal turns a value into decimal digits. Values from binary messages are
// hex until something needs to count with them.
func Decimal(path, text string, little bool) string {
	if _, _, raw := ByteRange(path); !raw {
		return text
	}
	b, err := hex.DecodeString(text)
	if err != nil || len(b) > 8 {
		return text
	}
	return strconv.FormatUint(Uint(b, little), 10)
}

// Body is the part that says the most: the body of a web request, the
// contents of an MQTT message, or all of a raw one.
func (m *Message) Body() *Part {
	if p := m.Part("body"); p != nil {
		return p
	}
	if len(m.Parts) > 0 {
		return &m.Parts[0]
	}
	return nil
}

// Housekeeping reports whether a message only keeps the connection going, in
// a way that every server of its protocol knows.
func (m *Message) Housekeeping() bool {
	switch m.Type {
	case "mqtt", "ws-ping", "ws-pong", "ws-close":
		return true
	case "request":
		up, _ := m.Get("header.upgrade")
		return strings.EqualFold(up, "websocket")
	case "response":
		status, _ := m.Get("status")
		return status == "101"
	}
	return false
}
