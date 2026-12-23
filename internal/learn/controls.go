package learn

import (
	"maps"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// place is where a control's value sits in a message, and how it is written.
type place struct {
	control string
	path    string
	size    int // bytes: the width of a number
	little  bool
	codec   pack.Codec
}

// pair is a message together with what a control was meant to be at the time.
type pair struct {
	want string
	m    *msg
}

// spot is a place that might hold a value.
type spot struct {
	path   string
	size   int
	little bool
}

func (s spot) get(m *msg) (string, bool) {
	v, ok := m.Get(s.path)
	if ok && s.size > 0 {
		v = wire.Decimal(s.path, v, s.little)
	}
	return v, ok
}

// all reads a spot in every message.
func (s spot) all(pairs []pair) []string {
	out := make([]string, len(pairs))
	for i, p := range pairs {
		out[i], _ = s.get(p.m)
	}
	return out
}

// Scales that companies like, the most common first.
var scales = [][]int{
	{0, 100}, {0, 255}, {0, 1000}, {10, 1000}, {0, 254}, {1, 100}, {1, 255}, {1, 254}, {0, 1023}, {0, 65535}, {0, 65280}, {0, 10}, {0, 4095},
	{2700, 6500}, {2200, 6500}, {2000, 6500}, {2200, 4000}, {2700, 5000}, {500, 153}, {153, 500}, {454, 153}, {370, 153}, {6500, 2700},
	{100, 0}, {255, 0}, {1000, 0}, {25, 255}, {25, 1000}, {3, 100},
}

var colorScales = [][]int{{0, 255}, {0, 100}, {0, 1000}, {0, 65535}, {0, 360}, {0, 254}, {0, 1}, {0, 3600}}

// Pairs of words and numbers that mean on and off.
var switches = [][2]string{
	{"on", "off"}, {"1", "0"}, {"true", "false"}, {"ON", "OFF"}, {"On", "Off"}, {"TRUE", "FALSE"}, {"True", "False"}, {"open", "close"},
	{"100", "0"}, {"255", "0"}, {"2", "1"}, {"01", "00"}, {"ff", "00"}, {"64", "00"}, {"02", "01"}, {"turn_on", "turn_off"}, {"enable", "disable"},
	{"opened", "closed"}, {"active", "inactive"}, {"yes", "no"}, {"y", "n"}, {"0", "1"}, {"00", "01"},
}

// spots lists where in these messages a control's value could be.
func (s *story) spots(control string, ms []*msg) (out []spot) {
	first := ms[0]
	everywhere := func(sp spot) bool {
		return !slices.ContainsFunc(ms, func(m *msg) bool { _, ok := sp.get(m); return !ok })
	}
	named := false
	first.Each(func(f *wire.Field) {
		if carries(f.Path) && f.Kind != wire.Hex {
			named = true
			if sp := (spot{path: f.Path}); everywhere(sp) {
				out = append(out, sp)
			}
		}
	})
	if named || !first.binary() {
		return out
	}
	shortest := len(first.Body().Data)
	for _, m := range ms {
		shortest = min(shortest, len(m.Body().Data))
	}
	from, to, skip := 0, shortest, func(int) bool { return false }
	if sp := first.on.split; sp != nil && sp.Frame != nil {
		f := sp.Frame
		from, to = len(f.Start)/2, shortest-f.Tail()
		skip = func(i int) bool {
			return f.Length != nil && i >= f.Length.At && i < f.Length.At+f.Length.Size
		}
	}
	for _, size := range map[string][]int{"power": {1}, "color": {3, 6}}[control] {
		for i := from; i+size <= to; i++ {
			if !skip(i) {
				out = append(out, spot{path: wire.BytePath(i, i+size)})
			}
		}
	}
	if control != "power" {
		for _, size := range []int{1, 2} {
			for i := from; i+size <= to; i++ {
				if skip(i) || skip(i+size-1) {
					continue
				}
				out = append(out, spot{wire.BytePath(i, i+size), size, false})
				if size > 1 {
					out = append(out, spot{wire.BytePath(i, i+size), size, true})
				}
			}
		}
	}
	return out
}

// known finds a control in messages that are few or hardly differ, using what
// the company's commands have already shown: the same field, written the same
// way. It is enough that nothing contradicts it. Nobody may know what was
// wanted at the time of any of these messages; then a field of the same name
// only counts in a message that is known to be about such things.
func (s *story) known(control string, ms []*msg, pairs []pair, commands []command, strict, about bool) (out []place) {
	if len(ms) == 0 {
		return nil
	}
	wants := values(pairs)
	limit := s.limits(len(pairs))
	if strict {
		limit.wrong = 0
	}
	spots := s.spots(control, ms)
	for _, c := range commands {
		var all []place // a color can need several places
		complete := true
		related := s.related(&c, ms[0])
		for _, q := range c.places {
			if q.control != control {
				continue
			}
			best := -1
			for i, sp := range spots {
				if q.size != sp.size || q.little != sp.little || isBytes(q.path) != isBytes(sp.path) {
					continue
				}
				name := label(c.ms[0], q.path)
				alike := name != "" && name == label(ms[0], sp.path) && (related || !isBytes(q.path) || len(wants) > 1)
				if name == "" || name == label(ms[0], sp.path) { // what has a name can be anywhere
					alike = alike || q.path == sp.path && related
				}
				if !alike && len(wants) < 3 || len(pairs) == 0 && !related && !about {
					continue
				}
				t := tally{}
				for _, p := range pairs {
					v, _ := sp.get(p.m)
					t.add(p.want, shows(&q.codec, control, v, p.want))
				}
				if t.ok(limit) && (best < 0 || alike) && (len(pairs) > 0 || !slices.ContainsFunc(ms, func(m *msg) bool { v, _ := sp.get(m); return !possible(&q.codec, v) })) {
					best = i
					if alike {
						break
					}
				}
			}
			if best < 0 {
				complete = false
				break
			}
			sp := spots[best]
			all = append(all, place{control, sp.path, sp.size, sp.little, q.codec})
		}
		if complete && len(all) > 0 {
			return join(nil, all)
		}
	}
	return nil
}

// possible reports whether text could be a value written with a codec.
func possible(c *pack.Codec, text string) bool {
	if len(c.Scale) == 2 {
		n, err := strconv.Atoi(text)
		return err == nil && n >= min(c.Scale[0], c.Scale[1]) && n <= max(c.Scale[0], c.Scale[1])
	}
	_, ok := c.Decode(text)
	return ok
}

// label is what a field is called. In lists of plain words the word before a
// value is its name, if it is one. In bytes a value often comes after its
// number and its length.
func label(m *msg, path string) string {
	if from, to, ok := wire.ByteRange(path); ok {
		data, head := m.Body().Data, 0
		if sp := m.on.split; sp != nil && sp.Frame != nil {
			head = sp.Frame.Head()
		}
		if from-2 >= head && to <= len(data) && int(data[from-1]) == to-from {
			return string(data[from-2 : from])
		}
		return ""
	}
	key := lastKey(path)
	if i, ok := strings.CutPrefix(key, "t"); ok {
		if n, err := strconv.Atoi(i); err == nil {
			before, _ := m.Get(strings.TrimSuffix(path, key) + "t" + strconv.Itoa(n-1))
			if _, err := strconv.ParseFloat(before, 64); err == nil || n == 1 || unique(before) {
				return ""
			}
			return before
		}
	}
	return strings.ToLower(key)
}

// shows reports whether text is what a codec makes of a wanted value.
func shows(c *pack.Codec, control, text, want string) bool {
	if c.Color == "" || c.Scale == nil {
		got, ok := c.Decode(text)
		return ok && pack.SameValue(control, got, want)
	}
	if c.Color == "hue" && gray(want) {
		return true
	}
	should, _ := c.Encode(want)
	x, err1 := strconv.ParseFloat(text, 64)
	y, err2 := strconv.ParseFloat(should, 64)
	width := math.Abs(float64(c.Scale[1] - c.Scale[0]))
	d := math.Abs(x - y)
	if c.Color == "hue" {
		d = min(d, math.Abs(width-d))
	}
	return err1 == nil && err2 == nil && d <= max(1, width*0.03)
}

// tally counts how often an explanation is right for every wanted value.
type tally map[string]*[2]int

func (t tally) add(want string, right bool) {
	if t[want] == nil {
		t[want] = &[2]int{}
	}
	if right {
		t[want][0]++
	} else {
		t[want][1]++
	}
}

// wrong counts the messages an explanation does not fit.
func (t tally) wrong() (n int) {
	for _, k := range t {
		n += k[1]
	}
	return n
}

// limits is how much may contradict an explanation.
type limits struct {
	wrong int     // so many messages
	never int     // one wanted value in so many may be wrong every time
	level float64 // how far off a level may be, as a share of all there is
	color float64 // the same for one part of a color
	doubt float64 // how much better a rare scale has to be than a common one (in bits if it is rough)
	rough bool
}

func (s *story) limits(pairs int) limits {
	if s.rough {
		return limits{pairs / 4, 3, 0.08, 0.12, 2, true}
	}
	// One message in six may contradict it: a gadget may not have caught up,
	// and people sometimes press "done" too early.
	return limits{pairs / 6, 6, 0.012, 0.04, 0.0005, false}
}

// direct reports whether an explanation holds for the messages that the
// control itself has caused. They matter more than what other messages repeat.
// A field that says which control is meant can look like a value otherwise.
func (l limits) direct(control string, pairs []pair, right func(i int) bool) bool {
	n, wrong := 0, 0
	for i, p := range pairs {
		if p.m.cause != nil && p.m.cause.control == control {
			if n++; !right(i) {
				wrong++
			}
		}
	}
	return wrong*len(pairs) <= max(l.wrong, len(pairs)/6)*n
}

// counter reports whether a field only numbers the messages. It takes at
// least so many different numbers to tell.
func (s *story) counter(sp spot, like *msg, least int) bool {
	if isBytes(sp.path) {
		return false
	}
	var ms []*msg
	seen := map[string]bool{}
	for _, m := range s.msgs {
		if m.Dir == like.Dir && m.on == like.on {
			if v, ok := sp.get(m); ok {
				ms = append(ms, m)
				seen[v] = true
			}
		}
	}
	if len(seen) < least {
		return false
	}
	_, counts := counting(ms, sp.get, 0)
	return counts
}

// ok reports whether an explanation holds. A few messages may contradict it,
// but hardly any wanted value may be wrong every time.
func (t tally) ok(l limits) bool {
	wrong, never := 0, 0
	for _, n := range t {
		wrong += n[1]
		if n[0] == 0 {
			never++
		}
	}
	return wrong <= l.wrong && never*l.never <= len(t)
}

// fit finds the fields that follow a control. all asks for every such field,
// as a command has to get all of them right; otherwise the best is enough.
// Some messages may contradict a report: the gadget had not caught up yet.
// Fields that belong to another control already are left alone.
func (s *story) fit(control string, pairs []pair, all bool, others []place, claimed ...place) []place {
	wants := values(pairs)
	if len(wants) < 2 {
		return nil
	}
	limit := s.limits(len(pairs))
	spots := slices.DeleteFunc(s.spots(control, messagesOf(pairs)), func(sp spot) bool {
		return slices.ContainsFunc(others, func(p place) bool { return overlap(p.path, sp.path) }) ||
			control == "color" && slices.ContainsFunc(claimed, func(p place) bool { return p.switches(sp, pairs) })
	})
	least := 6 // so many levels rarely come in ascending order
	if control == "power" {
		least = 3
	}
	spots = slices.DeleteFunc(spots, func(sp spot) bool { return s.counter(sp, pairs[0].m, least) })
	switch control {
	case "power":
		return fitPower(pairs, spots, wants, all, limit)
	case "color":
		return fitColor(pairs, spots, limit, claimed)
	}
	return fitLevel(control, pairs, spots, all, limit, func(sp spot) []float64 { return s.said(sp, messagesOf(pairs)) })
}

// said lists all numbers that a field ever had in messages like these. If
// one differs in something that they all have in common, it can be about
// something else.
func (s *story) said(sp spot, ms []*msg) (ys []float64) {
	common := map[string]string{}
	note := func(path, value string) {
		if !dull(path) && !slices.ContainsFunc(ms, func(m *msg) bool { v, _ := m.Get(path); return v != value }) {
			common[path] = value
		}
	}
	ms[0].Each(func(f *wire.Field) { note(f.Path, f.Value) })
	if ms[0].binary() {
		for i := range ms[0].Body().Data {
			path := wire.BytePath(i, i+1)
			value, _ := ms[0].Get(path)
			note(path, value)
		}
	}
messages:
	for _, m := range s.msgs {
		if m.Dir != ms[0].Dir || m.on != ms[0].on || m.shape != ms[0].shape {
			continue
		}
		v, _ := sp.get(m)
		y, err := strconv.ParseFloat(v, 64)
		if err != nil || slices.Contains(ys, y) {
			continue
		}
		for path, value := range common {
			if v, _ := m.Get(path); v != value {
				continue messages
			}
		}
		ys = append(ys, y)
	}
	return ys
}

// switches reports whether a field still tells whether the gadget is on, in
// messages about something else. Then it is nearly always on in all of them.
// In other companies' messages, the same field means something else each time.
func (p place) switches(sp spot, pairs []pair) bool {
	if p.control != "power" || p.path != sp.path {
		return false
	}
	seen := map[string]int{}
	for _, v := range sp.all(pairs) {
		if _, ok := p.codec.Decode(v); !ok {
			return false
		}
		seen[v]++
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(seen)), func(n int) bool { return n*4 >= len(pairs)*3 })
}

func fitPower(pairs []pair, spots []spot, wants map[string]int, all bool, limit limits) (out []place) {
	few := len(pairs) < 3 // then anything that changes would do, so only words count
	common := false
	repeated := wants["on"] > 1 || wants["off"] > 1
	bestRank, fewest := 1<<30, len(pairs)
	for _, sp := range spots {
		votes := map[string]map[string]int{"on": {}, "off": {}}
		for _, p := range pairs {
			v, _ := sp.get(p.m)
			votes[p.want][v]++
		}
		on, off := winner(votes["on"]), winner(votes["off"])
		wrong := len(pairs) - votes["on"][on] - votes["off"][off]
		if on == off || on == "" || off == "" || wrong > limit.wrong {
			continue
		}
		if !limit.direct("power", pairs, func(i int) bool {
			v, _ := sp.get(pairs[i].m)
			return v == map[string]string{"on": on, "off": off}[pairs[i].want]
		}) {
			continue
		}
		rank := slices.IndexFunc(switches, func(w [2]string) bool { return w[0] == on && w[1] == off })
		if wrong > len(pairs)/6 && (rank < 0 || isBytes(sp.path)) {
			continue // nobody chooses roughly "on", so this needs a good reason
		}
		if few && (rank < 0 || on == "2" || len(on) == 2 && on != "on" && on != "ON" && on != "On") {
			continue
		}
		if rank < 0 {
			_, counts := counting(messagesOf(pairs), func(m *msg) (string, bool) { v, ok := sp.get(m); return wire.Decimal(sp.path, v, false), ok }, 1)
			if counts || !repeated || len(on) > 40 || len(off) > 40 {
				continue
			}
			rank = len(switches)
		}
		if limit.rough && common != (rank < len(switches)) {
			if common {
				continue // there is a better explanation than words nobody uses
			}
			common, out, fewest, bestRank = true, nil, len(pairs), 1<<30
		}
		pl := place{control: "power", path: sp.path, codec: pack.Codec{Values: map[string]string{"on": on, "off": off}}}
		rank += wrong * 100
		switch {
		case all && wrong < fewest:
			out, fewest = []place{pl}, wrong
		case all && wrong == fewest:
			out = append(out, pl)
		case all:
		case rank < bestRank:
			out, bestRank = []place{pl}, rank
		}
	}
	return out
}

func winner(votes map[string]int) (best string) {
	n := 0
	for v, k := range votes {
		if k > n || k == n && v < best {
			best, n = v, k
		}
	}
	return best
}

const enough = 5 // bits of evidence beyond what trying everything would give

func fitLevel(control string, pairs []pair, spots []spot, all bool, limit limits, said func(spot) []float64) (out []place) {
	type hit struct {
		place
		err   float64
		rank  int
		wrong int
		exact bool // it explains the values to the last digit
	}
	var hits, odd []hit // odd ones have a scale that nobody uses
	most := limit.wrong // so many messages may contradict a scale at best
	if limit.rough {
		most = max(most, len(pairs)/2)
	}
	for _, sp := range spots {
		var xs, ys []float64
		numeric := true
		for _, p := range pairs {
			v, _ := sp.get(p.m)
			y, err := strconv.ParseFloat(v, 64)
			if err != nil {
				numeric = false
				break
			}
			x, _ := strconv.ParseFloat(p.want, 64)
			xs, ys = append(xs, x/100), append(ys, y)
		}
		if !numeric {
			continue
		}
		// judge returns how far off a scale is on average, and at worst.
		judge := func(scale []int, free int) (off, worstOff float64, wrong int, ok bool) {
			width := math.Abs(float64(scale[1] - scale[0]))
			tolerance := max(1, width*limit.level)
			if width < 100 {
				tolerance = max(0.51, width*(limit.level-0.012))
			}
			away := func(i int) float64 { return math.Abs(float64(scale[0]) + xs[i]*float64(scale[1]-scale[0]) - ys[i]) }
			// Nearly every scale is wrong, and this is the quick way to tell.
			for i := range xs {
				if away(i) > tolerance {
					if wrong++; wrong > most {
						return 0, 0, wrong, false
					}
				}
			}
			sum, t := 0.0, tally{}
			worst := map[float64]float64{} // wanted level → how far off
			for i := range xs {
				d := away(i)
				t.add(pairs[i].want, d <= tolerance)
				if d <= tolerance {
					sum += d / width
					worst[xs[i]] = max(worst[xs[i]], d)
				}
			}
			// How surprising would it be if this were a coincidence? Each
			// level that fits adds to it, in bits.
			surprise := 0.0
			for _, d := range worst {
				worstOff = max(worstOff, d)
				surprise += math.Log2(max(1, width/(1+2*max(0, d-0.5))))
			}
			surprise *= float64(max(0, len(worst)-free)) / float64(max(1, len(worst)))
			limit := limit
			if limit.rough {
				share, sure := whole(scale, ys), luck(scale, ys)
				if surprise += share * sure; share == 1 {
					limit.wrong = min(limit.wrong+int(sure/4), len(pairs)/2)
					limit.never = 2
				}
			}
			ok = t.ok(limit) && surprise >= enough+math.Log2(float64(len(spots)*len(scales))) &&
				limit.direct(control, pairs, func(i int) bool { return away(i) <= tolerance })
			return sum / float64(len(xs)), worstOff, t.wrong(), ok
		}
		best, ever := hit{rank: -1}, []float64(nil)
		for rank, scale := range scales {
			e, worst, wrong, ok := judge(scale, 0)
			if !ok {
				continue
			}
			if ever == nil {
				ever = append(said(sp), ys...)
				slices.Sort(ever)
				ever = slices.Compact(ever)
			}
			exact := worst <= 0.51
			if limit.rough {
				e += unlikely(scale, xs, ys)
				exact = exact || whole(scale, ys) > 0.9
			} else if e += float64(2 * wrong); !exact {
				// It explains the values, but not every last digit.
				e += 1 - whole(scale, ys)
			}
			// What the owner had set before the lesson has to fit as well.
			e += 2 * limit.doubt * float64(len(ever)) * (1 - whole(scale, ever))
			// If nobody has chosen the highest value, the lower one is safe. A
			// gadget that goes up to 255 takes 254 as well, but not the other
			// way round.
			safer := best.rank >= 0 && exact && wrong <= best.wrong && e <= best.err+limit.doubt &&
				slices.Max(scale) < slices.Max(best.codec.Scale) && float64(slices.Max(scale)) >= slices.Max(ever)
			if best.rank < 0 || e < best.err-limit.doubt || safer {
				best = hit{place{control, sp.path, sp.size, sp.little, pack.Codec{Scale: scale}}, e, rank, wrong, exact}
			}
		}
		if best.rank < 0 || !best.exact {
			if low, high, ok := line(xs, ys); ok {
				scale := []int{low, high}
				if e, worst, wrong, ok := judge(scale, 2); ok && (best.rank < 0 && (worst <= 1.01 || limit.rough) || worst <= 0.51 && wrong <= best.wrong) {
					x := hit{place{control, sp.path, sp.size, sp.little, pack.Codec{Scale: scale}}, e, len(scales), wrong, worst <= 0.51}
					if limit.rough {
						x.err += unlikely(scale, xs, ys)
						odd = append(odd, x) // a line fits nearly everything if it may be wrong
					} else {
						best = x
					}
				}
			}
		}
		if best.rank >= 0 {
			hits = append(hits, best)
		}
	}
	if len(hits) == 0 {
		hits = odd
	}
	fewest, least := len(pairs), math.Inf(1)
	for _, h := range hits {
		fewest, least = min(fewest, h.wrong), min(least, h.err)
	}
	hits = slices.DeleteFunc(hits, func(h hit) bool {
		if limit.rough {
			return h.err > least+limit.doubt
		}
		return h.wrong > fewest
	})
	// The first byte of a number follows the control as well, but leaves the
	// second one unexplained.
	ms := messagesOf(pairs)
	hits = slices.DeleteFunc(slices.Clone(hits), func(h hit) bool {
		return slices.ContainsFunc(hits, func(w hit) bool {
			return w.exact && w.size > h.size && overlap(w.path, h.path) && varies(ms, w.path, h.path)
		})
	})
	slices.SortStableFunc(hits, func(a, b hit) int {
		if a.size != b.size {
			return a.size - b.size // the narrowest number that explains everything
		}
		if (a.rank == len(scales)) != (b.rank == len(scales)) {
			return a.rank - b.rank
		}
		// Two bytes of a number and the byte before it can look like a number
		// too, only a less precise one.
		return int(math.Round(a.err/limit.doubt) - math.Round(b.err/limit.doubt))
	})
	for _, h := range hits {
		if !all && len(out) > 0 {
			break
		}
		if !slices.ContainsFunc(out, func(o place) bool { return overlap(o.path, h.path) }) {
			out = append(out, h.place)
		}
	}
	return out
}

// varies reports whether the bytes of a wide place that are not part of a
// narrow one are different from message to message.
func varies(ms []*msg, wide, narrow string) bool {
	from, to, ok1 := wire.ByteRange(wide)
	skip, end, ok2 := wire.ByteRange(narrow)
	if !ok1 || !ok2 {
		return false
	}
	for i := from; i < to; i++ {
		if i >= skip && i < end {
			continue
		}
		first, _ := ms[0].Get(wire.BytePath(i, i+1))
		if slices.ContainsFunc(ms, func(m *msg) bool { v, _ := m.Get(wire.BytePath(i, i+1)); return v != first }) {
			return true
		}
	}
	return false
}

// luck says how surprising it would be, in bits, if numbers stood for whole
// percentages on this scale only by coincidence.
func luck(scale []int, ys []float64) float64 {
	levels := slices.Compact(slices.Sorted(slices.Values(ys)))
	return float64(len(levels)) * math.Log2(max(1, math.Abs(float64(scale[1]-scale[0]))/101))
}

// stands returns the whole percentage that a number stands for on a scale, if
// there is one. Most companies round their numbers, some cut them off.
func stands(scale []int, y float64, cut bool) (percent int, ok bool) {
	const tiny = 1e-6
	low, width := float64(scale[0]), float64(scale[1]-scale[0])
	at := (y - low) / width * 100
	for _, p := range []float64{math.Round(at), math.Floor(at), math.Ceil(at)} {
		more := low + p*width/100 - y // so much was lost
		if p >= 0 && p <= 100 && (!cut && math.Abs(more) <= 0.5+tiny || cut && more >= -tiny && more < 1-tiny) {
			return int(p), true
		}
	}
	return 0, false
}

// unlikely says how unlikely it is, in bits, that an owner chose these values
// on this scale. Most people choose what they were asked for, or something
// close to it. Some choose anything. But everybody chooses whole percentages,
// and that gives the true scale away.
func unlikely(scale []int, xs, ys []float64) float64 {
	var bits [2]float64
	seen := map[[2]float64]bool{}
	for i, y := range ys {
		if seen[[2]float64{xs[i], y}] {
			continue // the gadget only repeats it
		}
		seen[[2]float64{xs[i], y}] = true
		for n := range bits {
			percent, ok := stands(scale, y, n == 1)
			switch off := math.Abs(float64(percent) - 100*xs[i]); {
			case !ok:
				bits[n] += 15 // nobody can have chosen this
			case off < 1:
				bits[n]++
			case off <= 5:
				bits[n] += 5
			default:
				bits[n] += 9
			}
		}
	}
	return min(bits[0], bits[1])
}

// whole returns the share of numbers that stand for a whole percentage.
func whole(scale []int, ys []float64) float64 {
	var n [2]int
	for _, y := range ys {
		for i := range n {
			if _, ok := stands(scale, y, i == 1); ok {
				n[i]++
			}
		}
	}
	return float64(max(n[0], n[1])) / float64(len(ys))
}

func overlap(a, b string) bool {
	a1, a2, ok1 := wire.ByteRange(a)
	b1, b2, ok2 := wire.ByteRange(b)
	return a == b || ok1 && ok2 && a1 < b2 && b1 < a2
}

// line draws the straight line through points, for scales nobody thought of.
func line(xs, ys []float64) (low, high int, ok bool) {
	var sx, sy, sxx, sxy float64
	n := float64(len(xs))
	for i := range xs {
		sx, sy, sxx, sxy = sx+xs[i], sy+ys[i], sxx+xs[i]*xs[i], sxy+xs[i]*ys[i]
	}
	d := n*sxx - sx*sx
	if d < 1e-9 {
		return 0, 0, false
	}
	slope := (n*sxy - sx*sy) / d
	start := (sy - slope*sx) / n
	low, high = int(math.Round(start)), int(math.Round(start+slope))
	return low, high, math.Abs(slope) >= 9 && low >= -1000 && low < 70000 && high >= -1000 && high < 70000
}

// fitColor looks for a color in one field, or spread over three. People pick
// colors by eye, so near enough has to do.
//
// claimed are the fields that belong to other controls in messages like these.
func fitColor(pairs []pair, spots []spot, limit limits, claimed []place) []place {
	bestErr, best := 1.0, []place(nil)
	for _, sp := range spots {
		if sp.size > 1 {
			continue
		}
		texts, away := sp.all(pairs), make([]float64, len(pairs))
	styles:
		for _, style := range pack.ColorStyles {
			codec := pack.Codec{Color: style}
			wrong := 0
			for i, p := range pairs {
				away[i] = 1
				if got, ok := codec.Decode(texts[i]); ok {
					away[i] = colorDistance(got, p.want)
				}
				if away[i] > 0.15 {
					if wrong++; wrong > limit.wrong {
						continue styles
					}
				}
			}
			sum, t, upper := 0.0, tally{}, false
			worst := map[string]float64{} // wanted color → how far off
			for i, p := range pairs {
				upper = upper || strings.ContainsAny(texts[i], "ABCDEF")
				if t.add(p.want, away[i] <= 0.15); away[i] <= 0.15 {
					sum += away[i]
					worst[p.want] = max(worst[p.want], away[i])
				}
			}
			direct := limit.direct("color", pairs, func(i int) bool { return away[i] <= 0.15 })
			surprise := 0.0 // in bits: how small the part of all colors is that would fit as well
			for _, d := range worst {
				surprise += min(20, -math.Log2(max(4.5*d*d*d, 1e-9)))
			}
			if style == pack.ColorNumber && numeric(texts) == nil || !direct || !t.ok(limit) || surprise < enough+math.Log2(float64(len(spots)*len(pack.ColorStyles))) {
				continue
			}
			if (style == pack.ColorUpper || style == pack.ColorHashUp) != upper {
				sum += 0.001 // only the letters differ
			}
			if e := (sum + float64(t.wrong())) / float64(len(pairs)); e < bestErr-1e-6 {
				bestErr, best = e, []place{{control: "color", path: sp.path, codec: codec}}
			}
		}
	}
	if best != nil {
		return best
	}
	for _, trio := range [][]string{{"red", "green", "blue"}, {"hue", "saturation", "value"}} {
		if found := fitParts(pairs, spots, trio, limit, claimed); found != nil {
			return found
		}
	}
	return nil
}

// numeric turns texts into numbers, unless one of them is something else.
func numeric(texts []string) []float64 {
	out := make([]float64, len(texts))
	for i, v := range texts {
		n, err := strconv.Atoi(v)
		if err != nil {
			return nil
		}
		out[i] = float64(n)
	}
	return out
}

// fitParts finds three neighboring fields that together make a color.
func fitParts(pairs []pair, spots []spot, trio []string, limit limits, claimed []place) []place {
	options := make([][]place, 3)
	at := make([][]int, 3)
	sure := make([][]float64, 3) // bits of evidence
	off := make([][]float64, 3)  // how far off each option is, all in all
	bad := make([][]marks, 3)    // which messages contradict it
	values := make([][]float64, len(spots))
	for n, sp := range spots {
		if sp.size > 0 || !isBytes(sp.path) {
			values[n] = numeric(sp.all(pairs))
		}
	}
	wants := make([]float64, len(pairs))
	for i, part := range trio {
		full := pack.Codec{Color: part, Scale: []int{0, 1_000_000}}
		for nth, p := range pairs {
			text, _ := full.Encode(p.want)
			wants[nth], _ = strconv.ParseFloat(text, 64)
			if part == "hue" && gray(p.want) {
				wants[nth] = -1 // any will do
			}
		}
		for n, sp := range spots {
			if values[n] == nil {
				continue
			}
		scales:
			for _, scale := range colorScales {
				away := func(nth int) (d float64, right bool) {
					got, want := values[n][nth], wants[nth]
					d = math.Abs(got/float64(scale[1]) - want/1_000_000)
					if got < 0 {
						d = 1
					} else if want < 0 {
						d = 0
					} else if part == "hue" {
						d = min(d, 1-d)
					}
					return d, d <= limit.color && got <= float64(scale[1])*1.01
				}
				misses := 0
				for nth := range pairs {
					if _, right := away(nth); !right {
						if misses++; misses > limit.wrong {
							continue scales
						}
					}
				}
				t, sum := tally{}, 0.0
				worst := map[string]float64{} // wanted color → how far off
				edge := map[string]bool{}     // nothing or everything: values that are everywhere
				var wrong marks
				for nth, p := range pairs {
					d, right := away(nth)
					if t.add(p.want, right); right {
						sum += d
						if wants[nth] >= 0 {
							worst[p.want] = max(worst[p.want], d)
							edge[p.want] = wants[nth] == 0 || wants[nth] == 1_000_000
						}
					} else {
						wrong[nth/64%len(wrong)] |= 1 << (nth % 64)
					}
				}
				if t.ok(limit) {
					surprise := 0.0
					for c, d := range worst {
						sure := -math.Log2(max(2*d, 1/float64(scale[1]+1)))
						if edge[c] {
							sure = min(sure, 2.5)
						}
						surprise += sure
					}
					sure[i] = append(sure[i], surprise)
					options[i] = append(options[i], place{"color", sp.path, sp.size, sp.little, pack.Codec{Color: part, Scale: scale}})
					at[i], off[i], bad[i] = append(at[i], n), append(off[i], sum), append(bad[i], wrong)
				}
			}
		}
		if len(options[i]) == 0 {
			return nil
		}
	}
	// A field called "s" is hardly the value, if there is one called "v".
	fair := func(p place) bool {
		if slices.ContainsFunc(claimed, func(c place) bool { return overlap(c.path, p.path) }) {
			return false
		}
		name := lastKey(p.path)
		return isBytes(p.path) || !slices.ContainsFunc(trio, func(part string) bool {
			return part != p.codec.Color && strings.EqualFold(name[:min(1, len(name))], part[:1])
		})
	}
	// Of all combinations, the one with the fewest contradictions, and then
	// the one whose fields sit closest together.
	var best []place
	nearest, least := 1<<30, 0.0
	tried := math.Log2(float64(len(spots)*len(colorScales)*6)) + 3
	for a, x := range options[0] {
		for b, y := range options[1] {
			for c, z := range options[2] {
				i, j, k := at[0][a], at[1][b], at[2][c]
				d := max(i, j, k) - min(i, j, k)
				if i == j || j == k || i == k || sure[0][a]+sure[1][b]+sure[2][c] < enough+tried+2*math.Log2(float64(d)) {
					continue
				}
				if overlap(x.path, y.path) || overlap(y.path, z.path) || overlap(x.path, z.path) || x.size != y.size && x.size == 0 {
					continue
				}
				if j < i || k < j {
					d += 2 // usually they are in order
				}
				if y.codec.Scale[1] != z.codec.Scale[1] {
					d += 4
				}
				if !fair(x) || !fair(y) || !fair(z) {
					d += 3
				}
				d += 1000 * bad[0][a].count(bad[1][b], bad[2][c])
				if e := off[0][a] + off[1][b] + off[2][c]; d < nearest || d == nearest && e < least-0.001 {
					nearest, least, best = d, e, []place{x, y, z}
				}
			}
		}
	}
	return best
}

// marks is a set of messages.
type marks [4]uint64

// count returns how many messages are in at least one of the sets.
func (m marks) count(more ...marks) (n int) {
	for i := range m {
		for _, x := range more {
			m[i] |= x[i]
		}
		n += bits.OnesCount64(m[i])
	}
	return n
}

func isBytes(path string) bool { _, _, ok := wire.ByteRange(path); return ok }

func channels(c string) [3]float64 {
	n, _ := strconv.ParseUint(strings.TrimPrefix(c, "#"), 16, 32)
	return [3]float64{float64(n>>16&255) / 255, float64(n>>8&255) / 255, float64(n&255) / 255}
}

func colorDistance(a, b string) float64 {
	x, y := channels(a), channels(b)
	return (math.Abs(x[0]-y[0]) + math.Abs(x[1]-y[1]) + math.Abs(x[2]-y[2])) / 3
}

func gray(c string) bool {
	x := channels(c)
	return max(x[0], x[1], x[2])-min(x[0], x[1], x[2]) < 0.2
}
