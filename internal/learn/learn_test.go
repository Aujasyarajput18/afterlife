package learn

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

var start = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// lamp is a lesson with a lamp that speaks JSON, one message per line. idle
// is how often it says how it is between two steps.
func lamp(steps []string, idle int) *record.Recording {
	r := &record.Recording{Gadget: "Test lamp", Started: start}
	at, conn, nr := 1.0, 0, 500
	dice := rand.New(rand.NewPCG(1, 2)) // people are not clockwork
	power, level := "0", 100
	add := func(e record.Event) {
		e.At = at
		r.Events = append(r.Events, e)
		at += 0.05
	}
	up := func(format string, a ...any) {
		add(record.Event{Kind: record.Up, Conn: conn, Text: fmt.Sprintf(format, a...) + "\n"})
	}
	down := func(format string, a ...any) {
		add(record.Event{Kind: record.Down, Conn: conn, Text: fmt.Sprintf(format, a...) + "\n"})
	}
	state := func() {
		up(`{"cmd":"state","sw":%s,"dim":%d}`, power, level*10)
		down(`{"cmd":"ok","ts":%d}`, start.Unix()+int64(at))
	}
	for i, step := range steps {
		if i%4 == 0 {
			if conn > 0 {
				add(record.Event{Kind: record.Close, Conn: conn, By: "gadget"})
			}
			conn++
			add(record.Event{Kind: record.DNS, Host: "mq.lamp.example"})
			add(record.Event{Kind: record.Open, Conn: conn, Host: "mq.lamp.example", Port: 4000})
			up(`{"cmd":"hello","id":"8f31aa07"}`)
			down(`{"cmd":"welcome","id":"8f31aa07","ts":%d}`, start.Unix()+int64(at))
			state()
		}
		for range idle {
			at += 2
			state()
		}
		at += 2 + 3*dice.Float64()
		since := at
		at += 0.7 + 2*dice.Float64()
		control, value, _ := strings.Cut(step, " ")
		if nr++; control == "power" {
			power = map[string]string{"on": "1", "off": "0"}[value]
			down(`{"cmd":"set","nr":%d,"sw":%s}`, nr, power)
		} else {
			level, _ = strconv.Atoi(value)
			down(`{"cmd":"set","nr":%d,"dim":%d}`, nr, level*10)
		}
		state()
		at++
		add(record.Event{Kind: record.Mark, Since: since, Control: control, Value: value})
	}
	at += 5
	state()
	return r
}

var lampSteps = []string{
	"power on", "power off", "power on", "power off", "power on", "brightness 10", "brightness 100", "brightness 50",
	"brightness 75", "power off", "brightness 30", "power on", "brightness 85",
}

// What has to come out of it.
const lampPack = `afterlife: 1
gadget:
  name: Test lamp
  kind: bulb
servers:
  main:
    host: mq.lamp.example
    port: 4000
    speaks: raw
    split:
      by: line
      end: "\n"
says:
  - name: hello
    to: main
    type: line
    with:
      body.cmd: hello
    answer:
      text: '{"cmd":"welcome","id":"{{id}}","ts":{{ts}}}'
      holes:
        id:
          copy: body.id
        ts:
          clock: s
    seen: 4
  - name: state
    to: main
    type: line
    with:
      body.cmd: state
    reports:
      - control: power
        at: body.sw
        values:
          "off": "0"
          "on": "1"
      - control: brightness
        at: body.dim
        scale: [0, 1000]
    answer:
      text: '{"cmd":"ok","ts":{{ts}}}'
      holes:
        ts:
          clock: s
    seen: 31
commands:
  - sets:
      - power
    to: main
    message:
      text: '{"cmd":"set","nr":{{nr}},"sw":{{sw}}}'
      holes:
        nr:
          count: always
          start: 514
        sw:
          control: power
          values:
            "off": "0"
            "on": "1"
    seen: 7
  - sets:
      - brightness
    to: main
    message:
      text: '{"cmd":"set","nr":{{nr}},"dim":{{dim}}}'
      holes:
        dim:
          control: brightness
          scale: [0, 1000]
        nr:
          count: always
          start: 514
    seen: 6
`

func written(t testing.TB, res *Result) string {
	t.Helper()
	if res.Pack == nil {
		return "no pack"
	}
	var b bytes.Buffer
	if err := res.Pack.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestLamp(t *testing.T) {
	r := lamp(lampSteps, 1)
	res, err := Learn(r, "Test lamp", "bulb")
	if err != nil || res.Verdict != Ready {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := written(t, res); got != lampPack {
		t.Errorf("the pack is\n%s", got)
	}
	res, x, err := Prove(r, "Test lamp", "bulb", start)
	if err != nil || x.Right != x.Of || x.Of < 5 || res.Pack.Proof == nil || res.Pack.Proof.Right != x.Right {
		t.Errorf("the hidden test: %+v, %v", x, err)
	}
	// Nothing in the pack may belong to this one lamp.
	if s := written(t, res); strings.Contains(s, "8f31aa07") {
		t.Errorf("the pack knows the lamp's name:\n%s", s)
	}
}

// TestLittle gives the learner less and less. It has to say so, instead of
// making something up.
func TestLittle(t *testing.T) {
	for n := range lampSteps {
		res, err := Learn(lamp(lampSteps[:n], 1), "Test lamp", "bulb")
		if err != nil {
			if n > 1 {
				t.Errorf("after %d steps: %v", n, err)
			}
			continue
		}
		can := []string{}
		if res.Pack != nil {
			can = res.Pack.Can()
		}
		if n < 2 && len(can) > 0 || n < 7 && slices.Contains(can, "brightness") || n > 8 && len(can) != 2 {
			t.Errorf("after %d steps it can do %v: %s %q", n, can, res.Verdict, res.Why)
		}
		if len(can) == 0 != (res.Verdict == Nothing) || res.Verdict != Ready && len(res.Why) == 0 {
			t.Errorf("after %d steps: %s %q with %v", n, res.Verdict, res.Why, can)
		}
	}
}

// examples are the recordings that come with Afterlife.
func examples(t testing.TB) map[string]*record.Recording {
	t.Helper()
	names, err := filepath.Glob("../../examples/*.alrec")
	if err != nil || len(names) == 0 {
		t.Fatal("the examples are missing")
	}
	out := map[string]*record.Recording{"by hand": lamp(lampSteps, 1)}
	for _, name := range names {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		r, err := record.Read(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(name)] = r
	}
	return out
}

// spoil makes the owner of a recording a careless one.
func spoil(r *record.Recording, dice *rand.Rand) *record.Recording {
	var marks []record.Event
	for _, k := range r.Marks() {
		if n, err := strconv.Atoi(k.Value); err == nil {
			k.Value = strconv.Itoa(min(max(n+dice.IntN(9)-4, 0), 100))
		}
		if dice.IntN(8) == 0 && k.Control == "power" {
			k.Value = map[string]string{"on": "off", "off": "on"}[k.Value]
		}
		if dice.IntN(8) > 0 {
			marks = append(marks, k)
		}
	}
	return r.With(marks)
}

// TestSameAgain learns from the same recording several times. Two people with
// the same recording have to get the same pack.
func TestSameAgain(t *testing.T) {
	dice := rand.New(rand.NewPCG(7, 7))
	for name, r := range examples(t) {
		for round := range 4 {
			if round > 0 {
				r = spoil(r, dice)
			}
			t.Run(fmt.Sprint(name, " ", round), func(t *testing.T) {
				t.Parallel()
				first := ""
				for i := range 12 {
					res, x, err := Prove(r, name, "", start)
					got := fmt.Sprint(err)
					if res != nil {
						got += fmt.Sprintf(" %s %q %q %q\n%s", res.Verdict, res.Why, res.Notes, res.Again(), written(t, res))
					}
					if x != nil {
						for _, c := range x.Checks { // what is made up is different every time
							got += fmt.Sprintf("\n%v %s %v %v %s", c.At, c.Name, c.Right, c.New, c.Want)
						}
					}
					if i == 0 {
						first = got
					} else if got != first {
						a, b := strings.Split(first, "\n"), strings.Split(got, "\n")
						for n := range min(len(a), len(b)) {
							if a[n] != b[n] {
								t.Fatalf("round %d, line %d:\n  the first time %s\n  now            %s", i, n+1, a[n], b[n])
							}
						}
						t.Fatalf("%d lines the first time, now %d", len(a), len(b))
					}
				}
			})
		}
	}
}

// TestLongLesson makes sure that a talkative gadget can be learned from
// before its owner falls asleep.
func TestLongLesson(t *testing.T) {
	r := lamp(lampSteps, 400) // about three hours
	began := time.Now()
	res, x, err := Prove(r, "Test lamp", "bulb", start)
	took := time.Since(began)
	if err != nil || res.Verdict != Ready || x.Right != x.Of {
		t.Fatalf("%+v %+v %v", res, x, err)
	}
	t.Logf("%d events in %v", len(r.Events), took)
	if took > 20*time.Second {
		t.Errorf("%d events take %v", len(r.Events), took)
	}
}

// TestQuickGadget has a gadget that is given a token and shows it elsewhere
// within the same millisecond. The company must not seem to repeat what the
// gadget said first.
func TestQuickGadget(t *testing.T) {
	r := &record.Recording{Gadget: "Quick plug", Started: start}
	dice := rand.New(rand.NewPCG(5, 6))
	at, conn, token, power := 0.0, 1, "6f0c81d2a4b39e57", 0
	add := func(e record.Event) { e.At = at; r.Events = append(r.Events, e) }
	say := func(kind string, conn int, format string, a ...any) {
		add(record.Event{Kind: kind, Conn: conn, Text: fmt.Sprintf(format, a...) + "\n"})
	}
	open := func() { // the main server comes first in the recording
		add(record.Event{Kind: record.Open, Conn: conn, Host: "main.plug.example", Port: 4000})
		say(record.Up, conn, `{"cmd":"hello","token":"%s"}`, token)
		at += 0.05
		say(record.Down, conn, `{"cmd":"welcome"}`)
	}
	open()
	for i := range 12 {
		if i%3 == 0 {
			at += 3
			add(record.Event{Kind: record.Close, Conn: conn, By: "gadget"})
			add(record.Event{Kind: record.Open, Conn: conn + 1, Host: "door.plug.example", Port: 4001})
			say(record.Up, conn+1, `{"cmd":"where","id":"8f31aa07"}`)
			at += 0.05
			token = fmt.Sprintf("%016x", dice.Uint64())
			say(record.Down, conn+1, `{"cmd":"there","token":"%s"}`, token)
			conn += 2
			open()
			add(record.Event{Kind: record.Close, Conn: conn - 1, By: "gadget"})
		}
		at += 2 + 3*dice.Float64()
		since := at
		at += 1 + dice.Float64()
		power = 1 - power
		say(record.Down, conn, `{"cmd":"set","sw":%d}`, power)
		at += 0.05
		say(record.Up, conn, `{"cmd":"state","sw":%d,"token":"%s"}`, power, token)
		at++
		add(record.Event{Kind: record.Mark, Since: since, Control: "power", Value: []string{"off", "on"}[power]})
	}
	res, err := Learn(r, "Quick plug", "plug")
	if err != nil || res.Verdict != Ready {
		t.Fatalf("%+v %v", res, err)
	}
	for _, m := range res.Pack.Says {
		if m.To == "door" && m.Answer != nil {
			if h := m.Answer.Holes["token"]; h.Invent == nil {
				t.Errorf("the token is explained like this: %+v", h)
			}
			return
		}
	}
	t.Error("nothing was learned about the server at the door:\n" + written(t, res))
}

// TestRunningNumber has binary messages with a running number right after the
// byte that says what they are. In a short recording that number never comes
// twice, so it seems to explain everything.
func TestRunningNumber(t *testing.T) {
	var whole []chunk
	add := func(dir wire.Dir, kind byte, text string) {
		whole = append(whole, chunk{dir: dir, data: append([]byte{0xaa, 0x03, kind, byte(len(whole))}, text...)})
	}
	for i := range 5 {
		add(wire.Up, 8, `{"on":1,"dim":50}`)
		add(wire.Down, 9, `{"ok":true}`)
		add(wire.Down, 2, []string{`{"on":0}`, `{"dim":20}`}[i%2]) // two sorts of orders
		add(wire.Up, 3, `{"done":true}`)
	}
	if k := findKind(&wire.Frame{Start: "aa03"}, whole); k == nil || k.At != 2 {
		t.Errorf("the kind is at %+v, and not at byte 2", k)
	}
}

// TestCoincidence has a company that says the same thing every five seconds.
// Every order happens to be carried out shortly before that. Still, the company
// does not answer the gadget: it would have said it anyway.
func TestCoincidence(t *testing.T) {
	r := &record.Recording{Gadget: "Plug", Started: start}
	at := 1.0
	add := func(e record.Event) { e.At = at; r.Events = append(r.Events, e) }
	say := func(kind, text string) { add(record.Event{Kind: kind, Conn: 1, Text: text + "\n"}) }
	add(record.Event{Kind: record.Open, Conn: 1, Host: "main.plug.example", Port: 4000})
	say(record.Up, `{"cmd":"hello","id":"8f31aa07"}`)
	at += 0.05
	say(record.Down, `{"cmd":"welcome"}`)
	for i := range 24 {
		at = 6 + 5*float64(i)
		say(record.Down, `{"cmd":"still there?"}`)
		at += 0.02
		say(record.Up, `{"cmd":"yes"}`)
		if i%3 == 1 {
			at += 2 + 0.1*float64(i%4)
			since, power := at-1, i/3%2
			say(record.Down, fmt.Sprintf(`{"cmd":"set","sw":%d}`, power))
			at += 0.02
			say(record.Up, `{"cmd":"done"}`)
			at += 0.5
			add(record.Event{Kind: record.Mark, Since: since, Control: "power", Value: []string{"off", "on"}[power]})
		}
	}
	res, err := Learn(r, "Plug", "plug")
	if err != nil || res.Verdict != Ready {
		t.Fatalf("%+v %v", res, err)
	}
	if len(res.Pack.Beats) != 1 {
		t.Errorf("the company said something regularly, but the pack has %d of that", len(res.Pack.Beats))
	}
	for _, m := range res.Pack.Says {
		if m.Name != "hello" && m.Answer != nil {
			t.Errorf("%q seems to get an answer", m.Name)
		}
	}
	if t.Failed() {
		t.Log(written(t, res))
	}
}

// FuzzLearn learns from recordings that are damaged or made up. It may refuse
// them, but it must neither crash nor think forever.
func FuzzLearn(f *testing.F) {
	var b bytes.Buffer
	lamp(lampSteps[:9], 0).Write(&b)
	f.Add(b.Bytes())
	f.Fuzz(func(t *testing.T, text []byte) {
		if len(text) > 20_000 {
			return
		}
		r, err := record.Read(bytes.NewReader(text))
		if err != nil {
			return
		}
		began := time.Now()
		res, _, err := Prove(r, "x", "", start)
		if took := time.Since(began); took > 10*time.Second {
			t.Fatalf("%d bytes take %v", len(text), took)
		}
		if err == nil && res.Pack != nil {
			if err := res.Pack.Check(); err != nil {
				t.Fatalf("the pack is not valid: %v", err)
			}
		}
	})
}
