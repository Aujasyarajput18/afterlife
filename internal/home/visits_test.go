package home

import (
	"slices"
	"testing"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pretend"
)

// TestStaysConnected has a lamp that keeps its line open. When it connects
// again during a lesson, somebody has unplugged it, however quickly its owner
// goes through the steps.
func TestStaysConnected(t *testing.T) {
	onOtherStreet(t, "Glowbert", func(*pretend.Spec) {}, func(st *street) {
		st.unplug()
		time.Sleep(time.Second)
		st.plugIn()
		time.Sleep(10 * time.Second)
		if err := st.gadget.Teach(); err != nil {
			t.Fatal(err)
		}
		replugs := 0
		for began := time.Now(); ; time.Sleep(500 * time.Millisecond) {
			l := st.gadget.View().Lesson
			if l == nil || l.State != "running" {
				break
			}
			if time.Since(began) > time.Hour {
				t.Fatalf("the lesson is stuck: %+v", l)
			}
			switch s := l.Steps[l.At]; s.Do {
			case "set":
				if err := st.gadget.Did(l.At, "", true); err != nil {
					t.Fatal(err)
				}
			case "replug":
				replugs++
				if l.Manual {
					t.Fatalf("step %d: it does not trust its own eyes", l.At)
				}
				st.unplug()
				time.Sleep(time.Second)
				st.plugIn()
				for at := l.At; at == l.At; time.Sleep(500 * time.Millisecond) {
					if l = st.gadget.View().Lesson; time.Since(began) > time.Hour {
						t.Fatal("the lamp is back, and nobody has noticed")
					}
				}
			}
		}
		if replugs < 2 {
			t.Errorf("it was unplugged %d times", replugs)
		}
	})
}

// TestHangsUp has a plug that asks its company again and again, and hangs up
// after every answer. Most of the time it is not connected to anybody, and
// that is no reason to worry anybody.
func TestHangsUp(t *testing.T) {
	for _, every := range []time.Duration{2 * time.Second, 10 * time.Second, 45 * time.Second} {
		t.Run(every.String(), func(t *testing.T) {
			t.Parallel()
			onOtherStreet(t, "Plonk", func(s *pretend.Spec) {
				s.Every = every
				s.Shuffle |= 1 << 4 // a new connection for every question
			}, func(st *street) {
				calm := func(when string, long time.Duration) {
					t.Helper()
					for began := time.Now(); time.Since(began) < long; time.Sleep(100 * time.Millisecond) {
						if v := st.gadget.View(); !v.Online {
							t.Fatalf("%s: after %v it seems to be gone", when, time.Since(began))
						}
					}
				}
				st.standBy()
				time.Sleep(2 * every)
				calm("with its company", 5*time.Minute)

				if err := st.gadget.Drill(); err != nil {
					t.Fatal(err)
				}
				for began := time.Now(); st.gadget.View().Drill.State == "running"; time.Sleep(time.Second) {
					if time.Since(began) > time.Hour {
						t.Fatal("the drill never ends")
					}
				}
				d := st.gadget.View().Drill
				if d.State != "asking" || slices.ContainsFunc(d.Trials, func(x Trial) bool { return x.State != "done" }) {
					t.Fatalf("the drill: %+v", d)
				}
				if err := st.gadget.Saw(map[string]bool{"power": true}); err != nil {
					t.Fatal(err)
				}
				st.expect("company", 2*time.Minute)

				// In a lesson, it has to be unplugged. It must not look as if that
				// had happened just because it connects again.
				if err := st.gadget.Teach(); err != nil {
					t.Fatal(err)
				}
				for {
					time.Sleep(500 * time.Millisecond)
					l := st.gadget.View().Lesson
					if l == nil || l.State != "running" {
						t.Fatalf("the lesson: %+v", l)
					}
					if l.Steps[l.At].Do == "replug" {
						time.Sleep(3 * time.Minute)
						if now := st.gadget.View().Lesson; now.At != l.At || !now.Manual {
							t.Fatal("nobody unplugged it, but the lesson went on")
						}
						break
					}
					if l.Steps[l.At].Do == "set" {
						if err := st.gadget.Did(l.At, "", true); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := st.gadget.Cancel(); err != nil {
					t.Fatal(err)
				}
				st.standBy()

				st.vanish()
				st.expect("afterlife", 5*time.Minute)
				time.Sleep(2 * every)
				calm("with Afterlife", 5*time.Minute)

				st.unplug()
				time.Sleep(3 * every)
				if st.gadget.View().Online {
					t.Error("it is unplugged, and nobody has noticed")
				}
				st.plugIn()
				st.expect("afterlife", time.Minute+every)
			})
		})
	}
}
