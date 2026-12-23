package wire

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	maxHead = 64 << 10
	maxBody = 4 << 20
)

var errTooBig = errors.New("the message is too large")

// httpSide reads one direction of an HTTP connection. It is forgiving on
// purpose: gadget firmware sends requests that a strict parser would refuse.
type httpSide struct {
	dir  Dir
	buf  []byte
	head *Message // waiting for its body
	want int      // body bytes still to come: >=0 a length, -1 chunked, -2 until the end
}

func (h *httpSide) feed(data []byte, at time.Time) (out []*Message, err error) {
	h.buf = append(h.buf, data...)
	for {
		if h.head == nil {
			for len(h.buf) > 0 && (h.buf[0] == '\r' || h.buf[0] == '\n') {
				h.buf = h.buf[1:]
			}
			n, skip := headEnd(h.buf)
			if n < 0 {
				if len(h.buf) > maxHead {
					return out, errTooBig
				}
				return out, nil
			}
			m, want, err := h.parseHead(append([]byte(nil), h.buf[:n]...))
			if err != nil {
				return out, err
			}
			h.buf, h.head, h.want = h.buf[n+skip:], m, want
		}
		var body []byte
		switch {
		case h.want >= 0:
			if len(h.buf) < h.want {
				return out, nil
			}
			body, h.buf = append([]byte(nil), h.buf[:h.want]...), h.buf[h.want:]
		case h.want == -1:
			b, used, err := unchunk(h.buf)
			if err != nil {
				return out, err
			}
			if used == 0 {
				return out, nil
			}
			body, h.buf = b, h.buf[used:]
		default:
			if len(h.buf) > maxBody {
				return out, errTooBig
			}
			return out, nil // the body ends when the connection does
		}
		out = append(out, h.done(body, at))
	}
}

func (h *httpSide) done(body []byte, at time.Time) *Message {
	m := h.head
	h.head = nil
	m.At = at
	m.Parts = append(m.Parts, NewBody("body", body))
	return m
}

// end is called when the connection closes: a body without a length is
// complete now.
func (h *httpSide) end(at time.Time) []*Message {
	if h.head != nil && h.want == -2 {
		m := h.done(append([]byte(nil), h.buf...), at)
		h.buf = nil
		return []*Message{m}
	}
	return nil
}

func headEnd(b []byte) (n, skip int) {
	i, j := bytes.Index(b, []byte("\r\n\r\n")), bytes.Index(b, []byte("\n\n"))
	if i >= 0 && (j < 0 || i < j) {
		return i, 4
	}
	if j >= 0 {
		return j, 2
	}
	return -1, 0
}

func (h *httpSide) parseHead(b []byte) (*Message, int, error) {
	line, rest, _ := bytes.Cut(b, []byte("\n"))
	start := strings.TrimRight(string(line), "\r")
	words := strings.SplitN(start, " ", 3)
	if len(words) < 2 {
		return nil, 0, fmt.Errorf("this is not HTTP: %.40q", start)
	}
	m := &Message{Dir: h.dir}
	first := Part{Name: "start", Data: []byte(start)}
	if h.dir == Up {
		m.Type = "request"
		first.Fields = append(first.Fields, Field{Path: "method", Value: words[0], End: len(words[0])})
		target, at := words[1], len(words[0])+1
		if i := strings.Index(target, "://"); i > 0 { // some gadgets send the whole address
			if j := strings.IndexByte(target[i+3:], '/'); j >= 0 {
				at += i + 3 + j
				target = target[i+3+j:]
			}
		}
		path, query, has := strings.Cut(target, "?")
		for _, s := range segments(path, at, "path") {
			if s.Path != "path.0" {
				first.Fields = append(first.Fields, s)
			}
		}
		if has {
			if q, ok := formFields([]byte(query), at+len(path)+1, "query"); ok {
				first.Fields = append(first.Fields, q...)
			}
		}
	} else {
		m.Type = "response"
		at := len(words[0]) + 1
		first.Fields = append(first.Fields, Field{Path: "status", Kind: Number, Value: words[1], Start: at, End: at + len(words[1])})
	}

	headers := Part{Name: "header", Data: rest}
	length, chunked, closing := -2, false, strings.HasSuffix(start, "HTTP/1.0") || strings.HasPrefix(start, "HTTP/1.0")
	upgrade := false
	at := 0
	for _, raw := range bytes.SplitAfter(rest, []byte("\n")) {
		text := strings.TrimRight(string(raw), "\r\n")
		name, value, ok := strings.Cut(text, ":")
		if ok {
			key := strings.ToLower(strings.TrimSpace(name))
			begin := len(name) + 1
			for begin < len(text) && text[begin] == ' ' {
				begin++
			}
			value = strings.TrimSpace(value)
			headers.Fields = append(headers.Fields, Field{Path: "header." + key, Value: value, Start: at + begin, End: at + begin + len(value)})
			switch key {
			case "content-length":
				n, err := strconv.Atoi(value)
				if err != nil || n < 0 || n > maxBody {
					return nil, 0, errTooBig
				}
				length = n
			case "transfer-encoding":
				chunked = strings.Contains(strings.ToLower(value), "chunked")
			case "connection":
				v := strings.ToLower(value)
				closing = strings.Contains(v, "close") || (closing && !strings.Contains(v, "keep-alive"))
				upgrade = strings.Contains(v, "upgrade")
			}
		}
		at += len(raw)
	}
	m.Close = closing
	m.Parts = []Part{first, headers}
	switch code := words[1]; {
	case chunked:
		return m, -1, nil
	case length >= 0:
		return m, length, nil
	case h.dir == Up, upgrade, code == "101", code == "204", code == "304":
		return m, 0, nil
	}
	return m, -2, nil
}

func unchunk(b []byte) (body []byte, used int, err error) {
	at := 0
	for {
		i := bytes.IndexByte(b[at:], '\n')
		if i < 0 {
			if len(b)-at > 1024 {
				return nil, 0, errors.New("bad chunk")
			}
			return nil, 0, nil
		}
		text, _, _ := strings.Cut(strings.TrimSpace(string(b[at:at+i])), ";")
		n, err := strconv.ParseUint(text, 16, 31)
		if err != nil {
			return nil, 0, errors.New("bad chunk")
		}
		at += i + 1
		if n == 0 {
			for { // trailers, then an empty line
				i := bytes.IndexByte(b[at:], '\n')
				if i < 0 {
					return nil, 0, nil
				}
				line := strings.TrimSpace(string(b[at : at+i]))
				at += i + 1
				if line == "" {
					if body == nil {
						body = []byte{}
					}
					return body, at, nil
				}
			}
		}
		if len(body)+int(n) > maxBody {
			return nil, 0, errTooBig
		}
		if at+int(n) > len(b) {
			return nil, 0, nil
		}
		body = append(body, b[at:at+int(n)]...)
		at += int(n)
		if at < len(b) && b[at] == '\r' {
			at++
		}
		if at >= len(b) {
			return nil, 0, nil
		}
		if b[at] == '\n' {
			at++
		}
	}
}
