package learn

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// command is a way of changing one or more controls.
type command struct {
	on     *server
	sets   []string
	ms     []*msg
	places []place
}

// covers reports whether a message is this command and not just built the
// same way: what all commands have in common, it has too.
func (c *command) covers(m *msg) bool {
	if len(c.ms) < 3 {
		return true
	}
	same := true
	c.ms[0].Each(func(f *wire.Field) {
		if !same || f.Kind == wire.Hex || !carries(f.Path) && f.Path != "kind" {
			return
		}
		if slices.ContainsFunc(c.ms, func(x *msg) bool { v, _ := x.Get(f.Path); return v != f.Value }) {
			return
		}
		v, _ := m.Get(f.Path)
		same = v == f.Value
	})
	return same
}

// related reports whether a message is of the same sort as a command, whatever
// else is in it: everything that is the same in all commands is the same here,
// and that sets it apart from other things the company says.
func (s *story) related(c *command, m *msg) bool {
	first := c.ms[0]
	if c.on != m.on || first.Type != m.Type || m.Dir != wire.Down {
		return false
	}
	if first.class == m.class {
		return true
	}
	if len(c.ms) < 2 {
		return false
	}
	same, apart := true, false
	first.Each(func(f *wire.Field) {
		if !same || f.Kind == wire.Hex || !carries(f.Path) && f.Path != "kind" || s.own[f.Value] {
			return
		}
		if slices.ContainsFunc(c.ms, func(x *msg) bool { v, _ := x.Get(f.Path); return v != f.Value }) {
			return
		}
		v, ok := m.Get(f.Path)
		same = ok && v == f.Value
		apart = apart || slices.ContainsFunc(s.msgs, func(x *msg) bool {
			if x.Dir != wire.Down || x.on != m.on || x.Housekeeping() {
				return false
			}
			v, _ := x.Get(f.Path)
			return v != f.Value
		})
	})
	return same && apart
}

// sort works out how the company's commands are written. Messages that
// look alike are first tried together: many companies always send the whole
// state. If that explains nothing they are taken control by control.
func (s *story) sort(ms []*msg) (out []command) {
	type key struct {
		on    *server
		shape string
	}
	pools := map[key][]*msg{}
	var order []key
	for _, m := range ms {
		k := key{m.on, m.shape}
		if pools[k] == nil {
			order = append(order, k)
		}
		pools[k] = append(pools[k], m)
	}
	for _, k := range order {
		pool := pools[k]
		marked := map[string]bool{}
		for _, m := range pool {
			marked[m.cause.control] = true
		}
		complete := func(cs []command) bool {
			for control := range marked {
				if !slices.ContainsFunc(cs, func(c command) bool { return slices.Contains(c.sets, control) }) {
					return false
				}
			}
			return true
		}
		// What an owner did wrong is repeated by everything that comes after
		// it, so with them it is better to look at every step by itself.
		ways := []func(*server, []*msg) []command{s.together, s.apart}
		if s.rough {
			slices.Reverse(ways)
		}
		found := ways[0](k.on, pool)
		if !complete(found) {
			if other := ways[1](k.on, pool); !s.rough || complete(other) {
				found = other
			}
		}
		out = append(out, found...)
	}
	return out
}

// together takes all messages for the same command, which sets everything at
// once.
func (s *story) together(on *server, pool []*msg) []command {
	all := command{on: on, ms: pool}
	for _, control := range pack.Controls {
		if found := s.fit(control, s.pairs(control, pool), true, all.places); found != nil {
			before := len(all.places)
			if all.places = join(all.places, found); len(all.places) > before {
				all.sets = append(all.sets, control)
			}
		}
	}
	if len(all.sets) == 0 {
		return nil
	}
	return []command{all}
}

// apart takes the messages control by control.
func (s *story) apart(on *server, pool []*msg) (each []command) {
	var claimed []place
	for _, control := range pack.Controls {
		alone := command{on: on, sets: []string{control}}
		for _, m := range pool {
			if m.cause.control == control {
				alone.ms = append(alone.ms, m)
			}
		}
		if len(alone.ms) > 0 {
			if alone.places = s.fit(control, s.pairs(control, alone.ms), true, nil, claimed...); alone.places != nil {
				each = append(each, alone)
				claimed = append(claimed, alone.places...)
			}
		}
	}
	if all := s.unite(each, pool); all != nil {
		return []command{*all}
	}
	return each
}

// unite makes one command out of several that look the same, if each of them
// repeats what the others have set. A single step that the owner only believed
// to have done can hide that, because it makes everything look wrong from then
// on.
func (s *story) unite(each []command, pool []*msg) *command {
	if !s.rough || len(each) < 2 {
		return nil
	}
	all := &command{on: each[0].on, ms: pool}
	for _, c := range each {
		before := len(all.places)
		if all.places = join(all.places, c.places); len(all.places) != before+len(c.places) {
			return nil
		}
		all.sets = append(all.sets, c.sets...)
	}
	same, other := 0, 0
	last := map[string]string{}
	for _, m := range pool[0].class.msgs {
		if m.shape != pool[0].shape {
			continue
		}
		t := told{msg: m, places: all.places}
		for _, control := range all.sets {
			v, ok := t.value(control)
			if !ok {
				return nil
			}
			if m.cause != nil && m.cause.control != control && last[control] != "" {
				if v == last[control] {
					same++
				} else {
					other++
				}
			}
			last[control] = v
		}
	}
	if same < 3 || other*4 > same {
		return nil
	}
	return all
}

// join adds places, unless another control already claimed the same bytes. Of
// a color that sits in several places either all are free or none counts.
func join(have, more []place) []place {
	taken := func(p place) bool {
		return slices.ContainsFunc(have, func(h place) bool { return overlap(h.path, p.path) })
	}
	if len(more) > 0 && more[0].codec.Color != "" && slices.ContainsFunc(more, taken) {
		return have
	}
	for _, p := range more {
		if !taken(p) {
			have = append(have, p)
		}
	}
	return have
}

func (s *story) pairs(control string, ms []*msg) (out []pair) {
	for _, m := range ms {
		want := s.wanted(m)[control]
		if m.cause != nil && m.cause.control == control {
			want = m.cause.value
		}
		if want != "" {
			out = append(out, pair{want, m})
		}
	}
	return out
}

// level pairs answers that might always carry what is wanted. The last answer
// before the owner saw an action work must be the one that made it happen.
func (s *story) level(control string, ms []*msg) []pair {
	if s.rough {
		return s.once(control, ms)
	}
	out := s.pairs(control, ms)
	for _, k := range s.marks {
		if k.control != control || k.caused != nil {
			continue
		}
		var last *msg
		for _, m := range ms {
			if !m.At.Before(k.from) && m.At.Before(k.to) {
				last = m
			}
		}
		if last != nil {
			out = append(out, pair{k.value, last})
		}
	}
	return out
}

// once is level for owners who make mistakes: every step counts only once,
// however long it took them to go on.
func (s *story) once(control string, ms []*msg) (out []pair) {
	for i, k := range s.marks {
		if k.control != control {
			continue
		}
		var last *msg
		for _, m := range ms {
			if i+1 < len(s.marks) && !m.At.Before(s.marks[i+1].from) {
				break
			}
			if !m.At.Before(k.from) {
				last = m
			}
		}
		if last != nil {
			out = append(out, pair{k.value, last})
		}
	}
	return out
}

// lasts picks, for every stretch between two actions, the last message of a
// kind. By then the gadget has done what it was told.
func (s *story) lasts(c *class) (out []*msg) {
	after := func(m *msg, k *mark) bool {
		if k.caused != nil {
			return m.n > k.caused.n
		}
		return m.At.After(k.to)
	}
	for i, k := range s.marks {
		var last *msg
		for _, m := range c.msgs {
			if !after(m, k) {
				continue
			}
			if i+1 < len(s.marks) {
				if next := s.marks[i+1]; next.caused != nil && m.n > next.caused.n || next.caused == nil && !m.At.Before(next.from) {
					break
				}
			}
			last = m
		}
		if last != nil {
			out = append(out, last)
		}
	}
	return out
}

// reports finds where a kind of gadget message says how the gadget is.
func (s *story) reports(c *class, commands []command) (out []pack.Report) {
	ms := s.lasts(c)
	var others []place
	for _, control := range pack.Controls {
		var known []pair
		for _, m := range ms {
			if want := s.wanted(m)[control]; want != "" {
				known = append(known, pair{want, m})
			}
		}
		if len(known) < 2 {
			continue
		}
		// Messages of one kind can differ in length; look at the usual one.
		shapes := map[string]int{}
		for _, p := range known {
			shapes[p.m.shape]++
		}
		usual := winner(shapes)
		known = slices.DeleteFunc(known, func(p pair) bool { return p.m.shape != usual })
		// The company's own way of writing a value is known best from its
		// commands.
		places := s.known(control, messagesOf(known), known, commands, false, false)
		if places == nil {
			places = s.fit(control, known, false, others)
		}
		others = append(others, places...)
		for _, p := range places {
			out = append(out, pack.Report{Control: control, At: p.path, Codec: p.codec, Little: p.little})
		}
	}
	return out
}

// values counts how often each value was wanted.
func values(pairs []pair) map[string]int {
	out := map[string]int{}
	for _, p := range pairs {
		out[p.want]++
	}
	return out
}

func messagesOf(pairs []pair) []*msg {
	ms := make([]*msg, len(pairs))
	for i, p := range pairs {
		ms[i] = p.m
	}
	return ms
}

// usual returns the messages that have the most common shape.
func usual(ms []*msg) []*msg {
	shapes := map[string]int{}
	for _, m := range ms {
		shapes[m.shape]++
	}
	best := winner(shapes)
	return slices.DeleteFunc(slices.Clone(ms), func(m *msg) bool { return m.shape != best })
}

// builder puts a pack together.
type builder struct {
	s      *story
	p      *pack.Pack
	ups    []*class
	downs  []*class
	unsure map[string][]string    // where → fields nobody could explain
	single map[string][]string    // where → values made for this one gadget
	vague  map[*pack.Message]bool // a long part of it is different every time
	notes  []string
}

func (b *builder) write(where string, ms []*msg, places []place) *pack.Message {
	w := b.s.write(ms, places, b.ups)
	if len(w.unsure) > 0 {
		b.unsure[where] = append(b.unsure[where], w.unsure...)
		b.vague[w.out] = w.vague()
	}
	if len(w.single) > 0 {
		b.single[where] = append(b.single[where], w.single...)
	}
	return w.out
}

func (s *story) build(name, kind string) *builder {
	b := &builder{s: s, unsure: map[string][]string{}, single: map[string][]string{}, vague: map[*pack.Message]bool{}}
	for _, m := range s.msgs {
		m.shape = m.describe()
	}
	s.findOwn()
	b.ups, b.downs = s.classify(wire.Up), s.classify(wire.Down)
	s.findOwn() // now that messages of the same shape can be told apart
	links, beats := s.causes(b.ups, b.downs)

	// Web gadgets fetch their commands; everybody else is told.
	var ordered []*msg
	for _, m := range s.msgs {
		if m.Dir == wire.Down && m.cause != nil {
			ordered = append(ordered, m)
		}
	}
	answers, fetched := map[*class][]*msg{}, map[*class][]*msg{}
	for _, m := range s.msgs {
		if m.Type == "response" && m.asked != nil && m.asked.class != nil {
			m.answers = m.asked
			answers[m.asked.class] = append(answers[m.asked.class], m)
		}
	}
	for _, u := range b.ups {
		if u.kind == "request" && len(s.marks) > 0 {
			fetched[u] = s.polls(u, answers[u])
			ordered = append(ordered, fetched[u]...)
		}
	}
	slices.SortFunc(ordered, func(a, b *msg) int { return a.n - b.n })
	s.pin()
	commands := s.sort(ordered)

	settled := map[*class][]place{} // answers that always carry what is wanted
	for _, u := range b.ups {
		if u.kind != "request" || len(fetched[u]) > 0 {
			continue
		}
		ms := usual(answers[u])
		for _, control := range pack.Controls {
			pairs := s.level(control, ms)
			if len(values(pairs)) < 3 && slices.ContainsFunc(commands, func(c command) bool { return slices.Contains(c.sets, control) }) {
				continue // two values are easily a coincidence, and the company has its own way of saying this
			}
			settled[u] = join(settled[u], s.fit(control, pairs, true, settled[u]))
		}
		settled[u] = s.carried(settled[u], ms, commands)
	}

	reports := map[*class][]pack.Report{}
	ways := slices.Clone(commands) // the ways the company writes values
	for _, u := range b.ups {
		if len(settled[u]) > 0 {
			ways = append(ways, command{on: u.on, ms: usual(answers[u]), places: settled[u]})
		}
	}
	for _, u := range b.ups {
		if !u.msgs[0].Housekeeping() && u.kind != "connect" && u.kind != "subscribe" {
			reports[u] = s.reports(u, ways)
		}
	}
	b.name(links, reports, fetched, settled)
	s.commands, s.settled = commands, settled

	b.p = &pack.Pack{Format: pack.Format, Gadget: pack.Gadget{Name: name, Kind: kind}, Servers: map[string]*pack.Server{}}
	for _, v := range s.servers {
		b.p.Servers[v.name] = &pack.Server{Host: v.host, Port: v.port, TLS: v.tls, Speaks: v.speaks, Split: v.split}
	}
	for _, u := range b.ups {
		say := &pack.Say{Name: u.name, To: u.on.name, Type: u.kind, Head: u.head, With: u.with, Has: u.has, Seen: len(u.msgs), Reports: reports[u]}
		b.p.Says = append(b.p.Says, say)
		if u.kind == "request" {
			b.web(say, u, answers[u], fetched[u], settled[u])
			continue
		}
		b.replies(say, u, links, commands)
	}
	for _, c := range commands {
		m := b.write("the command for "+strings.Join(c.sets, " and "), c.ms, c.places)
		b.p.Commands = append(b.p.Commands, &pack.Command{Sets: c.sets, To: c.on.name, Message: m, Seen: len(c.ms)})
	}
	for _, c := range beats {
		ms := usual(slices.DeleteFunc(slices.Clone(c.msgs), func(m *msg) bool { return m.answers != nil || m.cause != nil }))
		if gap := every(ms); gap >= time.Second {
			b.p.Beats = append(b.p.Beats, &pack.Beat{To: c.on.name, Every: pack.Duration(gap), Message: b.write("the regular message", ms, nil), Seen: len(ms)})
		}
	}
	return b
}

// web writes down how the company answers one kind of web request.
func (b *builder) web(say *pack.Say, u *class, answers, commands []*msg, settled []place) {
	idle := slices.DeleteFunc(slices.Clone(answers), func(m *msg) bool { return m.cause != nil })
	if len(idle) == 0 {
		return
	}
	idle = usual(idle)
	say.Answer = b.write("the answer to "+u.name, idle, settled)
	say.Delivers = len(commands) > 0
	var waits []time.Duration
	for _, m := range idle {
		waits = append(waits, m.At.Sub(m.asked.At))
	}
	slices.Sort(waits)
	if w := waits[len(waits)/2]; w > 2500*time.Millisecond {
		say.Hold = pack.Duration(w.Round(time.Second))
	}
}

// replies writes down what the company says after one kind of message.
func (b *builder) replies(say *pack.Say, u *class, links []*link, commands []command) {
	var mine []*link
	for _, l := range links {
		if l.up == u {
			mine = append(mine, l)
		}
	}
	slices.SortFunc(mine, func(x, y *link) int { return cmp.Or(cmp.Compare(x.far, y.far), cmp.Compare(x.delay, y.delay)) })
	for _, l := range mine {
		var ms []*msg
		for d, u := range l.pairs {
			if d.answers == u {
				ms = append(ms, d)
			}
		}
		if len(ms) == 0 {
			continue
		}
		slices.SortFunc(ms, func(x, y *msg) int { return x.n - y.n })
		ms = usual(ms)
		var places []place
		tells := false // it is one of the company's commands, sent as a greeting
		for _, c := range commands {
			if b.s.related(&c, ms[0]) && c.covers(ms[0]) {
				tells = true
				if c.ms[0].shape == ms[0].shape {
					places = join(places, c.places)
				}
			}
		}
		places = b.s.carried(places, ms, commands)
		if tells && len(places) == 0 {
			b.notes = append(b.notes, "After “"+u.name+"” the company also sends the gadget a command. Afterlife leaves that out, because it could not tell what the command depends on.")
			continue
		}
		m := b.write("the answer to "+u.name, ms, places)
		if say.Answer == nil && !tells {
			say.Answer = m
		} else {
			say.Then = append(say.Then, m)
		}
	}
}

// carried finds the controls that an answer repeats, such as a greeting that
// tells the gadget how it should be.
func (s *story) carried(places []place, ms []*msg, commands []command) []place {
	var open []string
	for _, control := range pack.Controls {
		if pairs := s.pairs(control, ms); len(pairs) > 0 {
			places = join(places, s.known(control, ms, pairs, commands, true, false))
		} else {
			open = append(open, control)
		}
	}
	about := len(places) > 0
	for _, control := range open {
		places = join(places, s.known(control, ms, nil, commands, true, about))
	}
	return places
}

// name gives servers and messages names that mean something to people.
func (b *builder) name(links []*link, reports map[*class][]pack.Report, fetched map[*class][]*msg, settled map[*class][]place) {
	taken := map[string]bool{}
	give := func(name string) string {
		for n := 1; ; n++ {
			try := name
			if n > 1 {
				try += " " + strconv.Itoa(n)
			}
			if !taken[try] {
				taken[try] = true
				return try
			}
		}
	}
	busiest := slices.MaxFunc(b.s.servers, func(x, y *server) int { return cmp.Compare(messages(x), messages(y)) })
	for _, v := range b.s.servers {
		if v == busiest {
			v.name = give("main")
		} else {
			first, _, _ := strings.Cut(v.host, ".")
			if first = strings.Trim(notName.ReplaceAllString(first, "-"), "-"); first == "" || first[0] < 'a' {
				first = "server"
			}
			v.name = give(first)
		}
	}
	taken = map[string]bool{}
	firsts := map[*class]int{}
	for _, v := range b.s.servers {
		for _, t := range v.talks {
			for _, m := range t.msgs {
				if m.Dir == wire.Up && m.class != nil && m.Type != "connect" && m.Type != "subscribe" {
					firsts[m.class]++
					break
				}
			}
		}
	}
	answered := map[*class]bool{}
	obeyed := map[*class]bool{}
	for _, l := range links {
		if l.up != nil {
			answered[l.up] = true
		}
	}
	for _, u := range b.ups {
		after := 0
		for _, m := range u.msgs {
			for _, d := range m.talk.msgs {
				if d.n < m.n && d.cause != nil && m.At.Sub(d.At) < time.Second {
					after++
					break
				}
			}
		}
		obeyed[u] = after*10 >= len(u.msgs)*8
	}
	for _, u := range b.ups {
		name := "message"
		switch {
		case u.kind == "connect" || u.kind == "subscribe":
			name = u.kind
		case len(fetched[u]) > 0 || len(settled[u]) > 0:
			name = "poll"
		case len(reports[u]) > 0:
			name = "state"
		case u.on != busiest && u.kind == "request":
			name = "start"
		case firsts[u] > 0:
			name = "hello"
		case obeyed[u]:
			name = "done"
		case every(u.msgs) > 0 && answered[u]:
			name = "ping"
		case every(u.msgs) > 0:
			name = "alive"
		}
		u.name = give(name)
	}
}

func messages(v *server) (n int) {
	for _, t := range v.talks {
		n += len(t.msgs)
	}
	return n
}
