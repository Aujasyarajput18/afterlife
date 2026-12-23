// Package home is one household: its gadgets, what Afterlife knows about
// them, and everything the owner can do. It keeps it all in a folder on this
// computer and nowhere else.
package home

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// Options say how a home is set up.
type Options struct {
	Dir     string    // where everything is kept; "" keeps it in memory only
	Net     relay.Net // the real network, or a pretend one
	Library []*pack.Pack
	Ports   []int         // more ports to open, besides the usual ones
	Quiet   time.Duration // how long nobody should touch anything during a lesson
	Problem func(string)  // told about trouble nobody asked about
}

// Home is one household.
type Home struct {
	o     Options
	relay *relay.Relay
	ctx   context.Context
	stop  context.CancelFunc
	busy  sync.WaitGroup
	kick  chan struct{} // something should be written to the disk
	look  chan struct{} // it is worth checking who has which address
	asked atomic.Pointer[asked]

	mu        sync.Mutex
	gadgets   map[string]*Gadget
	strangers map[netip.Addr]*Stranger
	detour    time.Time // when the router last asked in place of the gadgets
	library   []*pack.Pack
	written   []byte // what is on the disk

	watch    sync.Mutex
	watchers map[chan struct{}]bool
}

// asked is the last time any device asked for a name, and what the address of
// this computer was then.
type asked struct {
	at      time.Time
	address netip.Addr
}

// Stranger is a device that asks Afterlife for names, but that nobody has
// introduced yet.
type Stranger struct {
	Address netip.Addr
	Names   []string // what it asked for, latest last
	Seen    time.Time
}

// ErrUnknown means there is no such gadget.
var ErrUnknown = errors.New("there is no such gadget")

// Open starts looking after a home.
func Open(o Options) (*Home, error) {
	if o.Quiet == 0 {
		o.Quiet = time.Minute
	}
	if o.Problem == nil {
		o.Problem = func(string) {}
	}
	if o.Dir != "" {
		if err := makeDir(o.Dir); err != nil {
			return nil, err
		}
	}
	certs, err := relay.NewCerts(o.Dir)
	if err != nil {
		return nil, fmt.Errorf("keys for the gadgets: %w", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	h := &Home{
		o: o, relay: relay.New(o.Net, certs), ctx: ctx, stop: stop, kick: make(chan struct{}, 1), look: make(chan struct{}, 1),
		gadgets: map[string]*Gadget{}, strangers: map[netip.Addr]*Stranger{}, library: o.Library, watchers: map[chan struct{}]bool{},
	}
	h.relay.Meet(h.meet)
	if err := h.load(); err != nil {
		stop()
		return nil, err
	}
	if err := h.relay.Serve(); err != nil {
		o.Problem(err.Error())
	}
	h.relay.Open(append(slices.Clone(relay.Usual), o.Ports...)...)
	h.busy.Go(h.keep)
	h.busy.Go(h.track)
	return h, nil
}

// Close stops everything and saves what has to be kept.
func (h *Home) Close() error {
	h.stop()
	h.relay.Close()
	h.busy.Wait()
	return h.save(true)
}

// Watch returns a channel that is told whenever something has changed.
func (h *Home) Watch() (changes <-chan struct{}, done func()) {
	c := make(chan struct{}, 1)
	h.watch.Lock()
	h.watchers[c] = true
	h.watch.Unlock()
	return c, func() {
		h.watch.Lock()
		delete(h.watchers, c)
		h.watch.Unlock()
	}
}

// Nudge tells everybody who is watching that something outside has changed.
func (h *Home) Nudge() { h.changed() }

// changed tells everybody who is watching. It may be called with any lock.
func (h *Home) changed() {
	h.watch.Lock()
	defer h.watch.Unlock()
	for c := range h.watchers {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// keep saves changes, a little later so that many of them are written once.
func (h *Home) keep() {
	minute := time.NewTicker(time.Minute)
	defer minute.Stop()
	for n := 1; ; {
		select {
		case <-h.ctx.Done():
			return
		case <-h.kick:
			select {
			case <-h.ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
			h.report(h.save(false))
		case <-minute.C:
			for _, g := range h.list() {
				h.mu.Lock()
				g.part()
				h.mu.Unlock()
			}
			if n++; n%10 == 0 {
				h.report(h.save(true))
			}
		}
	}
}

func (h *Home) report(err error) {
	if err != nil {
		h.o.Problem(err.Error())
	}
}

// touch asks for everything to be saved soon.
func (h *Home) touch() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
	h.changed()
}

const maxStrangers = 100

func (h *Home) meet(ip netip.Addr, name string) {
	if ip.IsLoopback() || !strings.Contains(name, ".") || strings.HasSuffix(name, ".arpa") || strings.HasSuffix(name, ".local") {
		return
	}
	h.mu.Lock()
	defer h.changed()
	defer h.mu.Unlock()
	if n, ok := h.o.Net.(interface{ Router() netip.Addr }); ok && ip == n.Router() {
		h.detour = time.Now()
		return
	}
	h.wasAsked()
	s := h.strangers[ip]
	if s == nil {
		if len(h.strangers) >= maxStrangers {
			oldest := slices.MinFunc(slices.Collect(maps.Values(h.strangers)), func(a, b *Stranger) int { return a.Seen.Compare(b.Seen) })
			delete(h.strangers, oldest.Address)
		}
		s = &Stranger{Address: ip}
		h.strangers[ip] = s
	}
	s.Seen = time.Now()
	s.Names = append(slices.DeleteFunc(s.Names, func(n string) bool { return n == name }), name)
	if len(s.Names) > 20 {
		s.Names = s.Names[1:]
	}
	h.checkAddresses()
}

func (h *Home) wasAsked() { h.asked.Store(&asked{time.Now(), h.o.Net.Address()}) }

// Get finds a gadget.
func (h *Home) Get(id string) (*Gadget, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if g := h.gadgets[id]; g != nil {
		return g, nil
	}
	return nil, ErrUnknown
}

func (h *Home) list() []*Gadget {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.SortedFunc(maps.Values(h.gadgets), func(a, b *Gadget) int {
		return cmp.Or(a.saved.Added.Compare(b.saved.Added), cmp.Compare(a.saved.ID, b.saved.ID))
	})
}

// Introduction is what the owner says about a new gadget.
type Introduction struct {
	Name     string   `json:"name"`     // what the family calls it
	Brand    string   `json:"brand"`    // what it says on the box; it goes into the pack
	Model    string   `json:"model"`    //
	Kind     string   `json:"kind"`     // plug or bulb
	Address  string   `json:"address"`  // on the home network
	Controls []string `json:"controls"` // what its app can change
}

func (i *Introduction) check() (netip.Addr, error) {
	i.Name = strings.TrimSpace(i.Name)
	if i.Name == "" || len(i.Name) > 60 {
		return netip.Addr{}, errors.New("give the gadget a name of at most 60 letters")
	}
	i.Brand, i.Model = strings.TrimSpace(i.Brand), strings.TrimSpace(i.Model)
	if len(i.Brand) > 40 || len(i.Model) > 40 {
		return netip.Addr{}, errors.New("give the brand and the model in at most 40 letters each")
	}
	if i.Kind != "plug" && i.Kind != "bulb" {
		return netip.Addr{}, errors.New("say whether it is a plug or a bulb")
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(i.Address))
	if err != nil || !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() {
		return ip, errors.New("the address should look like 192.168.1.23")
	}
	var controls []string
	for _, c := range pack.Controls {
		if c == "power" || i.Kind == "bulb" && slices.Contains(i.Controls, c) {
			controls = append(controls, c)
		}
	}
	i.Controls = controls
	return ip, nil
}

// Add introduces a gadget. From now on Afterlife stands between it and its
// company, and passes everything on.
func (h *Home) Add(i Introduction) (*Gadget, error) {
	ip, err := i.check()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.changed()
	defer h.mu.Unlock()
	for _, g := range h.gadgets {
		if g.saved.Address == ip {
			return nil, fmt.Errorf("%s already has this address", g.saved.Name)
		}
	}
	if ip == h.o.Net.Address() {
		return nil, errors.New("that is the address of this computer")
	}
	if len(h.gadgets) >= 200 {
		return nil, errors.New("Afterlife can look after 200 gadgets at most")
	}
	var id [6]byte
	rand.Read(id[:])
	g := h.settle(&Saved{ID: hex.EncodeToString(id[:]), Name: i.Name, Brand: i.Brand, Model: i.Model, Kind: i.Kind, Address: ip, Controls: i.Controls, Mode: relay.Watch, Added: time.Now()}, ip)
	g.saved.Hardware = h.hardware(ip)
	if s := h.strangers[ip]; s != nil {
		g.names = slices.Clone(s.Names)
		delete(h.strangers, ip)
	}
	h.touch()
	return g, nil
}

// settle connects a gadget to the relay. h.mu is held.
func (h *Home) settle(s *Saved, at netip.Addr) *Gadget {
	g := &Gadget{h: h, saved: s, talks: map[int]*talk{}, facts: map[string]string{}, names: slices.Clone(s.Names)}
	h.gadgets[s.ID] = g
	g.relay = h.relay.Add(at, g.event)
	return g
}

// Remove forgets a gadget and everything that was recorded about it.
func (h *Home) Remove(id string) error {
	g, err := h.Get(id)
	if err != nil {
		return err
	}
	g.halt()
	h.mu.Lock()
	defer h.changed()
	defer h.mu.Unlock()
	h.relay.Remove(g.relay)
	delete(h.gadgets, id)
	h.touch()
	return h.discard(id)
}
