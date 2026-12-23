package wire

import (
	"bytes"
	"strings"
	"time"
)

// greeting is how every encrypted connection begins: the lowest and highest
// value of each byte. The first one alone means little. Gadgets that begin
// with a length or a number of their own can begin with it too.
var greeting = [][2]byte{
	{0x16, 0x16}, {3, 3}, {0, 4}, {0, 0x40}, {0, 0xff}, // a handshake, the version, and its length
	{1, 1}, {0, 0}, {0, 0xff}, {0, 0xff}, {3, 3}, // the greeting, its length, and the version again
}

// Sniff recognizes a protocol by the first bytes a gadget sends. It returns
// "" when it needs to see more.
func Sniff(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if b[0] == greeting[0][0] {
		for i, r := range greeting {
			if i == len(b) {
				return ""
			}
			if b[i] < r[0] || b[i] > r[1] {
				return "raw"
			}
		}
		return "tls"
	}
	if b[0] == Connect<<4 {
		i := bytes.Index(b[:min(len(b), 16)], []byte("MQ"))
		if i > 0 {
			return "mqtt"
		}
		if len(b) < 12 {
			return ""
		}
		return "raw"
	}
	word, _, complete := bytes.Cut(b[:min(len(b), 12)], []byte(" "))
	for _, method := range []string{"GET", "POST", "PUT", "HEAD", "DELETE", "PATCH", "OPTIONS"} {
		if complete && strings.EqualFold(string(word), method) {
			return "http"
		}
		if !complete && len(word) <= len(method) && strings.EqualFold(string(word), method[:len(word)]) {
			return ""
		}
	}
	return "raw"
}

// Talk reads both sides of one connection.
type Talk struct {
	Proto string // http, websocket, mqtt or raw; "" until it is known
	Split *Split // how to read a raw protocol

	first    [2][]byte
	http     [2]*httpSide
	mqtt     [2]*mqttSide
	ws       [2]*wsSide
	raw      [2]*rawSide
	upgraded bool
}

// Feed adds bytes one side sent and returns the messages they complete.
func (t *Talk) Feed(dir Dir, data []byte, at time.Time) ([]*Message, error) {
	if t.Proto == "" {
		t.first[dir] = append(t.first[dir], data...)
		t.Proto = Sniff(t.first[Up])
		if len(t.first[Up]) == 0 && len(t.first[Down]) > 0 {
			t.Proto = "raw" // the company spoke first
		}
		if t.Proto == "" {
			return nil, nil
		}
		if t.Proto == "tls" {
			t.Proto = "raw"
		}
		data = t.first[dir]
	}
	switch t.Proto {
	case "http", "websocket":
		return t.web(dir, data, at)
	case "mqtt":
		if t.mqtt[0] == nil {
			version := byte(4)
			t.mqtt = [2]*mqttSide{{dir: Up, version: &version}, {dir: Down, version: &version}}
		}
		return t.mqtt[dir].feed(data, at)
	}
	if t.raw[0] == nil {
		split := t.Split
		if split == nil {
			split = &Split{By: "piece"}
		}
		t.raw = [2]*rawSide{{dir: Up, split: split}, {dir: Down, split: split}}
	}
	return t.raw[dir].feed(data, at)
}

func (t *Talk) web(dir Dir, data []byte, at time.Time) (out []*Message, err error) {
	if t.http[0] == nil {
		t.http = [2]*httpSide{{dir: Up}, {dir: Down}}
		t.ws = [2]*wsSide{{dir: Up}, {dir: Down}}
	}
	if t.upgraded {
		return t.ws[dir].feed(data, at)
	}
	out, err = t.http[dir].feed(data, at)
	if err != nil {
		return out, err
	}
	for _, m := range out {
		if status, _ := m.Get("status"); m.Type == "response" && status == "101" {
			t.Upgrade()
			more, err := t.ws[Down].feed(t.http[Down].buf, at)
			return append(out, more...), err
		}
	}
	return out, nil
}

// Upgrade switches a web connection to WebSocket.
func (t *Talk) Upgrade() {
	t.upgraded = true
	t.Proto = "websocket"
}

// End is called when the connection closes and returns a last message that
// only the closing completed.
func (t *Talk) End(at time.Time) []*Message {
	if t.http[Down] != nil && !t.upgraded {
		return t.http[Down].end(at)
	}
	return nil
}

// Rest returns the bytes of an unfinished message.
func (t *Talk) Rest(dir Dir) []byte {
	switch {
	case t.raw[0] != nil:
		return t.raw[dir].buf
	case t.mqtt[0] != nil:
		return t.mqtt[dir].buf
	case t.upgraded:
		return t.ws[dir].buf
	case t.http[0] != nil:
		return t.http[dir].buf
	}
	return t.first[dir]
}
