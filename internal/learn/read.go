package learn

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// server is one address the gadget talked to.
type server struct {
	name   string
	host   string
	port   int
	tls    bool
	speaks string
	split  *wire.Split
	talks  []*talk
}

// talk is one connection.
type talk struct {
	id     int
	on     *server
	opened time.Time
	closed time.Time // zero when it was still open at the end
	raw    []chunk
	msgs   []*msg
	broken error
}

type chunk struct {
	dir  wire.Dir
	data []byte
	at   time.Time
	n    int // position in the recording
}

// msg is one message with what the learner found out about it.
type msg struct {
	*wire.Message
	on      *server
	talk    *talk
	n       int  // position in the recording, and later among all messages
	asked   *msg // http: the request this answers
	class   *class
	cause   *mark // the owner's action that made the company say this
	answers *msg  // the gadget's message that made the company say this
	shape   string
}

// mark is something the owner did, some time between from and to. Once the
// message it caused has been found, both are the moment of that message.
type mark struct {
	from, to       time.Time
	control, value string
	caused         *msg
}

// story is a recording, taken apart.
type story struct {
	servers []*server
	msgs    []*msg // of all connections, in order
	marks   []*mark
	refused []string
	end     time.Time
	own     map[string]bool // values that belong to this one gadget

	r        *record.Recording
	rough    bool               // the owner's word is only roughly right
	commands []command          // what the company says when the owner does something
	settled  map[*class][]place // where its answers always say how the gadget should be
}

func readStory(r *record.Recording) *story {
	s := &story{r: r, own: map[string]bool{}}
	servers := map[string]*server{}
	talks := map[int]*talk{}
	for i := range r.Events {
		e := &r.Events[i]
		at := r.Time(e)
		s.end = at
		switch e.Kind {
		case record.Open:
			key := strings.ToLower(e.Host) + ":" + strconv.Itoa(e.Port)
			v := servers[key]
			if v == nil {
				v = &server{host: strings.ToLower(e.Host), port: e.Port, tls: e.TLS}
				servers[key] = v
				s.servers = append(s.servers, v)
			}
			t := &talk{id: e.Conn, on: v, opened: at}
			v.talks = append(v.talks, t)
			talks[e.Conn] = t
		case record.Up, record.Down:
			if t := talks[e.Conn]; t != nil {
				dir := wire.Up
				if e.Kind == record.Down {
					dir = wire.Down
				}
				t.raw = append(t.raw, chunk{dir, e.Data(), at, i})
			}
		case record.Close:
			if t := talks[e.Conn]; t != nil {
				t.closed = at
			}
		case record.Refused:
			if !slices.Contains(s.refused, e.Host) {
				s.refused = append(s.refused, e.Host)
			}
		case record.Mark:
			k := &mark{from: at, to: at, control: e.Control, value: e.Value}
			if e.Since > 0 {
				k.from = r.Time(&record.Event{At: e.Since})
			}
			s.marks = append(s.marks, k)
		}
	}
	s.servers = slices.DeleteFunc(s.servers, func(v *server) bool {
		return !slices.ContainsFunc(v.talks, func(t *talk) bool { return len(t.raw) > 0 })
	})
	for _, v := range s.servers {
		v.read()
		for _, t := range v.talks {
			s.msgs = append(s.msgs, t.msgs...)
		}
	}
	// A quick gadget can answer in the same millisecond. Who was first matters:
	// whatever it repeats, it has only just been told.
	slices.SortStableFunc(s.msgs, func(a, b *msg) int { return cmp.Or(a.At.Compare(b.At), a.n-b.n) })
	for i, m := range s.msgs {
		m.n = i
	}
	return s
}

const settling = 3 * time.Second // after an action, until everybody knows

// wanted is what the owner is known to have wanted when a message was sent.
// While an action is under way, nobody can be sure. The owner says "done"
// after seeing it work, so by then the company knew; the gadget may still
// have to tell that it obeyed.
func (s *story) wanted(m *msg) map[string]string {
	settling := settling
	if m.Dir == wire.Down {
		settling = 0
	}
	w := map[string]string{}
	for _, k := range s.marks {
		if k.caused != nil {
			if m.n >= k.caused.n {
				w[k.control] = k.value
			}
			continue
		}
		if m.At.Before(k.from) {
			break
		}
		switch {
		case k.control == "button":
			delete(w, "power") // who knows what it did
		case m.At.Before(k.to.Add(settling)):
			delete(w, k.control)
		default:
			w[k.control] = k.value
		}
	}
	return w
}

// read finds out which language a server speaks and splits what was said into
// messages.
func (v *server) read() {
	votes := map[string]int{}
	for _, t := range v.talks {
		var first []byte
		for _, c := range t.raw {
			if c.dir == wire.Up {
				if first = append(first, c.data...); len(first) > 64 {
					break
				}
			}
		}
		if p := wire.Sniff(first); p != "" {
			votes[p]++
		} else if len(t.raw) > 0 {
			votes["raw"]++
		}
	}
	v.speaks = "raw"
	if len(votes) > 0 {
		v.speaks = slices.MaxFunc(slices.Sorted(maps.Keys(votes)), func(a, b string) int { return cmp.Compare(votes[a], votes[b]) })
	}
	if v.speaks == "tls" {
		v.speaks = "raw"
	}
	if v.speaks == "raw" {
		v.split = inferSplit(v.talks)
	}
	for _, t := range v.talks {
		w := &wire.Talk{Split: v.split}
		var asked []*msg
		take := func(list []*wire.Message, n int) {
			for _, m := range list {
				x := &msg{Message: m, on: v, talk: t, n: n}
				switch m.Type {
				case "request":
					asked = append(asked, x)
				case "response":
					if len(asked) > 0 {
						x.asked, asked = asked[0], asked[1:]
					}
				case "text", "binary":
					v.speaks = "websocket"
				}
				t.msgs = append(t.msgs, x)
			}
		}
		for _, c := range t.raw {
			list, err := w.Feed(c.dir, c.data, c.at)
			take(list, c.n)
			if err != nil {
				t.broken = err
				break
			}
		}
		if n := len(t.raw); n > 0 && t.broken == nil && !t.closed.IsZero() {
			take(w.End(t.raw[n-1].at), t.raw[n-1].n)
		}
	}
}

// binary reports whether a message has to be read byte by byte.
func (m *msg) binary() bool { b := m.Body(); return b != nil && b.Binary }

// describe gives a message its shape: which fields it has, whatever their
// values.
func (m *msg) describe() string {
	var b strings.Builder
	b.WriteString(m.Type)
	if m.binary() {
		if k, ok := m.Get("kind"); ok {
			b.WriteString(" kind=" + k)
		}
		named := false
		for _, f := range m.Body().Fields {
			if strings.HasPrefix(f.Path, "body.") {
				b.WriteString(" " + f.Path)
				named = true
			}
		}
		if !named {
			b.WriteString(" bytes=" + strconv.Itoa(len(m.Body().Data)))
		}
		return b.String()
	}
	m.Each(func(f *wire.Field) {
		if carries(f.Path) {
			b.WriteString(" " + f.Path)
		}
	})
	return b.String()
}

// carries reports whether a field is part of the content and not of the
// envelope.
func carries(path string) bool {
	return strings.HasPrefix(path, "body") || strings.HasPrefix(path, "query.")
}
