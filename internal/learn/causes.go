package learn

import (
	"cmp"
	"slices"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// link says that one kind of company message is caused by one kind of thing:
// a message from the gadget, or something the owner did.
type link struct {
	up    *class // nil: the owner
	down  *class
	pairs map[*msg]*msg  // company message → gadget message
	marks map[*msg]*mark // company message → owner's action
	delay time.Duration  // usual time in between
	loose bool           // the time in between is different every time
	share float64        // how often the cause has this effect
	far   float64        // how many other messages the gadget sent in between
}

const reach = 3 * time.Second // how long an answer may take

// follow pairs a kind of company message with the gadget's messages right
// before it.
func (s *story) follow(up, down *class) *link {
	l := s.pairUp(up, down, nil)
	if same := repeats(l.pairs); same != nil {
		if exact := s.pairUp(up, down, same); exact.share > l.share*0.9 {
			return exact
		}
	}
	return l
}

// pairUp looks for the first answer to every message. When same is given,
// only an answer that repeats the message's own number will do.
func (s *story) pairUp(up, down *class, same func(u, d *msg) bool) *link {
	l := &link{up: up, down: down, pairs: map[*msg]*msg{}}
	var delays []time.Duration
	chances := 0
	taken := map[*msg]bool{}
	between := 0
	for _, u := range up.msgs {
		var hit *msg
		for _, d := range down.msgs {
			if d.n > u.n && d.talk == u.talk && !taken[d] {
				if d.At.Sub(u.At) > reach {
					break
				}
				if same == nil || same(u, d) {
					hit = d
					break
				}
			}
		}
		if hit != nil {
			taken[hit] = true
			l.pairs[hit] = u
			delays = append(delays, hit.At.Sub(u.At))
			chances++
			for _, x := range u.talk.msgs {
				if x.Dir == wire.Up && x.n > u.n && x.n < hit.n {
					between++
				}
			}
		} else if over := u.At.Add(reach); !over.After(s.end) && (u.talk.closed.IsZero() || u.talk.closed.After(over)) {
			chances++ // there was time for an answer, and none came
		}
	}
	l.settle(delays, float64(len(delays)), chances)
	l.far = float64(between) / float64(max(1, len(l.pairs)))
	return l
}

// repeats finds the number that answers repeat from the question. Answers can
// overtake each other, and then it tells which one belongs to which. It
// returns nil when there is no such number or nothing is out of order.
func repeats(pairs map[*msg]*msg) func(u, d *msg) bool {
	type both struct{ up, down string }
	votes, values := map[both]int{}, map[both]map[string]bool{}
	for d, u := range pairs {
		in := numbers(u)
		for path, v := range numbers(d) {
			for q, w := range in {
				if v == w {
					b := both{q, path}
					if votes[b]++; values[b] == nil {
						values[b] = map[string]bool{}
					}
					values[b][v] = true
				}
			}
		}
	}
	var best both
	for b, n := range votes {
		if len(values[b])*2 > n && len(values[b]) > 2 && (n > votes[best] || n == votes[best] && b.up+b.down < best.up+best.down) {
			best = b
		}
	}
	if n := votes[best]; n == len(pairs) || n*10 < len(pairs)*6 {
		return nil
	}
	return func(u, d *msg) bool {
		v, ok := numbers(u)[best.up]
		return ok && v == numbers(d)[best.down]
	}
}

// numbers lists the values in a message that could be its running number.
func numbers(m *msg) map[string]string {
	out := map[string]string{}
	if b := m.Body(); m.binary() && b != nil {
		for i := range min(len(b.Data)-1, 14) {
			for _, size := range []int{1, 2} {
				p := wire.BytePath(i, i+size)
				out[p], _ = m.Get(p)
			}
		}
		return out
	}
	m.Each(func(f *wire.Field) {
		if carries(f.Path) && len(f.Value) < 40 {
			out[f.Path] = f.Value
		}
	})
	return out
}

func (l *link) settle(delays []time.Duration, hits float64, chances int) {
	if chances > 0 {
		l.share = hits / float64(chances)
	}
	if len(delays) > 0 {
		slices.Sort(delays)
		l.delay = delays[len(delays)/2]
		tenth := len(delays) / 10 // the usual ones; a few may be slow
		l.loose = delays[len(delays)-1-tenth]-delays[tenth] > 700*time.Millisecond
	}
}

// obey pairs a kind of company message with the owner's actions. only limits
// which actions count.
func (s *story) obey(down []*msg, only func(*mark) bool) *link {
	l := &link{marks: map[*msg]*mark{}}
	var delays []time.Duration
	chances, hits := 0, 0.0
	for i, k := range s.marks {
		if !only(k) {
			continue
		}
		chances++
		until := s.end
		if i+1 < len(s.marks) {
			until = s.marks[i+1].from
		}
		var d *msg
		for _, x := range down {
			if x.At.Before(k.from) || l.marks[x] != nil {
				continue
			}
			if x.At.After(until) || x.At.Sub(k.to) > 15*time.Second || d != nil && x.At.After(k.to) {
				break
			}
			if d = x; !s.rough {
				break
			}
			// Before the owner was content, there may have been others.
		}
		if d == nil {
			continue
		}
		l.marks[d] = k
		delays = append(delays, d.At.Sub(k.from))
		if hits++; d.At.After(k.to.Add(time.Second)) {
			hits -= 0.5 // the owner had seen it work by then, so it is less likely
		}
	}
	l.settle(delays, hits, chances)
	return l
}

// causes finds out why the company says what it says outside of web answers.
// Every message has one cause: the gadget said something, the owner did
// something, or it was simply time.
func (s *story) causes(ups, downs []*class) (links []*link, beats []*class) {
	var told []*class
	clock := map[*class]bool{}
	for _, d := range downs {
		if d.kind != "response" {
			told = append(told, d)
			clock[d] = s.steady(d.msgs)
		}
	}
	// First what every kind of message shows by itself.
	for _, d := range told {
		links = append(links, s.blame(d, ups, clock[d], false)...)
	}
	s.tidy(told)
	// Then what they show together: a greeting can be "turn on" today and
	// "turn off" tomorrow.
	for _, u := range ups {
		if u.kind == "connect" {
			continue
		}
		rest := &class{on: u.on}
		for _, d := range told {
			if d.on == u.on && !clock[d] {
				rest.msgs = append(rest.msgs, unexplained(d.msgs)...)
			}
		}
		slices.SortFunc(rest.msgs, func(a, b *msg) int { return a.n - b.n })
		if l := s.follow(u, rest); l.share >= 0.75 && len(l.pairs) > 1 {
			links = append(links, l)
			for d, m := range l.pairs {
				d.answers = m
			}
		}
	}
	// Last the actions that nothing has come of so far. One message is weak
	// evidence, so it only counts for those.
	for _, d := range told {
		links = append(links, s.blame(d, ups, clock[d], true)...)
	}
	for _, d := range told {
		// Commands can look the same, apart from the word that says what to do.
		if left := unexplained(d.msgs); len(left)*2 > len(d.msgs) && every(d.msgs) > 0 || exact(left) {
			beats = append(beats, d)
		}
	}
	return links, beats
}

func unexplained(ms []*msg) (out []*msg) {
	for _, m := range ms {
		if m.cause == nil && m.answers == nil {
			out = append(out, m)
		}
	}
	return out
}

// blame finds the causes of one kind of message.
func (s *story) blame(d *class, ups []*class, clock, weak bool) (links []*link) {
	var options []*link
	if !weak {
		for _, u := range ups {
			// Nobody can be sent anything over MQTT before it has subscribed.
			if u.on != d.on || u.kind == "connect" {
				continue
			}
			// What comes like clockwork also follows everything else at times.
			if l := s.follow(u, d); l.share >= 0.75 && !(clock && (l.loose || l.anyway(d))) {
				options = append(options, l)
			}
		}
	}
	// Anything the company says often enough follows an action sooner or
	// later. A command would rarely come without one.
	action := func(k *mark) bool { return k.control != "button" }
	often := len(s.obey(d.msgs, action).marks)
	if s.rough {
		often = 0
		for _, m := range d.msgs {
			if s.busy(m) {
				often++
			}
		}
	}
	enough := 0.6
	if s.rough {
		enough = 0.5 // they may have forgotten the rest
	}
	if !clock && often*2 >= len(d.msgs) {
		done := map[*mark]bool{}
		if weak {
			for _, m := range s.msgs {
				if m.cause != nil {
					done[m.cause] = true
				}
			}
		}
		seen := map[[2]string]bool{}
		for _, k := range s.marks {
			for _, key := range [][2]string{{"", ""}, {k.control, ""}, {k.control, k.value}} {
				if !action(k) || seen[key] {
					continue
				}
				seen[key] = true
				l := s.obey(d.msgs, func(k *mark) bool {
					return action(k) && !done[k] && (key[0] == "" || k.control == key[0]) && (key[1] == "" || k.value == key[1])
				})
				if l.down = d; l.share >= enough && (weak || len(l.marks) > 1) {
					options = append(options, l)
				}
			}
		}
	}
	left := map[*msg]bool{}
	for _, m := range unexplained(d.msgs) {
		left[m] = true
	}
	for len(left) > 0 {
		var best *link
		gain := 0.0
		for _, l := range options {
			n := 0
			for m := range left {
				if l.pairs[m] != nil || l.marks[m] != nil {
					n++
				}
			}
			g := float64(n) * l.share * l.share
			if l.up == nil {
				g *= 0.99 // when in doubt, it was the message
			}
			if g > gain*1.05 || g > gain*0.95 && best != nil && (l.up == nil) == (best.up == nil) && cmp.Or(cmp.Compare(l.far, best.far), cmp.Compare(l.delay, best.delay)) < 0 {
				best, gain = l, g
			}
		}
		if best == nil {
			break
		}
		links = append(links, best)
		for m := range left {
			if u := best.pairs[m]; u != nil {
				m.answers = u
				delete(left, m)
			} else if k := best.marks[m]; k != nil {
				m.cause = k
				delete(left, m)
			}
		}
	}
	return links
}

// tidy takes back what was blamed on an action that already has its message.
// One action can cause several messages, but then they come together.
func (s *story) tidy(told []*class) {
	caused := map[*mark][]*msg{}
	share, count := map[*class]float64{}, map[*class]int{}
	for _, d := range told {
		hits, others := 0.0, 0
		for _, m := range d.msgs {
			switch {
			case m.cause != nil:
				caused[m.cause] = append(caused[m.cause], m)
				count[d]++
				if hits++; m.At.After(m.cause.to.Add(time.Second)) {
					hits -= 0.5
				}
			case m.answers != nil:
				others++
			}
		}
		// A command comes with most actions, and hardly without one.
		share[d] = hits / float64(max(1, len(s.marks))) * hits / float64(max(1, len(d.msgs)-others))
	}
	for _, ms := range caused {
		main := slices.MaxFunc(ms, func(a, b *msg) int {
			return cmp.Or(cmp.Compare(share[a.class], share[b.class]), cmp.Compare(count[a.class], count[b.class]), cmp.Compare(b.n, a.n))
		})
		for _, m := range ms {
			if m.At.Sub(main.At).Abs() > time.Second {
				m.cause = nil
			}
		}
	}
}

// steady reports whether a message comes like clockwork. People can do the
// same thing every ten seconds or so, but not to a fraction of a second, and
// not for as long as the gadget is connected.
func (s *story) steady(ms []*msg) bool {
	gaps := between(ms)
	if len(gaps) < 5 {
		return false
	}
	middle := gaps[len(gaps)/2]
	near := 0
	for _, g := range gaps {
		if (g - middle).Abs() <= 300*time.Millisecond {
			near++
		}
	}
	if near*10 < len(gaps)*8 || middle < time.Second {
		return false
	}
	connected := time.Duration(0)
	for _, t := range ms[0].on.talks {
		until := t.closed
		if until.IsZero() {
			until = s.end
		}
		connected += until.Sub(t.opened)
	}
	return len(ms)*10 >= int(connected/middle)*5
}

// anyway reports whether the answers would have come at that very moment
// without the question: they are in time with the others of their kind, and
// most of those had no such question.
func (l *link) anyway(d *class) bool {
	gaps := between(d.msgs)
	middle := gaps[len(gaps)/2]
	last := map[*talk]time.Time{}
	due := 0
	for _, m := range d.msgs {
		before, ok := last[m.talk]
		if !ok {
			before = m.talk.opened
		}
		if last[m.talk] = m.At; l.pairs[m] != nil && (m.At.Sub(before)-middle).Abs() <= 300*time.Millisecond {
			due++
		}
	}
	return due*10 >= len(l.pairs)*8 && len(l.pairs)*2 < len(d.msgs)
}

// between returns the times between messages on the same connection, sorted.
func between(ms []*msg) (gaps []time.Duration) {
	last := map[*talk]time.Time{}
	for _, m := range ms {
		if t, ok := last[m.talk]; ok {
			gaps = append(gaps, m.At.Sub(t))
		}
		last[m.talk] = m.At
	}
	slices.Sort(gaps)
	return gaps
}

// every returns how often a message comes when it comes regularly, or 0.
func every(ms []*msg) time.Duration {
	gaps := between(ms)
	if len(gaps) < 2 {
		return 0
	}
	middle := gaps[len(gaps)/2]
	near := 0
	for _, g := range gaps {
		if (g - middle).Abs() <= max(middle/10, 300*time.Millisecond) {
			near++
		}
	}
	if near*10 < len(gaps)*8 || middle < time.Second {
		return 0
	}
	return middle.Round(100 * time.Millisecond)
}

// exact reports whether messages come so regularly that nobody could have
// caused them.
func exact(ms []*msg) bool {
	gaps := between(ms)
	return len(gaps) >= 3 && gaps[0] >= 5*time.Second && gaps[len(gaps)-1]-gaps[0] <= 300*time.Millisecond
}

// polls finds out how a gadget that asks over and over gets to know what its
// owner wants. It returns the answers that carried a command.
func (s *story) polls(u *class, answers []*msg) (commands []*msg) {
	usual := map[string]int{}
	for _, a := range answers {
		if !s.busy(a) {
			usual[a.shape]++
		}
	}
	if len(usual) == 0 {
		for _, a := range answers {
			usual[a.shape]++
		}
	}
	idle, most := "", 0
	for shape, n := range usual {
		if n > most || n == most && shape < idle {
			idle, most = shape, n
		}
	}
	var special []*msg
	for _, a := range answers {
		if a.shape != idle {
			special = append(special, a)
		}
	}
	l := s.obey(special, func(k *mark) bool { return k.control != "button" })
	if l.share < 0.5 {
		return nil
	}
	for m, k := range l.marks {
		m.cause = k
		commands = append(commands, m)
	}
	slices.SortFunc(commands, func(a, b *msg) int { return a.n - b.n })
	return commands
}

// busy reports whether the owner was doing something around this message.
func (s *story) busy(m *msg) bool {
	return slices.ContainsFunc(s.marks, func(k *mark) bool {
		return !m.At.Before(k.from) && m.At.Before(k.to.Add(15*time.Second))
	})
}

// pin fixes the moment of every action whose effect was found.
func (s *story) pin() {
	for _, m := range s.msgs {
		if k := m.cause; m.Dir == wire.Down && k != nil && k.caused == nil {
			k.caused = m
		}
	}
}
