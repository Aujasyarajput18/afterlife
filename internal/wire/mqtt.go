package wire

import (
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
	"time"
)

// MQTT packet types.
const (
	Connect     = 1
	Connack     = 2
	Publish     = 3
	Puback      = 4
	Pubrec      = 5
	Pubrel      = 6
	Pubcomp     = 7
	Subscribe   = 8
	Suback      = 9
	Unsubscribe = 10
	Unsuback    = 11
	Pingreq     = 12
	Pingresp    = 13
	Disconnect  = 14
)

const maxPacket = 1 << 20

var errPacket = errors.New("this is not a valid MQTT packet")

// Packet is one MQTT packet, versions 3.1, 3.1.1 and 5.
type Packet struct {
	Type    byte
	Version byte // the protocol level of the connection: 3, 4 or 5

	Client, User, Pass string // connect
	Keep               uint16
	Clean              bool
	WillTopic          string
	WillBody           []byte

	Topic       string // publish
	Body        []byte
	ID          uint16
	QoS         byte
	Retain, Dup bool

	Filters []string // subscribe, unsubscribe
	Asked   []byte   // the quality each filter asked for
	Codes   []byte   // suback, connack: 0 is a yes
}

// mqttSide reads one direction of an MQTT connection.
type mqttSide struct {
	dir     Dir
	buf     []byte
	version *byte // shared by both directions, set by the connect packet
}

func (q *mqttSide) feed(data []byte, at time.Time) (out []*Message, err error) {
	q.buf = append(q.buf, data...)
	for {
		size, head := 0, 0
		for shift := 0; ; shift += 7 {
			head++
			if head >= len(q.buf) {
				return out, nil
			}
			c := q.buf[head]
			size |= int(c&127) << shift
			if c < 128 {
				break
			}
			if shift > 14 {
				return out, errPacket
			}
		}
		head++
		if size > maxPacket {
			return out, errTooBig
		}
		if len(q.buf) < head+size {
			return out, nil
		}
		p, err := parsePacket(q.buf[0], q.buf[head:head+size], *q.version)
		if err != nil {
			return out, err
		}
		if p.Type == Connect {
			*q.version = p.Version
		}
		q.buf = q.buf[head+size:]
		out = append(out, p.message(q.dir, at))
	}
}

// message gives the packet the same shape as every other protocol's messages.
func (p *Packet) message(dir Dir, at time.Time) *Message {
	m := &Message{Dir: dir, At: at, Packet: p}
	switch p.Type {
	case Connect:
		m.Type = "connect"
		part := Part{Name: "connect"}
		for _, f := range [][2]string{{"connect", p.Client}, {"user", p.User}, {"pass", p.Pass}} {
			if f[1] != "" {
				part.Fields = append(part.Fields, Field{Path: f[0], Value: f[1]})
			}
		}
		m.Parts = []Part{part}
		if p.WillTopic != "" {
			will := NewBody("will", p.WillBody)
			will.Fields = append(will.Fields, segments(p.WillTopic, 0, "willtopic")...)
			m.Parts = append(m.Parts, will)
		}
	case Subscribe:
		m.Type = "subscribe"
		part := Part{Name: "subscribe"}
		for i, f := range p.Filters {
			name := "subscribe"
			if i > 0 {
				name += strconv.Itoa(i)
			}
			part.Fields = append(part.Fields, Field{Path: name, Value: f})
			part.Fields = append(part.Fields, segments(f, 0, name)...)
		}
		m.Parts = []Part{part}
	case Publish:
		m.Type = "publish"
		m.Parts = []Part{
			{Name: "topic", Data: []byte(p.Topic), Fields: segments(p.Topic, 0, "topic")},
			NewBody("body", p.Body),
		}
	default:
		m.Type = "mqtt"
	}
	return m
}

type packetReader struct {
	b   []byte
	bad bool
}

func (r *packetReader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.bad = true
		return make([]byte, max(0, min(n, 8)))
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *packetReader) u8() byte      { return r.take(1)[0] }
func (r *packetReader) u16() uint16   { return binary.BigEndian.Uint16(r.take(2)) }
func (r *packetReader) bytes() []byte { return append([]byte(nil), r.take(int(r.u16()))...) }
func (r *packetReader) text() string  { return string(r.bytes()) }

// skip passes over the properties that version 5 adds to most packets.
func (r *packetReader) skip(version byte) {
	if version < 5 || r.bad {
		return
	}
	n := 0
	for shift := 0; shift <= 21; shift += 7 {
		c := r.u8()
		n |= int(c&127) << shift
		if c < 128 {
			break
		}
	}
	r.take(n)
}

func parsePacket(first byte, body []byte, version byte) (*Packet, error) {
	p := &Packet{Type: first >> 4, Version: version}
	r := &packetReader{b: body}
	switch p.Type {
	case Connect:
		if name := r.text(); name != "MQTT" && name != "MQIsdp" {
			return nil, errPacket
		}
		p.Version = r.u8() & 0x7f
		flags := r.u8()
		p.Clean = flags&2 != 0
		p.Keep = r.u16()
		r.skip(p.Version)
		p.Client = r.text()
		if flags&4 != 0 {
			r.skip(p.Version)
			p.WillTopic = r.text()
			p.WillBody = r.bytes()
		}
		if flags&0x80 != 0 {
			p.User = r.text()
		}
		if flags&0x40 != 0 {
			p.Pass = r.text()
		}
	case Connack:
		r.u8()
		p.Codes = []byte{r.u8()}
	case Publish:
		p.Dup, p.QoS, p.Retain = first&8 != 0, first>>1&3, first&1 != 0
		p.Topic = r.text()
		if p.QoS > 0 {
			p.ID = r.u16()
		}
		r.skip(version)
		p.Body = append([]byte(nil), r.b...)
	case Puback, Pubrec, Pubrel, Pubcomp, Unsuback:
		p.ID = r.u16()
	case Suback:
		p.ID = r.u16()
		r.skip(version)
		p.Codes = append([]byte(nil), r.b...)
	case Subscribe, Unsubscribe:
		p.ID = r.u16()
		r.skip(version)
		for len(r.b) > 0 && !r.bad {
			p.Filters = append(p.Filters, r.text())
			if p.Type == Subscribe {
				p.Asked = append(p.Asked, r.u8()&3)
			}
		}
		if len(p.Filters) == 0 {
			return nil, errPacket
		}
	case Pingreq, Pingresp, Disconnect, 15:
	default:
		return nil, errPacket
	}
	if r.bad {
		return nil, errPacket
	}
	return p, nil
}

// Bytes writes the packet for the wire.
func (p *Packet) Bytes() []byte {
	var b []byte
	str := func(s string) {
		b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
		b = append(b, s...)
	}
	props := func() {
		if p.Version >= 5 {
			b = append(b, 0)
		}
	}
	first := p.Type << 4
	switch p.Type {
	case Connect:
		if p.Version == 3 {
			str("MQIsdp")
		} else {
			str("MQTT")
		}
		var flags byte
		if p.Clean {
			flags |= 2
		}
		if p.WillTopic != "" {
			flags |= 4
		}
		if p.User != "" {
			flags |= 0x80
		}
		if p.Pass != "" {
			flags |= 0x40
		}
		b = append(b, p.Version, flags)
		b = binary.BigEndian.AppendUint16(b, p.Keep)
		props()
		str(p.Client)
		if p.WillTopic != "" {
			props()
			str(p.WillTopic)
			str(string(p.WillBody))
		}
		if p.User != "" {
			str(p.User)
		}
		if p.Pass != "" {
			str(p.Pass)
		}
	case Connack:
		b = append(b, 0, 0)
		if len(p.Codes) > 0 {
			b[1] = p.Codes[0]
		}
		props()
	case Publish:
		if p.Dup {
			first |= 8
		}
		first |= p.QoS << 1
		if p.Retain {
			first |= 1
		}
		str(p.Topic)
		if p.QoS > 0 {
			b = binary.BigEndian.AppendUint16(b, p.ID)
		}
		props()
		b = append(b, p.Body...)
	case Puback, Pubrec, Pubrel, Pubcomp:
		if p.Type == Pubrel {
			first |= 2
		}
		b = binary.BigEndian.AppendUint16(b, p.ID)
	case Suback:
		b = binary.BigEndian.AppendUint16(b, p.ID)
		props()
		b = append(b, p.Codes...)
	case Unsuback:
		b = binary.BigEndian.AppendUint16(b, p.ID)
		props()
		if p.Version >= 5 {
			b = append(b, make([]byte, len(p.Filters))...)
		}
	case Subscribe, Unsubscribe:
		first |= 2
		b = binary.BigEndian.AppendUint16(b, p.ID)
		props()
		for i, f := range p.Filters {
			str(f)
			if p.Type == Subscribe {
				var qos byte
				if i < len(p.Asked) {
					qos = p.Asked[i]
				}
				b = append(b, qos)
			}
		}
	}
	out := []byte{first}
	for n := len(b); ; {
		c := byte(n & 127)
		if n >>= 7; n > 0 {
			out = append(out, c|128)
			continue
		}
		out = append(out, c)
		break
	}
	return append(out, b...)
}

// TopicMatches applies MQTT's own wildcards.
func TopicMatches(filter, topic string) bool {
	f, t := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, seg := range f {
		if seg == "#" {
			return true
		}
		if i >= len(t) || (seg != "+" && seg != t[i]) {
			return false
		}
	}
	return len(f) == len(t)
}

// Name says what kind of packet this is.
func (p *Packet) Name() string {
	names := map[byte]string{
		Connect: "connect", Connack: "connected", Publish: "publish", Puback: "received", Pubrec: "received", Pubrel: "release", Pubcomp: "complete",
		Subscribe: "subscribe", Suback: "subscribed", Unsubscribe: "unsubscribe", Unsuback: "unsubscribed", Pingreq: "ping", Pingresp: "pong", Disconnect: "disconnect",
	}
	return names[byte(p.Type)]
}
