package engine

import (
	"encoding/hex"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// form knows how the holes in a message's text have to be written.
type form map[string]*wire.Field

// newForm reads a message in which the holes are filled with marks.
func newForm(fields []wire.Field, marks map[string]string) form {
	f := form{}
	for i := range fields {
		for name, mark := range marks {
			if strings.Contains(fields[i].Value, mark) {
				f[name] = &fields[i]
			}
		}
	}
	return f
}

// filler writes one message.
type filler struct {
	e    *Engine
	c    *conn
	m    *pack.Message
	u    *wire.Message // the message being answered, if there is one
	form form
	now  time.Time
	made map[string]string // holes already filled: the same everywhere in one message
	went map[string]pack.Hole
	used int // how much text went into holes
}

// maxFilled is how much may go into the holes of one message. A pack from a
// stranger could repeat something long thousands of times.
const maxFilled = 1 << 20

// value finds what goes into a hole, as text. raw is set when the text is hex
// for bytes.
func (f *filler) value(name string) (text string, raw bool) {
	text, raw = f.find(name)
	if f.used += len(text); f.used > maxFilled {
		text = ""
	}
	return text, raw
}

func (f *filler) find(name string) (text string, raw bool) {
	h := f.m.Holes[name]
	if t, ok := f.made[name]; ok {
		return t, h.Copy != "" && isBytes(h.Copy) || h.Recall != "" && isBytes(h.Recall)
	}
	switch {
	case h.Copy != "":
		text, _ = f.u.Get(h.Copy)
		raw = isBytes(h.Copy)
	case h.Recall != "":
		var ok bool
		if f.c != nil {
			text, ok = f.c.said[h.From][h.Recall]
		}
		if !ok {
			text = f.e.said[h.From][h.Recall]
		}
		raw = isBytes(h.Recall)
	case h.Control != "":
		want := f.e.want[h.Control]
		if want == "" {
			want = f.e.fallback(h.Control)
		}
		text, _ = h.Codec.Encode(want)
	case h.Clock != "":
		text = Clock(h.Clock, h.Zone, f.now)
	case h.Count != "":
		// Fields of the same name count together, whatever message they are in.
		counts, key := f.c.counts, name
		if h.Count == "always" {
			counts, key = f.e.counts, f.c.name+" "+name
		}
		n, begun := counts[key]
		if n++; !begun || n < int64(h.Start) {
			n = int64(h.Start)
		}
		if h.Size > 0 && h.Size < 8 {
			n %= 1 << (8 * h.Size)
		}
		counts[key] = n
		text = strconv.FormatInt(n, 10)
	case h.Invent != nil:
		if text = f.e.kept[h.Invent.Keep]; text == "" {
			text = random(h.Invent.Letters, h.Invent.Length)
			if h.Invent.Keep != "" {
				f.e.kept[h.Invent.Keep] = text
			}
		}
	case h.Address:
		if f.e.address != nil {
			text = f.e.address()
		}
	case h.Unknown != nil:
		text = *h.Unknown
	}
	if f.made == nil {
		f.made = map[string]string{}
	}
	f.made[name] = text
	return text, raw
}

func isBytes(path string) bool { _, _, ok := wire.ByteRange(path); return ok }

// Clock writes a moment the way a company does.
func Clock(style string, zone int, now time.Time) string {
	switch style {
	case "s":
		return strconv.FormatInt(now.Unix()+int64(zone), 10)
	case "ms":
		return strconv.FormatInt(now.UnixMilli()+int64(zone)*1000, 10)
	case "http":
		return now.UTC().Format(http.TimeFormat)
	}
	return now.In(time.FixedZone("", zone)).Format(style)
}

// text fills the holes of a text. body says that it is the message itself,
// where values may need quoting.
func (f *filler) text(s string, body bool) string {
	return pack.FillHoles(s, func(name string) string {
		v, raw := f.value(name)
		if raw {
			if b, err := hex.DecodeString(v); err == nil {
				v = string(b)
			}
		}
		if at := f.form[name]; body && at != nil {
			return wire.Encode(v, at.Quotes, at.URL)
		}
		return strings.NewReplacer("\r", "", "\n", "").Replace(v)
	})
}

// bytes fills the holes of a binary message.
func (f *filler) bytes(s string) (b []byte) {
	add := func(text string) {
		part, _ := hex.DecodeString(strings.ReplaceAll(text, " ", ""))
		b = append(b, part...)
	}
	pack.Walk(s, add, func(name string) {
		h, from := f.m.Holes[name], len(b)
		v, raw := f.value(name)
		switch {
		case raw || h.Size == 0 && (h.Control != "" || h.Invent != nil || h.Unknown != nil):
			add(v) // already hex
		case h.Size > 0:
			n, _ := strconv.ParseUint(v, 10, 64)
			b = append(b, make([]byte, h.Size)...)
			wire.PutUint(b[from:], n, h.Little)
		case h.Address:
			if ip, err := netip.ParseAddr(v); err == nil {
				b = append(b, ip.AsSlice()...)
			}
		default:
			b = append(b, v...)
		}
		f.went[wire.BytePath(from, len(b))] = h
	})
	return b
}

// send writes a message in the language of its connection.
func (e *Engine) send(c *conn, m *pack.Message, u *wire.Message, name string, now time.Time) Out {
	f := &filler{e: e, c: c, m: m, u: u, form: e.forms[m], now: now, went: map[string]pack.Hole{}}
	body := append(f.bytes(m.Bytes), f.text(m.Text, true)...)
	for hole, field := range f.form {
		f.went[field.Path] = m.Holes[hole]
	}
	out := Out{Conn: c.id, Name: name, Holes: f.went}
	switch {
	case c.socket:
		op := byte(wire.WSText)
		if m.Bytes != "" {
			op = wire.WSBinary
		}
		out.Data = wire.WSFrame(op, body, nil)
	case c.server.Speaks == "http" || c.server.Speaks == "websocket":
		out.Data, out.Close = f.web(body)
	case c.server.Speaks == "mqtt":
		p := &wire.Packet{Type: wire.Publish, Version: c.version, Topic: f.text(m.Topic, false), Body: body, QoS: byte(m.QoS), Retain: m.Retain}
		if p.QoS > 0 {
			c.packets++
			p.ID = max(c.packets, 1)
		}
		out.Data = p.Bytes()
	default:
		out.Data = Wrap(c.server.Split, body)
	}
	return out
}

// Wrap adds what a raw protocol puts around every message.
func Wrap(s *wire.Split, body []byte) []byte {
	switch {
	case s == nil:
	case s.By == "line":
		body = append(body, s.End...)
	case s.By == "frame" && s.Frame != nil:
		tail := make([]byte, s.Frame.Tail())
		if end, err := hex.DecodeString(s.Frame.End); err == nil {
			copy(tail[len(tail)-len(end):], end)
		}
		body = append(body, tail...)
		s.Frame.Seal(body)
	}
	return body
}

func (f *filler) web(body []byte) ([]byte, bool) {
	var b strings.Builder
	status := f.m.Status
	if status == "" {
		status = "200 OK"
	}
	b.WriteString("HTTP/1.1 " + status + "\r\n")
	sized, closing := false, false
	for _, h := range f.m.Headers {
		name, value, _ := strings.Cut(h, ":")
		switch strings.ToLower(name) {
		case "content-length":
			if sized {
				continue
			}
			sized = true
			value = " " + strconv.Itoa(len(body))
		case "transfer-encoding":
			continue
		case "connection":
			closing = strings.Contains(strings.ToLower(value), "close")
		}
		b.WriteString(name + ":" + f.text(value, false) + "\r\n")
	}
	if !sized && !strings.HasPrefix(status, "204") && !strings.HasPrefix(status, "304") {
		b.WriteString("Content-Length: " + strconv.Itoa(len(body)) + "\r\n")
	}
	b.WriteString("\r\n")
	return append([]byte(b.String()), body...), closing
}
