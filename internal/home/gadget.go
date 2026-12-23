package home

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/engine"
	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Gadget is one gadget of the home.
type Gadget struct {
	h     *Home
	relay *relay.Gadget

	// Guarded by h.mu.
	saved     *Saved
	pack      *pack.Pack
	memory    engine.Memory // from before the last restart
	written   []byte        // the memory that is on the disk
	recording *record.Recording
	exam      *learn.Exam
	lesson    *lesson
	drill     *drill
	hunt      *hunt

	urgent atomic.Bool // the memory should be saved soon

	// What is going on, as told by the relay. Nothing else is locked while
	// holding live, because the relay calls with its own locks held.
	live   sync.Mutex
	guide  *pack.Pack // the pack, to give messages their names
	talks  map[int]*talk
	lines  []Line
	said   int // lines so far
	ups    int
	downs  int
	names  []string  // what it looked up
	looked time.Time // since when it has looked for its company without connecting here
	joins  []join    // the latest connections
	heard  time.Time
	facts  map[string]string // the last result of every command: control → done or failed
}

type talk struct {
	wire   *wire.Talk
	server string
}

// join is a gadget making a connection.
type join struct {
	at       time.Time
	conn     int
	door     string
	expected bool // there was a reason, so it says nothing about the gadget's habits
}

// Line is one thing that happened to a gadget.
type Line struct {
	N     int       `json:"n"`
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`            // said, or what happened: open, close, gone, hollow, tried, back, parted, refused, done, failed
	Up    bool      `json:"up,omitempty"`    // the gadget said it
	Local bool      `json:"local,omitempty"` // Afterlife answered, not the company
	Quiet bool      `json:"quiet,omitempty"` // only keeps the connection going
	Host  string    `json:"host,omitempty"`
	Name  string    `json:"name,omitempty"` // what the pack calls it
	Text  string    `json:"text,omitempty"`
}

const (
	maxLines = 400
	maxText  = 4000
)

// add notes a line. live is held.
func (g *Gadget) add(l Line) {
	g.said++
	l.N, l.At = g.said, time.Now()
	if len(l.Text) > maxText {
		l.Text = l.Text[:maxText] + "…"
	}
	if g.lines = append(g.lines, l); len(g.lines) > maxLines {
		g.lines = slices.Delete(g.lines, 0, len(g.lines)-maxLines)
	}
}

// event is called by the relay, with its locks held.
func (g *Gadget) event(e relay.Event) {
	now := time.Now()
	g.live.Lock()
	switch e.Kind {
	case "lookup":
		if g.names = append(slices.DeleteFunc(g.names, func(n string) bool { return n == e.Host }), e.Host); len(g.names) > 20 {
			g.names = g.names[1:]
		}
		if g.looked.IsZero() {
			g.looked = now
		}
		g.h.wasAsked()
		g.h.checkAddresses()
	case "open":
		t := &talk{wire: &wire.Talk{}}
		if g.guide != nil {
			for name, s := range g.guide.Servers {
				if s.Port == e.Port && (t.server == "" || s.Host == e.Host) {
					t.server, t.wire.Split = name, s.Split
				}
			}
		}
		g.talks[e.Conn], g.looked = t, time.Time{}
		if g.joins = append(g.joins, join{at: now, conn: e.Conn, door: fmt.Sprintf("%s:%d", e.Host, e.Port)}); len(g.joins) > 100 {
			g.joins = g.joins[1:]
		}
		g.add(Line{Kind: "open", Host: fmt.Sprintf("%s:%d", e.Host, e.Port), Local: e.Local})
	case "close":
		delete(g.talks, e.Conn)
		for i := range g.joins {
			if j := &g.joins[i]; j.conn == e.Conn {
				j.expected = j.expected || e.Dropped
			}
		}
		g.add(Line{Kind: "close", Host: e.Host, Local: e.Local})
	case "up", "down":
		g.hear(e, now)
	case "refused":
		g.add(Line{Kind: "refused", Host: e.Host})
	case "gone", "hollow", "tried", "back":
		g.add(Line{Kind: e.Kind, Host: e.Host, Text: e.Err})
	case "done", "failed":
		g.facts[e.Control] = e.Kind
		g.urgent.Store(true)
		g.add(Line{Kind: e.Kind, Local: true, Name: e.Control, Text: e.Value})
	case "state":
		g.urgent.Store(true)
	}
	g.live.Unlock()
	if slices.Contains([]string{"state", "done", "gone", "hollow", "back", "fits"}, e.Kind) {
		select {
		case g.h.kick <- struct{}{}:
		default:
		}
	}
	g.h.changed()
}

func (g *Gadget) hear(e relay.Event, now time.Time) {
	dir := wire.Down
	if e.Kind == "up" {
		dir = wire.Up
		g.ups++
		g.heard = now
	} else {
		g.downs++
	}
	t := g.talks[e.Conn]
	if t == nil {
		return
	}
	msgs, err := t.wire.Feed(dir, e.Data, now)
	for _, m := range msgs {
		l := Line{Kind: "said", Up: dir == wire.Up, Local: e.Local, Host: e.Host, Text: learn.Show(m), Quiet: m.Housekeeping(), Name: e.Name}
		if g.guide != nil && l.Up {
			for _, s := range g.guide.Says {
				if s.To == t.server && engine.Matches(s, m) {
					l.Name = s.Name
					break
				}
			}
		}
		g.add(l)
	}
	if err != nil { // not a language Afterlife can follow; show no more of it
		delete(g.talks, e.Conn)
	}
}

// joined is when the gadget last connected. live is held.
func (g *Gadget) joined() time.Time {
	if len(g.joins) == 0 {
		return time.Time{}
	}
	return g.joins[len(g.joins)-1].at
}

// Lines returns what happened after line n, at most the last 400 lines.
func (g *Gadget) Lines(n int) []Line {
	g.live.Lock()
	defer g.live.Unlock()
	i := slices.IndexFunc(g.lines, func(l Line) bool { return l.N > n })
	if i < 0 {
		return []Line{}
	}
	return slices.Clone(g.lines[i:])
}

// Set changes something on the gadget.
func (g *Gadget) Set(control, value string) error {
	g.live.Lock()
	delete(g.facts, control)
	g.live.Unlock()
	if err := g.relay.Set(control, value); err != nil {
		return err
	}
	g.urgent.Store(true)
	g.h.touch()
	return nil
}

// ErrBusy means that a lesson or a drill has to end first.
var ErrBusy = errors.New("finish the lesson or the drill first")

// idle reports whether nothing is being taught or tested. h.mu is held.
func (g *Gadget) idle() bool {
	return (g.lesson == nil || !g.lesson.running()) && (g.drill == nil || !g.drill.running()) && g.hunt == nil
}

// SetMode decides who is in charge of the gadget.
func (g *Gadget) SetMode(m relay.Mode) error {
	if !slices.Contains([]relay.Mode{relay.Off, relay.Watch, relay.Standby, relay.Local}, m) {
		return fmt.Errorf("there is no mode called %q", m)
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if !g.idle() {
		return ErrBusy
	}
	if err := g.relay.SetMode(m); err != nil {
		return err
	}
	g.saved.Mode, g.saved.Parted = m, false
	g.h.touch()
	return nil
}

// part keeps a gadget for good once its company has been gone for long. The
// names of dead companies are sold to whoever wants them, and the new owner
// must not get the gadget with them. h.mu is held.
func (g *Gadget) part() {
	if g.saved.Mode != relay.Standby || !g.idle() || !g.relay.Forsaken() {
		return
	}
	if err := g.relay.SetMode(relay.Local); err != nil {
		g.h.o.Problem(err.Error())
		return
	}
	g.saved.Mode, g.saved.Parted = relay.Local, true
	g.live.Lock()
	g.add(Line{Kind: "parted"})
	g.live.Unlock()
	g.h.touch()
}

// Rename changes what the gadget is called, at home and in the shop.
func (g *Gadget) Rename(name, brand, model string) error {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	i := Introduction{Name: name, Brand: brand, Model: model, Kind: g.saved.Kind, Address: g.saved.Address.String()}
	if _, err := i.check(); err != nil {
		return err
	}
	g.saved.Name, g.saved.Brand, g.saved.Model = i.Name, i.Brand, i.Model
	if g.pack != nil && g.saved.From == "lesson" {
		p := *g.pack // the old one may be in use
		p.Gadget.Name, p.Gadget.Brand, p.Gadget.Model = g.saved.product(g.pack), i.Brand, i.Model
		g.pack = &p
		if err := g.keepPack(); err != nil {
			return err
		}
	}
	g.h.touch()
	return nil
}

// Pack returns the gadget's rescue pack, or nil.
func (g *Gadget) Pack() *pack.Pack {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	return g.pack
}

// Suspicious is why Afterlife does not take a pack without asking.
type Suspicious struct{ Links []pack.Link }

func (s *Suspicious) Error() string {
	return "this pack sends your gadget to places that Afterlife does not stand in for"
}

// Import gives the gadget a rescue pack that somebody else made. sure means
// that the owner has seen what is suspicious about it.
func (g *Gadget) Import(from io.Reader, sure bool) error {
	p, err := pack.Read(from)
	if err != nil {
		return err
	}
	if links := p.Links(); len(links) > 0 && !sure {
		return &Suspicious{links}
	}
	return g.give(p, "file")
}

// Borrow gives the gadget one of the packs that Afterlife knows already.
func (g *Gadget) Borrow(name string) error {
	g.h.mu.Lock()
	library := g.h.shelf()
	g.h.mu.Unlock()
	for _, b := range library {
		if b.name == name && b.from != g.saved.ID {
			return g.give(b.pack, "library")
		}
	}
	return fmt.Errorf("there is no pack called %q", name)
}

func (g *Gadget) give(p *pack.Pack, from string) error {
	if p.Gadget.Single {
		return errors.New("this pack only works for the one gadget it was learned from")
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if !g.idle() {
		return ErrBusy
	}
	if err := g.adopt(p, from); err != nil {
		return err
	}
	g.saved.Verdict, g.saved.Why, g.saved.Notes = learn.Ready, nil, nil
	g.saved.Kind, g.saved.Controls = p.Gadget.Kind, p.Can()
	if g.saved.Brand == "" && g.saved.Model == "" {
		g.saved.Brand, g.saved.Model = p.Gadget.Brand, p.Gadget.Model
	}
	g.exam = nil
	// As long as the company answers, this changes nothing.
	g.saved.Mode, g.saved.Parted = relay.Standby, false
	g.h.touch()
	return g.relay.SetMode(relay.Standby)
}

// halt ends whatever is going on.
func (g *Gadget) halt() {
	g.h.mu.Lock()
	l, d, h := g.lesson, g.drill, g.hunt
	g.h.mu.Unlock()
	if l != nil {
		l.stop()
	}
	if d != nil {
		d.stop()
	}
	if h != nil {
		h.stop()
	}
}

// shelved is a pack that can be used for other gadgets.
type shelved struct {
	name string
	from string // the gadget it was learned from
	home string // …and what the family calls that
	pack *pack.Pack
}

// shelf lists the packs that came with Afterlife and those learned in this
// home. h.mu is held.
func (h *Home) shelf() (out []shelved) {
	for _, g := range h.gadgets {
		if g.pack != nil && g.saved.From == "lesson" && !g.pack.Gadget.Single {
			out = append(out, shelved{"home:" + g.saved.ID, g.saved.ID, g.saved.Name, g.pack})
		}
	}
	slices.SortFunc(out, func(a, b shelved) int { return strings.Compare(a.name, b.name) })
	for _, p := range h.library {
		out = append(out, shelved{"library:" + p.Gadget.Name, "", "", p})
	}
	return out
}

// fits reports whether a gadget that looked up these names is likely to be
// the kind a pack was made for.
func fits(p *pack.Pack, names []string) bool {
	for _, s := range p.Servers {
		if slices.Contains(names, strings.ToLower(s.Host)) {
			return true
		}
	}
	return false
}
