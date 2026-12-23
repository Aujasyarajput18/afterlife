package home

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// Trial is one part of a shutdown drill.
type Trial struct {
	Do      string `json:"do"` // connect, set or stay
	Control string `json:"control,omitempty"`
	Value   string `json:"value,omitempty"`
	State   string `json:"state,omitempty"` // doing, done or failed
	Why     string `json:"why,omitempty"`
}

// drill cuts a gadget off from its company for a few minutes, to see whether
// it gets along with Afterlife alone. Guarded by h.mu.
type drill struct {
	trials []Trial
	at     int
	state  string // running, asking, finished or failed
	was    relay.Mode
	quit   context.CancelFunc
	over   chan struct{}
	once   sync.Once
}

func (d *drill) running() bool { return d.state == "running" || d.state == "asking" }

func (d *drill) stop() {
	d.once.Do(d.quit)
	<-d.over
}

// ErrNoPack means that Afterlife has not learned this gadget yet.
var ErrNoPack = errors.New("there is no rescue pack for this gadget yet")

// Drill starts a shutdown drill.
func (g *Gadget) Drill() error {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if !g.idle() {
		return ErrBusy
	}
	if g.pack == nil {
		return ErrNoPack
	}
	d := &drill{state: "running", was: g.saved.Mode, over: make(chan struct{}), trials: []Trial{{Do: "connect", State: "doing"}}}
	_, is := g.state()
	for _, c := range g.pack.Can() {
		for _, v := range other(c, is[c]) {
			d.trials = append(d.trials, Trial{Do: "set", Control: c, Value: v})
		}
	}
	d.trials = append(d.trials, Trial{Do: "stay"})
	if err := g.relay.SetMode(relay.Local); err != nil {
		return err
	}
	var ctx context.Context
	ctx, d.quit = context.WithCancel(g.h.ctx)
	g.drill = d
	g.h.busy.Go(func() { g.try(ctx, d) })
	g.h.changed()
	return nil
}

func (g *Gadget) state() (want, is map[string]string) {
	s := g.relay.Status()
	return s.Want, s.Is
}

// other picks values that anybody can tell apart from how the gadget is now.
func other(control, now string) []string {
	switch control {
	case "power":
		if now == "on" {
			return []string{"off", "on"}
		}
		return []string{"on", "off", "on"}
	case "color":
		return []string{"#ff0000", "#0060ff"}
	}
	if n, err := strconv.Atoi(now); err == nil && n < 50 {
		return []string{"90", "35"}
	}
	return []string{"20", "80"}
}

func (g *Gadget) try(ctx context.Context, d *drill) {
	defer close(d.over)
	mark := func(i int, state, why string) {
		g.h.mu.Lock()
		d.trials[i].State, d.trials[i].Why = state, why
		if d.at = i; state != "doing" && i+1 < len(d.trials) {
			d.at = i + 1
			d.trials[i+1].State = "doing"
		}
		g.h.mu.Unlock()
		g.h.changed()
	}
	until := func(limit time.Duration, ok func() bool) bool {
		end := time.Now().Add(limit)
		for !ok() {
			if ctx.Err() != nil || time.Now().After(end) {
				return false
			}
			select {
			case <-ctx.Done():
			case <-time.After(200 * time.Millisecond):
			}
		}
		return true
	}
	with := func() bool { s := g.relay.Status(); return s.Local && s.Online }
	if !until(5*time.Minute, with) {
		mark(0, "failed", "It did not accept Afterlife. If it is far away or slow, unplug it and plug it back in, then try again.")
		g.over(ctx, d)
		return
	}
	select { // it has just introduced itself; let it finish
	case <-ctx.Done():
	case <-time.After(3 * time.Second):
	}
	mark(0, "done", "")
	for i := 1; i < len(d.trials)-1 && ctx.Err() == nil; i++ {
		t := d.trials[i]
		mark(i, "doing", "")
		if err := g.Set(t.Control, t.Value); err != nil {
			mark(i, "failed", err.Error())
			continue
		}
		result := func() string {
			g.live.Lock()
			defer g.live.Unlock()
			return g.facts[t.Control]
		}
		if !until(45*time.Second, func() bool { return result() != "" }) || result() == "failed" {
			mark(i, "failed", "The gadget did not confirm it.")
			continue
		}
		mark(i, "done", "")
		select { // long enough for the owner to see it
		case <-ctx.Done():
		case <-time.After(1500 * time.Millisecond):
		}
	}
	last := len(d.trials) - 1
	mark(last, "doing", "")
	g.live.Lock()
	joined := g.joined()
	g.live.Unlock()
	stayed := !until(g.h.o.Quiet, func() bool {
		g.live.Lock()
		defer g.live.Unlock()
		return g.joined().After(joined) && !g.usual()
	})
	if ctx.Err() == nil {
		if stayed && with() {
			mark(last, "done", "")
		} else {
			mark(last, "failed", "The gadget keeps connecting again, as if something were missing.")
		}
	}
	g.over(ctx, d)
}

// usual reports whether the gadget makes new connections all the time anyway,
// as those do that ask their company again and again. live is held.
func (g *Gadget) usual() bool {
	if g.guide == nil {
		return false
	}
	for _, s := range g.guide.Servers {
		if s.Speaks != "http" {
			return false
		}
	}
	return true
}

// over ends the part of a drill that runs by itself.
func (g *Gadget) over(ctx context.Context, d *drill) {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	defer g.h.changed()
	worked := slices.ContainsFunc(d.trials, func(t Trial) bool { return t.Do == "set" && t.State == "done" })
	if ctx.Err() != nil || !worked {
		d.state = "failed"
		if ctx.Err() == nil {
			g.saved.Drill = d.result(nil)
			g.h.touch()
		}
		g.saved.Mode = d.was
		g.relay.SetMode(d.was)
		return
	}
	d.state = "asking" // Afterlife stays in charge until the owner has looked
	g.h.busy.Go(func() { g.giveBack(ctx, d) })
}

// patience is how long a gadget is kept from its company when its owner has
// gone away without saying what they saw.
const patience = 30 * time.Minute

// giveBack returns a gadget to its company if nobody answers. The question
// stays, and so does what the drill has found out.
func (g *Gadget) giveBack(ctx context.Context, d *drill) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(patience):
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if d.state == "asking" {
		if err := g.relay.SetMode(d.was); err != nil {
			g.h.o.Problem(err.Error())
		}
		g.h.changed()
	}
}

// result puts together what the gadget did and what its owner saw.
func (d *drill) result(saw map[string]bool) *Tested {
	t := &Tested{At: time.Now(), Passed: true, Worked: map[string]bool{}, Why: map[string]string{}}
	for _, x := range d.trials {
		name, ok := x.Do, x.State == "done"
		if x.Do == "set" {
			name, ok = x.Control, ok && saw[x.Control]
			before, seen := t.Worked[name]
			t.Worked[name] = ok && (before || !seen)
		}
		if x.State == "failed" {
			t.Why[name] = x.Why
		}
		t.Passed = t.Passed && ok
	}
	return t
}

// good returns how many of the controls worked.
func (t *Tested) good() (n int) {
	for _, ok := range t.Worked {
		if ok {
			n++
		}
	}
	return n
}

// judge puts the lesson and the last drill together. The drill counts more:
// it was the real gadget, and the owner was watching.
func (d *Saved) judge() (verdict string, why []string) {
	t := d.Drill
	if t == nil {
		return d.Verdict, d.Why
	}
	if t.good() == 0 {
		for _, x := range []string{"connect", "stay"} {
			if t.Why[x] != "" {
				return learn.Unsure, []string{t.Why[x]}
			}
		}
		if len(t.Why) == 0 {
			return learn.Unsure, []string{"In the drill the gadget confirmed what Afterlife said, but you saw nothing happen."}
		}
		return learn.Unsure, []string{"In the drill the gadget did nothing of what Afterlife said."}
	}
	for _, c := range slices.Sorted(maps.Keys(t.Worked)) {
		if !t.Worked[c] {
			why = append(why, fmt.Sprintf("In the drill, changing the %s did not work.", c))
		}
	}
	if t.Why["stay"] != "" {
		why = append(why, t.Why["stay"])
	}
	if d.Verdict == learn.Partly {
		why = append(why, d.Why...)
	}
	if len(why) > 0 {
		return learn.Partly, why
	}
	return learn.Ready, nil
}

// Saw is the owner's answer after a drill: which controls really worked.
func (g *Gadget) Saw(worked map[string]bool) error {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	d := g.drill
	if d == nil || d.state != "asking" {
		return errors.New("there is no drill to answer for")
	}
	d.once.Do(d.quit)
	d.state = "finished"
	t := d.result(worked)
	g.saved.Drill = t
	if g.saved.Mode = relay.Standby; t.good() == 0 || d.was == relay.Local {
		g.saved.Mode = d.was
	}
	if t.Passed {
		if g.pack.Proof == nil {
			g.pack.Proof = &pack.Proof{}
		}
		g.pack.Proof.Drill = t.At.UTC().Format(time.DateOnly)
		if err := g.keepPack(); err != nil {
			g.h.o.Problem(err.Error())
		}
	}
	g.h.touch()
	return g.relay.SetMode(g.saved.Mode)
}

// Undrill stops a drill and gives the gadget back to its company.
func (g *Gadget) Undrill() error {
	g.h.mu.Lock()
	d := g.drill
	g.h.mu.Unlock()
	if d == nil {
		return errors.New("there is no drill going on")
	}
	d.stop()
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if d.state == "asking" {
		d.state = "failed"
		g.saved.Mode = d.was
		g.relay.SetMode(d.was)
	}
	g.drill = nil
	g.h.touch()
	return nil
}

// hunt is the search for the port a gadget uses.
type hunt struct {
	far  float64
	quit context.CancelFunc
	over chan struct{}
	once sync.Once
}

func (x *hunt) stop() {
	x.once.Do(x.quit)
	<-x.over
}

// Hunt looks for a port that Afterlife does not listen on yet.
func (g *Gadget) Hunt() error {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if !g.idle() {
		return ErrBusy
	}
	x := &hunt{over: make(chan struct{})}
	var ctx context.Context
	ctx, x.quit = context.WithCancel(g.h.ctx)
	g.hunt = x
	ip := g.saved.Address
	g.h.busy.Go(func() {
		defer close(x.over)
		port, err := g.h.relay.Hunt(ctx, ip, func(far float64) {
			g.h.mu.Lock()
			x.far = far
			g.h.mu.Unlock()
			g.h.changed()
		})
		g.h.mu.Lock()
		g.hunt = nil
		if err == nil {
			g.saved.Ports = append(g.saved.Ports, port)
		}
		g.h.mu.Unlock()
		if err == nil {
			g.h.relay.Open(port)
		} else if ctx.Err() == nil {
			g.live.Lock()
			g.add(Line{Kind: "hunted", Text: err.Error()})
			g.live.Unlock()
		}
		g.h.touch()
	})
	g.h.changed()
	return nil
}
