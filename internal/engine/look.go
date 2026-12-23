package engine

import (
	"bytes"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Reply says whether a gadget is waiting for a message, and who could give it.
type Reply uint8

const (
	Unasked Reply = iota // nobody is waiting for it
	Routine              // every server that speaks this protocol would say it
	Answer               // only the company knows what to say
)

// look is what stays the same about one of the company's messages.
type look struct {
	status string            // of a web answer
	empty  bool              // there is nothing in it
	fixed  map[string]string // fields that always say the same
	names  map[string]bool   // all fields
	start  []byte            // how its bytes begin
}

// newLook takes the contents of a message whose holes were filled with marks.
func newLook(s *pack.Server, m *pack.Message, fields []wire.Field, marks map[string]string) *look {
	l := &look{empty: m.Text == "" && m.Bytes == "", fixed: map[string]string{}, names: map[string]bool{}}
	if s.Speaks == "http" || s.Speaks == "websocket" {
		l.status, _, _ = strings.Cut(m.Status, " ")
		if l.status == "" {
			l.status = "200"
		}
	}
	for _, f := range fields {
		l.names[f.Path] = true
		filled := false
		for _, mark := range marks {
			filled = filled || strings.Contains(f.Value, mark)
		}
		if !filled {
			l.fixed[f.Path] = f.Value
		}
	}
	open := true // the bytes are known up to here
	pack.Walk(m.Bytes, func(text string) {
		if b, err := hex.DecodeString(strings.ReplaceAll(text, " ", "")); err == nil && open {
			l.start = append(l.start, b...)
		}
	}, func(string) { open = false })
	if s.Split != nil && s.Split.Frame != nil {
		if k := s.Split.Frame.Kind; k != nil && k.At+k.Size <= len(l.start) {
			l.names["kind"], l.fixed["kind"] = true, hex.EncodeToString(l.start[k.At:k.At+k.Size])
		}
		l.start = nil // the frame itself was checked already, and its length changes
	}
	return l
}

// fits reports whether a message could be one like this.
func (l *look) fits(m *wire.Message) bool {
	if status, web := m.Get("status"); web && status != l.status {
		return false
	}
	b := m.Body()
	if b == nil || len(b.Data) == 0 || l.empty {
		return l.empty == (b == nil || len(b.Data) == 0)
	}
	same, shared := false, false
	for _, f := range b.Fields {
		v, ok := l.fixed[f.Path]
		same = same || ok && v == f.Value
		shared = shared || l.names[f.Path]
	}
	switch {
	case len(l.fixed) > 0:
		return same
	case len(l.names) > 0 || !b.Binary:
		return shared || len(l.names) == 0 && len(b.Fields) == 0 // as in {}
	}
	return bytes.HasPrefix(b.Data, l.start[:min(len(l.start), 2)])
}

// Answers reports whether a server says anything without being told to by the
// owner that only the company knows.
func (e *Engine) Answers(server string) bool {
	return slices.ContainsFunc(e.pack.Says, func(s *pack.Say) bool { return s.To == server && s.Answer != nil }) ||
		slices.ContainsFunc(e.pack.Beats, func(b *pack.Beat) bool { return b.To == server })
}

// Judges reports whether anybody could tell a server that works from one that
// only takes calls.
func (e *Engine) Judges(server string) bool {
	s := e.pack.Servers[server]
	return s != nil && (s.Speaks == "mqtt" || s.Speaks == "websocket" || e.Answers(server))
}

// Weigh says what a message from a server proves: that something is there, or
// that the company is.
func (e *Engine) Weigh(server string, m *wire.Message) Reply {
	if p := m.Packet; p != nil {
		switch p.Type {
		case wire.Connack, wire.Suback:
			if len(p.Codes) == 0 || p.Codes[0] >= 128 || p.Type == wire.Connack && p.Codes[0] != 0 {
				return Unasked // it was turned away
			}
			return Routine
		case wire.Unsuback, wire.Puback, wire.Pubrec, wire.Pubcomp, wire.Pingresp:
			return Routine
		case wire.Publish:
			if p.Retain { // brokers repeat these long after everybody has gone home
				return Unasked
			}
		default:
			return Unasked
		}
	}
	switch m.Type {
	case "ws-ping", "ws-pong":
		return Routine
	case "ws-close":
		return Unasked
	case "response":
		if status, _ := m.Get("status"); status == "101" {
			return Routine
		}
	}
	for _, l := range e.looks[server] {
		if l.fits(m) {
			return Answer
		}
	}
	return Unasked
}

// marked fills the holes of a text with numbers that appear nowhere else.
func marked(text string) (string, map[string]string) {
	n, marks := 7_310_000, map[string]string{}
	return pack.FillHoles(text, func(name string) string {
		n++
		marks[name] = strconv.Itoa(n)
		return marks[name]
	}), marks
}
