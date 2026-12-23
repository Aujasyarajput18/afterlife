package wire

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"time"
)

// WebSocket frame types.
const (
	WSText   = 1
	WSBinary = 2
	WSClose  = 8
	WSPing   = 9
	WSPong   = 10
)

// wsSide reads one direction of a WebSocket connection.
type wsSide struct {
	dir  Dir
	buf  []byte
	op   byte // of a message that comes in pieces
	part []byte
}

func (w *wsSide) feed(data []byte, at time.Time) (out []*Message, err error) {
	w.buf = append(w.buf, data...)
	for {
		b := w.buf
		if len(b) < 2 {
			return out, nil
		}
		if b[0]&0x70 != 0 {
			return out, errors.New("this WebSocket uses an extension")
		}
		size, at0 := uint64(b[1]&127), 2
		switch size {
		case 126:
			if len(b) < 4 {
				return out, nil
			}
			size, at0 = uint64(binary.BigEndian.Uint16(b[2:])), 4
		case 127:
			if len(b) < 10 {
				return out, nil
			}
			size, at0 = binary.BigEndian.Uint64(b[2:]), 10
		}
		if size > maxPacket {
			return out, errTooBig
		}
		var mask []byte
		if b[1]&128 != 0 {
			if len(b) < at0+4 {
				return out, nil
			}
			mask = b[at0 : at0+4]
			at0 += 4
		}
		if uint64(len(b)-at0) < size {
			return out, nil
		}
		body := append([]byte(nil), b[at0:at0+int(size)]...)
		for i := range body {
			if mask != nil {
				body[i] ^= mask[i&3]
			}
		}
		w.buf = b[at0+int(size):]
		op, last := b[0]&15, b[0]&128 != 0
		if op >= 8 {
			name := map[byte]string{WSClose: "ws-close", WSPing: "ws-ping", WSPong: "ws-pong"}[op]
			out = append(out, &Message{Dir: w.dir, At: at, Type: name, Parts: []Part{{Name: "control", Data: body, Binary: true}}})
			continue
		}
		if op != 0 {
			w.op, w.part = op, nil
		}
		if w.part = append(w.part, body...); len(w.part) > maxPacket {
			return out, errTooBig
		}
		if last {
			name := "text"
			if w.op == WSBinary {
				name = "binary"
			}
			out = append(out, &Message{Dir: w.dir, At: at, Type: name, Parts: []Part{NewBody("body", w.part)}})
			w.part = nil
		}
	}
}

// WSFrame writes one WebSocket frame. Gadgets must mask what they send;
// companies must not.
func WSFrame(op byte, body []byte, mask []byte) []byte {
	b := []byte{0x80 | op}
	var flag byte
	if mask != nil {
		flag = 128
	}
	switch n := len(body); {
	case n < 126:
		b = append(b, flag|byte(n))
	case n < 1<<16:
		b = binary.BigEndian.AppendUint16(append(b, flag|126), uint16(n))
	default:
		b = binary.BigEndian.AppendUint64(append(b, flag|127), uint64(n))
	}
	if mask == nil {
		return append(b, body...)
	}
	b = append(b, mask...)
	for i, c := range body {
		b = append(b, c^mask[i&3])
	}
	return b
}

// WSAccept answers the key a gadget sends when it opens a WebSocket.
func WSAccept(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}
