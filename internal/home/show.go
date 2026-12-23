package home

import (
	"slices"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
)

// Piece is a stretch of a message: written out, or filled in every time.
type Piece struct {
	Text    string `json:"text"`
	Hole    bool   `json:"hole,omitempty"`
	Explain string `json:"explain,omitempty"`
	Sort    string `json:"sort,omitempty"` // copy, control, clock, count, made, address or unknown
	Guess   bool   `json:"guess,omitempty"`
}

// Said is a message as the pack describes it.
type Said struct {
	Head   []Piece `json:"head,omitempty"`
	Body   []Piece `json:"body"`
	Binary bool    `json:"binary,omitempty"`
}

// Rule is one thing Afterlife learned to do.
type Rule struct {
	When    string   `json:"when"`              // what the gadget says, or why Afterlife speaks up
	Kind    string   `json:"kind"`              // answer, command or beat
	Like    string   `json:"like,omitempty"`    // what such a message looks like
	Tells   []string `json:"tells,omitempty"`   // what the gadget reveals about itself in it
	Answers []Said   `json:"answers,omitempty"` // empty: nothing has to be said
	Seen    int      `json:"seen"`
}

// Learned is a rescue pack in words.
type Learned struct {
	Servers []ServerView `json:"servers"`
	Rules   []Rule       `json:"rules"`
	Unknown int          `json:"unknown"` // values that nobody can explain
}

// ServerView is a server of the company that Afterlife stands in for.
type ServerView struct {
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Speaks string `json:"speaks"`
	TLS    bool   `json:"tls,omitempty"`
}

func pieces(text string, m *pack.Message) (out []Piece) {
	pack.Walk(text, func(s string) {
		if s != "" {
			out = append(out, Piece{Text: s})
		}
	}, func(name string) {
		h := m.Holes[name]
		p := Piece{Text: name, Hole: true, Explain: h.Explain(), Guess: h.Guess}
		switch {
		case h.Copy != "" || h.Recall != "":
			p.Sort = "copy"
		case h.Control != "":
			p.Sort = "control"
		case h.Clock != "":
			p.Sort = "clock"
		case h.Count != "":
			p.Sort = "count"
		case h.Invent != nil:
			p.Sort = "made"
		case h.Address:
			p.Sort = "address"
		default:
			p.Sort = "unknown"
			p.Text = *h.Unknown
		}
		out = append(out, p)
	})
	return out
}

func said(m *pack.Message) Said {
	s := Said{Body: pieces(m.Text, m)}
	if m.Topic != "" {
		s.Head = pieces(m.Topic, m)
	}
	if m.Bytes != "" {
		s.Binary = true
		s.Body = append(pieces(m.Bytes, m), s.Body...)
	}
	return s
}

// Explain puts a pack into words.
func Explain(p *pack.Pack) Learned {
	l := Learned{Servers: []ServerView{}, Rules: []Rule{}}
	for _, name := range sortedServers(p) {
		s := p.Servers[name]
		l.Servers = append(l.Servers, ServerView{Host: s.Host, Port: s.Port, Speaks: s.Speaks, TLS: s.TLS})
	}
	for _, s := range p.Says {
		if s.Type == "connect" || s.Type == "subscribe" {
			continue // every MQTT server knows what to do
		}
		r := Rule{When: s.Name, Kind: "answer", Like: s.Head, Seen: s.Seen}
		for _, x := range s.Reports {
			if !slices.Contains(r.Tells, x.Control) {
				r.Tells = append(r.Tells, x.Control)
			}
		}
		if s.Answer != nil {
			r.Answers = append(r.Answers, said(s.Answer))
		}
		for _, m := range s.Then {
			r.Answers = append(r.Answers, said(m))
		}
		l.Rules = append(l.Rules, r)
	}
	for _, c := range p.Commands {
		l.Rules = append(l.Rules, Rule{When: strings.Join(c.Sets, ", "), Kind: "command", Answers: []Said{said(c.Message)}, Seen: c.Seen})
	}
	for _, b := range p.Beats {
		l.Rules = append(l.Rules, Rule{When: time.Duration(b.Every).String(), Kind: "beat", Answers: []Said{said(b.Message)}, Seen: b.Seen})
	}
	for _, r := range l.Rules {
		for _, a := range r.Answers {
			for _, x := range append(slices.Clone(a.Head), a.Body...) {
				if x.Sort == "unknown" {
					l.Unknown++
				}
			}
		}
	}
	return l
}

func sortedServers(p *pack.Pack) []string {
	var names []string
	for name := range p.Servers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Exam is the hidden test, message by message.
type Exam struct {
	From   float64 `json:"from"` // seconds into the lesson
	Right  int     `json:"right"`
	Of     int     `json:"of"`
	New    int     `json:"new"`
	Checks []Check `json:"checks"`
}

// Check is one message of the test.
type Check struct {
	At    float64 `json:"at"`
	Name  string  `json:"name"`
	Right bool    `json:"right,omitempty"`
	New   bool    `json:"new,omitempty"`
	Want  string  `json:"want,omitempty"` // what the company said
	Got   string  `json:"got,omitempty"`  // what Afterlife would have said
	Why   string  `json:"why,omitempty"`
}

// Exam returns the hidden test of the last lesson. After a restart it is
// taken again, from the recording.
func (g *Gadget) Exam() (*Exam, error) {
	r, err := g.Recording()
	if err != nil {
		return nil, err
	}
	g.h.mu.Lock()
	x, name, kind := g.exam, g.saved.product(nil), g.saved.Kind
	g.h.mu.Unlock()
	if x == nil {
		if _, x, err = learn.Prove(r, name, kind, time.Now()); err != nil {
			return nil, err
		}
		if x == nil {
			return nil, learn.ErrNoExam
		}
		g.h.mu.Lock()
		g.exam = x
		g.h.mu.Unlock()
	}
	out := &Exam{From: x.From.Seconds(), Right: x.Right, Of: x.Of, New: x.New, Checks: []Check{}}
	for _, c := range x.Checks {
		out.Checks = append(out.Checks, Check{At: c.At.Seconds(), Name: c.Name, Right: c.Right, New: c.New, Want: c.Want, Got: c.Got, Why: c.Why})
	}
	return out, nil
}

// Told is one message of a lesson, or something the owner did.
type Told struct {
	At   float64 `json:"at"`
	Up   bool    `json:"up,omitempty"`
	You  bool    `json:"you,omitempty"`
	Name string  `json:"name,omitempty"`
	Why  string  `json:"why,omitempty"`
	Text string  `json:"text,omitempty"`
}

// Conversation retells the last lesson.
func (g *Gadget) Conversation() ([]Told, error) {
	r, err := g.Recording()
	if err != nil {
		return nil, err
	}
	out := []Told{}
	for _, l := range learn.Conversation(r) {
		if l.Name != "housekeeping" {
			out = append(out, Told{At: l.At.Seconds(), Up: l.Up, Name: l.Name, Why: l.Why, Text: l.Text})
		}
	}
	for _, m := range r.Marks() {
		out = append(out, Told{At: m.At, You: true, Name: m.Control, Text: m.Value})
	}
	slices.SortStableFunc(out, func(a, b Told) int {
		switch {
		case a.At < b.At:
			return -1
		case a.At > b.At:
			return 1
		}
		return 0
	})
	return out, nil
}

// Shared is what somebody should look at before giving a pack away.
type Shared struct {
	Name   string   `json:"name"` // of the product
	Single bool     `json:"single"`
	Words  []string `json:"words"` // everything that was copied from the recording
}

// Share lists what a pack would give away.
func (g *Gadget) Share() (*Shared, error) {
	p := g.Pack()
	if p == nil {
		return nil, ErrNoPack
	}
	s := &Shared{Name: p.Gadget.Name, Single: p.Gadget.Single, Words: []string{}}
	p.Texts(func(_, text string) {
		for _, w := range strings.FieldsFunc(strings.ToValidUTF8(text, " "), func(r rune) bool {
			return r <= ' ' || r == 0x7f || strings.ContainsRune(`"'{}[]()<>,;&=\`, r)
		}) {
			if w = strings.Trim(w, ":*/ "); len(w) > 1 && !slices.Contains(s.Words, w) {
				s.Words = append(s.Words, w)
			}
		}
	})
	return s, nil
}
