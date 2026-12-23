package learn

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// writer turns several messages of one shape into a single template, by
// finding out where every value in them comes from.
type writer struct {
	s      *story
	ups    []*class
	ms     []*msg // all of the same shape
	places []place
	out    *pack.Message
	unsure []string // fields nothing explained
	single []string // values that look like they were made for one gadget
}

// write makes the template. The text is the company's own, word for word;
// only values that have to change become holes.
func (s *story) write(ms []*msg, places []place, ups []*class) *writer {
	w := &writer{s: s, ups: ups, ms: ms, places: places, out: &pack.Message{Holes: map[string]pack.Hole{}}}
	last := ms[len(ms)-1]
	switch last.Type {
	case "publish":
		w.out.Topic = w.fields(last.Part("topic"), 0, len(last.Part("topic").Data))
		w.out.QoS, w.out.Retain = int(min(last.Packet.QoS, 1)), last.Packet.Retain
	case "response":
		w.web(last)
	}
	if b := last.Body(); b != nil {
		to := len(b.Data)
		if !b.Binary {
			w.out.Text = w.fields(b, 0, to)
		} else {
			var f *wire.Frame
			if last.on.split != nil {
				f = last.on.split.Frame
			}
			from := 0
			if f != nil {
				to -= f.Tail()
				if at, _ := f.JSONBody(b.Data); at > 0 {
					from = at
					w.out.Text = w.fields(b, at, to)
				}
			}
			if from == 0 {
				from = to
			}
			w.out.Bytes = w.bytes(from, f)
		}
	}
	if len(w.out.Holes) == 0 {
		w.out.Holes = nil
	}
	for _, name := range slices.Sorted(maps.Keys(w.out.Holes)) {
		if h := w.out.Holes[name]; madeUp(h.Values["on"]) && madeUp(h.Values["off"]) {
			w.single = append(w.single, name)
		}
	}
	return w
}

// vague reports whether something long enough to be a signature or a secret
// stayed unexplained.
func (w *writer) vague() bool {
	for _, path := range w.unsure {
		if from, to, ok := wire.ByteRange(path); ok && to-from >= 8 {
			return true
		}
	}
	return slices.ContainsFunc(slices.Collect(maps.Values(w.out.Holes)), func(h pack.Hole) bool {
		return h.Guess && h.Invent != nil && h.Invent.Length >= 24
	})
}

// names lists the values that belong to this gadget, the longest first.
func (s *story) names() []string {
	return slices.SortedFunc(maps.Keys(s.own), func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b)) })
}

// madeUp reports whether a value looks like a key or a signature.
func madeUp(v string) bool {
	if len(v) < 16 || strings.ContainsAny(v, " /:,") || strings.Contains(v, ".") && !strings.HasPrefix(v, "eyJ") {
		return false
	}
	digits, letters := 0, 0
	for _, c := range v {
		if c >= '0' && c <= '9' {
			digits++
		} else {
			letters++
		}
	}
	return digits >= 3 && letters >= 3 && entropy([]byte(v)) > 2.8
}

// web copies the head of a web answer. Headers that only help the company
// find its way back through its own logs are left out.
func (w *writer) web(last *msg) {
	start := string(last.Part("start").Data)
	_, w.out.Status, _ = strings.Cut(start, " ")
	h := last.Part("header")
	for _, f := range h.Fields {
		name := strings.TrimPrefix(f.Path, "header.")
		line := string(h.Data[:f.Start])
		line = line[strings.LastIndexByte(line, '\n')+1:]
		written, _, _ := strings.Cut(line, ":")
		same := !slices.ContainsFunc(w.ms, func(m *msg) bool { v, ok := m.Get(f.Path); return !ok || v != f.Value })
		switch {
		case name == "date":
			w.out.Headers = append(w.out.Headers, written+": {{"+w.hole("date", pack.Hole{Clock: "http"})+"}}")
		case name == "content-length":
			w.out.Headers = append(w.out.Headers, written+": 0")
		case name == "transfer-encoding":
			w.out.Headers = append(w.out.Headers, "Content-Length: 0")
		case same && !w.s.own[f.Value]:
			w.out.Headers = append(w.out.Headers, written+": "+strings.NewReplacer("{{", "{ {").Replace(f.Value))
		}
	}
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var notName = regexp.MustCompile(`[^a-z0-9_]+`)

// hole registers a source and returns the name to use for it. The same source
// always gets the same name.
func (w *writer) hole(base string, h pack.Hole) string {
	base = strings.Trim(notName.ReplaceAllString(strings.ToLower(base), "_"), "_")
	if base == "" || base[0] < 'a' || base[0] > 'z' {
		base = "value_" + base
	}
	base = strings.Trim(base, "_")
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name += "_" + strconv.Itoa(n)
		}
		old, taken := w.out.Holes[name]
		if !taken {
			w.out.Holes[name] = h
			return name
		}
		if sameHole(old, h) {
			return name
		}
	}
}

func sameHole(a, b pack.Hole) bool {
	return a.Copy == b.Copy && a.Recall == b.Recall && a.From == b.From && a.Control == b.Control && a.Clock == b.Clock && a.Count == b.Count &&
		a.Zone == b.Zone && a.Size == b.Size && a.Little == b.Little && a.Address == b.Address && a.Invent == nil && b.Invent == nil && a.Unknown == nil && b.Unknown == nil &&
		a.Codec.Color == b.Codec.Color && slices.Equal(a.Scale, b.Scale) && a.Values["on"] == b.Values["on"] && a.Values["off"] == b.Values["off"]
}

// fields rewrites a stretch of text.
func (w *writer) fields(p *wire.Part, from, to int) string {
	var b strings.Builder
	at := from
	for _, f := range p.Fields {
		if f.Start < at || f.End > to || f.Kind == wire.Hex {
			continue
		}
		h, ok := w.source(f.Path)
		if !ok {
			if madeUp(f.Value) && !w.s.own[f.Value] && !slices.Contains(w.unsure, f.Path) {
				w.single = append(w.single, f.Path)
			}
			// A constant that contains this gadget's own serial number would
			// send everyone else's gadget the wrong one.
			for _, v := range w.s.names() {
				i := strings.Index(f.Value, v)
				if len(v) < 6 || i < 0 || f.End-f.Start != len(f.Value) {
					continue
				}
				if h, ok := w.remember(func(*msg) string { return v }); ok {
					b.Write(p.Data[at : f.Start+i])
					b.WriteString("{{" + w.hole("id", h) + "}}")
					at = f.Start + i + len(v)
					break
				}
			}
			continue
		}
		b.Write(p.Data[at:f.Start])
		b.WriteString("{{" + w.hole(lastKey(f.Path), h) + "}}")
		at = f.End
	}
	b.Write(p.Data[at:to])
	return b.String()
}

func lastKey(path string) string {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '.' || r == '~' })
	for _, p := range slices.Backward(parts) {
		if _, err := strconv.Atoi(p); err != nil {
			return p
		}
	}
	return path
}

// source finds out where a field's value comes from. It returns false for
// values that are always the same.
func (w *writer) source(path string) (pack.Hole, bool) {
	for _, p := range w.places {
		if p.path == path {
			return pack.Hole{Control: p.control, Codec: p.codec}, true
		}
	}
	values := make([]string, len(w.ms))
	different := map[string]bool{}
	for i, m := range w.ms {
		values[i], _ = m.Get(path)
		different[values[i]] = true
	}
	same := len(different) == 1
	at := func(i int) string { return values[i] }

	if q := w.copied(path, at, same); q != "" {
		return pack.Hole{Copy: q}, true
	}
	if style, zone, ok := clockOf(values, w.times()); ok {
		return pack.Hole{Clock: style, Zone: zone}, true
	}
	index := map[*msg]int{}
	for i, m := range w.ms {
		index[m] = i
	}
	value := func(m *msg) string { return values[index[m]] }
	if h, ok := w.invented(path, values); ok {
		return h, true
	}
	if w.s.own[values[0]] || !same && !slices.ContainsFunc(values, func(v string) bool { return !unique(v) }) {
		if h, ok := w.remember(value); ok {
			return h, true
		}
	}
	if a, err := netip.ParseAddr(values[0]); err == nil && slices.ContainsFunc(w.s.servers, func(v *server) bool { return v.host == a.String() }) {
		return pack.Hole{Address: true}, true
	}
	if same {
		return w.together(func(m *msg) (string, bool) { return m.Get(path) }, 0)
	}
	if h, ok := w.counted(func(m *msg) (string, bool) { return m.Get(path) }, 0); ok {
		return h, true
	}
	w.unsure = append(w.unsure, path)
	if letters, n, ok := randomText(values); ok {
		return pack.Hole{Invent: &pack.Invent{Letters: letters, Length: n}, Guess: true}, true
	}
	return pack.Hole{Unknown: &values[len(values)-1], Guess: true}, true
}

func (w *writer) times() []time.Time {
	out := make([]time.Time, len(w.ms))
	for i, m := range w.ms {
		out[i] = m.At
	}
	return out
}

// copied looks for a field of the gadget's message that always has the same
// value as this one.
func (w *writer) copied(path string, value func(int) string, same bool) string {
	first := w.ms[0].answers
	if first == nil || value(0) == "" {
		return ""
	}
	best, bestRank := "", 0
	first.Each(func(f *wire.Field) {
		if f.Value != value(0) || dull(f.Path) || f.Kind == wire.Hex {
			return
		}
		alike := strings.EqualFold(lastKey(f.Path), lastKey(path))
		if same && !w.s.own[value(0)] && !(alike && len(value(0)) >= 5) && !(len(w.ms) == 1 && (alike && len(value(0)) > 1 || unique(value(0)))) {
			return // a constant that happens to be equal
		}
		for i, m := range w.ms {
			if m.answers == nil {
				return
			}
			if v, ok := m.answers.Get(f.Path); !ok || v != value(i) {
				return
			}
		}
		rank := 1000 - len(f.Path)
		if alike {
			rank += 1000
		}
		if rank > bestRank {
			best, bestRank = f.Path, rank
		}
	})
	return best
}

// remember looks for something the gadget said earlier that has this value.
func (w *writer) remember(value func(*msg) string) (pack.Hole, bool) {
	type option struct {
		c    *class
		path string
		same bool // always said on the same connection
	}
	var options []option
	for _, c := range w.ups {
		paths := map[string]bool{}
		for _, u := range c.msgs {
			u.Each(func(f *wire.Field) {
				if f.Value == value(w.ms[0]) && !dull(f.Path) {
					paths[f.Path] = true
				}
			})
			if len(paths) > 0 {
				break
			}
		}
		for _, path := range slices.Sorted(maps.Keys(paths)) {
			o := option{c, path, true}
			if !slices.ContainsFunc(w.ms, func(m *msg) bool {
				var near, far *msg
				for _, u := range c.msgs {
					if u.n >= m.n {
						break
					}
					far = u
					if u.talk == m.talk {
						near = u
					}
				}
				if near == nil {
					o.same, near = false, far
				}
				if near == nil {
					return true
				}
				v, ok := near.Get(path)
				return !ok || v != value(m)
			}) {
				options = append(options, o)
			}
		}
	}
	if len(options) == 0 {
		return pack.Hole{}, false
	}
	best := slices.MinFunc(options, func(a, b option) int {
		if a.same != b.same {
			if a.same {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.c.msgs[0].n, b.c.msgs[0].n), cmp.Compare(len(a.path), len(b.path)), cmp.Compare(a.path, b.path))
	})
	return pack.Hole{Recall: best.path, From: best.c.name}, true
}

// invented recognizes a value the company made up and the gadget repeats
// later, such as a session token.
func (w *writer) invented(path string, values []string) (pack.Hole, bool) {
	for i, m := range w.ms {
		v := values[i]
		if len(v) < 6 || strings.ContainsAny(v, " \t") || !unique(v) && len(v) < 16 {
			return pack.Hole{}, false
		}
		if i > 0 {
			continue
		}
		before, after := false, false
		for _, u := range w.s.msgs {
			if u.Dir == wire.Up && u.has(v) {
				if u.n < m.n {
					before = true
				} else {
					after = true
				}
			}
		}
		if before || !after {
			return pack.Hole{}, false
		}
	}
	letters, n, ok := randomText(values)
	if !ok {
		return pack.Hole{}, false
	}
	return pack.Hole{Invent: &pack.Invent{Letters: letters, Length: n, Keep: strings.ToLower(lastKey(path))}}, true
}

// has reports whether a message contains a value anywhere.
func (m *msg) has(v string) bool {
	found := false
	m.Each(func(f *wire.Field) {
		found = found || f.Value == v || len(v) >= 8 && len(f.Value) < 300 && strings.HasSuffix(f.Value, v)
	})
	return found
}

// randomText describes made-up text well enough to make up more of it.
func randomText(values []string) (letters string, length int, ok bool) {
	if !slices.ContainsFunc(values, func(v string) bool { return !uuid.MatchString(v) }) {
		return pack.UUID, 36, true
	}
	lower, upper, digit, hexOnly, other := false, false, false, true, ""
	for _, v := range values {
		length = max(length, len(v))
		for _, c := range v {
			switch {
			case c >= '0' && c <= '9':
				digit = true
			case c >= 'a' && c <= 'z':
				lower = true
				hexOnly = hexOnly && c <= 'f'
			case c >= 'A' && c <= 'Z':
				upper = true
				hexOnly = hexOnly && c <= 'F'
			case strings.ContainsRune("-_=+/", c):
				if !strings.ContainsRune(other, c) {
					other += string(c)
				}
			default:
				return "", 0, false
			}
		}
	}
	if length < 6 || strings.Contains(other, "-") && len(values[0]) == 36 {
		return "", 0, false
	}
	if digit {
		letters += "0123456789"
	}
	switch {
	case lower && hexOnly:
		letters += "abcdef"
	case lower:
		letters += "abcdefghijklmnopqrstuvwxyz"
	}
	switch {
	case upper && hexOnly:
		letters += "ABCDEF"
	case upper:
		letters += "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	}
	return letters, length, len(letters) > 1
}

// counted recognizes a number that goes up by one. Companies usually number
// all their messages together, so the others are asked first.
func (w *writer) counted(get func(*msg) (string, bool), size int) (pack.Hole, bool) {
	var all []*msg
	for _, c := range w.s.numbered(w.ms[0].on) {
		for _, m := range c.msgs {
			if _, ok := get(m); ok && m.Type == w.ms[0].Type {
				all = append(all, m)
			}
		}
	}
	slices.SortFunc(all, func(a, b *msg) int { return a.n - b.n })
	if len(all) > len(w.ms) {
		if h, ok := counting(all, get, size); ok {
			return h, true
		}
	}
	return counting(w.ms, get, size)
}

// numbered lists the kinds of messages a company sends on its own account.
// Mere answers often repeat the gadget's number instead.
func (s *story) numbered(on *server) (out []*class) {
	seen := map[*class]bool{}
	for _, m := range s.msgs {
		if c := m.class; m.Dir == wire.Down && c != nil && c.on == on && !seen[c] {
			seen[c] = true
			if slices.ContainsFunc(c.msgs, func(m *msg) bool { return m.cause != nil }) || len(unexplained(c.msgs))*2 > len(c.msgs) {
				out = append(out, c)
			}
		}
	}
	return out
}

// together recognizes a number that was the same in these few messages, but is
// part of a count that runs through everything the company says.
func (w *writer) together(get func(*msg) (string, bool), size int) (pack.Hole, bool) {
	if len(w.ms) > 5 {
		return pack.Hole{}, false
	}
	var all []*msg
	last := map[*talk]int64{}
	steps := 0
	for _, m := range w.s.msgs {
		if m.Dir != wire.Down || m.on != w.ms[0].on || m.Type != w.ms[0].Type || m.Housekeeping() {
			continue
		}
		v, _ := get(m)
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return pack.Hole{}, false
		}
		if p, ok := last[m.talk]; ok {
			if n != p+1 {
				return pack.Hole{}, false
			}
			steps++
		}
		last[m.talk] = n
		all = append(all, m)
	}
	if steps < 5 {
		return pack.Hole{}, false
	}
	return counting(all, get, size)
}

func counting(ms []*msg, get func(*msg) (string, bool), size int) (pack.Hole, bool) {
	last := map[*talk]int64{}
	always, steps := true, 0
	var before, top, low int64 = -1, 0, 1 << 40
	// A number of one or two bytes starts over when it is full.
	wraps := func(p, n int64) bool {
		if size != 1 && size != 2 {
			return false
		}
		full := int64(1) << (8 * size)
		return p > full*3/4 && n < full/4
	}
	next := func(p, n int64) bool { return n > p && n-p <= 200 || wraps(p, n) }
	for _, m := range ms {
		v, _ := get(m)
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 || n > 1<<40 {
			return pack.Hole{}, false
		}
		if p, ok := last[m.talk]; ok {
			if !next(p, n) {
				return pack.Hole{}, false
			}
			steps++
		} else {
			low = min(low, n)
		}
		always = always && (before < 0 || next(before, n))
		if before >= 0 && wraps(before, n) {
			top = 0
		}
		last[m.talk], before, top = n, n, max(top, n)
	}
	switch {
	case always && (steps > 0 || len(ms) > 2):
		start := top + 1
		if size == 1 || size == 2 {
			start %= 1 << (8 * size)
		}
		return pack.Hole{Count: "always", Start: int(start)}, true
	case steps > 0:
		return pack.Hole{Count: "connection", Start: int(low)}, true
	}
	return pack.Hole{}, false
}

var layouts = []string{
	"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05Z", "2006-01-02T15:04:05.000Z", "2006-01-02T15:04:05.000Z07:00", "2006-01-02 15:04:05", "2006/01/02 15:04:05",
	"2006-01-02T15:04:05", "20060102150405", "2006-01-02 15:04", "Mon, 02 Jan 2006 15:04:05 GMT", "Mon Jan _2 15:04:05 2006", "02.01.2006 15:04:05", "01/02/2006 15:04:05", "060102150405",
}

// clockOf recognizes the time, however it is written. It also notices times
// that are always the same distance away, such as "valid for one hour".
func clockOf(values []string, at []time.Time) (style string, zone int, ok bool) {
	steady := func(read func(string) (time.Time, bool)) (int, bool) {
		var offsets []time.Duration
		for i, v := range values {
			t, ok := read(v)
			if !ok {
				return 0, false
			}
			offsets = append(offsets, t.Sub(at[i]))
		}
		slices.Sort(offsets)
		middle := offsets[len(offsets)/2]
		if offsets[len(offsets)-1]-offsets[0] > 5*time.Second || middle.Abs() > 48*time.Hour {
			return 0, false
		}
		quarters := middle.Round(15 * time.Minute)
		if (middle - quarters).Abs() > 2*time.Minute {
			return 0, false
		}
		return int(quarters / time.Second), true
	}
	digits := func(n int) func(string) (int64, bool) {
		return func(v string) (int64, bool) {
			x, err := strconv.ParseInt(v, 10, 64)
			return x, err == nil && len(v) == n
		}
	}
	if zone, ok := steady(func(v string) (time.Time, bool) { x, ok := digits(10)(v); return time.Unix(x, 0), ok }); ok {
		return "s", zone, true
	}
	if zone, ok := steady(func(v string) (time.Time, bool) { x, ok := digits(13)(v); return time.UnixMilli(x), ok }); ok {
		return "ms", zone, true
	}
	for _, layout := range layouts {
		if zone, ok := steady(func(v string) (time.Time, bool) {
			t, err := time.Parse(layout, v)
			return t, err == nil && t.Format(layout) == v
		}); ok {
			if strings.HasSuffix(layout, "Z07:00") && !strings.HasSuffix(values[0], "Z") {
				t, _ := time.Parse(layout, values[0])
				_, zone = t.Zone()
			}
			return layout, zone, true
		}
	}
	return "", 0, false
}

// bytes explains the binary beginning of a message, byte by byte.
func (w *writer) bytes(to int, f *wire.Frame) string {
	last := w.ms[len(w.ms)-1].Body().Data
	data := func(m *msg) []byte { return m.Body().Data }
	names := make([]string, to) // the hole each byte belongs to
	open := func(i int) bool {
		if i < 0 || i >= to || names[i] != "" {
			return false
		}
		return f == nil || f.Length == nil || i < f.Length.At || i >= f.Length.At+f.Length.Size
	}
	varies := func(i int) bool {
		return slices.ContainsFunc(w.ms, func(m *msg) bool { return data(m)[i] != last[i] })
	}
	put := func(from, end int, base string, h pack.Hole) {
		name := w.hole(base, h)
		for i := from; i < end; i++ {
			names[i] = name
		}
	}
	for _, p := range w.places {
		if from, end, ok := wire.ByteRange(p.path); ok && end <= to {
			put(from, end, p.control, pack.Hole{Control: p.control, Codec: p.codec, Size: p.size, Little: p.little})
		}
	}
	// same finds where in the gadget's messages the bytes from here on are
	// repeated, and for how long.
	same := func(at int, from []*msg) (q, n int) {
		if len(from) != len(w.ms) || slices.Contains(from, nil) || slices.ContainsFunc(from, func(u *msg) bool { return u.Body() == nil || !u.binary() }) {
			return 0, 0
		}
		for start := range data(from[0]) {
			k := 0
			for open(at + k) {
				ok := true
				for i, m := range w.ms {
					u := data(from[i])
					ok = ok && start+k < len(u) && u[start+k] == data(m)[at+k]
				}
				if !ok {
					break
				}
				k++
			}
			if k > n || k == n && k > 0 && abs(start-at) < abs(q-at) {
				q, n = start, k
			}
		}
		return q, n
	}
	asked := make([]*msg, len(w.ms))
	for i, m := range w.ms {
		asked[i] = m.answers
	}
	numbers := func(from, end int, little bool) []string {
		out := make([]string, len(w.ms))
		for i, m := range w.ms {
			out[i] = strconv.FormatUint(wire.Uint(data(m)[from:end], little), 10)
		}
		return out
	}
	for a := 0; a < to; a++ {
		if !open(a) || !varies(a) {
			continue
		}
		b := a + 1
		for open(b) && varies(b) {
			b++
		}
		if q, n := same(a, asked); n > 0 && len(w.ms) > 1 {
			// Take the bytes before it along too: they may be the upper half
			// of the same number.
			for open(a-1) && q > 0 && !slices.ContainsFunc(w.ms, func(m *msg) bool { return data(m)[a-1] != data(m.answers)[q-1] }) {
				a, q, n = a-1, q-1, n+1
			}
			// If a serial number comes after it, that is where it ends.
			for b < a+n && last[b] == 0 {
				b++
			}
			if id := last[min(b, a+n) : a+n]; len(id) >= 6 && rich(id) {
				n += w.serial(id, w.ms[0].answers.class) - len(id)
			}
			put(a, a+n, "number", pack.Hole{Copy: wire.BytePath(q, q+n)})
			continue
		}
		if w.clockBytes(a, to, open, numbers, put) {
			continue
		}
		found := false
		for end := min(b, a+4); end > a && !found; end-- {
			for _, little := range []bool{false, true} {
				number := func(m *msg) (string, bool) {
					if d := m.Body(); d != nil && m.binary() && end <= len(d.Data) {
						return strconv.FormatUint(wire.Uint(d.Data[a:end], little), 10), true
					}
					return "", false
				}
				if h, ok := w.counted(number, end-a); ok {
					h.Size, h.Little = end-a, little
					put(a, end, "count", h)
					found = true
					break
				}
			}
		}
		if !found {
			w.unsure = append(w.unsure, wire.BytePath(a, b))
			v := hex.EncodeToString(last[a:b])
			put(a, b, "unknown", pack.Hole{Unknown: &v, Guess: true})
			a = b - 1
		}
	}
	for a := 0; a < to; a++ {
		if !open(a) || varies(a) {
			continue
		}
		if h, ok := w.together(func(m *msg) (string, bool) {
			if d := m.Body(); d != nil && m.binary() && a < len(d.Data) {
				return strconv.Itoa(int(d.Data[a])), true
			}
			return "", false
		}, 1); ok {
			h.Size = 1
			put(a, a+1, "count", h)
		}
	}
	// What never changed may still be this gadget's own serial number.
	for a := 0; a < to; a++ {
		if !open(a) {
			continue
		}
		if q, n := same(a, asked); n >= 6 && rich(last[a:a+n]) {
			n = w.serial(last[a:a+n], w.ms[0].answers.class)
			put(a, a+n, "id", pack.Hole{Copy: wire.BytePath(q, q+n)})
			continue
		}
		for _, v := range w.s.names() {
			if len(v) >= 6 && a+len(v) <= to && string(last[a:a+len(v)]) == v {
				if h, ok := w.remember(func(*msg) string { return v }); ok {
					put(a, a+len(v), "id", h)
					break
				}
			}
		}
	}
	// It is remembered from what the gadget says first. Other messages repeat
	// it too, but some only come after a command, and that may be this one.
	for _, c := range w.ups {
		if c.on != w.ms[0].on || !c.msgs[0].binary() {
			continue
		}
		before := make([]*msg, len(w.ms))
		for i, m := range w.ms {
			for _, u := range c.msgs {
				if u.n < m.n && u.talk == m.talk {
					before[i] = u
				}
			}
		}
		for a := 0; a < to; a++ {
			if !open(a) {
				continue
			}
			if q, n := same(a, before); n >= 6 && rich(last[a:a+n]) {
				n = w.serial(last[a:a+n], c)
				put(a, a+n, "id", pack.Hole{Recall: wire.BytePath(q, q+n), From: c.name})
			}
		}
	}
	var out strings.Builder
	for i := 0; i < to; {
		if name := names[i]; name != "" {
			out.WriteString("{{" + name + "}}")
			for i < to && names[i] == name {
				i++
			}
			continue
		}
		out.WriteString(hex.EncodeToString(last[i : i+1]))
		i++
	}
	return out.String()
}

// serial returns where a serial number ends. What comes right after it can be
// the same in two messages by chance, but hardly in all of them.
func (w *writer) serial(id []byte, from *class) int {
	n := len(id)
	if i := slices.IndexFunc(id, func(c byte) bool { return c <= ' ' || c > '~' }); i >= 6 {
		n = i // it is written in letters and digits
	}
	for _, c := range w.ups {
		if c == from || c.on != from.on || !c.msgs[0].binary() {
			continue
		}
		data := c.msgs[len(c.msgs)-1].Body().Data
		if at := bytes.Index(data, id[:6]); at >= 0 {
			k := 6
			for k < n && at+k < len(data) && data[at+k] == id[k] {
				k++
			}
			n = k
		}
	}
	return n
}

func abs(n int) int { return max(n, -n) }

// rich reports whether bytes look like more than padding.
func rich(b []byte) bool {
	n := 0
	for i := range b {
		if b[i] != 0 && !bytes.Contains(b[:i], b[i:i+1]) {
			n++
		}
	}
	return n >= 4
}

// clockBytes looks for the time in a number that includes byte a.
func (w *writer) clockBytes(a, to int, open func(int) bool, numbers func(int, int, bool) []string, put func(int, int, string, pack.Hole)) bool {
	for _, size := range []int{4, 8} {
		for from := a; from > a-size; from-- {
			free := from+size <= to
			for i := from; free && i < from+size; i++ {
				free = open(i)
			}
			if !free {
				continue
			}
			for _, little := range []bool{false, true} {
				if style, zone, ok := clockOf(numbers(from, from+size, little), w.times()); ok {
					put(from, from+size, "time", pack.Hole{Clock: style, Zone: zone, Size: size, Little: little})
					return true
				}
			}
		}
	}
	return false
}
