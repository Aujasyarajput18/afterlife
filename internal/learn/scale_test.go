package learn

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestUnlikely has owners who often miss the value they were asked for. Still,
// the numbers of the company have to give its scale away.
func TestUnlikely(t *testing.T) {
	dice := rand.New(rand.NewPCG(3, 3))
	const rounds = 400
	found := 0
	for range rounds {
		scale, cut := scales[dice.IntN(len(scales))], dice.IntN(2) == 1
		low, width := float64(scale[0]), float64(scale[1]-scale[0])
		var xs, ys []float64
		for _, asked := range []int{10, 100, 50, 75, 30, 85} {
			percent := min(100, max(0, asked+dice.IntN(7)-3))
			if dice.IntN(4) == 0 {
				percent = dice.IntN(101)
			}
			y := low + width*float64(percent)/100
			if cut {
				y = math.Floor(y + 1e-9)
			} else {
				y = math.Round(y)
			}
			xs, ys = append(xs, float64(asked)/100), append(ys, y)
		}
		if share := whole(scale, ys); share < 1 {
			t.Errorf("%v (cut off: %v): only %.2f of %v stand for a whole percentage", scale, cut, share, ys)
		}
		best := scales[0]
		for _, s := range scales {
			if unlikely(s, xs, ys) < unlikely(best, xs, ys) {
				best = s
			}
		}
		off := 0.0 // the true scale and the best one can be nearly the same
		for _, at := range []float64{0, 0.5, 1} {
			a, b := low+width*at, float64(best[0])+float64(best[1]-best[0])*at
			off = max(off, math.Abs(a-b)/math.Abs(width))
		}
		if off <= 0.04 {
			found++
		}
	}
	if found < rounds*97/100 {
		t.Errorf("the right scale was found for %d of %d owners", found, rounds)
	}
}
