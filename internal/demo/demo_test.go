package demo

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/home"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

func eventually(t *testing.T, what string, limit time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("after %v still not: %s", limit, what)
		}
	}
}

// TestStory does everything a visitor of the demo would do, for every thing
// in the house.
func TestStory(t *testing.T) {
	for i, f := range furniture {
		if f.id == newcomer {
			continue
		}
		t.Run(f.label, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				story(t, i)
				time.Sleep(time.Minute) // for the companies to finish their last words
			})
		})
	}
}

func story(t *testing.T, which int) {
	time.Sleep(time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC).Sub(time.Now()))
	w, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	f := furniture[which]
	x := w.things[which]
	g, err := w.Home.Get(w.Home.View().Gadgets[which].ID)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "everything is online", time.Minute, func() bool {
		for _, x := range w.View().Things {
			if !x.Online {
				return false
			}
		}
		return true
	})
	if err := g.Teach(); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	if err := w.Teach(g.View().ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the lesson is over", 10*time.Minute, func() bool { l := g.View().Lesson; return l.State == "finished" || l.State == "failed" })
	v := g.View()
	t.Logf("the lesson took %v: %s %q, proof %+v", time.Since(began).Round(time.Second), v.Verdict, v.Why, v.Proof)
	if !x.firm.Spec.Rescuable() {
		if v.Verdict != "no" || v.Pack || v.Refused == "" {
			t.Errorf("the verdict on %s is %q %q: %+v", f.label, v.Verdict, v.Why, v)
			for _, l := range g.Lines(0) {
				t.Logf("%+v", l)
			}
			t.Logf("%+v", v.Lesson)
		}
		return
	}
	if v.Verdict != "ready" || len(v.Can) != len(x.firm.Spec.Controls()) || v.Proof.Right != v.Proof.Of || v.Proof.Of < 5 {
		t.Fatalf("the lesson led to %s %q, %v, %+v (%s)", v.Verdict, v.Why, v.Can, v.Proof, v.Lesson.Problem)
	}
	rehearse := func() map[string]bool {
		began := time.Now()
		if err := g.Drill(); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the drill is over", 10*time.Minute, func() bool { return g.View().Drill.State != "running" })
		d := g.View().Drill
		t.Logf("the drill took %v: %+v", time.Since(began).Round(time.Second), d.Trials)
		worked := map[string]bool{}
		for _, x := range d.Trials {
			if x.State != "done" {
				t.Errorf("the drill failed at %+v", x)
			}
			worked[x.Control] = true
		}
		return worked
	}
	// Whatever the gadget says, the owner has the last word.
	if err := func() error { rehearse(); return g.Saw(nil) }(); err != nil {
		t.Fatal(err)
	}
	if v = g.View(); v.Mode != relay.Watch || v.Tested.Passed || v.Verdict != "unsure" || len(v.Why) != 1 {
		t.Errorf("after a drill in which nothing was seen: %s, %s %q, %+v", v.Mode, v.Verdict, v.Why, v.Tested)
	}
	if can := g.View().Can; len(can) > 1 {
		worked := rehearse()
		worked[can[1]] = false
		if err := g.Saw(worked); err != nil {
			t.Fatal(err)
		}
		if v = g.View(); v.Mode != relay.Standby || v.Tested.Passed || v.Verdict != "partly" || len(v.Why) != 1 || v.Proof.Drill != "" {
			t.Errorf("after a drill without %s: %s, %s %q, %+v", can[1], v.Mode, v.Verdict, v.Why, v.Tested)
		}
		if err := g.SetMode(relay.Watch); err != nil {
			t.Fatal(err)
		}
	}
	worked := rehearse()
	// The owner forgets to say what they saw. The company gets its gadget back
	// after half an hour, and the question can still be answered.
	time.Sleep(29 * time.Minute)
	if v := g.View(); v.Charge != "afterlife" || !v.Online {
		t.Errorf("while waiting for an answer: %s in charge, online %v", v.Charge, v.Online)
	}
	time.Sleep(3 * time.Minute)
	if v := g.View(); v.Charge != "company" || !v.Online || v.Drill.State != "asking" || v.Mode != relay.Watch {
		t.Errorf("nobody answers: %s in charge, online %v, %s, %s", v.Charge, v.Online, v.Drill.State, v.Mode)
	}
	if err := g.Saw(worked); err != nil {
		t.Fatal(err)
	}
	if v = g.View(); v.Mode != relay.Standby || v.Tested == nil || !v.Tested.Passed || v.Proof.Drill == "" || v.Verdict != "ready" || len(v.Why) > 0 {
		t.Errorf("after the drill: %s, %s %q, %+v %+v", v.Mode, v.Verdict, v.Why, v.Tested, v.Proof)
	}
	eventually(t, "the company is back in charge", 2*time.Minute, func() bool { v := g.View(); return v.Charge == "company" && v.Online })

	// The company shuts down for good.
	if err := w.Power(f.brand, false); err != nil {
		t.Fatal(err)
	}
	if err := w.Tap(f.id, "power", "on"); err == nil {
		t.Error("the app of a dead company still works")
	}
	eventually(t, "Afterlife is in charge", 3*time.Minute, func() bool { v := g.View(); return v.Charge == "afterlife" && v.Online && v.Gone != nil })
	for _, control := range x.firm.Spec.Controls() {
		value := map[string]string{"power": "off", "brightness": "42", "temperature": "10", "color": "#12c456"}[control]
		if err := g.Set(control, value); err != nil {
			t.Fatal(err)
		}
		eventually(t, "it obeys Afterlife", time.Minute, func() bool {
			v := g.View()
			return pack.SameValue(control, w.State(f.id)[control], value) && pack.SameValue(control, v.Is[control], value) && v.Result[control] == "done"
		})
	}

	if f.brand != "Glowbert" {
		return
	}
	// The other lamp of this brand was bought second-hand after the end. Its
	// owner has nothing but the pack.
	s := w.Home.View().Strangers
	if len(s) != 1 || s[0].Match == nil || s[0].Match.From != f.label {
		t.Fatalf("the new lamp is not recognized: %+v", s)
	}
	n, err := w.Home.Add(home.Introduction{Name: "Hallway", Kind: "bulb", Address: s[0].Address})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Borrow(s[0].Match.Pack); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new lamp accepts Afterlife", 3*time.Minute, func() bool { v := n.View(); return v.Charge == "afterlife" && v.Online })
	if err := n.Set("color", "#ff00aa"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new lamp obeys", time.Minute, func() bool { return pack.SameValue("color", w.State(newcomer)["color"], "#ff00aa") })

	// And one day the company comes back.
	w.Power(f.brand, true)
	eventually(t, "the company is noticed again", 5*time.Minute, func() bool { v := g.View(); return v.Charge == "company" && v.Online && v.Gone == nil })
}
