package home

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// Step is one thing the owner is asked to do in a lesson.
type Step struct {
	Do      string `json:"do"` // hello, replug, set or wait
	Control string `json:"control,omitempty"`
	Value   string `json:"value,omitempty"`
	Test    bool   `json:"test,omitempty"`  // it is part of the hidden test
	Again   bool   `json:"again,omitempty"` // something is still not clear
	State   string `json:"state,omitempty"` // done or skipped
}

// plan is a whole lesson: a first round that shows every control several
// times, and a second one that is mostly kept back to test the pack.
func plan(controls []string) []Step {
	var first, second []Step
	for _, c := range controls {
		show, test := learn.Values(c)
		for _, v := range show {
			first = append(first, Step{Do: "set", Control: c, Value: v})
		}
		for _, v := range test {
			second = append(second, Step{Do: "set", Control: c, Value: v, Test: true})
		}
	}
	// Mixed, but the values of one control stay in order: switching something
	// on that is on already teaches nothing.
	rand.Shuffle(len(second), func(i, j int) { second[i], second[j] = second[j], second[i] })
	next := map[string]int{}
	for i := range second {
		c := second[i].Control
		_, test := learn.Values(c)
		second[i].Value = test[next[c]]
		next[c]++
	}
	out := []Step{{Do: "hello"}}
	for i, s := range first {
		if i > 0 && (i == len(first)/3 || i == len(first)*2/3) {
			out = append(out, Step{Do: "replug"})
		}
		out = append(out, s)
	}
	out = append(out, Step{Do: "wait"})
	for i, s := range second {
		if i == len(second)/2 {
			out = append(out, Step{Do: "replug", Test: true})
		}
		out = append(out, s)
	}
	return append(out, Step{Do: "wait", Test: true})
}

// lesson is the owner teaching Afterlife. Guarded by h.mu.
type lesson struct {
	steps    []Step
	at       int
	since    time.Time // when the current step was shown
	rec      *record.Recorder
	disk     *os.File
	manual   bool     // the owner has to say when the gadget is back
	known    []string // controls that are understood so far
	deaf     bool     // the company has not given a single order so far
	studying bool
	rounds   int    // how often it went on because something was not clear
	early    bool   // the owner has had enough
	state    string // running, learning, finished or failed
	problem  string
	was      relay.Mode
	refused  atomic.Bool // the gadget hung up when it saw Afterlife's certificate
	quit     context.CancelFunc
	over     chan struct{}
	once     sync.Once
}

func (l *lesson) running() bool { return l.state == "running" || l.state == "learning" }

func (l *lesson) stop() {
	l.once.Do(l.quit)
	<-l.over
}

// Teach starts a lesson. While it lasts, the company is in charge and
// everything that is said is written down.
func (g *Gadget) Teach() error {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if !g.idle() {
		return ErrBusy
	}
	if s := g.relay.Status(); !s.Gone.IsZero() || g.saved.Parted {
		return errors.New("its company is out of reach, so there is nothing to learn from right now")
	}
	l := &lesson{steps: plan(g.saved.Controls), state: "running", since: time.Now(), was: g.saved.Mode, over: make(chan struct{})}
	var err error
	if g.h.o.Dir != "" {
		name := g.h.path(g.saved.ID, lessonPart)
		if err := makeDir(g.h.path(g.saved.ID, "")); err != nil {
			return err
		}
		if l.disk, err = os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err != nil {
			return err
		}
		l.rec, err = record.NewRecorder(g.saved.product(nil), l.disk)
	} else {
		l.rec, err = record.NewRecorder(g.saved.product(nil), nil)
	}
	if err != nil {
		return err
	}
	l.rec.Watch(func(e record.Event) {
		if e.Kind == record.Refused {
			l.refused.Store(true)
		}
	})
	if err := g.relay.SetMode(relay.Watch); err != nil {
		return err
	}
	var ctx context.Context
	ctx, l.quit = context.WithCancel(g.h.ctx)
	g.lesson = l
	g.relay.Record(l.rec)
	g.h.busy.Go(func() { g.attend(ctx, l) })
	g.h.changed()
	return nil
}

// attend moves a lesson on when the next step is up to the gadget or the
// clock rather than the owner.
func (g *Gadget) attend(ctx context.Context, l *lesson) {
	defer close(l.over)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			g.end(l, "")
			return
		case now := <-tick.C:
			g.h.mu.Lock()
			if state := l.state; state != "running" {
				g.h.mu.Unlock()
				if state == "learning" && !g.conclude(l) {
					continue
				}
				return
			}
			g.live.Lock()
			heard := g.heard
			i := slices.IndexFunc(g.joins, func(j join) bool { return j.at.After(l.since) })
			back := i >= 0 && heard.After(g.joins[i].at) && now.Sub(g.joins[i].at) > 3*time.Second
			g.live.Unlock()
			switch s := l.steps[l.at]; {
			case l.refused.Load() && l.at == 0 && heard.Before(l.since):
				l.state = "learning" // it hangs up on everyone but its company
			case s.Do == "hello" && back, s.Do == "replug" && back && !l.manual, s.Do == "wait" && now.Sub(l.since) > g.quiet(s):
				g.advance(l, "done")
			}
			g.h.mu.Unlock()
		}
	}
}

func (g *Gadget) quiet(s Step) time.Duration {
	if s.Test {
		return g.h.o.Quiet / 2
	}
	return g.h.o.Quiet
}

// advance goes to the next step. h.mu is held.
func (g *Gadget) advance(l *lesson, state string) {
	was, began := l.steps[l.at].Do, l.since
	l.steps[l.at].State = state
	if l.at++; l.at >= len(l.steps) {
		l.state = "learning"
	}
	l.since = time.Now()
	// Some gadgets connect again and again anyway; that says nothing about
	// whether somebody has unplugged them.
	l.manual = false
	often := map[string]int{}
	g.live.Lock()
	for i := range g.joins {
		j := &g.joins[i]
		if (was == "hello" || was == "replug") && j.at.After(began) {
			j.expected = true
		}
		if !j.expected && l.since.Sub(j.at) < 5*time.Minute {
			often[j.door]++
			l.manual = l.manual || often[j.door] > 1
		}
	}
	g.live.Unlock()
	g.h.changed()
}

// Did is the owner saying that a step is done. value is what they really
// chose, if it is not what they were asked for.
func (g *Gadget) Did(step int, value string, skip bool) error {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	l := g.lesson
	if l == nil || l.state != "running" {
		return errors.New("there is no lesson going on")
	}
	if step != l.at {
		return nil // clicked twice
	}
	s := &l.steps[l.at]
	switch s.Do {
	case "wait":
		return errors.New("please wait: what the gadget does by itself is part of the lesson")
	case "hello":
		return errors.New("without the gadget there is nothing to learn; unplug it and plug it back in")
	}
	if skip {
		g.advance(l, "skipped")
		return nil
	}
	if s.Do == "set" {
		if value != "" {
			if !pack.Valid(s.Control, value) {
				return fmt.Errorf("%s cannot be %q", s.Control, value)
			}
			s.Value = value
		}
		l.rec.Mark(s.Control, s.Value, l.since)
		if !l.studying {
			l.studying = true
			r, name, kind := l.rec.Recording(), g.saved.product(nil), g.saved.Kind
			g.h.busy.Go(func() { g.study(l, r, name, kind) })
		}
	}
	g.advance(l, "done")
	return nil
}

// study finds out what is understood already, to show it during the lesson.
func (g *Gadget) study(l *lesson, r *record.Recording, name, kind string) {
	var known []string
	deaf := false
	if res, err := learn.Learn(r, name, kind); err == nil {
		if res.Pack != nil {
			known = res.Pack.Can()
		}
		deaf = res.Deaf()
	}
	g.h.mu.Lock()
	l.known, l.deaf, l.studying = known, deaf, false
	g.h.mu.Unlock()
	g.h.changed()
}

// Finish ends a lesson early and learns from what there is.
func (g *Gadget) Finish() error {
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	l := g.lesson
	if l == nil || l.state != "running" {
		return errors.New("there is no lesson going on")
	}
	l.state, l.early = "learning", true
	g.h.changed()
	return nil
}

// Cancel ends a lesson and throws the recording away.
func (g *Gadget) Cancel() error {
	g.h.mu.Lock()
	l := g.lesson
	g.h.mu.Unlock()
	if l == nil {
		return errors.New("there is no lesson going on")
	}
	l.stop()
	g.h.mu.Lock()
	if g.lesson == l && l.state == "failed" && l.problem == "" {
		g.lesson = nil
	}
	g.h.mu.Unlock()
	g.h.changed()
	return nil
}

// end puts everything back after a lesson that led to nothing.
func (g *Gadget) end(l *lesson, problem string) {
	g.relay.Record(nil)
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if l.disk != nil {
		l.disk.Close()
		os.Remove(l.disk.Name())
	}
	l.state, l.problem = "failed", problem
	g.relay.SetMode(l.was)
	g.h.changed()
}

// repeat lets a lesson go on if it did not make everything clear.
func (g *Gadget) repeat(l *lesson, res *learn.Result) bool {
	again := res.Again()
	if len(again) == 0 || l.early || l.rounds == learn.Rounds {
		return false
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	for _, c := range again {
		for _, v := range learn.More(c, l.rounds) {
			l.steps = append(l.steps, Step{Do: "set", Control: c, Value: v, Again: true})
		}
	}
	l.steps = append(l.steps, Step{Do: "wait", Test: true, Again: true})
	l.rounds++
	l.deaf = res.Deaf()
	l.state, l.since = "running", time.Now()
	g.h.changed()
	return true
}

// conclude makes a rescue pack out of a lesson. It returns false if the lesson
// has to go on for that.
func (g *Gadget) conclude(l *lesson) bool {
	r := l.rec.Recording()
	g.h.mu.Lock()
	name, kind := g.saved.product(nil), g.saved.Kind
	g.h.mu.Unlock()
	res, exam, err := learn.Prove(r, name, kind, time.Now())
	if res != nil && g.repeat(l, res) {
		return false
	}
	g.relay.Record(nil)
	if err != nil && !errors.Is(err, learn.ErrNoExam) {
		problem := "Afterlife could not learn from this lesson: " + err.Error() + "."
		if errors.Is(err, learn.ErrTooLittle) {
			problem = "The gadget said next to nothing during the lesson. Does it really ask this computer for names?"
		}
		g.end(l, problem)
		return true
	}
	g.h.mu.Lock()
	had := g.pack != nil
	g.h.mu.Unlock()
	if res.Pack == nil && had {
		g.end(l, "Afterlife understood less than last time, so it keeps what it knew. "+strings.Join(res.Why, " "))
		return true
	}
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	if l.disk != nil {
		l.disk.Close()
		if err := os.Rename(l.disk.Name(), g.h.path(g.saved.ID, lessonFile)); err != nil {
			g.h.o.Problem(err.Error())
		}
	}
	g.recording, g.exam = r, exam
	g.saved.Verdict, g.saved.Why, g.saved.Notes = res.Verdict, res.Why, res.Notes
	l.state = "finished"
	if res.Pack != nil {
		about := &res.Pack.Gadget
		about.Name, about.Brand, about.Model = g.saved.product(res.Pack), g.saved.Brand, g.saved.Model
		if err := g.adopt(res.Pack, "lesson"); err != nil {
			l.state, l.problem = "failed", err.Error()
		}
	}
	g.saved.Mode, g.saved.Parted = relay.Watch, false // until the drill has shown that it works
	g.relay.SetMode(relay.Watch)
	l.known = nil
	if g.pack != nil {
		l.known = slices.Clone(g.pack.Can())
	}
	g.h.touch()
	return true
}
