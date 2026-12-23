package relay

import (
	"slices"
	"time"
)

// visits is the rhythm of a gadget that asks its company again and again.
// Many of those hang up after every answer, so whether they are connected at
// this very moment says nothing about how they are.
type visits struct {
	last  time.Time        // when it last asked for something
	gaps  [3]time.Duration // between the latest questions
	local bool             // Afterlife answered
}

func (v *visits) note(now time.Time, local bool) {
	gap := now.Sub(v.last)
	if v.local != local || gap > 5*time.Minute { // that was another life
		*v = visits{last: now, local: local}
		return
	}
	if v.last = now; gap > 200*time.Millisecond { // otherwise it is still the same question
		v.gaps = [3]time.Duration{gap, v.gaps[0], v.gaps[1]}
	}
}

// here reports whether the gadget is not overdue yet.
func (v *visits) here(now time.Time) bool {
	return now.Sub(v.last) < 2*slices.Max(v.gaps[:])+2*time.Second
}

// visiting reports whether a gadget is around that has no lasting connection.
// g.mu is held.
func (g *Gadget) visiting() bool {
	if g.pack == nil || g.mode == Local && !g.visits.local {
		return false
	}
	for _, s := range g.pack.Servers {
		if s.Speaks != "http" {
			return false
		}
	}
	return g.visits.here(time.Now())
}
