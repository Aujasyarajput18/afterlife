package learn

import (
	"slices"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// What a lesson asks the owner to choose in the company's app: a first round
// that shows a control from all sides, and a second one to be tested on.
var lessons = map[string][2][]string{
	"power":       {{"on", "off", "on", "off", "on"}, {"off", "on"}},
	"brightness":  {{"10", "100", "50", "75"}, {"30", "85"}},
	"temperature": {{"0", "100", "50"}, {"25"}},
	"color":       {{"#ff0000", "#00ff00", "#0000ff", "#ffffff"}, {"#ff8000", "#ff80ff"}}, // the last one is pale, to tell how pale from how bright
}

// Values returns both rounds for one control.
func Values(control string) (first, second []string) {
	return lessons[control][0], lessons[control][1]
}

// Rounds is how often a lesson goes on when something is still not clear.
const Rounds = 2

// Again lists the controls that are worth a few more tries, because the
// recording does not make clear how they work.
func (r *Result) Again() []string {
	if r.hopeless {
		return nil
	}
	again := slices.Clone(r.missing)
	for _, c := range r.shaky {
		if !slices.Contains(again, c) {
			again = append(again, c)
		}
	}
	// If the owner made mistakes, they can also hide how the gadget says
	// whether it is on. And if every order came alone, nobody knows how the
	// next one looks.
	if r.Pack != nil && slices.Contains(r.Pack.Can(), "power") && !slices.Contains(again, "power") && (r.alone || r.messy && !reported(r.Pack, "power")) {
		again = append(again, "power")
	}
	return again
}

// alone reports whether every order was the only one on its connection. The
// company may number them, and then it can't be seen: they are all number one.
func (s *story) alone() bool {
	orders := map[*talk]int{}
	for _, m := range s.msgs {
		if m.Dir == wire.Down && m.cause != nil && m.Type != "response" {
			if orders[m.talk]++; orders[m.talk] > 1 {
				return false
			}
		}
	}
	return len(orders) > 0
}

// Deaf reports whether the owner should be told that nothing of what they do
// is heard. In the first few steps, orders can be too rare to recognize them,
// but not to notice that something was said.
func (r *Result) Deaf() bool {
	return r.Verdict == Nothing && (r.tries >= 5 || r.tries >= 3 && !r.spoke)
}

// spoke reports whether the company said something by itself, not in answer to
// the gadget, most of the times the owner did something.
func (s *story) spoke() bool {
	last := map[*talk]time.Time{} // when the gadget last said something
	at, times, tries := map[*mark]bool{}, 0, 0
	for _, m := range s.msgs {
		if m.Dir == wire.Up {
			last[m.talk] = m.At
			continue
		}
		if m.Housekeeping() || m.At.Sub(last[m.talk]) < time.Second {
			continue
		}
		for _, k := range s.marks {
			if !m.At.Before(k.from) && !m.At.After(k.to) {
				at[k] = true
			}
		}
	}
	for _, k := range s.marks {
		if k.control != "button" {
			if tries++; at[k] {
				times++
			}
		}
	}
	return times*2 > tries
}

// More lists what to ask for then.
func More(control string, round int) []string {
	switch control {
	case "power":
		return []string{"off", "on", "off", "on"}
	case "color":
		return lessons[control][0]
	case "brightness", "temperature":
		return [][]string{{"20", "90", "60", "40"}, {"80", "10", "35", "65"}}[round%2]
	}
	return nil
}

// reported reports whether the gadget ever says what a control is set to.
func reported(p *pack.Pack, control string) bool {
	return slices.ContainsFunc(p.Says, func(s *pack.Say) bool {
		return slices.ContainsFunc(s.Reports, func(r pack.Report) bool { return r.Control == control })
	})
}
