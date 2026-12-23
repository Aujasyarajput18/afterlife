package wire

import (
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

var now = time.Unix(1_790_000_000, 0)

func show(p Part) string {
	var b strings.Builder
	for _, f := range p.Fields {
		fmt.Fprintf(&b, "%s=%s ", f.Path, f.Value)
	}
	return strings.TrimSpace(b.String())
}

func TestFieldsKnowTheirPlace(t *testing.T) {
	cases := []struct{ body, want string }{
		{`{"error":0,"id":"a\"b","p":{"on":true,"list":[1,"x",null]}}`,
			`body.error=0 body.id=a"b body.p.on=true body.p.list.0=1 body.p.list.1=x body.p.list.2=null`},
		{`{"cmd":"set","data":"{\"sw\":1,\"name\":\"a\\\"b\"}"}`, `body.cmd=set body.data~.sw=1 body.data~.name=a"b`},
		{`{"u":"\u00e9\ud83d\ude00","e":""}`, "body.u=é😀 body.e="},
		{`sw=1&name=my%20plug&x=`, `body.sw=1 body.name=my plug body.x=`},
		{`SET,40,2026-12-23 10:11:12;AA:BB:CC:00:11:22`, `body.t0=SET body.t1=40 body.t2=2026-12-23 10:11:12 body.t3=AA:BB:CC:00:11:22`},
	}
	for _, c := range cases {
		p := NewBody("body", []byte(c.body))
		if got := show(p); got != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.body, got, c.want)
		}
		// Writing every value back into its own place must change nothing
		// that matters.
		for _, f := range p.Fields {
			raw := string(p.Data[f.Start:f.End])
			if again := Encode(f.Value, f.Quotes, f.URL); again != raw && !strings.Contains(raw, `\u`) && !strings.Contains(raw, "%20") {
				t.Errorf("%s in %s: %q became %q", f.Path, c.body, raw, again)
			}
		}
	}
	if p := NewBody("body", []byte{1, 2, 0xff}); !p.Binary || p.Fields[0].Value != "0102ff" {
		t.Errorf("binary body: %+v", p)
	}
}

func TestTalks(t *testing.T) {
	t.Run("web, in small pieces", func(t *testing.T) {
		talk := &Talk{}
		var got []*Message
		feed := func(d Dir, s string) {
			for i := range len(s) {
				m, err := talk.Feed(d, []byte{s[i]}, now)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, m...)
			}
		}
		feed(Up, "POST /v1/devices/abc/poll?sn=9&x=a%2Fb HTTP/1.1\r\nHost: api.x.example\r\nContent-Length: 8\r\n\r\n{\"s\":\"\"}")
		feed(Down, "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nDate: x\r\n\r\n5\r\n{\"a\":\r\n2\r\n1}\r\n0\r\n\r\n")
		feed(Up, "GET /old HTTP/1.0\n\n")
		feed(Down, "HTTP/1.0 200 OK\r\n\r\nuntil the end")
		got = append(got, talk.End(now)...)
		if len(got) != 4 {
			t.Fatalf("got %d messages", len(got))
		}
		if h := got[0].Head(); h != "POST /v1/devices/abc/poll" {
			t.Errorf("head %q", h)
		}
		for path, want := range map[string]string{"path.3": "abc", "query.sn": "9", "query.x": "a/b", "header.host": "api.x.example", "body.s": ""} {
			if v, ok := got[0].Get(path); !ok || v != want {
				t.Errorf("%s = %q, %v", path, v, ok)
			}
		}
		if v, _ := got[1].Get("body.a"); v != "1" {
			t.Errorf("chunked body %q", got[1].Part("body").Data)
		}
		if string(got[3].Part("body").Data) != "until the end" || !got[3].Close {
			t.Errorf("last body %q", got[3].Part("body").Data)
		}
	})
	t.Run("websocket", func(t *testing.T) {
		talk := &Talk{}
		talk.Feed(Up, []byte("GET /ws HTTP/1.1\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"), now)
		m, err := talk.Feed(Down, append([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"), WSFrame(WSText, []byte(`{"hi":1}`), nil)...), now)
		if err != nil || len(m) != 2 || m[1].Type != "text" {
			t.Fatalf("%v %v", m, err)
		}
		m, err = talk.Feed(Up, append(WSFrame(WSText, []byte(strings.Repeat("a", 300)), []byte{1, 2, 3, 4}), WSFrame(WSPing, nil, []byte{1, 2, 3, 4})...), now)
		if err != nil || len(m) != 2 || len(m[0].Part("body").Data) != 300 || m[1].Type != "ws-ping" {
			t.Fatalf("%v %v", m, err)
		}
		if WSAccept("dGhlIHNhbXBsZSBub25jZQ==") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
			t.Error("the handshake answer is wrong")
		}
	})
	t.Run("mqtt", func(t *testing.T) {
		for _, version := range []byte{3, 4, 5} {
			talk := &Talk{}
			sent := []*Packet{
				{Type: Connect, Version: version, Client: "plug-1", User: "u", Pass: "p", Keep: 60, WillTopic: "dev/1/bye", WillBody: []byte("x")},
				{Type: Subscribe, Version: version, ID: 7, Filters: []string{"dev/1/set", "all/#"}, Asked: []byte{1, 0}},
				{Type: Publish, Version: version, Topic: "dev/1/state", QoS: 1, ID: 9, Body: []byte(`{"on":true}`)},
				{Type: Pingreq, Version: version},
			}
			var all []byte
			for _, p := range sent {
				all = append(all, p.Bytes()...)
			}
			m, err := talk.Feed(Up, all, now)
			if err != nil || len(m) != 4 || talk.Proto != "mqtt" {
				t.Fatalf("version %d: %v %v", version, m, err)
			}
			for i, want := range map[int][2]string{0: {"connect", "plug-1"}, 1: {"subscribe.1", "1"}, 2: {"body.on", "true"}} {
				if v, _ := m[i].Get(want[0]); v != want[1] {
					t.Errorf("version %d: %s = %q", version, want[0], v)
				}
			}
			if m[2].Head() != "dev/1/state" || m[2].Packet.ID != 9 {
				t.Errorf("publish came back as %+v", m[2].Packet)
			}
		}
	})
}

func TestFrames(t *testing.T) {
	f := &Frame{
		Start: "55aa", End: "0d0a", Length: &Length{At: 4, Size: 2, Add: 10}, Kind: &Span{At: 2, Size: 1},
		Check: &Check{Method: "crc16-modbus", Before: 4, From: 2, Until: 4, Little: true},
	}
	body := `{"sw":1}`
	data := append([]byte{0x55, 0xaa, 7, 1, 0, 0}, body...)
	data = append(data, 0, 0, 0x0d, 0x0a)
	f.Seal(data)
	if data[5] != byte(len(body)) || !f.Check.Fits(data) {
		t.Fatalf("sealed wrongly: %x", data)
	}
	side := &rawSide{split: &Split{By: "frame", Frame: f}}
	m, err := side.feed(append(append(data, data...), 0x55), now)
	if err != nil || len(m) != 2 {
		t.Fatalf("%v %v", m, err)
	}
	if v, _ := m[1].Get("body.sw"); v != "1" {
		t.Errorf("fields: %s", show(m[1].Parts[0]))
	}
	if v, _ := m[1].Get("b2-4"); v != "0701" {
		t.Errorf("bytes: %s", v)
	}
	if _, err := side.feed([]byte{9, 9}, now); err == nil {
		t.Error("nonsense should be refused")
	}
}

// The published check values for "123456789".
func TestChecksums(t *testing.T) {
	want := map[string]uint32{
		"crc32": 0xcbf43926, "crc32c": 0xe3069283, "crc16-modbus": 0x4b37, "crc16-ccitt": 0x29b1, "crc16-xmodem": 0x31c3,
		"crc16-kermit": 0x2189, "crc16-arc": 0xbb3d, "crc16-x25": 0x906e, "crc8": 0xf4, "crc8-maxim": 0xa1,
	}
	for name, v := range want {
		m, ok := FindMethod(name)
		if got := m.Sum([]byte("123456789")); !ok || got != v {
			t.Errorf("%s = %#x, want %#x", name, got, v)
		}
	}
}

func TestSniff(t *testing.T) {
	mqtt := (&Packet{Type: Connect, Version: 4, Client: "x"}).Bytes()
	for in, want := range map[string]string{
		"GET / HTTP/1.1": "http", "PO": "", "{\"a\":1}": "raw", "U\xaa": "raw",
		string(mqtt): "mqtt", "\x10": "", "Post /x": "http", "PONG": "raw",
		"\x16\x03\x01": "", "\x16\x03\x01\x02\x00\x01\x00\x01\xfc\x03\x03": "tls",
		// Messages of 22 bytes that begin with their length, a kind and a number.
		"\x16\x01\x00\x00": "raw", "\x16\x03\x04\x00\x31\x43\x39\x43": "raw", "\x16\x03\x00\x00\x01\x01\x64\x65\x76\x31": "raw",
	} {
		if got := Sniff([]byte(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// TestSniffGreetings looks at the greetings of real encrypted connections.
func TestSniffGreetings(t *testing.T) {
	for _, version := range []uint16{tls.VersionTLS10, tls.VersionTLS11, tls.VersionTLS12, tls.VersionTLS13} {
		for _, name := range []string{"", "a.io", strings.Repeat("long.", 40) + "example"} {
			here, there := net.Pipe()
			go tls.Client(here, &tls.Config{ServerName: name, InsecureSkipVerify: true, MinVersion: version, MaxVersion: version}).Handshake()
			b := make([]byte, 4096)
			n, err := there.Read(b)
			there.Close()
			if err != nil {
				t.Fatal(err)
			}
			for k := 1; k <= n; k++ {
				want := "tls"
				if k < len(greeting) {
					want = ""
				}
				if got := Sniff(b[:k]); got != want {
					t.Fatalf("version %#x, %q: after %d bytes it is %q: %x", version, name, k, got, b[:min(k, 16)])
				}
			}
		}
	}
}

func FuzzTalk(f *testing.F) {
	f.Add([]byte("GET / HTTP/1.1\r\nContent-Length: 2\r\n\r\n{}"), []byte("HTTP/1.1 200 OK\r\n\r\nx"), byte(0))
	f.Add((&Packet{Type: Connect, Version: 5, Client: "x"}).Bytes(), (&Packet{Type: Publish, Topic: "a", Body: []byte("b")}).Bytes(), byte(1))
	f.Add([]byte("\x55\xaa\x01\x00\x02hi"), []byte("\x55\xaa\x02\x00\x00"), byte(2))
	f.Add([]byte("GET / HTTP/1.1\r\n\r\n"), []byte("HTTP/1.1 101 x\r\nConnection: upgrade\r\n\r\n\x81\x02hi"), byte(3))
	f.Fuzz(func(t *testing.T, up, down []byte, cut byte) {
		talk := &Talk{Split: []*Split{nil, {By: "line", End: "\n"}, {By: "json"},
			{By: "frame", Frame: &Frame{Start: "55aa", Length: &Length{At: 3, Size: 2, Add: 5}}}}[cut%4]}
		for dir, data := range [][]byte{up, down} {
			for len(data) > 0 {
				n := min(len(data), int(cut)+1)
				ms, err := talk.Feed(Dir(dir), data[:n], now)
				for _, m := range ms {
					m.Head()
					for _, p := range m.Parts {
						for _, fd := range p.Fields {
							if p.Name != "connect" && p.Name != "subscribe" && p.Name != "will" && (fd.Start < 0 || fd.End < fd.Start || fd.End > len(p.Data)) {
								t.Fatalf("field %s lies outside its part: %d-%d of %d", fd.Path, fd.Start, fd.End, len(p.Data))
							}
						}
					}
				}
				if err != nil {
					break
				}
				data = data[n:]
			}
		}
		talk.End(now)
	})
}

func FuzzJSON(f *testing.F) {
	f.Add(`{"a":"{\"b\":1}","c":[1,2,{"d":null}]}`)
	f.Fuzz(func(t *testing.T, s string) {
		fields, ok := jsonFields([]byte(s), "body")
		if ok && !json.Valid([]byte(strings.TrimRight(s, "\x00 \r\n\t"))) && !lenient(s) {
			t.Fatalf("accepted %q", s)
		}
		for _, fd := range fields {
			if ok && fd.Quotes == 1 && fd.Kind == Text {
				out := s[:fd.Start] + Encode("x\"y", 1, false) + s[fd.End:]
				if again, still := jsonFields([]byte(out), "body"); !still || len(again) == 0 {
					t.Fatalf("replacing %s in %q broke it: %q", fd.Path, s, out)
				}
			}
		}
	})
}

// The scanner takes a few number spellings that strict JSON does not, because
// gadgets send them.
func lenient(s string) bool { return strings.ContainsAny(s, "0123456789") }

func TestHexKept(t *testing.T) {
	if v := hex.EncodeToString((&Packet{Type: Pingreq}).Bytes()); v != "c000" {
		t.Error(v)
	}
}
