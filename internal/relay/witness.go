package relay

import (
	"maps"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/engine"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Companies rarely disappear from one day to the next. For months after the
// end, their names lead to servers that say "410 Gone" to everything, to
// brokers that turn everybody away, or to an advertisement. Later the names
// are for sale, and whoever buys them could do with the gadgets as they like.
//
// So being able to connect means little. The witness listens whether the
// company still says what it used to say, and a server that was gone for long
// does not get its gadgets back unless their owner wants that.

const (
	overdue  = 30 * time.Second // nobody waits longer for an answer
	enough   = 3                // conversations in a row that lead nowhere…
	lasting  = time.Minute      // …for at least this long, and the server is gone
	again    = time.Minute      // between two looks whether it can be reached
	firstTry = 5 * time.Minute  // before a server that did not answer gets another chance
	lastTry  = 24 * time.Hour   // the longest time between two chances

	// Farewell is how long a company can be gone and still get its gadgets
	// back without anybody being asked.
	Farewell = 14 * 24 * time.Hour

	inUse    = 2 * time.Minute // after the owner used the gadget, nothing is tried
	maxHosts = 100
)

// host is what Afterlife knows about one of the servers a gadget talks to.
type host struct {
	gone   time.Time // since when it has been gone; zero while it works
	down   bool      // Afterlife answers in its place
	trying bool      // it was gone, and has a chance to show that it is back
	tries  int       // chances it did not take
	next   time.Time // when it gets the next one
	bad    int       // conversations in a row that led nowhere
	since  time.Time // the first of those
}

// Past is what has to survive a restart about a gadget's company.
type Past struct {
	Fits   bool                 `json:"fits,omitempty"`  // the pack is known to be the right one
	Gone   map[string]time.Time `json:"gone,omitempty"`  // servers that are gone, and since when
	Chosen time.Time            `json:"chosen,omitzero"` // when somebody last decided who is in charge
}

// witness follows one conversation between a gadget and its company.
type witness struct {
	talk  *wire.Talk
	name  string // the server, as the pack calls it
	began time.Time
	due   [3]time.Time // since when an answer is missing, for every kind of reply
	heard bool         // the company said something that makes sense
	wrong bool         // …or something else, while the gadget was waiting
	blind bool         // this server only ever speaks when the owner wants something
}

// host finds what is known about a server. g.mu is held.
func (g *Gadget) host(name string) *host {
	h := g.hosts[name]
	if h == nil {
		if len(g.hosts) >= maxHosts { // nobody has that many servers
			maps.DeleteFunc(g.hosts, func(n string, _ *host) bool { return g.pack == nil || !g.matters(n) })
		}
		h = &host{}
		g.hosts[name] = h
	}
	return h
}

// matters reports whether a server is one the gadget cannot do without, as
// far as anybody knows. g.mu is held.
func (g *Gadget) matters(name string) bool {
	if g.pack == nil {
		return true
	}
	for _, s := range g.pack.Servers {
		if s.Host == name {
			return true
		}
	}
	return false
}

// lost returns since when the company has been gone: the part of it that is
// told what the gadget does, and tells it what to do. g.mu is held.
func (g *Gadget) lost() (since time.Time) {
	for name, h := range g.hosts {
		if !h.gone.IsZero() && (g.pack == nil || g.heart[name]) && (since.IsZero() || h.gone.Before(since)) {
			since = h.gone
		}
	}
	return since
}

// takenOver reports whether Afterlife is in charge although the company would
// get the gadget back. g.mu is held.
func (g *Gadget) takenOver() bool {
	for _, s := range g.sessions {
		if s.local && g.heart[s.host] {
			return true
		}
	}
	for name, h := range g.hosts {
		if (h.down || h.trying) && g.heart[name] {
			return true
		}
	}
	return false
}

// replaced reports whether Afterlife answers for any of the servers.
// g.mu is held.
func (g *Gadget) replaced() bool {
	for _, h := range g.hosts {
		if h.down || h.trying {
			return true
		}
	}
	return false
}

// trying reports whether the company has a chance right now. For a minute, the
// gadget may get no sensible answers. g.mu is held.
func (g *Gadget) trying() bool {
	for _, h := range g.hosts {
		if h.trying {
			return true
		}
	}
	return false
}

// strange reports whether the company seems to be fine, but does not talk the
// way the pack says. g.mu is held.
func (g *Gadget) strange() bool {
	for _, h := range g.hosts {
		if g.pack != nil && !g.fits && h.bad >= enough && h.gone.IsZero() && time.Since(h.since) >= lasting {
			return true
		}
	}
	return false
}

// restart forgets everything about the servers except which ones were gone.
// g.mu is held.
func (g *Gadget) restart() {
	for _, h := range g.hosts {
		*h = host{gone: h.gone, trying: g.mode == Standby && !h.gone.IsZero()}
	}
}

// forsaken reports whether a server was gone for so long that it must not
// come back by itself. g.mu is held.
func (g *Gadget) forsaken(since time.Time) bool {
	if since.IsZero() {
		return false
	}
	if g.chosen.After(since) {
		since = g.chosen
	}
	return time.Since(since) >= Farewell
}

// Forsaken reports whether the company has been gone for so long that the
// gadget should have nothing to do with it any more.
func (g *Gadget) Forsaken() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.forsaken(g.lost())
}

// Past returns what has to survive a restart.
func (g *Gadget) Past() Past {
	g.mu.Lock()
	defer g.mu.Unlock()
	p := Past{Fits: g.fits, Chosen: g.chosen, Gone: map[string]time.Time{}}
	for name, h := range g.hosts {
		if !h.gone.IsZero() {
			p.Gone[name] = h.gone
		}
	}
	return p
}

// Recall restores it. Call it after Use and SetMode, before the gadget can
// connect.
func (g *Gadget) Recall(p Past) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fits, g.chosen = p.Fits, p.Chosen
	for name, since := range p.Gone {
		if g.matters(name) && len(g.hosts) < maxHosts {
			h := g.host(name)
			h.gone = since
			h.down = g.mode == Standby && g.forsaken(since)
			h.trying = g.mode == Standby && !h.down
		}
	}
}

// lose notes that a server cannot be reached. It reports whether Afterlife
// answers in its place.
func (g *Gadget) lose(s *session, why string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.matters(s.host) {
		return false // something the gadget does now and then; the company may be fine
	}
	g.replace(s, why, again)
	return g.mode == Standby
}

// replace is for when a server is gone. If it can still be reached, there is
// no why. g.mu is held.
func (g *Gadget) replace(s *session, why string, wait time.Duration) {
	h := g.host(s.host)
	switch {
	case h.gone.IsZero():
		h.gone = time.Now()
		kind := "gone"
		if why == "" {
			kind = "hollow"
		}
		g.watch(Event{Kind: kind, Host: s.host, Port: s.port, Err: why})
	case h.trying:
		g.watch(Event{Kind: "tried", Host: s.host, Port: s.port, Err: why})
	}
	h.trying, h.bad, h.down, h.next = false, 0, g.mode == Standby, time.Now().Add(wait)
}

// drop ends the connections to a server, either those that Afterlife answers
// or those it passes on. Gadgets connect again by themselves. g.mu is held.
func (g *Gadget) drop(host string, local bool) {
	for _, s := range g.sessions {
		if s.host == host && s.local == local {
			s.drop()
		}
	}
}

// retake ends all chances, because the owner wants something right now.
// g.mu is held.
func (g *Gadget) retake() {
	for name, h := range g.hosts {
		if h.trying {
			h.trying, h.down, h.next = false, true, time.Now().Add(firstTry)
			for _, s := range g.sessions {
				if s.host == name && !s.local {
					g.engine.Close(s.id)
					s.drop()
				}
			}
		}
	}
}

// works notes that a server does what it should. g.mu is held.
func (g *Gadget) works(name string) {
	if !g.matters(name) {
		return
	}
	h := g.host(name)
	back := !h.gone.IsZero()
	h.gone, h.down, h.trying, h.tries = time.Time{}, false, false, 0
	if back {
		g.watch(Event{Kind: "back", Host: name})
	}
}

// expect notes what the company should be saying now. g.mu is held.
func (g *Gadget) expect(s *session, out []engine.Out) {
	for _, o := range out {
		w, at := s.witness, time.Now().Add(o.Wait)
		if w != nil && o.Conn == s.id && o.Reply != engine.Unasked && (w.due[o.Reply].IsZero() || at.Before(w.due[o.Reply])) {
			w.due[o.Reply] = at
			g.wake() // the clock has to look when it is overdue
		}
	}
}

// hear judges what the company said.
func (g *Gadget) hear(s *session, b []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	w := s.witness
	if w == nil {
		g.works(s.host) // nobody knows any better
		return
	}
	list, _ := w.talk.Feed(wire.Down, b, time.Now())
	g.weigh(s, list)
	if !g.fits {
		g.works(s.host) // the pack may be for another gadget
	}
}

// reached notes that a server takes calls, when that is all anybody can see.
func (g *Gadget) reached(host string) {
	g.mu.Lock()
	g.works(host)
	g.mu.Unlock()
}

func (g *Gadget) weigh(s *session, list []*wire.Message) {
	w := s.witness
	if g.engine == nil {
		return
	}
	for _, m := range list {
		switch r := g.engine.Weigh(w.name, m); {
		case r == engine.Unasked:
			w.wrong = w.wrong || w.waiting(0)
			if w.due != [3]time.Time{} && (m.Type == "response" || m.Packet != nil && m.Packet.Type == wire.Connack) {
				w.due, w.wrong = [3]time.Time{}, false // this was meant to be the answer
				g.fails(s)
			}
		case r == engine.Routine && g.engine.Answers(w.name):
			w.heard, w.due[r] = true, time.Time{}
		default:
			w.heard, w.wrong, w.due = true, false, [3]time.Time{}
			g.proves(s.host)
		}
	}
}

// waiting reports whether the company should have said something this long ago.
func (w *witness) waiting(long time.Duration) bool {
	return slices.ContainsFunc(w.due[:], func(t time.Time) bool { return !t.IsZero() && time.Since(t) >= long })
}

// proves notes that a server said what the pack expects. g.mu is held.
func (g *Gadget) proves(name string) {
	if !g.matters(name) {
		return
	}
	g.host(name).bad = 0
	g.suits(name)
	g.works(name)
}

// suits notes that the pack is the right one: either the company talks the
// way it says, or the gadget obeyed Afterlife. g.mu is held.
func (g *Gadget) suits(name string) {
	if !g.fits {
		g.fits = true
		g.watch(Event{Kind: "fits", Host: name})
	}
}

// fails notes that a conversation led nowhere. One is not enough to give a
// server up, not even when it only has a chance: what Afterlife told the
// gadget meanwhile may mean nothing to the company, and gadgets need a few
// attempts to notice that. g.mu is held.
func (g *Gadget) fails(s *session) {
	h, now := g.host(s.host), time.Now()
	if h.bad++; h.bad == 1 {
		h.since = now
	}
	if h.bad < enough || now.Sub(h.since) < lasting || !g.fits {
		return
	}
	wait := min(firstTry<<h.tries, lastTry)
	if h.trying && h.tries < 16 {
		h.tries++
	}
	if g.replace(s, "", wait); h.down {
		g.drop(s.host, false)
	}
}

// watchClock looks for answers that are overdue, and says when to look again.
// g.mu is held.
func (g *Gadget) watchClock(now time.Time) (next time.Time) {
	for _, s := range slices.Collect(maps.Values(g.sessions)) {
		w := s.witness
		if w == nil || s.dropped {
			continue
		}
		sooner := func(t time.Time) {
			if next.IsZero() || t.Before(next) {
				next = t
			}
		}
		for kind, since := range w.due {
			switch at := since.Add(overdue); {
			case since.IsZero():
			case now.Before(at):
				sooner(at)
			default:
				w.due[kind] = time.Time{} // it counts again when the gadget says something else
				g.fails(s)
			}
		}
		if at := w.began.Add(overdue); w.blind && now.Before(at) {
			sooner(at)
		} else if w.blind {
			w.blind = false
			g.proves(s.host) // that it stays on the line is all there is
		}
	}
	return next
}

// finish judges a conversation that is over.
func (g *Gadget) finish(s *session, by string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	w, now := s.witness, time.Now()
	if w == nil || s.dropped {
		return
	}
	g.weigh(s, w.talk.End(now))
	if w.waiting(0) && (by == "company" || w.wrong || w.waiting(2*time.Second)) ||
		by == "company" && !w.heard && now.Sub(w.began) < overdue {
		g.fails(s)
	}
}

// attend sends a witness along, if there is anything to judge.
func (g *Gadget) attend(s *session) {
	if g.engine == nil {
		return
	}
	name := g.serverName(s)
	if g.engine.Open(s.id, name) != nil || !g.matters(s.host) {
		return
	}
	s.witness = &witness{talk: &wire.Talk{Split: g.pack.Servers[name].Split}, name: name, began: time.Now(), blind: !g.engine.Judges(name)}
	if s.witness.blind {
		g.wake()
	}
}

// checkCompany looks whether servers that were gone can be reached again.
// Then they get a chance to show that they still know the gadget. All of them
// at once, because one may ask for what another one has told it.
func (g *Gadget) checkCompany() {
	g.mu.Lock()
	var try []session
	ripe := map[string]bool{}
	if g.mode == Standby && time.Since(g.wished) > inUse {
		for _, v := range g.pack.Servers {
			h := g.hosts[v.Host]
			if h == nil || !h.down || g.forsaken(h.gone) || slices.ContainsFunc(try, func(s session) bool { return s.host == v.Host }) {
				continue
			}
			try = append(try, session{host: v.Host, port: v.Port, tls: v.TLS})
			if !time.Now().Before(h.next) {
				ripe[v.Host] = true
			}
		}
	}
	g.mu.Unlock()
	if len(ripe) == 0 {
		return
	}
	there := make([]bool, len(try))
	var all sync.WaitGroup
	for i := range try {
		all.Go(func() {
			if up, err := g.reach(&try[i], nil); err == nil {
				up.Close()
				there[i] = true
			}
		})
	}
	all.Wait()
	g.mu.Lock()
	defer g.mu.Unlock()
	any := false
	for i, s := range try {
		any = any || ripe[s.host] && there[i]
	}
	for i, s := range try {
		switch h := g.host(s.host); {
		case g.mode != Standby || !h.down: // the owner was faster
		case any && there[i]:
			h.down, h.trying = false, true
			g.drop(s.host, true)
		case ripe[s.host]:
			h.next = time.Now().Add(again)
		}
	}
}

// drop hangs up on both sides. What was said is not judged.
func (s *session) drop() {
	s.dropped = true
	for _, c := range []net.Conn{s.conn, s.up} {
		if c != nil {
			c.Close()
		}
	}
}

// ownName reports whether a name belongs to the same company as the servers
// of the pack.
func (g *Gadget) ownName(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pack == nil {
		return false
	}
	for _, s := range g.pack.Servers {
		if pack.Domain(s.Host) == pack.Domain(name) {
			return true
		}
	}
	return false
}
