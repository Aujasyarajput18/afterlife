package home

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// learn goes through a lesson like an owner does. choose says what they pick
// in the company's app. If it says nothing, they only claim to have done it.
func (st *street) learn(choose func(at int, s Step) string) *LessonView {
	st.t.Helper()
	st.expect("company", time.Minute)
	if err := st.gadget.Teach(); err != nil {
		st.t.Fatal(err)
	}
	unplugged := -1
	r := rand.New(rand.NewPCG(5, 5)) // people are not clocks
	pause := func(from, to float64) {
		time.Sleep(time.Duration((from + r.Float64()*(to-from)) * float64(time.Second)))
	}
	for range 10_000 {
		time.Sleep(500 * time.Millisecond)
		l := st.gadget.View().Lesson
		switch {
		case l == nil || l.State == "finished" || l.State == "failed":
			return l
		case l.State == "learning":
			continue
		}
		switch s := l.Steps[l.At]; {
		case s.Do == "replug" && unplugged != l.At:
			unplugged = l.At
			time.Sleep(time.Second)
			st.thing.Replug()
		case s.Do == "replug" && l.Manual && st.thing.Online(), s.Do == "set":
			if s.Do == "set" {
				pause(0.5, 3)
				if v := choose(l.At, s); v != "" {
					if err := st.firm.Set(st.thing.ID, s.Control, v); err != nil {
						st.t.Fatal(err)
					}
					pause(2, 6)
				}
			}
			err := st.gadget.Did(l.At, "", false)
			if now := st.gadget.View().Lesson; err != nil && now != nil && now.State == "running" {
				st.t.Fatal(err)
			}
		}
	}
	st.t.Fatalf("the lesson never ends: %+v", st.gadget.View().Lesson)
	return nil
}

func again(l *LessonView) (n int) {
	for _, s := range l.Steps {
		if s.Again {
			n++
		}
	}
	return n
}

// TestAbsentMinded has an owner who says "done" to everything and does
// nothing, until Afterlife asks again.
func TestAbsentMinded(t *testing.T) {
	for _, brand := range brands {
		t.Run(brand, func(t *testing.T) {
			t.Parallel()
			onStreet(t, brand, func(st *street) {
				l := st.learn(func(_ int, s Step) string {
					if s.Again {
						return s.Value
					}
					return ""
				})
				v := st.gadget.View()
				t.Logf("%d extra steps, then %s %v %q", again(l), v.Verdict, v.Can, v.Why)
				if l.State != "finished" || again(l) == 0 || len(v.Can) != len(st.firm.Spec.Controls()) {
					t.Errorf("the lesson is %s (%s), with %d extra steps. It understood %v: %s %q", l.State, l.Problem, again(l), v.Can, v.Verdict, v.Why)
				}
				if !slices.ContainsFunc(v.Notes, func(s string) bool { return strings.Contains(s, "had no effect") }) {
					t.Errorf("nobody mentions the steps without an effect: %q", v.Notes)
				}
				if got := st.gadget.relay.Status(); got.Local || v.Mode != relay.Watch {
					t.Errorf("after the lesson, the company is not in charge: %s", v.Mode)
				}
			})
		})
	}
}

// TestNobodyThere has an owner who does nothing at all. The lesson has to end
// some time, and must not pretend that it understood anything.
func TestNobodyThere(t *testing.T) {
	onStreet(t, "Tinwatt", func(st *street) {
		l := st.learn(func(int, Step) string { return "" })
		v := st.gadget.View()
		rounds := 0
		for i, s := range l.Steps {
			if s.Again && !l.Steps[i-1].Again || s.Again && l.Steps[i-1].Do == "wait" {
				rounds++
			}
		}
		if l.State != "finished" || rounds != learn.Rounds || v.Verdict != "nothing" || v.Pack || len(v.Can) > 0 {
			t.Errorf("a lesson without an owner is %s after %d more rounds: %s, %v, %q", l.State, rounds, v.Verdict, v.Can, v.Why)
		}
		st.works("company")
	})
}

// TestSameWiFi has an app that talks to the gadget directly, past the company,
// for as long as the phone is in the same Wi-Fi. Afterlife hears nothing of
// that. It has to say so soon enough for the lesson to be saved.
func TestSameWiFi(t *testing.T) {
	for _, brand := range brands {
		for _, listens := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s %v", brand, listens), func(t *testing.T) {
				t.Parallel()
				onStreet(t, brand, func(st *street) {
					told := 0
					l := st.learn(func(at int, s Step) string {
						if st.gadget.View().Lesson.Deaf {
							if told == 0 {
								told = at
							}
							if listens {
								return s.Value
							}
						} else if told > 0 && listens {
							return s.Value
						}
						st.thing.Tell(s.Control, s.Value)
						time.Sleep(3 * time.Second)
						return ""
					})
					v := st.gadget.View()
					t.Logf("told at step %d of %d, then %s %v %q", told, len(l.Steps), v.Verdict, v.Can, v.Why)
					if told == 0 || told > 8 {
						t.Errorf("it says that it hears nothing at step %d", told)
					}
					if listens && (l.State != "finished" || l.Deaf || len(v.Can) != len(st.firm.Spec.Controls())) {
						t.Errorf("the lesson was not saved: %s (%s), %s %v %q", l.State, l.Problem, v.Verdict, v.Can, v.Why)
					}
					if !listens && (v.Verdict != "nothing" || v.Pack || len(v.Why) != 1 || !strings.Contains(v.Why[0], "Wi-Fi")) {
						t.Errorf("it heard nothing, and says: %s %v %q", v.Verdict, v.Can, v.Why)
					}
					st.works("company")
				})
			})
		}
	}
}

// TestAttentive has careful owners. Nobody may tell them that they can't be
// heard.
func TestAttentive(t *testing.T) {
	for _, brand := range brands {
		t.Run(brand, func(t *testing.T) {
			t.Parallel()
			onStreet(t, brand, func(st *street) {
				l := st.learn(func(at int, s Step) string {
					if st.gadget.View().Lesson.Deaf {
						t.Errorf("step %d: it does not hear the company", at)
					}
					return s.Value
				})
				if v := st.gadget.View(); l.State != "finished" || v.Verdict != "ready" {
					t.Errorf("the lesson is %s: %s %q", l.State, v.Verdict, v.Why)
				}
			})
		})
	}
}

// TestEnough has an owner who loses patience.
func TestEnough(t *testing.T) {
	onStreet(t, "Glowbert", func(st *street) {
		l := st.learn(func(_ int, s Step) string {
			if s.Control == "power" {
				return s.Value
			}
			if s.Test {
				st.gadget.Finish()
			}
			return ""
		})
		v := st.gadget.View()
		if l.State != "finished" || again(l) > 0 {
			t.Errorf("the lesson is %s and goes on for %d more steps", l.State, again(l))
		}
		if v.Verdict != "partly" || !slices.Equal(v.Can, []string{"power"}) {
			t.Errorf("it understood %v: %s %q", v.Can, v.Verdict, v.Why)
		}
		if st.gadget.Finish() == nil || st.gadget.Did(3, "", false) == nil {
			t.Error("a lesson that is over can still be changed")
		}
	})
}

// TestWrongAnswers tells the lesson things that make no sense.
func TestWrongAnswers(t *testing.T) {
	onStreet(t, "Glowbert", func(st *street) {
		bad := map[string][]string{
			"power": {"maybe", "ON", "1"}, "brightness": {"101", "-1", "half", "50%", "1e1"},
			"temperature": {"warm", "3000"}, "color": {"purple", "#fff", "#12345g", "ff0000"},
		}
		tried := map[string]bool{}
		st.learn(func(at int, s Step) string {
			if !tried[s.Control] {
				tried[s.Control] = true
				for _, v := range bad[s.Control] {
					if err := st.gadget.Did(at, v, false); err == nil || !strings.Contains(err.Error(), v) {
						t.Errorf("the owner says that %s was %q: %v", s.Control, v, err)
					}
				}
				for _, x := range []int{at - 1, at + 1, -1, 1000} { // clicked twice, or made up
					if err := st.gadget.Did(x, "", false); err != nil {
						t.Error(err)
					}
				}
				if l := st.gadget.View().Lesson; l.At != at || l.Steps[at].Value != s.Value {
					t.Errorf("step %d became %d, %+v", at, l.At, l.Steps[at])
				}
			}
			return s.Value
		})
		if v := st.gadget.View(); v.Verdict != "ready" || len(v.Can) != len(st.firm.Spec.Controls()) {
			t.Errorf("after some wrong answers: %s %v %q", v.Verdict, v.Can, v.Why)
		}
	})
}

// TestStoppedLesson leaves everything as it was.
func TestStoppedLesson(t *testing.T) {
	onStreet(t, "Lumpkin", func(st *street) {
		st.standBy()
		if v := st.gadget.View(); v.Mode != relay.Standby {
			t.Fatalf("it starts with %s", v.Mode)
		}
		st.learn(func(at int, s Step) string {
			if at > 3 {
				if err := st.gadget.Teach(); err != ErrBusy {
					t.Errorf("two lessons at once: %v", err)
				}
				if err := st.gadget.Cancel(); err != nil {
					t.Error(err)
				}
				return ""
			}
			return s.Value
		})
		v := st.gadget.View()
		if v.Lesson != nil || v.Mode != relay.Standby || !v.Pack || v.From != "library" || v.Lessons {
			t.Errorf("after a lesson that was stopped: %+v", v)
		}
		left, _ := filepath.Glob(filepath.Join(st.dir, "*", "*lesson*"))
		more, _ := filepath.Glob(filepath.Join(st.dir, "*", "*", "*lesson*"))
		for _, name := range append(left, more...) {
			if x, err := os.Stat(name); err == nil && !x.IsDir() {
				t.Errorf("%s is left over", name)
			}
		}
		st.works("company")
	})
}
