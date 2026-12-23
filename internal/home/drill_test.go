package home

import (
	"slices"
	"testing"

	"github.com/Aujasyarajput18/afterlife/internal/learn"
)

func TestJudge(t *testing.T) {
	trials := func(states ...string) []Trial { // connect, power off, power on, brightness, stay
		do := []Trial{{Do: "connect"}, {Do: "set", Control: "power"}, {Do: "set", Control: "power"}, {Do: "set", Control: "brightness"}, {Do: "stay"}}
		for i, s := range states {
			if do[i].State = s; s == "failed" {
				do[i].Why = "why " + do[i].Do
			}
		}
		return do
	}
	all := map[string]bool{"power": true, "brightness": true}
	learned := []string{"the color is a riddle"}
	for name, x := range map[string]struct {
		lesson  string
		trials  []Trial
		saw     map[string]bool
		passed  bool
		good    int
		verdict string
		why     []string
	}{
		"no drill yet":             {lesson: learn.Partly, verdict: learn.Partly, why: learned},
		"everything works":         {lesson: learn.Ready, trials: trials("done", "done", "done", "done", "done"), saw: all, passed: true, good: 2, verdict: learn.Ready},
		"it was a riddle, no more": {lesson: learn.Unsure, trials: trials("done", "done", "done", "done", "done"), saw: all, passed: true, good: 2, verdict: learn.Ready},
		"the color stays a riddle": {lesson: learn.Partly, trials: trials("done", "done", "done", "done", "done"), saw: all, passed: true, good: 2, verdict: learn.Partly, why: learned},
		"it lied about brightness": {lesson: learn.Ready, trials: trials("done", "done", "done", "done", "done"), saw: map[string]bool{"power": true}, good: 1, verdict: learn.Partly, why: []string{"In the drill, changing the brightness did not work."}},
		"it lied about everything": {lesson: learn.Ready, trials: trials("done", "done", "done", "done", "done"), verdict: learn.Unsure, why: []string{"In the drill the gadget confirmed what Afterlife said, but you saw nothing happen."}},
		"only off, never on":       {lesson: learn.Partly, trials: trials("done", "done", "failed", "done", "done"), saw: all, good: 1, verdict: learn.Partly, why: []string{"In the drill, changing the power did not work.", learned[0]}},
		"only on, never off":       {lesson: learn.Ready, trials: trials("done", "failed", "done", "done", "done"), saw: all, good: 1, verdict: learn.Partly, why: []string{"In the drill, changing the power did not work."}},
		"it does not stay":         {lesson: learn.Ready, trials: trials("done", "done", "done", "done", "failed"), saw: all, good: 2, verdict: learn.Partly, why: []string{"why stay"}},
		"it does not even come":    {lesson: learn.Ready, trials: trials("failed"), verdict: learn.Unsure, why: []string{"why connect"}},
		"it does nothing":          {lesson: learn.Ready, trials: trials("done", "failed", "failed", "failed", "done"), verdict: learn.Unsure, why: []string{"In the drill the gadget did nothing of what Afterlife said."}},
	} {
		t.Run(name, func(t *testing.T) {
			s := &Saved{Verdict: x.lesson, Why: learned}
			if x.trials != nil {
				s.Drill = (&drill{trials: x.trials}).result(x.saw)
				if s.Drill.Passed != x.passed || s.Drill.good() != x.good {
					t.Errorf("passed %v, %d work: %+v", s.Drill.Passed, s.Drill.good(), s.Drill)
				}
			}
			if verdict, why := s.judge(); verdict != x.verdict || !slices.Equal(why, x.why) {
				t.Errorf("%s %q, should be %s %q", verdict, why, x.verdict, x.why)
			}
		})
	}
}
