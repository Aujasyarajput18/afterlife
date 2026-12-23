package engine

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/packs"
)

// A pack as somebody might write it by hand.
const byHand = `
afterlife: 1
gadget: {name: Test lamp, kind: bulb}
servers:
  main: {host: mq.lamp.example, port: 4000, speaks: raw, split: {by: line, end: "\n"}}
says:
  - name: hello
    to: main
    type: line
    with: {body.say: hello}
    has: [body.id]
    answer:
      text: '{"say":"welcome","to":"{{id}}","time":{{time}},"day":"{{day}}","token":"{{token}}"}'
      holes:
        id: {copy: body.id}
        time: {clock: s, zone: 3600}
        day: {clock: "2006-01-02"}
        token: {invent: {letters: abc, length: 8, keep: token}}
  - name: state
    to: main
    type: line
    with: {body.say: state}
    reports:
      - {control: power, at: body.on, values: {"on": "true", "off": "false"}}
      - {control: brightness, at: body.level, scale: [10, 1000]}
    answer:
      text: '{"say":"ok","token":"{{token}}"}'
      holes:
        token: {invent: {letters: abc, length: 8, keep: token}}
commands:
  - sets: [power]
    to: main
    message:
      text: '{"say":"set","id":"{{id}}","nr":{{nr}},"on":{{on}}}'
      holes:
        id: {recall: body.id, from: hello}
        nr: {count: always, start: 100}
        "on": {control: power, values: {"on": "true", "off": "false"}}
  - sets: [brightness]
    to: main
    message:
      text: '{"say":"dim","nr":{{nr}},"level":{{level}}}'
      holes:
        nr: {count: always, start: 100}
        level: {control: brightness, scale: [10, 1000]}
beats:
  - to: main
    every: 30s
    message: {text: '{"say":"still here?"}'}
`

var noon = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// desk is an engine and everything it has said.
type desk struct {
	*Engine
	t     *testing.T
	now   time.Time
	notes []Note
}

func newDesk(t *testing.T, text string) *desk {
	t.Helper()
	p, err := pack.Read(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	d := &desk{t: t, now: noon}
	d.Engine = New(p, func() string { return "192.168.1.5" }, func(n Note) { d.notes = append(d.notes, n) })
	return d
}

// hears lets the gadget say something, and returns what it is told.
func (d *desk) hears(lines ...string) string {
	d.t.Helper()
	out, err := d.Data(1, []byte(strings.Join(lines, "\n")+"\n"), d.now)
	if err != nil {
		d.t.Fatal(err)
	}
	return said(out)
}

// waits lets time go by, and returns what was said meanwhile and when.
func (d *desk) waits(long time.Duration) (out []string) {
	d.t.Helper()
	for end := d.now.Add(long); ; {
		next := d.Next(d.now)
		if next.After(end) {
			d.now = end
			return out
		}
		d.now = next.Add(time.Millisecond)
		if s := said(d.Tick(d.now)); s != "" {
			out = append(out, fmt.Sprintf("%v %s", d.now.Sub(noon).Round(100*time.Millisecond), s))
		}
	}
}

func said(out []Out) string {
	var all []string
	for _, o := range out {
		all = append(all, strings.TrimSpace(string(o.Data)))
	}
	return strings.Join(all, " | ")
}

func (d *desk) noted(kind string) (n Note) {
	d.t.Helper()
	i := slices.IndexFunc(d.notes, func(n Note) bool { return n.Kind == kind })
	if i < 0 {
		d.t.Fatalf("nobody was told %q: %+v", kind, d.notes)
	}
	n, d.notes = d.notes[i], d.notes[i+1:]
	return n
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func TestConversation(t *testing.T) {
	d := newDesk(t, byHand)
	if err := d.Open(1, "main"); err != nil {
		t.Fatal(err)
	}
	if d.Open(2, "nowhere") == nil {
		t.Error("a server that does not exist was opened")
	}
	// Nothing is sent to a gadget that has not said a word yet.
	if out, err := d.Set("power", "on", d.now); err != nil || len(out) > 0 || d.Online() {
		t.Errorf("a silent gadget was told %q, %v", said(out), err)
	}
	hello := d.hears(`{"say":"hello","id":"lamp \"7\""}`)
	token := hello[strings.LastIndex(hello, `:"`)+2 : len(hello)-2]
	expect(t, "hello", hello, fmt.Sprintf(`{"say":"welcome","to":"lamp \"7\"","time":%d,"day":"2026-12-01","token":"%s"}`, noon.Unix()+3600, token))
	if len(token) != 8 || strings.Trim(token, "abc") != "" || !d.Online() {
		t.Errorf("the token is %q", token)
	}
	d.now = d.now.Add(100 * time.Millisecond)
	expect(t, "the first report", d.hears(`{"say":"state","on":false,"level":505}`),
		fmt.Sprintf(`{"say":"ok","token":"%s"} | {"say":"set","id":"lamp \"7\"","nr":100,"on":true}`, token))
	d.now = d.now.Add(100 * time.Millisecond)
	expect(t, "the second report", d.hears(`{"say":"state","on":true,"level":505}`), fmt.Sprintf(`{"say":"ok","token":"%s"}`, token))
	if n := d.noted("done"); n.Control != "power" || n.Value != "on" || !n.Proof {
		t.Errorf("the lamp is on: %+v", n)
	}
	if want, is := d.State(); want["power"] != "on" || is["power"] != "on" || is["brightness"] != "50" {
		t.Errorf("want %v, is %v", want, is)
	}

	// Two commands at once, for a small computer. Nobody confirms the second.
	d.now = d.now.Add(time.Second)
	at := d.now.Sub(noon)
	first, _ := d.Set("power", "off", d.now)
	second, _ := d.Set("brightness", "100", d.now)
	expect(t, "the first command", said(first), `{"say":"set","id":"lamp \"7\"","nr":101,"on":false}`)
	expect(t, "the second command", said(second), "")
	d.hears(`{"say":"state","on":false,"level":505}`)
	got := strings.Join(d.waits(20*time.Second), "\n")
	expect(t, "what follows", got, strings.Join([]string{
		(at + 200*time.Millisecond).Round(100*time.Millisecond).String() + ` {"say":"dim","nr":102,"level":1000}`,
		(at + 5200*time.Millisecond).Round(100*time.Millisecond).String() + ` {"say":"dim","nr":103,"level":1000}`,
		(at + 10200*time.Millisecond).Round(100*time.Millisecond).String() + ` {"say":"dim","nr":104,"level":1000}`,
	}, "\n"))
	if n := d.noted("failed"); n.Control != "brightness" || n.Value != "100" {
		t.Errorf("the lamp is not brighter: %+v", n)
	}
	expect(t, "a while later", strings.Join(d.waits(15*time.Second), "\n"), `30s {"say":"still here?"}`)

	// Somebody uses the button on the lamp.
	d.hears(`{"say":"state","on":true,"level":10}`)
	if want, _ := d.State(); want["power"] != "on" || want["brightness"] != "0" {
		t.Errorf("after the button, Afterlife wants %v", want)
	}
	expect(t, "something nobody knows", d.hears(`{"say":"what?"}`, `{"say":"hello"}`, `nonsense`), "")
	if n := d.noted("unknown"); n.Conn != 1 {
		t.Errorf("%+v", n)
	}
	for control, value := range map[string]string{"power": "maybe", "brightness": "101", "color": "#ff0000", "volume": "3"} {
		if _, err := d.Set(control, value, d.now); err == nil {
			t.Errorf("%s was set to %s", control, value)
		}
	}
	d.Close(1)
	if _, err := d.Data(1, []byte("hello\n"), d.now); err == nil || d.Online() {
		t.Error("a closed connection still works")
	}
	if out := d.waits(5 * time.Minute); len(out) > 0 {
		t.Errorf("into the void: %q", out)
	}
}

// TestOldNews has a lamp that gave up waiting and called again. What it said
// first is read last, and is not true anymore.
func TestOldNews(t *testing.T) {
	d := newDesk(t, byHand)
	d.Open(1, "main")
	d.Open(2, "main")
	before := d.now
	late := func(line string) string {
		t.Helper()
		out, err := d.Late(2, []byte(line+"\n"), before, d.now)
		if err != nil {
			t.Fatal(err)
		}
		return said(out)
	}
	d.now = d.now.Add(3 * time.Second)
	late(`{"say":"state","on":false,"level":10}`)
	if _, is := d.State(); is["power"] != "off" || is["brightness"] != "0" {
		t.Errorf("nothing else is known, and it was not believed: %v", is)
	}
	d.now = d.now.Add(time.Second)
	d.hears(`{"say":"hello","id":"a"}`, `{"say":"state","on":true,"level":505}`)
	d.now = d.now.Add(time.Second)
	d.Set("power", "off", d.now)
	if answer := late(`{"say":"state","on":false,"level":10}`); !strings.HasPrefix(answer, `{"say":"ok"`) {
		t.Errorf("it may still be waiting, and was told %q", answer)
	}
	if want, is := d.State(); want["power"] != "off" || is["power"] != "on" || want["brightness"] != "50" || is["brightness"] != "50" || !d.Busy("power") {
		t.Errorf("old news were believed: it wants %v and says it is %v", want, is)
	}
	d.now = d.now.Add(time.Second)
	d.hears(`{"say":"state","on":false,"level":505}`)
	if _, is := d.State(); is["power"] != "off" || d.Busy("power") {
		t.Errorf("fresh news were not believed: %v", is)
	}
}

// TestRestart is Afterlife being switched off and on again. The gadget must
// not notice: it may refuse numbers that it has seen before.
func TestRestart(t *testing.T) {
	d := newDesk(t, byHand)
	d.Open(1, "main")
	hello := d.hears(`{"say":"hello","id":"A"}`)
	d.hears(`{"say":"state","on":false,"level":505}`)
	out, _ := d.Set("power", "on", d.now)
	expect(t, "before", said(out), `{"say":"set","id":"A","nr":100,"on":true}`)
	m := d.Memory()

	d = newDesk(t, byHand)
	d.Remember(m)
	d.Assume(map[string]string{"power": "on", "brightness": "nonsense"})
	d.Open(1, "main")
	token := hello[strings.LastIndex(hello, `:"`)+2 : len(hello)-2]
	expect(t, "the token", d.hears(`{"say":"state","on":true,"level":505}`), fmt.Sprintf(`{"say":"ok","token":"%s"}`, token))
	out, _ = d.Set("power", "off", d.now)
	expect(t, "after", said(out), `{"say":"set","id":"A","nr":101,"on":false}`)
}

// FuzzEngine plays packs from strangers against gadgets from strangers.
// Nothing may crash, go on forever or grow without limit.
func FuzzEngine(f *testing.F) {
	all, err := packs.All()
	if err != nil {
		f.Fatal(err)
	}
	for _, p := range all {
		var b bytes.Buffer
		p.Write(&b)
		f.Add(b.Bytes(), []byte("GET /v1/x HTTP/1.1\r\nHost: x\r\n\r\n"), uint16(9))
	}
	f.Add([]byte(byHand), []byte(`{"say":"hello","id":"A"}`+"\n"+`{"say":"state","on":false,"level":505}`+"\n"), uint16(500))
	f.Fuzz(func(t *testing.T, text, up []byte, cut uint16) {
		p, err := pack.Read(bytes.NewReader(text))
		if err != nil {
			return
		}
		var b bytes.Buffer
		if err := p.Write(&b); err != nil {
			t.Fatalf("a valid pack cannot be saved: %v", err)
		}
		again, err := pack.Read(&b)
		if err != nil {
			t.Fatalf("a saved pack is not valid: %v", err)
		}
		if len(again.Says) != len(p.Says) || !reflect.DeepEqual(again.Servers, p.Servers) {
			t.Fatal("saving a pack changes it")
		}
		p.Links()
		p.Guesses()
		p.Main()
		e := New(p, func() string { return "192.168.1.5" }, nil)
		now, size := noon, 0
		count := func(out []Out) {
			for _, o := range out {
				if size += len(o.Data); len(o.Data) > 8<<20 {
					t.Fatalf("one message of %d bytes", len(o.Data))
				}
			}
		}
		id := 0
		for name := range p.Servers {
			id++
			e.Open(id, name)
			for data := up; len(data) > 0; {
				n := min(len(data), int(cut)+1)
				out, err := e.Data(id, data[:n], now)
				count(out)
				if err != nil {
					break
				}
				data = data[n:]
			}
		}
		for control, value := range map[string]string{"power": "on", "brightness": "7", "temperature": "93", "color": "#12c456"} {
			out, _ := e.Set(control, value, now)
			count(out)
		}
		for range 40 {
			next := e.Next(now)
			if next.Before(now) {
				t.Fatal("something should have happened in the past")
			}
			now = next.Add(time.Millisecond)
			count(e.Tick(now))
		}
		m := e.Memory()
		New(p, nil, nil).Remember(m)
	})
}
