package learn

import (
	"cmp"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// class is one kind of message: the ones that say the same sort of thing.
type class struct {
	on   *server
	dir  wire.Dir
	kind string // the type of its messages
	head string // topic or address, with * for the parts that differ
	with map[string]string
	has  []string
	msgs []*msg
	name string
}

var versionLike = regexp.MustCompile(`^[vV]?\d+(\.\d+)+$`)

// unique reports whether a value looks like something no two gadgets share: a
// serial number, a hardware address, a secret.
func unique(v string) bool {
	if len(v) < 5 || len(v) > 200 || versionLike.MatchString(v) {
		return false
	}
	digits, run, longest := 0, 0, 0
	for _, c := range strings.ToLower(v) {
		if c >= '0' && c <= '9' {
			digits++
		} else if c <= ' ' {
			return false
		}
		if c >= 'a' && c <= 'z' && !strings.ContainsRune("aeiou", c) {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	if len(v) >= 10 && longest >= 5 || len(v) >= 14 && longest >= 4 {
		return true // nobody could pronounce it: made up by a machine
	}
	if _, err := netip.ParseAddr(v); err == nil && !strings.Contains(v, ":") {
		return false
	}
	return digits == len(v) || (digits > 0 && len(v) >= 6)
}

var dullHeaders = []string{
	"host", "user-agent", "content-type", "content-length", "accept", "accept-encoding", "accept-language", "connection",
	"upgrade", "sec-websocket-key", "sec-websocket-version", "sec-websocket-protocol", "sec-websocket-extensions",
	"cache-control", "date", "origin", "transfer-encoding", "expect", "pragma",
}

func dull(path string) bool {
	name, ok := strings.CutPrefix(path, "header.")
	return path == "method" || ok && slices.Contains(dullHeaders, name)
}

// inHead reports whether a field is a piece of an address or a topic. Those
// are often the same in every message without meaning anything personal.
func inHead(path string) bool {
	return strings.HasPrefix(path, "head.") || strings.HasPrefix(path, "path.") || strings.HasPrefix(path, "topic.")
}

// findOwn collects the values that belong to this one gadget: they look
// unique, and they never change in the places where the gadget says them.
func (s *story) findOwn() {
	type place struct {
		on    *server
		shape string
		class *class
		path  string
	}
	seen := map[place]map[string]bool{}
	note := func(m *msg, path, value string) {
		p := place{m.on, m.shape, m.class, path}
		if seen[p] == nil {
			seen[p] = map[string]bool{}
		}
		if len(seen[p]) < 3 {
			seen[p][value] = true
		}
	}
	for _, m := range s.msgs {
		if m.Dir != wire.Up {
			continue
		}
		m.Each(func(f *wire.Field) {
			if !dull(f.Path) && f.Kind != wire.Hex {
				note(m, f.Path, f.Value)
			}
			if m.Type == "connect" && len(f.Value) >= 5 && slices.Contains([]string{"client", "user", "pass"}, f.Path) {
				s.own[f.Value] = true
			}
		})
		if m.Type == "publish" || m.Type == "request" {
			for i, seg := range strings.Split(m.Head(), "/") {
				note(m, "head."+strconv.Itoa(i), seg)
			}
		}
	}
	// Something it says about itself in every kind of message, always the
	// same and under the same name, is its name, whatever it looks like.
	type named struct {
		on    *server
		key   string
		value string
	}
	kinds := map[named]map[*class]bool{}
	for p, values := range seen {
		if len(values) != 1 {
			continue
		}
		for v := range values {
			if unique(v) {
				s.own[v] = true
			}
			if p.class != nil && len(v) >= 8 && !strings.ContainsAny(v, " \t") && !inHead(p.path) {
				n := named{p.on, lastKey(p.path), v}
				if kinds[n] == nil {
					kinds[n] = map[*class]bool{}
				}
				kinds[n][p.class] = true
			}
		}
	}
	for n, classes := range kinds {
		if len(classes) > 1 {
			s.own[n.value] = true
		}
	}
	for _, v := range s.servers {
		s.addressed(v)
	}
}

// addressed looks for a name that looks like a word, such as a serial number
// that happens to have no digits. It is part of every address the gadget uses,
// and the gadget calls itself that in its messages too.
func (s *story) addressed(on *server) {
	var always map[string]bool           // parts of every address
	says := map[string]map[string]bool{} // what a field is called → what it said there
	for _, t := range on.talks {
		for _, m := range t.msgs {
			if m.Dir != wire.Up {
				continue
			}
			if m.Type == "publish" || m.Type == "request" {
				segs := map[string]bool{}
				for _, seg := range strings.Split(m.Head(), "/") {
					if len(seg) >= 8 && (always == nil || always[seg]) {
						segs[seg] = true
					}
				}
				always = segs
			}
			m.Each(func(f *wire.Field) {
				if dull(f.Path) || inHead(f.Path) || f.Kind == wire.Hex {
					return
				}
				key := lastKey(f.Path)
				if says[key] == nil {
					says[key] = map[string]bool{}
				}
				if len(says[key]) < 2 {
					says[key][f.Value] = true
				}
			})
		}
	}
	for seg := range always {
		for key, values := range says {
			for v := range values {
				// A name to log in with can have more in front, such as "plug-".
				if len(values) == 1 && (v == seg || slices.Contains([]string{"client", "user"}, key) && strings.HasSuffix(v, seg)) {
					s.own[seg] = true
				}
			}
		}
	}
}

// heads replaces what is special about this gadget, or different every time,
// in topics and addresses by *.
func (s *story) heads(group []*msg) map[string]string {
	split := map[string][]string{}
	for _, m := range group {
		h := m.Head()
		split[h] = strings.Split(h, "/")
	}
	out := map[string]string{}
	for h, segs := range split {
		segs = slices.Clone(segs)
		for i, seg := range segs {
			values := map[string]bool{}
			for _, other := range split {
				if len(other) == len(segs) {
					values[other[i]] = true
				}
			}
			mine := false
			for v := range s.own {
				mine = mine || len(v) >= 6 && strings.Contains(seg, v) || seg == v
			}
			if mine || len(values) > 12 {
				segs[i] = "*"
			}
		}
		out[h] = strings.Join(segs, "/")
	}
	return out
}

// classify sorts messages of one direction into kinds.
func (s *story) classify(dir wire.Dir) (out []*class) {
	type key struct {
		on   *server
		kind string
		head string
	}
	first := map[key][]*msg{}
	for _, m := range s.msgs {
		if m.Dir == dir && !m.Housekeeping() {
			k := key{on: m.on, kind: m.Type}
			first[k] = append(first[k], m)
		}
	}
	groups := map[key][]*msg{}
	var order []key
	for k, group := range first {
		heads := map[string]string{}
		if k.kind == "publish" || k.kind == "request" {
			heads = s.heads(group)
		}
		for _, m := range group {
			g := k
			g.head = heads[m.Head()]
			groups[g] = append(groups[g], m)
		}
	}
	for k := range groups {
		order = append(order, k)
	}
	slices.SortFunc(order, func(a, b key) int { return cmp.Compare(groups[a][0].n, groups[b][0].n) })
	for _, k := range order {
		classes := s.divide(groups[k])
		if dir == wire.Down {
			classes = s.ticking(classes)
		}
		for _, c := range classes {
			c.on, c.dir, c.kind, c.head = k.on, dir, k.kind, k.head
			for _, m := range c.msgs {
				m.class = c
			}
			out = append(out, c)
		}
	}
	return out
}

// ticking takes messages that come like clockwork out of a kind whose other
// messages don't. "Are you there?" can look just like "turn on".
func (s *story) ticking(classes []*class) (out []*class) {
	for _, c := range classes {
		if s.steady(c.msgs) {
			out = append(out, c)
			continue
		}
		var tick *class
		c.msgs[0].Each(func(f *wire.Field) {
			if tick != nil || !carries(f.Path) || f.Kind != wire.Text && f.Kind != wire.Number {
				return
			}
			by := map[string][]*msg{}
			for _, m := range c.msgs {
				v, _ := m.Get(f.Path)
				by[v] = append(by[v], m)
			}
			if len(by) < 2 || len(by) > 8 {
				return
			}
			for _, v := range slices.Sorted(maps.Keys(by)) {
				if s.steady(by[v]) {
					tick = &class{with: map[string]string{f.Path: v}, msgs: by[v]}
					c.msgs = slices.DeleteFunc(c.msgs, func(m *msg) bool { return slices.Contains(tick.msgs, m) })
					return
				}
			}
		})
		if out = append(out, c); tick != nil {
			out = append(out, tick)
		}
	}
	return out
}

// divide separates messages that arrive in the same place but mean different
// things. Most protocols have a field for that, whatever it is called: it is
// there in every message, has few values, and tells what the rest looks like.
func (s *story) divide(group []*msg) []*class {
	shapes := map[string][]*msg{}
	for _, m := range group {
		shapes[m.shape] = append(shapes[m.shape], m)
	}
	if len(shapes) == 1 {
		return []*class{{msgs: group}}
	}
	if path := s.teller(group, shapes); path != "" {
		by := map[string]*class{}
		var out []*class
		for _, m := range group {
			v, ok := m.Get(path)
			c := by[v]
			if c == nil {
				c = &class{with: map[string]string{path: v}}
				if !ok {
					c.with = nil
				}
				by[v] = c
				out = append(out, c)
			}
			c.msgs = append(c.msgs, m)
		}
		slices.SortStableFunc(out, func(a, b *class) int { return cmp.Compare(len(b.with), len(a.with)) })
		return out
	}
	// No such field: tell them apart by which fields they have, starting with
	// the messages that have the most.
	names := slices.Collect(maps.Keys(shapes))
	paths := map[string][]string{}
	for shape, list := range shapes {
		paths[shape] = contents(list[0])
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(paths[b]), len(paths[a])), cmp.Compare(len(b), len(a)), cmp.Compare(b, a))
	})
	var out []*class
	for i, shape := range names {
		c := &class{msgs: shapes[shape]}
		for _, other := range names[i+1:] {
			if slices.ContainsFunc(c.has, func(p string) bool { return !slices.Contains(paths[other], p) }) {
				continue
			}
			for _, p := range paths[shape] {
				if !slices.Contains(paths[other], p) {
					c.has = append(c.has, p)
					break
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// contents lists the fields of a message. For a message of plain bytes that
// is its whole length, so that a longer one can be told from a shorter one.
func contents(m *msg) (out []string) {
	if m.binary() {
		data := m.Body().Data
		for n := len(data); n > 0; n-- {
			out = append(out, wire.BytePath(0, n))
		}
		return out
	}
	m.Each(func(f *wire.Field) {
		if carries(f.Path) {
			out = append(out, f.Path)
		}
	})
	return out
}

// teller finds the field that says what a message is.
func (s *story) teller(group []*msg, shapes map[string][]*msg) string {
	type candidate struct {
		seen   int
		first  int
		values map[string]map[string]int // value → shape → messages
	}
	found := map[string]*candidate{}
	note := func(path, value, shape string, position int) {
		c := found[path]
		if c == nil {
			c = &candidate{first: position, values: map[string]map[string]int{}}
			found[path] = c
		}
		c.seen++
		if c.values[value] == nil {
			c.values[value] = map[string]int{}
		}
		c.values[value][shape]++
	}
	for _, m := range group {
		position := 0
		m.Each(func(f *wire.Field) {
			position++
			if f.Path == "kind" || carries(f.Path) && (f.Kind == wire.Text || f.Kind == wire.Number) && len(f.Value) <= 40 && !s.own[f.Value] {
				note(f.Path, f.Value, m.shape, position)
			}
		})
		if _, ok := m.Get("kind"); !ok && m.binary() {
			for i := range min(len(m.Body().Data), 16) {
				p := wire.BytePath(i, i+1)
				v, _ := m.Get(p)
				note(p, v, m.shape, i)
			}
		}
	}
	most := 0
	for _, list := range shapes {
		most = max(most, len(list))
	}
	best, bestRight, bestValues, bestFirst := "", 0, 0, 0
	for _, path := range slices.Sorted(maps.Keys(found)) {
		c := found[path]
		// There are about as many words as there are kinds of messages. A
		// field with many more values, or one that counts, says something else.
		if c.seen*100 < len(group)*95 || len(c.values) < 2 || len(c.values) > 2*len(shapes)+4 || (len(c.values) > 3 && len(c.values)*2 > len(group)) || path != "kind" && counts(group, path) {
			continue
		}
		right := 0
		for _, by := range c.values {
			n := 0
			for _, k := range by {
				n = max(n, k)
			}
			right += n
		}
		if (right-most)*2 < len(group)-most || right == most {
			continue // it does not tell enough
		}
		if best == "" || right > bestRight || right == bestRight && (len(c.values) < bestValues || len(c.values) == bestValues && c.first < bestFirst) {
			best, bestRight, bestValues, bestFirst = path, right, len(c.values), c.first
		}
	}
	return best
}

// counts reports whether a field goes up from message to message.
func counts(group []*msg, path string) bool {
	last := map[*talk]float64{}
	type once struct {
		t *talk
		n float64
	}
	distinct := map[once]bool{}
	up, one, steps := 0, 0, 0
	for _, m := range group {
		v, ok := m.Get(path)
		if !ok {
			continue
		}
		n, err := strconv.ParseFloat(wire.Decimal(path, v, false), 64)
		if err != nil {
			return false
		}
		if before, ok := last[m.talk]; ok {
			steps++
			if n > before {
				up++
			}
			if n == before+1 {
				one++
			}
		}
		last[m.talk] = n
		distinct[once{m.talk, n}] = true
	}
	return steps >= 4 && (up*10 >= steps*7 || one*10 >= steps*4) && len(distinct)*10 >= len(group)*8
}
