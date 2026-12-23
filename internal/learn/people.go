package learn

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// People are not precise. Asked for 50%, they stop the slider at 48, after
// passing 12 and 30. They forget a step, say "done" for another, or switch
// the light off first because they hit the wrong button. All of that spoils
// the comparison of what they wanted with what the company said.
//
// But it is enough to understand roughly how the company writes a value. Then
// its own messages tell what the owner really did, to the last digit.

// study learns from a recording, going by what the owner really did.
func study(r *record.Recording, name, kind string) (*Result, *story, error) {
	for _, k := range r.Marks() {
		if k.Control != "button" && !pack.Valid(k.Control, k.Value) {
			return nil, nil, fmt.Errorf("the recording is damaged: after %.1f seconds, it says that somebody set %q to %q", k.At, k.Control, k.Value)
		}
	}
	res, s, err := examine(r, name, kind, false)
	if err != nil {
		return nil, nil, err
	}
	did, slips := s.deeds()
	if res.hopeless || len(res.missing) == 0 && slips == (slip{}) {
		return res, s, nil // there is nothing to clear up
	}
	best := &reading{res, s, s.doubts(res), slip{}}
	try := func(did []record.Event, slips slip) {
		again, t, err := examine(r.With(did), name, kind, false)
		if err != nil || again.Pack == nil && best.res.Pack != nil {
			return
		}
		again.Did = did
		if slips != (slip{}) {
			again.Notes = append(again.Notes, slips.String())
		}
		if x := (&reading{again, t, t.doubts(again), slips}); x.doubts <= best.doubts || best.res.Did == nil && len(again.missing) <= len(best.res.missing) {
			best = x
		}
	}
	try(did, slips)
	if _, s, err := examine(r, name, kind, true); err == nil {
		try(s.deeds())
	}
	// Whatever has become clear can clear up more. Somebody who knows how the
	// company writes "off" also knows which steps never switched anything off.
	for range 3 {
		before := best
		did, more := best.s.deeds()
		if best.res.Did == nil || more == (slip{}) {
			break
		}
		try(did, slip{before.slips.near + more.near, before.slips.more + more.more, before.slips.none + more.none})
		if best == before {
			break
		}
	}
	best.res.messy = slips != (slip{}) || len(best.res.missing) > 0
	if best.res.Pack != nil {
		best.res.shaky = best.s.shaky(r)
	}
	return best.res, best.s, nil
}

// reading is one way to understand a recording.
type reading struct {
	res    *Result
	s      *story
	doubts int // how much of it stays unclear
	slips  slip
}

// doubts measures how much a result leaves unexplained: controls that are
// missing, messages of the company that the pack would not have foreseen even
// though it was learned from them, and what the gadget never seems to report.
func (s *story) doubts(res *Result) int {
	n := len(res.missing)*1000 + riddles(res.Pack)*10
	if res.Pack != nil {
		for _, c := range res.Pack.Can() {
			if !reported(res.Pack, c) {
				n++
			}
		}
		x := &Exam{Checks: s.replay(s.r, res.Pack, 0)}
		x.tally()
		n += 10 * (x.Of - x.Right)
	}
	return n
}

// riddles counts what nobody can explain in the messages that change
// something.
func riddles(p *pack.Pack) (n int) {
	if p == nil {
		return 0
	}
	count := func(m *pack.Message) {
		if m == nil || !slices.ContainsFunc(pack.Controls, m.Mentions) {
			return
		}
		for _, h := range m.Holes {
			if h.Unknown != nil {
				n++
			}
		}
	}
	for _, c := range p.Commands {
		count(c.Message)
	}
	for _, x := range p.Says {
		count(x.Answer)
	}
	return n
}

// shaky lists the controls that were found, but should be seen a few more
// times. Some were hardly ever changed. For others the company often told the
// gadget something else than the owner said: either the owner was careless, or
// the messages are misunderstood.
func (s *story) shaky(r *record.Recording) (out []string) {
	orders := s.orders()
	right, wrong := map[string]int{}, map[string]int{}
	moment := func(at float64) time.Time { return r.Started.Add(time.Duration(at * float64(time.Second))) }
	for _, k := range r.Marks() {
		if k.Control == "button" {
			continue
		}
		from, to := moment(k.Since), moment(k.At).Add(time.Second)
		last := ""
		for _, t := range orders {
			if t.At.Before(from) || t.At.After(to) {
				continue
			}
			if v, ok := t.value(k.Control); ok && slices.ContainsFunc(t.places, func(p place) bool { return p.control == k.Control }) {
				last = v
			}
		}
		switch {
		case last == "":
		case roughly(k.Control, last, k.Value):
			right[k.Control]++
		default:
			wrong[k.Control]++
		}
	}
	changes := map[string]int{}
	for _, k := range s.r.Marks() {
		changes[k.Control]++
	}
	for _, c := range pack.Controls {
		if n := changes[c]; n > 0 && n < 3 || wrong[c] > 0 && wrong[c]*3 >= wrong[c]+right[c] {
			out = append(out, c)
		}
	}
	return out
}

// roughly reports whether two values are so close that people may not care.
func roughly(control, a, b string) bool {
	switch control {
	case "power":
		return a == b
	case "color":
		return colorDistance(a, b) <= 0.15
	}
	x, _ := strconv.Atoi(a)
	y, _ := strconv.Atoi(b)
	return max(x-y, y-x) <= 10
}

// slip counts what the owner did differently from what they said.
type slip struct{ near, more, none int }

func (x slip) String() string {
	var parts []string
	add := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf(many, n))
		}
	}
	add(x.near, "one value was a little different", "%d values were a little different")
	add(x.more, "one thing was changed that nobody asked for", "%d things were changed that nobody asked for")
	add(x.none, "one step had no effect", "%d steps had no effect")
	return "The lesson did not go exactly as planned: " + strings.Join(parts, ", ") + ". That is fine. Afterlife went by what the company really told the gadget."
}

// told is something the company said about how the gadget should be.
type told struct {
	*msg
	places []place
	always bool      // answers of this kind always say it, changed or not
	since  time.Time // the one before that
}

// value reads a control out of a message.
func (t *told) value(control string) (string, bool) {
	parts, codecs := map[string]string{}, map[string]*pack.Codec{}
	for i := range t.places {
		p := &t.places[i]
		if p.control != control {
			continue
		}
		text, ok := spot{p.path, p.size, p.little}.get(t.msg)
		if !ok {
			return "", false
		}
		if !slices.Contains(pack.ColorParts, p.codec.Color) {
			return p.codec.Decode(text)
		}
		parts[p.codec.Color], codecs[p.codec.Color] = text, &p.codec
	}
	return pack.DecodeParts(parts, codecs)
}

// orders lists every message in which the company said how the gadget should
// be, whether or not the owner said why.
func (s *story) orders() (out []*told) {
	last := map[*class]*told{}
	for _, m := range s.msgs {
		if m.Dir != wire.Down || m.Housekeeping() {
			continue
		}
		if m.asked != nil && m.asked.class != nil && len(s.settled[m.asked.class]) > 0 {
			u := m.asked.class
			t := &told{msg: m, places: s.settled[u], always: true}
			if !t.readable() {
				continue
			}
			if last[u] != nil {
				t.since = last[u].At
			}
			last[u] = t
			out = append(out, t)
			continue
		}
		if m.asked == nil && m.answers != nil {
			continue // a greeting
		}
		for i := range s.commands {
			if c := &s.commands[i]; c.on == m.on && c.ms[0].shape == m.shape && c.same(m) {
				if t := (&told{msg: m, places: c.places}); t.readable() {
					out = append(out, t)
					break
				}
			}
		}
	}
	return out
}

func (t *told) readable() bool {
	return !slices.ContainsFunc(t.places, func(p place) bool { _, ok := t.value(p.control); return !ok })
}

// same reports whether a message has everything that all messages of this
// command have in common. Other commands may be built the same way.
func (c *command) same(m *msg) bool {
	if len(c.ms) < 2 {
		return true
	}
	free := func(path string) bool {
		return slices.ContainsFunc(c.places, func(p place) bool { return overlap(p.path, path) })
	}
	common := func(get func(*msg) string) bool {
		v := get(c.ms[0])
		return slices.ContainsFunc(c.ms, func(x *msg) bool { return get(x) != v }) || get(m) == v
	}
	same, named := true, false
	c.ms[0].Each(func(f *wire.Field) {
		if f.Kind != wire.Hex && (carries(f.Path) || f.Path == "kind") {
			named = named || carries(f.Path)
			same = same && (free(f.Path) || common(func(x *msg) string { v, _ := x.Get(f.Path); return v }))
		}
	})
	if named || !same || !m.binary() {
		return same
	}
	end := len(m.Body().Data)
	if sp := m.on.split; sp != nil && sp.Frame != nil {
		end -= sp.Frame.Tail()
	}
	for i := range end {
		if !free(wire.BytePath(i, i+1)) && !common(func(x *msg) string { return string(x.Body().Data[i : i+1]) }) {
			return false
		}
	}
	return true
}

// deeds lists what the owner really did in the company's app, and how that
// differs from what they said.
func (s *story) deeds() (out []record.Event, slips slip) {
	event := func(control, value string, from, to time.Time) {
		begin := s.r.Started
		out = append(out, record.Event{Kind: record.Mark, Control: control, Value: value, Since: max(from.Sub(begin).Seconds(), 1e-6), At: to.Sub(begin).Seconds()})
	}
	orders := s.orders()
	carries := func(t *told, control string) bool {
		return slices.ContainsFunc(t.places, func(p place) bool { return p.control == control })
	}
	found := map[string]bool{} // the controls that are understood
	for _, t := range orders {
		for _, p := range t.places {
			found[p.control] = true
		}
	}
	// What every action led to: the last thing the company said about it
	// before the owner was content.
	effect := map[*mark]*told{}
	reason := map[*told]*mark{}
	for i, k := range s.marks {
		if !found[k.control] {
			event(k.control, k.value, k.from, k.to)
			continue
		}
		until := s.end
		if i+1 < len(s.marks) {
			until = s.marks[i+1].from
		}
		for _, t := range orders {
			if t.At.Before(k.from) || !carries(t, k.control) || reason[t] != nil && !t.always {
				continue
			}
			if t.At.After(until) || t.At.Sub(k.to) > 15*time.Second || t.At.After(k.to) && effect[k] != nil {
				break
			}
			effect[k] = t
			if v, _ := t.value(k.control); t.At.After(k.to) && !pack.SameValue(k.control, v, k.value) {
				delete(effect, k) // not yet
			}
		}
		if t := effect[k]; t != nil {
			reason[t] = k
		}
	}
	busy := func(at time.Time) bool {
		return slices.ContainsFunc(s.marks, func(k *mark) bool { return !at.Before(k.from) && !at.After(k.to.Add(time.Second)) })
	}
	known := map[string]string{}
	worked := map[*mark]bool{}
	for _, t := range orders {
		k := reason[t]
		var changed []string
		for _, c := range pack.Controls {
			if !carries(t, c) {
				continue
			}
			v, _ := t.value(c)
			if old := known[c]; old != "" && old != v {
				changed = append(changed, c)
			}
			known[c] = v
		}
		if k != nil && slices.Contains(changed, k.control) {
			changed = []string{k.control} // the rest came along with it
		}
		if t.always {
			for _, c := range changed {
				event(c, known[c], t.since.Add(time.Millisecond), t.At.Add(time.Millisecond))
				if k != nil && k.control == c {
					worked[k] = true
					if !pack.SameValue(c, known[c], k.value) {
						slips.near++
					}
				} else {
					slips.more++
				}
			}
			continue
		}
		control := ""
		switch {
		case len(changed) > 0:
			control = changed[0]
		case k != nil:
			control = k.control
		case busy(t.At): // the same again
			control = t.places[0].control
		default:
			continue
		}
		event(control, known[control], t.At.Add(-20*time.Millisecond), t.At.Add(20*time.Millisecond))
		if k != nil && k.control == control {
			worked[k] = true
			if !pack.SameValue(control, known[control], k.value) {
				slips.near++
			}
		} else {
			slips.more++
		}
	}
	for _, k := range s.marks {
		if found[k.control] && !worked[k] {
			slips.none++
		}
	}
	slices.SortStableFunc(out, func(a, b record.Event) int { return cmp.Compare(a.At, b.At) })
	return out, slips
}
