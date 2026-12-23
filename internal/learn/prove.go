package learn

import (
	"cmp"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/engine"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Exam compares what Afterlife would have said with what the company really
// said, in a part of the recording that the pack was not learned from.
type Exam struct {
	From    time.Duration // the hidden part begins here
	Length  time.Duration // and lasts this long
	Actions int           // things the owner did in it
	Right   int
	Of      int
	New     int // messages about something that only came up in the hidden part
	Checks  []Check
	Pack    *pack.Pack // the one that was put to the test
}

// Check is one message of the exam.
type Check struct {
	At    time.Duration
	Name  string // what it was: "answer to state", "command: power"
	Right bool
	New   bool   // there was nothing like it before, so nobody could foresee it
	Want  string // what the company said; empty if it said nothing
	Got   string // what Afterlife would have said; empty if nothing
	Why   string // the difference, in words

	m *msg // what the company said
}

// ErrNoExam means the owner did too little for a part to be held back.
var ErrNoExam = errors.New("there is too little in the recording to keep a part of it for a test")

// Prove learns a pack and puts it to the test. A first pack is learned from
// the beginning of the recording only, and has to foresee every message of the
// rest. The pack that is returned was learned from all of it, and carries the
// result.
func Prove(r *record.Recording, name, kind string, now time.Time) (*Result, *Exam, error) {
	res, s, err := study(r, name, kind)
	if err != nil || res.Pack == nil {
		return res, nil, err
	}
	x, err := s.exam(r, res.Pack, name, kind)
	if err != nil {
		return res, nil, err
	}
	marks := 0
	for _, k := range s.marks {
		if k.control != "button" {
			marks++
		}
	}
	res.Pack.Proof = &pack.Proof{
		Date: now.UTC().Format(time.DateOnly), Minutes: int(math.Ceil(r.Length().Minutes())), Actions: marks,
		Hidden: fmt.Sprintf("%d%%", int(math.Round(100*float64(x.Length)/float64(max(1, r.Length()))))),
		Right:  x.Right, Of: x.Of, Guesses: res.Pack.Guesses(),
	}
	return res, x, nil
}

// exam lets a pack that only knows the beginning of a recording foresee the
// rest. It gets to see as little as it needs to learn every control.
func (s *story) exam(r *record.Recording, full *pack.Pack, name, kind string) (*Exam, error) {
	marks := slices.DeleteFunc(s.r.Marks(), func(e record.Event) bool { return e.Control == "button" })
	variety := func(marks []record.Event, control string) int {
		values := map[string]bool{}
		for _, m := range marks {
			if m.Control == control {
				values[m.Value] = true
			}
		}
		return min(len(values), map[string]int{"power": 2, "brightness": 3, "temperature": 3, "color": 4}[control])
	}
	for k := max(3, len(marks)*55/100); k <= len(marks)-1; k++ {
		if slices.ContainsFunc(pack.Controls, func(c string) bool { return variety(marks[:k], c) < variety(marks, c) }) {
			continue
		}
		at, next := marks[k-1].At, marks[k].Since
		if next == 0 {
			next = marks[k].At
		}
		at = (at + max(at, next)) / 2
		first, err := Learn(r.Until(at), name, kind)
		if err != nil || first.Pack == nil || slices.ContainsFunc(full.Can(), func(c string) bool { return !slices.Contains(first.Pack.Can(), c) }) {
			continue
		}
		from := time.Duration(at * float64(time.Second))
		x := &Exam{From: from, Length: r.Length() - from, Actions: len(marks) - k, Pack: first.Pack, Checks: s.replay(r, first.Pack, from)}
		s.review(x, r, full)
		x.tally()
		return x, nil
	}
	return nil, ErrNoExam
}

// review looks at what came up in the hidden part only. The first pack could
// not know about it, but the finished one was learned from it. If that one
// does not foresee it either, it has not been understood, and that is a
// mistake like any other.
func (s *story) review(x *Exam, r *record.Recording, full *pack.Pack) {
	defer func() {
		for i := range x.Checks {
			x.Checks[i].m = nil // or the whole recording stays in memory
		}
	}()
	if !slices.ContainsFunc(x.Checks, func(c Check) bool { return c.New }) {
		return
	}
	known := map[*msg]bool{}
	for _, c := range s.replay(r, full, x.From) {
		if c.m != nil && c.Right {
			known[c.m] = true
		}
	}
	for i := range x.Checks {
		if c := &x.Checks[i]; c.New && !known[c.m] {
			c.New = false
			c.Why += " The finished pack does not foresee it either."
		}
	}
}

func (x *Exam) tally() {
	for _, c := range x.Checks {
		switch {
		case c.New:
			x.New++
		case c.Right:
			x.Right++
			fallthrough
		default:
			x.Of++
		}
	}
}

// Test puts any pack to the test, such as one that somebody else made: it has
// to foresee everything the company said in a recording.
func Test(r *record.Recording, p *pack.Pack) (*Exam, error) {
	res, s, err := study(r, p.Gadget.Name, p.Gadget.Kind)
	if err != nil {
		return nil, err
	}
	if res.Pack == nil {
		return nil, errors.New(strings.Join(res.Why, " "))
	}
	x := &Exam{Length: r.Length(), Pack: p, Checks: s.replay(r, p, 0)}
	if len(x.Checks) == 0 {
		return nil, ErrTooLittle
	}
	x.tally()
	return x, nil
}

// said is a message Afterlife would have sent.
type said struct {
	*msg
	name  string
	holes map[string]pack.Hole
	used  bool
}

// replay lets a pack live through a recording: it hears everything the gadget
// said, at the moment it said it, and every wish of the owner. What it answers
// is compared with what the company answered, from the given moment on.
func (s *story) replay(r *record.Recording, p *pack.Pack, from time.Duration) (checks []Check) {
	e := engine.New(p, func() string { return "192.0.2.1" }, nil)
	names := map[string]string{} // host:port → server
	for name, v := range p.Servers {
		names[strings.ToLower(v.Host)+":"+strconv.Itoa(v.Port)] = name
	}
	// Both sides are read the same way, whatever the pack believes about where
	// a message ends.
	splits := map[string]*wire.Split{}
	for _, v := range s.servers {
		splits[v.host+":"+strconv.Itoa(v.port)] = v.split
	}
	talks := map[int]*wire.Talk{}
	answers := map[int][]*said{}
	hear := func(outs []engine.Out, now time.Time) {
		for _, o := range outs {
			t := talks[o.Conn]
			if t == nil {
				continue
			}
			list, _ := t.Feed(wire.Down, o.Data, now)
			for _, m := range list {
				x := &said{msg: &msg{Message: m}, name: o.Name, holes: o.Holes}
				if !x.Housekeeping() {
					answers[o.Conn] = append(answers[o.Conn], x)
				}
			}
		}
	}
	type step struct {
		at time.Time
		do func(now time.Time)
	}
	var steps []step
	for i := range r.Events {
		ev := &r.Events[i]
		at := r.Time(ev)
		switch ev.Kind {
		case record.Open:
			key := strings.ToLower(ev.Host) + ":" + strconv.Itoa(ev.Port)
			if name := names[key]; name != "" {
				steps = append(steps, step{at, func(time.Time) {
					talks[ev.Conn] = &wire.Talk{Split: splits[key]}
					e.Open(ev.Conn, name)
				}})
			}
		case record.Up:
			steps = append(steps, step{at, func(now time.Time) {
				if t := talks[ev.Conn]; t != nil {
					t.Feed(wire.Up, ev.Data(), now)
					outs, _ := e.Data(ev.Conn, ev.Data(), now)
					hear(outs, now)
				}
			}})
		case record.Close:
			// The gadget may have hung up because it had its answer, and
			// Afterlife may have given it a moment later.
			steps = append(steps, step{at.Add(time.Second), func(time.Time) { e.Close(ev.Conn) }})
		}
	}
	for _, k := range s.marks {
		if k.control == "button" {
			continue
		}
		// The wish reached the company right before it passed it on. A web
		// gadget has to come and ask, so it was before that.
		at := k.from
		if m := k.caused; m != nil {
			at = m.At.Add(-time.Millisecond)
			if m.asked != nil && m.At.Sub(m.asked.At) < 2500*time.Millisecond {
				at = m.asked.At.Add(-time.Millisecond)
			}
		}
		steps = append(steps, step{at, func(now time.Time) {
			outs, _ := e.Set(k.control, k.value, now)
			hear(outs, now)
		}})
	}
	slices.SortStableFunc(steps, func(a, b step) int { return a.at.Compare(b.at) })
	clock := r.Started
	for _, st := range steps {
		for next := e.Next(clock); next.Before(st.at); next = e.Next(clock) {
			if clock = next.Add(time.Millisecond); clock.After(st.at) {
				break
			}
			hear(e.Tick(clock), clock)
		}
		if st.at.After(clock) {
			clock = st.at
		}
		st.do(clock)
	}
	for next := e.Next(clock); next.Before(s.end.Add(reach)); next = e.Next(clock) {
		clock = next.Add(time.Millisecond)
		hear(e.Tick(clock), clock)
	}
	return s.compare(r, p, answers, from)
}

const regular = "regular message"

func (s *story) compare(r *record.Recording, p *pack.Pack, answers map[int][]*said, from time.Duration) (checks []Check) {
	begin := r.Started.Add(from)
	var asked []*msg
	for _, m := range s.msgs {
		if m.Dir == wire.Down && !m.Housekeeping() && !m.At.Before(begin) {
			asked = append(asked, m)
		}
	}
	// Everything that is right comes first, so that a mistake does not use up
	// the answer to something else, and then what is closest in time.
	type match struct {
		m   *msg
		x   *said
		d   []string
		far time.Duration
	}
	var matches []match
	for _, m := range asked {
		for _, x := range answers[m.talk.id] {
			far := x.At.Sub(m.At).Abs()
			if far > reach && !(x.name == regular && far < 2*time.Minute) {
				continue
			}
			if d := s.differences(m, x); len(d) <= 3 {
				matches = append(matches, match{m, x, d, far})
			}
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int {
		if (len(a.d) == 0) != (len(b.d) == 0) {
			return len(a.d) - len(b.d)
		}
		return cmp.Or(cmp.Compare(a.far, b.far), cmp.Compare(len(a.d), len(b.d)))
	})
	found := map[*msg]match{}
	for _, f := range matches {
		if found[f.m].x == nil && !f.x.used {
			f.x.used = true
			found[f.m] = f
		}
	}
	for _, m := range asked {
		c := Check{At: m.At.Sub(r.Started), Want: Show(m.Message), Name: m.reason(), m: m}
		switch f := found[m]; {
		case f.x == nil:
			c.Why = "Afterlife would have said nothing."
		case len(f.d) > 0:
			c.Got, c.Why = Show(f.x.Message), strings.Join(f.d, " ")
		default:
			c.Right, c.Got, c.Name = true, Show(f.x.Message), f.x.name
		}
		c.New = !c.Right && m.fresh(p, begin)
		checks = append(checks, c)
	}
	// What the company would not have said.
	for _, t := range s.talks() {
		until := t.closed
		if until.IsZero() {
			until = s.end
		}
		for _, x := range answers[t.id] {
			if !x.used && x.name != regular && !x.At.Before(begin) && until.Sub(x.At) > time.Second {
				checks = append(checks, Check{At: x.At.Sub(r.Started), Name: x.name, Got: Show(x.Message), Why: "The company said nothing."})
			}
		}
	}
	slices.SortStableFunc(checks, func(a, b Check) int { return cmp.Compare(a.At, b.At) })
	return checks
}

// fresh reports whether a message was caused by something that never happened
// before a moment, or not often enough to see a rhythm in it.
func (m *msg) fresh(p *pack.Pack, begin time.Time) bool {
	switch {
	case m.cause != nil:
		return false
	case m.class == nil:
		return false
	}
	var before []*msg
	for _, x := range m.class.msgs {
		if x.At.Before(begin) && x.cause == nil && (x.answers == nil) == (m.answers == nil) &&
			(m.answers == nil || x.shape == m.shape && x.answers.class == m.answers.class) {
			before = append(before, x)
		}
	}
	if m.answers == nil {
		return len(between(before)) < 5
	}
	return len(before) < 2 // one example does not show what changes
}

func (s *story) talks() (out []*talk) {
	for _, v := range s.servers {
		out = append(out, v.talks...)
	}
	return out
}

// reason says in a few words why the company said something.
func (m *msg) reason() string {
	switch {
	case m.cause != nil:
		return "command: " + m.cause.control
	case m.answers != nil && m.answers.class != nil:
		return "answer to " + m.answers.class.name
	}
	return regular
}

// differences lists what is not the same about two messages. The time, running
// numbers and made-up values cannot be foreseen; they only have to be there.
func (s *story) differences(m *msg, x *said) (out []string) {
	if m.Type != x.Type {
		return []string{"It", "is", "another", "kind of message."}
	}
	if m.Type != "response" && m.Head() != x.Head() || m.Type == "response" && status(m) != status(x.msg) {
		out = append(out, "It would have gone to another place.")
	}
	near := func(path, a, b string) bool {
		if a == b {
			return true
		}
		switch h := x.holes[path]; {
		case h.Clock != "":
			t, ok1 := moment(h.Clock, a)
			u, ok2 := moment(h.Clock, b)
			return ok1 && ok2 && t.Sub(u).Abs() <= 10*time.Second
		case h.Control != "":
			if s.changing(h.Control, m.At) {
				return true
			}
			if h.Color != "" && len(h.Scale) == 0 {
				c, ok1 := h.Codec.Decode(a)
				d, ok2 := h.Codec.Decode(b)
				return ok1 && ok2 && pack.SameValue(h.Control, c, d)
			}
			v, err1 := strconv.Atoi(a) // it may be rounded another way
			w, err2 := strconv.Atoi(b)
			return err1 == nil && err2 == nil && len(h.Scale) == 2 && abs(h.Scale[1]-h.Scale[0]) >= 100 && abs(v-w) <= 1
		default:
			return h.Count != "" || h.Invent != nil || h.Address || h.Unknown != nil
		}
	}
	fields := map[string]string{}
	x.Each(func(f *wire.Field) {
		if carries(f.Path) && f.Kind != wire.Hex {
			fields[f.Path] = f.Value
		}
	})
	named := len(fields) > 0
	m.Each(func(f *wire.Field) {
		if !carries(f.Path) || f.Kind == wire.Hex {
			return
		}
		named = true
		v, ok := fields[f.Path]
		if delete(fields, f.Path); !ok {
			out = append(out, fmt.Sprintf("%s is missing.", pack.FieldName(f.Path)))
		} else if !near(f.Path, f.Value, v) {
			out = append(out, fmt.Sprintf("%s was %q, not %q.", pack.FieldName(f.Path), short(f.Value), short(v)))
		}
	})
	for _, path := range slices.Sorted(maps.Keys(fields)) {
		out = append(out, fmt.Sprintf("%s should not be there.", pack.FieldName(path)))
	}
	if !m.binary() || !x.binary() {
		if !named && m.Body() != nil && x.Body() != nil && string(m.Body().Data) != string(x.Body().Data) {
			out = append(out, "The text is different.")
		}
		return out
	}
	a, b := m.Body().Data, x.Body().Data
	end := len(a)
	skip := func(i int) bool { return false }
	if sp := m.on.split; sp != nil && sp.Frame != nil {
		f := sp.Frame
		if named {
			end, _ = f.JSONBody(a)
		}
		skip = func(i int) bool { // these follow from the rest
			return f.Length != nil && i >= f.Length.At && i < f.Length.At+f.Length.Size ||
				f.Check != nil && i >= len(a)-f.Check.Before && i < len(a)-f.Check.Before+f.Check.Size()
		}
	}
	if !named && len(a) != len(b) {
		return append(out, fmt.Sprintf("It was %d bytes long, not %d.", len(a), len(b)))
	}
	for i := 0; i < min(end, len(b)); i++ {
		if a[i] == b[i] || skip(i) {
			continue
		}
		at, free := i, false
		for path, h := range x.holes {
			if from, to, ok := wire.ByteRange(path); ok && i >= from && i < to && to <= min(len(a), len(b)) {
				free = near(path, number(a[from:to], h), number(b[from:to], h))
				i = to - 1
				break
			}
		}
		if !free {
			out = append(out, fmt.Sprintf("Byte %d was %02x, not %02x.", at, a[at], b[at]))
		}
	}
	return out
}

// changing reports whether the owner was just changing something, so that
// nobody can tell if the company knew already.
func (s *story) changing(control string, at time.Time) bool {
	return slices.ContainsFunc(s.marks, func(k *mark) bool {
		return k.control == control && k.caused == nil && !at.Before(k.from) && !at.After(k.to)
	})
}

func number(b []byte, h pack.Hole) string {
	if h.Size == 0 {
		return hex.EncodeToString(b)
	}
	return strconv.FormatUint(wire.Uint(b, h.Little), 10)
}

func status(m *msg) string { v, _ := m.Get("status"); return v }

func short(s string) string {
	if len(s) > 60 {
		return s[:57] + "…"
	}
	return s
}

// moment reads a time in one of the styles of a pack.
func moment(style, text string) (time.Time, bool) {
	switch style {
	case "s", "ms":
		n, err := strconv.ParseInt(text, 10, 64)
		if style == "s" {
			return time.Unix(n, 0), err == nil
		}
		return time.UnixMilli(n), err == nil
	case "http":
		style = time.RFC1123
	}
	t, err := time.Parse(style, text)
	return t, err == nil
}
