package wire

import (
	"bytes"
	"encoding/hex"
	"errors"
	"time"
)

// Split says where one message ends and the next begins, for protocols that a
// company made up itself.
type Split struct {
	By    string `yaml:"by"`              // line, json, frame or piece
	End   string `yaml:"end,omitempty"`   // line: the bytes that end a message
	Frame *Frame `yaml:"frame,omitempty"` // frame: how a binary message is packed
}

// Frame describes the wrapping of a binary message.
type Frame struct {
	Start  string  `yaml:"start,omitempty"`  // every message begins with these bytes (hex)
	End    string  `yaml:"end,omitempty"`    // and ends with these (hex)
	Length *Length `yaml:"length,omitempty"` // where it says how long it is
	Size   int     `yaml:"size,omitempty"`   // or: every message has this many bytes
	Kind   *Span   `yaml:"kind,omitempty"`   // where it says what kind of message it is
	Check  *Check  `yaml:"check,omitempty"`  // its checksum
}

// Span is a stretch of bytes.
type Span struct {
	At   int `yaml:"at"`
	Size int `yaml:"size"`
}

// Length is a number inside a message that gives its size: the whole message
// has that number plus Add bytes.
type Length struct {
	At     int  `yaml:"at"`
	Size   int  `yaml:"size"`
	Little bool `yaml:"little,omitempty"`
	Add    int  `yaml:"add"`
}

// Check is a checksum. Before counts the bytes between the start of the
// checksum and the end of the message; it covers everything from From up to
// Until bytes before the end.
type Check struct {
	Method string `yaml:"method"`
	Before int    `yaml:"before"`
	From   int    `yaml:"from"`
	Until  int    `yaml:"until"`
	Little bool   `yaml:"little,omitempty"`
}

const maxFrame = 64 << 10

var errFrame = errors.New("the bytes do not fit the message format")

type rawSide struct {
	dir   Dir
	split *Split
	buf   []byte
}

func (r *rawSide) feed(data []byte, at time.Time) (out []*Message, err error) {
	r.buf = append(r.buf, data...)
	for len(r.buf) > 0 {
		n, m := 0, (*Message)(nil)
		switch r.split.By {
		case "line":
			i := bytes.Index(r.buf, []byte(r.split.End))
			if i < 0 {
				if len(r.buf) > maxPacket {
					return out, errTooBig
				}
				return out, nil
			}
			n = i + len(r.split.End)
			m = &Message{Type: "line", Parts: []Part{NewBody("body", clone(r.buf[:i]))}}
		case "json":
			switch n = JSONLength(r.buf); {
			case n < 0:
				return out, errFrame
			case n == 0:
				if len(r.buf) > maxPacket {
					return out, errTooBig
				}
				return out, nil
			}
			m = &Message{Type: "line", Parts: []Part{NewBody("body", bytes.TrimLeft(clone(r.buf[:n]), " \r\n\t\x00"))}}
		case "frame":
			if n, err = r.split.Frame.Next(r.buf); err != nil || n == 0 {
				return out, err
			}
			m = r.split.Frame.Message(clone(r.buf[:n]))
		default:
			n = len(r.buf)
			m = &Message{Type: "piece", Parts: []Part{NewBody("body", clone(r.buf))}}
		}
		m.Dir, m.At = r.dir, at
		out = append(out, m)
		r.buf = r.buf[n:]
	}
	return out, nil
}

func clone(b []byte) []byte { return append([]byte(nil), b...) }

// Next returns the size of the first message in b, or 0 if it is incomplete.
func (f *Frame) Next(b []byte) (int, error) {
	start, _ := hex.DecodeString(f.Start)
	if n := min(len(start), len(b)); !bytes.Equal(b[:n], start[:n]) {
		return 0, errFrame
	}
	size := f.Size
	if f.Length != nil {
		if len(b) < f.Length.At+f.Length.Size {
			return 0, nil
		}
		v := Uint(b[f.Length.At:f.Length.At+f.Length.Size], f.Length.Little)
		if v > maxFrame {
			return 0, errFrame
		}
		size = int(v) + f.Length.Add
	} else if size == 0 {
		end, _ := hex.DecodeString(f.End)
		if len(end) == 0 {
			return 0, errFrame
		}
		i := bytes.Index(b, end)
		if i < 0 {
			if len(b) > maxFrame {
				return 0, errTooBig
			}
			return 0, nil
		}
		size = i + len(end)
	}
	if size < 1 || size > maxFrame || (f.Length != nil && size < f.Length.At+f.Length.Size) {
		return 0, errFrame
	}
	if len(b) < size {
		return 0, nil
	}
	return size, nil
}

// Message names the fields of one binary message. A body written as JSON is
// taken apart like any other JSON.
func (f *Frame) Message(data []byte) *Message {
	p := Part{Name: "frame", Data: data, Binary: true}
	if f.Kind != nil && f.Kind.At+f.Kind.Size <= len(data) {
		from, to := f.Kind.At, f.Kind.At+f.Kind.Size
		p.Fields = append(p.Fields, Field{Path: "kind", Kind: Hex, Value: hex.EncodeToString(data[from:to]), Start: from, End: to})
	}
	if at, end := f.JSONBody(data); at > 0 {
		if inner, ok := jsonFields(data[at:end], "body"); ok {
			for i := range inner {
				inner[i].Start += at
				inner[i].End += at
			}
			p.Fields = append(p.Fields, inner...)
		}
	}
	return &Message{Type: "frame", Parts: []Part{p}}
}

// JSONBody returns where a binary message keeps a JSON document, if it has one.
func (f *Frame) JSONBody(data []byte) (from, to int) {
	to = len(data) - f.tail()
	for i := 1; i < to && i < 64; i++ {
		if data[i] == '{' && data[to-1] == '}' && JSONLength(data[i:to]) == to-i {
			return i, to
		}
	}
	return 0, 0
}

// tail is the number of bytes after the body: checksum and end marker.
func (f *Frame) tail() int {
	n := len(f.End) / 2
	if f.Check != nil {
		n = max(n, f.Check.Before)
	}
	return n
}

// Head is the number of bytes at the beginning that are not content.
func (f *Frame) Head() int {
	n := len(f.Start) / 2
	if f.Length != nil {
		n = max(n, f.Length.At+f.Length.Size)
	}
	if f.Kind != nil {
		n = max(n, f.Kind.At+f.Kind.Size)
	}
	return n
}

// Tail is the number of bytes after the body.
func (f *Frame) Tail() int { return f.tail() }

// Seal fills in the length and the checksum of a finished message.
func (f *Frame) Seal(data []byte) {
	if l := f.Length; l != nil && l.At+l.Size <= len(data) {
		PutUint(data[l.At:l.At+l.Size], uint64(len(data)-l.Add), l.Little)
	}
	if v, ok := f.Check.sum(data); ok {
		m, _ := FindMethod(f.Check.Method)
		at := len(data) - f.Check.Before
		PutUint(data[at:at+m.Size], uint64(v), f.Check.Little)
	}
}

// Fits reports whether the checksum of a message is right.
func (c *Check) Fits(data []byte) bool {
	v, ok := c.sum(data)
	if !ok {
		return false
	}
	m, _ := FindMethod(c.Method)
	at := len(data) - c.Before
	return Uint(data[at:at+m.Size], c.Little) == uint64(v)
}

func (c *Check) sum(data []byte) (uint32, bool) {
	if c == nil {
		return 0, false
	}
	m, ok := FindMethod(c.Method)
	from, to, at := c.From, len(data)-c.Until, len(data)-c.Before
	if !ok || from < 0 || from >= to || to > len(data) || at < 0 || at+m.Size > len(data) {
		return 0, false
	}
	return m.Sum(data[from:to]), true
}
