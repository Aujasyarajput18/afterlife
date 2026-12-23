package relay

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/engine"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
)

// Mode is what Afterlife does for a gadget.
type Mode string

const (
	Off     Mode = "off"     // keep out of it
	Watch   Mode = "watch"   // pass everything on to the company
	Standby Mode = "standby" // pass everything on, and take over when the company is gone
	Local   Mode = "local"   // answer in the company's place and never contact it
)

// Relay looks after the gadgets of one home.
type Relay struct {
	net   Net
	certs *Certs
	ctx   context.Context
	stop  context.CancelFunc
	busy  sync.WaitGroup

	mu      sync.Mutex
	gadgets map[netip.Addr]*Gadget
	doors   map[int]io.Closer
	trouble map[int]error
	closed  bool
	meet    func(ip netip.Addr, name string)
}

// Usual are the ports that gadgets connect to most.
var Usual = []int{80, 443, 1883, 8883, 8080, 8443, 8081, 6667, 6668, 8886, 50443}

// Meet calls f whenever a device that Afterlife does not look after asks for
// a name. f must return quickly.
func (r *Relay) Meet(f func(ip netip.Addr, name string)) {
	r.mu.Lock()
	r.meet = f
	r.mu.Unlock()
}

// New prepares a relay. Nothing is opened yet.
func New(n Net, certs *Certs) *Relay {
	ctx, stop := context.WithCancel(context.Background())
	return &Relay{net: n, certs: certs, ctx: ctx, stop: stop, gadgets: map[netip.Addr]*Gadget{}, doors: map[int]io.Closer{}, trouble: map[int]error{}}
}

// Ports lists every port Afterlife tried to open, with what went wrong.
// Negative numbers are for packets (DNS and time) rather than connections.
func (r *Relay) Ports() map[int]error {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := maps.Clone(r.trouble)
	for p := range r.doors {
		out[p] = nil
	}
	return out
}

// Serve starts the DNS server and the small clock.
func (r *Relay) Serve() error {
	dns, err := r.net.Packets(53, r.answerPacket)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.trouble[-53] = err
		return fmt.Errorf("DNS (port 53): %w", err)
	}
	r.doors[-53] = dns
	if long, err := r.net.Listen(53); err != nil {
		r.trouble[53] = err // only needed for very long answers
	} else {
		r.doors[53] = long
		r.busy.Go(func() { r.takeDNS(long) })
	}
	if clock, err := r.net.Packets(123, r.answerTime); err != nil {
		r.trouble[-123] = err // most gadgets do without
	} else {
		r.doors[-123] = clock
	}
	return nil
}

// Open listens on more ports. Those already open stay as they are.
func (r *Relay) Open(ports ...int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, port := range ports {
		if r.closed || r.doors[port] != nil || port < 1 || port > 65535 {
			continue
		}
		l, err := r.net.Listen(port)
		if err != nil {
			r.trouble[port] = err
			continue
		}
		delete(r.trouble, port)
		r.doors[port] = l
		r.busy.Go(func() { r.accept(l, port) })
	}
}

func (r *Relay) accept(l net.Listener, port int) {
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || r.ctx.Err() != nil {
				return
			}
			time.Sleep(100 * time.Millisecond) // out of file handles, most likely
			continue
		}
		var g *Gadget
		if a, err := netip.ParseAddrPort(c.RemoteAddr().String()); err == nil {
			g = r.gadget(a.Addr().Unmap())
		}
		if g == nil || !g.admit() {
			c.Close()
			continue
		}
		r.busy.Go(func() {
			defer g.leave()
			g.serve(c, port)
		})
	}
}

func (r *Relay) gadget(ip netip.Addr) *Gadget {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gadgets[ip.Unmap()]
}

// Add starts looking after the gadget at an address. Without an address, it
// waits for Move.
func (r *Relay) Add(ip netip.Addr, watch func(Event)) *Gadget {
	r.mu.Lock()
	defer r.mu.Unlock()
	if g := r.gadgets[ip]; g != nil {
		return g
	}
	if watch == nil {
		watch = func(Event) {}
	}
	g := &Gadget{
		r: r, mode: Watch, watch: watch, sessions: map[int]*session{}, kick: make(chan struct{}, 1),
		distrust: map[string]string{}, suspect: map[string]int{}, hosts: map[string]*host{}, owners: map[int]string{},
	}
	g.ctx, g.stop = context.WithCancel(r.ctx)
	if ip.IsValid() {
		r.gadgets[ip] = g
	}
	r.busy.Go(g.clock)
	return g
}

// Move tells the relay that a gadget has another address now, or none for the
// time being. Everything known about it stays.
func (r *Relay) Move(g *Gadget, to netip.Addr) {
	r.mu.Lock()
	maps.DeleteFunc(r.gadgets, func(_ netip.Addr, x *Gadget) bool { return x == g })
	if to.IsValid() {
		r.gadgets[to] = g
	}
	r.mu.Unlock()
	g.Cut()
}

// Remove stops looking after a gadget.
func (r *Relay) Remove(g *Gadget) {
	g.stop()
	r.Move(g, netip.Addr{})
}

// Close stops everything and waits until it has.
func (r *Relay) Close() {
	r.stop()
	r.mu.Lock()
	r.closed = true
	doors, gadgets := slices.Collect(maps.Values(r.doors)), slices.Collect(maps.Values(r.gadgets))
	r.mu.Unlock()
	for _, d := range doors {
		d.Close()
	}
	for _, g := range gadgets {
		g.Cut()
	}
	r.busy.Wait()
}

// Event is something that happened to a gadget.
type Event struct {
	Kind    string // lookup, open, up, down, close, refused, gone, hollow, tried, back, fits, said, unknown, state, done, failed
	Conn    int
	Host    string
	Port    int
	TLS     bool
	Local   bool   // it was Afterlife that spoke, not the company
	Dropped bool   // close: Afterlife hung up, for reasons of its own
	Name    string // what the message is called
	Control string
	Value   string
	Data    []byte
	Err     string
}

// Gadget is one gadget in the home.
type Gadget struct {
	r    *Relay
	ctx  context.Context
	stop context.CancelFunc
	kick chan struct{}

	mu       sync.Mutex
	watch    func(Event)
	mode     Mode
	pack     *pack.Pack
	engine   *engine.Engine
	rec      *record.Recorder
	leads    []lead
	owners   map[int]string // port → server the gadget last wanted there
	sessions map[int]*session
	last     int
	guests   int
	distrust map[string]string // servers that must show their own certificate, and why
	suspect  map[string]int
	hosts    map[string]*host // the company's servers
	heart    map[string]bool  // those that matter most
	fits     bool             // the pack is known to be the right one
	visits   visits           // of a gadget that asks again and again
	chosen   time.Time        // when the mode was last set
	wished   time.Time        // when the owner last used the gadget through Afterlife
}

// lead is a hint about whom the gadget wants to talk to next.
type lead struct {
	host string
	port int // 0: unknown
	at   time.Time
}

type session struct {
	id     int
	host   string
	port   int
	tls    bool
	local  bool
	conn   net.Conn
	up     net.Conn
	out    chan []byte
	ending bool
	since  time.Time // when Afterlife began to look for the company, if that took long

	witness *witness // while the company is on the line
	dropped bool     // by Afterlife
}

const maxSessions = 32 // of one gadget at a time

func (g *Gadget) admit() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.guests >= maxSessions || g.ctx.Err() != nil {
		return false
	}
	g.guests++
	return true
}

func (g *Gadget) leave() {
	g.mu.Lock()
	g.guests--
	g.mu.Unlock()
}

// Mode returns what Afterlife does for the gadget at the moment.
func (g *Gadget) Mode() Mode {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mode
}

// SetMode changes it. Connections that no longer fit are cut; gadgets connect
// again by themselves.
func (g *Gadget) SetMode(m Mode) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pack == nil && (m == Standby || m == Local) {
		return errors.New("there is no rescue pack for this gadget yet")
	}
	was := g.mode
	g.mode, g.chosen = m, time.Now()
	g.restart()
	passing := func(m Mode) bool { return m == Watch || m == Standby }
	for _, s := range g.sessions {
		if s.local && m == Local || !s.local && (was == m || passing(was) && passing(m)) {
			continue
		}
		s.drop()
	}
	g.wake()
	return nil
}

// Use gives the gadget a rescue pack.
func (g *Gadget) Use(p *pack.Pack) {
	g.mu.Lock()
	g.pack, g.engine, g.heart, g.fits = p, nil, map[string]bool{}, false
	if p != nil {
		g.engine = engine.New(p, func() string { return g.r.net.Address().String() }, g.note)
		for _, name := range p.Main() {
			g.heart[p.Servers[name].Host] = true
		}
	}
	g.restart()
	g.mu.Unlock()
	if p != nil {
		for _, s := range p.Servers {
			g.r.Open(s.Port)
		}
	}
	g.Cut()
	g.wake()
}

// Record starts or, with nil, stops writing down what is said. The gadget has
// to connect again, so that its greeting is part of the recording.
func (g *Gadget) Record(rec *record.Recorder) {
	g.mu.Lock()
	g.rec = rec
	g.mu.Unlock()
	if rec != nil {
		g.Cut()
	}
}

// Cut ends all of the gadget's connections.
func (g *Gadget) Cut() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.sessions {
		s.drop()
	}
}

// Set changes something on the gadget. That only works while Afterlife is in
// charge of it.
func (g *Gadget) Set(control, value string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.engine == nil {
		return errors.New("there is no rescue pack for this gadget yet")
	}
	if g.mode != Local && !g.takenOver() {
		return errors.New("the company is still in charge of this gadget")
	}
	g.retake()
	g.wished = time.Now()
	out, err := g.engine.Set(control, value, time.Now())
	g.send(out)
	g.wake()
	return err
}

// Status is a snapshot of a gadget.
type Status struct {
	Mode     Mode
	Online   bool // it is connected to somebody, or will be again in a moment
	Local    bool // …and that is Afterlife
	Want, Is map[string]string
	Distrust map[string]string
	Gone     time.Time // since when the company has been out of reach
	Strange  bool      // the company answers, but not the way the pack says
	Trying   bool      // it can be reached again, and has to show that it knows the gadget
}

// Status reports how the gadget is doing.
func (g *Gadget) Status() Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := Status{Mode: g.mode, Online: g.visiting(), Distrust: maps.Clone(g.distrust), Local: g.mode == Local || g.takenOver(), Gone: g.lost(), Strange: g.strange(), Trying: g.trying()}
	for _, x := range g.sessions {
		s.Online = s.Online || !x.local
	}
	if g.engine != nil {
		s.Want, s.Is = g.engine.State()
		s.Online = s.Online || g.engine.Online()
	}
	return s
}

// Assume tells the engine how the gadget is.
func (g *Gadget) Assume(state map[string]string) {
	g.mu.Lock()
	if g.engine != nil {
		g.engine.Assume(state)
	}
	g.mu.Unlock()
}

// Memory returns what has to survive a restart, or nothing if there is no pack.
func (g *Gadget) Memory() (m engine.Memory, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.engine == nil {
		return m, false
	}
	return g.engine.Memory(), true
}

// Remember restores it. Call it right after Use.
func (g *Gadget) Remember(m engine.Memory) {
	g.mu.Lock()
	if g.engine != nil {
		g.engine.Remember(m)
	}
	g.mu.Unlock()
}

func (g *Gadget) wake() {
	select {
	case g.kick <- struct{}{}:
	default:
	}
}

// note passes the engine's remarks on. It is called with the lock held.
func (g *Gadget) note(n engine.Note) {
	s := g.sessions[n.Conn]
	if s != nil && !s.local && n.Kind != "state" {
		return // the company is answering; the engine only listens
	}
	if s != nil && n.Proof {
		g.suits(s.host)
	}
	g.watch(Event{Kind: n.Kind, Conn: n.Conn, Name: n.Name, Control: n.Control, Value: n.Value, Local: true})
}

func (g *Gadget) knows(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pack != nil && g.matters(name)
}

func (g *Gadget) noteLookup(name string, exists bool) {
	g.mu.Lock()
	rec := g.rec
	if exists {
		g.lead(lead{host: name, at: time.Now()})
	}
	g.mu.Unlock()
	if rec != nil {
		rec.Lookup(name)
	}
	g.watch(Event{Kind: "lookup", Host: name})
}

func (g *Gadget) lead(l lead) {
	g.leads = append(slices.DeleteFunc(g.leads, func(o lead) bool { return o.host == l.host }), l)
	if len(g.leads) > 50 {
		g.leads = g.leads[1:]
	}
}

// clock makes the engine do things that nobody asked for just now.
func (g *Gadget) clock() {
	t := time.NewTimer(time.Hour)
	defer t.Stop()
	check := time.NewTicker(time.Minute)
	defer check.Stop()
	for {
		g.mu.Lock()
		wait := time.Hour
		if g.engine != nil {
			wait = time.Until(g.engine.Next(time.Now()))
			if next := g.watchClock(time.Now()); !next.IsZero() {
				wait = min(wait, time.Until(next))
			}
		}
		g.mu.Unlock()
		t.Reset(max(wait, time.Millisecond))
		select {
		case <-g.ctx.Done():
			return
		case <-g.kick:
		case <-check.C:
			g.checkCompany()
		case <-t.C:
			g.mu.Lock()
			if g.engine != nil {
				g.send(g.engine.Tick(time.Now()))
			}
			g.mu.Unlock()
		}
	}
}
