// Package demo is a pretend house in a pretend town, for trying Afterlife
// without any hardware. Nothing about it is scripted: the gadgets really talk
// to their companies, Afterlife really has to learn what they say, and when a
// company is shut down it is really gone.
package demo

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/home"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/vnet"
)

// World is the house, the companies, and Afterlife on the family's computer.
type World struct {
	Home *home.Home

	town   *pretend.Town
	ctx    context.Context
	stop   context.CancelFunc
	busy   sync.WaitGroup
	things []*thing
	firms  []*firm

	mu      sync.Mutex
	tapping map[string]context.CancelFunc // gadget → the demo is doing its lesson
}

type thing struct {
	id, label, look string
	gadget          *pretend.Gadget
	firm            *firm
}

type firm struct {
	*pretend.Company
	host  *vnet.Host
	alive bool // guarded by World.mu
}

// furniture is what stands in the house, and how the family left it.
var furniture = []struct {
	id, label, look, brand string
	state                  map[string]string
}{
	{"lamp", "Living room lamp", "lamp", "Glowbert", map[string]string{"power": "on", "color": "#ffb060", "brightness": "80"}},
	{"coffee", "Coffee machine", "coffee", "Plonk", map[string]string{"power": "on"}},
	{"fan", "Bedroom fan", "fan", "Tinwatt", nil},
	{"bedside", "Bedside lamp", "bedside", "Lumpkin", map[string]string{"power": "on", "temperature": "20", "brightness": "45"}},
	{"aquarium", "Aquarium", "aquarium", "Fortwick", map[string]string{"power": "on"}},
	{"hall", "Hallway lamp", "lamp", "Glowbert", nil},
}

// newcomer is the thing that is not introduced yet, so that there is
// somebody to use a pack that was already learned.
const newcomer = "hall"

// Start builds the world. It lives until Close.
func Start() (*World, error) {
	w := &World{town: pretend.NewTown(), tapping: map[string]context.CancelFunc{}}
	w.ctx, w.stop = context.WithCancel(context.Background())
	house := w.town.NewHome()
	computer := house.Computer()
	var err error
	if w.Home, err = home.Open(home.Options{Net: computer, Quiet: 20 * time.Second}); err != nil {
		return nil, err
	}
	house.UseDNS(computer.Address().String())
	firms := map[string]*firm{}
	for _, s := range pretend.Brands() {
		c, host, err := w.town.Found(s)
		if err != nil {
			return nil, err
		}
		firms[s.Brand] = &firm{Company: c, host: host, alive: true}
		w.firms = append(w.firms, firms[s.Brand])
	}
	r := rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 1))
	for _, f := range furniture {
		t := &thing{id: f.id, label: f.label, look: f.look, firm: firms[f.brand]}
		t.gadget = house.Join(t.firm.Company, r)
		t.gadget.Preset(f.state)
		w.things = append(w.things, t)
		if f.id != newcomer {
			if _, err := w.Home.Add(home.Introduction{Name: f.label, Brand: t.firm.Spec.Brand, Model: t.firm.Spec.Model, Kind: t.firm.Spec.Kind, Address: t.gadget.Address(), Controls: t.firm.Spec.Controls()}); err != nil {
				return nil, err
			}
			time.Sleep(time.Millisecond) // so that they stay in this order
		}
	}
	for _, t := range w.things {
		t.gadget.Watch(w.Home.Nudge)
		w.busy.Go(func() { t.gadget.Run(w.ctx) })
	}
	return w, nil
}

// Close ends the world.
func (w *World) Close() {
	w.stop()
	w.busy.Wait()
	w.Home.Close()
	for _, f := range w.firms {
		f.Stop()
	}
}

// View is the house as anybody standing in it would see it.
type View struct {
	Things []Thing `json:"things"`
	Firms  []Firm  `json:"firms"`
}

// Thing is one gadget, seen from the outside.
type Thing struct {
	ID       string            `json:"id"`
	Label    string            `json:"label"`
	Look     string            `json:"look"`
	Brand    string            `json:"brand"`
	Model    string            `json:"model"`
	Address  string            `json:"address"`
	Controls []string          `json:"controls"`
	State    map[string]string `json:"state"`   // what it is really doing
	Online   bool              `json:"online"`  // its little light is on
	Reached  bool              `json:"reached"` // its company's app can reach it
	Tapping  bool              `json:"tapping,omitempty"`
}

// Firm is one company.
type Firm struct {
	Name  string `json:"name"`
	Alive bool   `json:"alive"`
}

// View looks around.
func (w *World) View() View {
	w.mu.Lock()
	defer w.mu.Unlock()
	v := View{}
	for _, t := range w.things {
		s := t.firm.Spec
		_, tapping := w.tapping[t.gadget.Address()]
		v.Things = append(v.Things, Thing{ID: t.id, Label: t.label, Look: t.look, Brand: s.Brand, Model: s.Model, Address: t.gadget.Address(),
			Controls: s.Controls(), State: t.gadget.State(), Online: t.gadget.Online(), Reached: t.firm.Connected(t.gadget.ID), Tapping: tapping})
	}
	for _, f := range w.firms {
		v.Firms = append(v.Firms, Firm{f.Spec.Brand, f.alive})
	}
	return v
}

func (w *World) thing(id string) (*thing, error) {
	for _, t := range w.things {
		if t.id == id || t.gadget.Address() == id {
			return t, nil
		}
	}
	return nil, fmt.Errorf("there is no %q in the house", id)
}

// Tap uses the company's own phone app.
func (w *World) Tap(id, control, value string) error {
	t, err := w.thing(id)
	if err != nil {
		return err
	}
	if !slices.Contains(t.firm.Spec.Controls(), control) || !pack.Valid(control, value) {
		return errors.New("the app has no such button")
	}
	w.mu.Lock()
	alive := t.firm.alive
	w.mu.Unlock()
	if !alive {
		return fmt.Errorf("Can’t reach %s. Check your internet connection and try again.", t.firm.Spec.Brand)
	}
	return t.firm.Set(t.gadget.ID, control, value)
}

// Press pushes the button on a gadget, Replug pulls its plug for a moment.
func (w *World) Press(id string) error {
	t, err := w.thing(id)
	if err == nil {
		t.gadget.Press()
	}
	return err
}

// Replug pulls the plug of a gadget and puts it back in.
func (w *World) Replug(id string) error {
	t, err := w.thing(id)
	if err == nil {
		t.gadget.Replug()
	}
	return err
}

// Power shuts a company down, or brings it back.
func (w *World) Power(name string, on bool) error {
	i := slices.IndexFunc(w.firms, func(f *firm) bool { return f.Spec.Brand == name })
	if i < 0 {
		return fmt.Errorf("there is no company called %q", name)
	}
	f := w.firms[i]
	w.mu.Lock()
	f.alive = on
	w.mu.Unlock()
	f.host.Power(on)
	for _, h := range f.Spec.Hosts() {
		if on {
			w.town.Net.SetName(h, f.IP)
		} else {
			w.town.Net.SetName(h, "")
		}
	}
	w.Home.Nudge()
	return nil
}

// Teach does what the owner would do in a lesson: it unplugs the gadget and
// taps in the company's app, exactly as the lesson asks.
func (w *World) Teach(gadget string) error {
	g, err := w.Home.Get(gadget)
	if err != nil {
		return err
	}
	v := g.View()
	t, err := w.thing(v.Address)
	if err != nil {
		return err
	}
	if v.Lesson == nil || v.Lesson.State != "running" {
		return errors.New("start the lesson first")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.tapping[v.Address] != nil {
		return nil
	}
	ctx, quit := context.WithCancel(w.ctx)
	w.tapping[v.Address] = quit
	w.busy.Go(func() {
		w.tap(ctx, g, t)
		quit()
		w.mu.Lock()
		delete(w.tapping, v.Address)
		w.mu.Unlock()
		w.Home.Nudge()
	})
	return nil
}

func nap(ctx context.Context, from, to float64) {
	select {
	case <-ctx.Done():
	case <-time.After(time.Duration((from + rand.Float64()*(to-from)) * float64(time.Second))):
	}
}

func (w *World) tap(ctx context.Context, g *home.Gadget, t *thing) {
	replugged := -1
	for ctx.Err() == nil {
		l := g.View().Lesson
		switch {
		case l == nil || l.State != "running" && l.State != "learning":
			return
		case l.State == "learning" || l.At >= len(l.Steps):
			nap(ctx, 0.2, 0.3) // the lesson goes on if something is not clear yet
			continue
		}
		switch s := l.Steps[l.At]; s.Do {
		case "replug":
			if replugged != l.At {
				replugged = l.At
				nap(ctx, 1.2, 1.6) // so that the reconnect is part of this step
				t.gadget.Replug()
			}
			nap(ctx, 0.3, 0.4) // the lesson notices by itself that it is back
			if l.Manual && t.gadget.Online() {
				nap(ctx, 1, 2)
				g.Did(l.At, "", false)
			}
		case "wait", "hello":
			nap(ctx, 0.5, 0.6)
		case "set":
			nap(ctx, 0.3, 1.6)
			if err := w.Tap(t.id, s.Control, s.Value); err != nil {
				nap(ctx, 1, 2)
				continue
			}
			for range 100 {
				if pack.SameValue(s.Control, t.gadget.State()[s.Control], s.Value) || ctx.Err() != nil {
					break
				}
				nap(ctx, 0.1, 0.1)
			}
			nap(ctx, 0.3, 1.2)
			g.Did(l.At, "", false)
		}
	}
}

// State returns what a gadget is really doing; tests use it.
func (w *World) State(id string) map[string]string {
	t, err := w.thing(id)
	if err != nil {
		return nil
	}
	return maps.Clone(t.gadget.State())
}
