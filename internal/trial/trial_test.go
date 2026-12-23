package trial

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
)

var (
	from      = flag.Uint64("from", 0, "first company")
	companies = flag.Int("companies", 100, "how many companies")
	show      = flag.Int("show", 12, "how many failures to print")
	seed      = flag.Int64("seed", -1, "look closely at this one company")
	save      = flag.String("save", "", "keep the recordings of failures in this folder")
	full      = flag.Bool("full", false, "show the whole log of a single company")
	only      = flag.String("only", "", "just these companies, separated by commas")
)

func init() {
	flag.StringVar(&End, "end", "", "how all companies end: "+strings.Join(pretend.Ends, ", "))
	flag.BoolVar(&Clumsy, "clumsy", false, "owners make mistakes while they teach")
	flag.BoolVar(&Past, "past", false, "the apps talk to the gadgets directly while they are taught")
	flag.DurationVar(&Calm, "calm", 0, "how long companies work after they came back")
}

// TestHeard has careful owners. During their lesson, hardly anybody may be
// told that Afterlife can't hear what they do.
func TestHeard(t *testing.T) {
	var mu sync.Mutex
	firms, warned := 0, 0
	t.Run("lessons", func(t *testing.T) {
		for i := range uint64(*companies) {
			s := pretend.Invent(*from + i)
			if !s.Rescuable() {
				continue
			}
			t.Run(fmt.Sprint(s.Seed), func(t *testing.T) {
				t.Parallel()
				var o *Outcome
				synctest.Test(t, func(t *testing.T) {
					o = Run(t.Context(), s)
					time.Sleep(time.Minute)
				})
				if o.Recording == nil {
					return
				}
				times := 0
				marks := o.Recording.Marks()
				for i := range marks[:len(marks)-1] {
					at := (marks[i].At + max(marks[i].At, marks[i+1].Since)) / 2
					if res, err := learn.Learn(o.Recording.Until(at), s.Brand, s.Kind); err == nil && res.Deaf() {
						times++
					}
				}
				mu.Lock()
				defer mu.Unlock()
				if firms++; times > 0 {
					warned++
					t.Logf("%s: %d false alarms in %d steps", s, times, len(marks))
				}
			})
		}
	})
	t.Logf("%d of %d owners were told that Afterlife can't hear them", warned, firms)
	if warned*50 > firms {
		t.Error("that is too many")
	}
}

// TestCompanies plays the whole story with companies nobody designed.
func TestCompanies(t *testing.T) {
	var mu sync.Mutex
	var all []*Outcome
	var seeds []uint64
	for i := range uint64(*companies) {
		seeds = append(seeds, *from+i)
	}
	if *only != "" {
		seeds = nil
		for _, x := range strings.Split(*only, ",") {
			n, err := strconv.ParseUint(x, 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			seeds = append(seeds, n)
		}
	}
	t.Run("trials", func(t *testing.T) {
		for _, n := range seeds {
			s := pretend.Invent(n)
			t.Run(fmt.Sprint(s.Seed), func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					o := Run(t.Context(), s)
					time.Sleep(time.Minute)
					if o.OK() {
						o.Recording = nil // too many of them don't fit in memory
					}
					mu.Lock()
					all = append(all, o)
					mu.Unlock()
				})
			})
		}
	})
	slices.SortFunc(all, func(a, b *Outcome) int { return int(a.Spec.Seed) - int(b.Spec.Seed) })
	good, bad := 0, map[string]int{}
	byWire, byEnd, outages := map[string][2]int{}, map[string][2]int{}, map[string][]time.Duration{}
	for _, o := range all {
		if o.End != "" {
			e := byEnd[o.End]
			if e[1]++; o.OK() {
				e[0]++
			}
			byEnd[o.End] = e
			if o.Outage > 0 {
				outages[o.End] = append(outages[o.End], o.Outage)
			}
		}
		w := byWire[o.Spec.Wire]
		w[1]++
		if o.OK() {
			good++
			w[0]++
		} else {
			bad[o.Failed]++
		}
		byWire[o.Spec.Wire] = w
	}
	t.Logf("%d of %d worked", good, len(all))
	partly := 0
	for _, o := range all {
		if slices.Contains(o.Done, "say partly") {
			if partly++; partly <= *show {
				t.Logf("%s: %q", o.Spec, o.Result.Why)
			}
		}
	}
	if partly > 0 {
		t.Logf("  %d of them only in part, and Afterlife said so", partly)
	}
	for _, w := range []string{"poll", "mqtt", "websocket", "lines", "frames"} {
		t.Logf("  %-10s %d of %d", w, byWire[w][0], byWire[w][1])
	}
	for _, e := range pretend.Ends {
		slices.Sort(outages[e])
		if n := len(outages[e]); n > 0 {
			t.Logf("  %-10s %d of %d; Afterlife took over within %s, half of them within %s, 9 of 10 within %s", e, byEnd[e][0], byEnd[e][1],
				outages[e][n-1].Round(time.Second), outages[e][n/2].Round(time.Second), outages[e][n*9/10].Round(time.Second))
		}
	}
	for step, n := range bad {
		t.Logf("  failed to %s: %d", step, n)
	}
	locked, said := 0, map[string]int{}
	for _, o := range all {
		if !o.Spec.Rescuable() && o.Result != nil {
			locked++
			said[o.Result.Verdict]++
		}
	}
	t.Logf("%d can't be rescued, because they check certificates, or sign or encrypt what they say. The verdicts: %v", locked, said)
	exams, perfect, right, of := 0, 0, 0, 0
	for _, o := range all {
		if x := o.Exam; x != nil {
			exams, right, of = exams+1, right+x.Right, of+x.Of
			if x.Right == x.Of {
				perfect++
			} else if exams-perfect <= *show {
				t.Logf("%s\n      foresaw %d of %d\n      %s", o.Spec, x.Right, x.Of, strings.ReplaceAll(o.Misses()[0], "\n", "\n      "))
			}
		}
	}
	t.Logf("%d exams: %d of %d messages foreseen, %d packs without a mistake", exams, right, of, perfect)
	packs, deaf := 0, 0
	for _, o := range all {
		if o.Result == nil || o.Result.Pack == nil {
			continue
		}
		packs++
		silent := slices.DeleteFunc(o.Result.Pack.Can(), func(control string) bool {
			return slices.ContainsFunc(o.Result.Pack.Says, func(s *pack.Say) bool {
				return slices.ContainsFunc(s.Reports, func(r pack.Report) bool { return r.Control == control })
			})
		})
		if len(silent) > 0 {
			if deaf++; deaf <= *show {
				t.Logf("%s: nobody knows how it reports its %s", o.Spec, strings.Join(silent, ", "))
			}
		}
	}
	t.Logf("%d packs, and %d of them don't understand everything the gadget reports", packs, deaf)
	for _, o := range all {
		if o.Result != nil && o.Result.Pack != nil {
			for _, l := range o.Result.Pack.Links() {
				t.Errorf("%s: %s looks suspicious in %s", o.Spec, l.Text, l.Where)
			}
		}
	}
	n := 0
	for _, o := range all {
		if !o.OK() && n < *show {
			n++
			if *save != "" && o.Recording != nil {
				var b bytes.Buffer
				o.Recording.Write(&b)
				if err := os.WriteFile(filepath.Join(*save, fmt.Sprintf("%d.alrec", o.Spec.Seed)), b.Bytes(), 0o600); err != nil {
					t.Error(err)
				}
			}
			t.Logf("%s, end: %s\n      failed to %s: %s", o.Spec, o.End, o.Failed, strings.ReplaceAll(o.Why, "\n", "\n      "))
		}
	}
	if good < len(all) {
		t.Fail()
	}
}

// TestOnceFailed has companies that Afterlife failed with at some time, and
// what was the matter.
func TestOnceFailed(t *testing.T) {
	was := Clumsy
	defer func() { Clumsy = was }()
	for _, group := range []struct {
		clumsy    bool
		companies map[uint64]string
	}{
		{false, map[uint64]string{
			13124: "the plug gave up waiting for its company, and Afterlife believed what it had said before",
			26751: "the same with a bulb",
			28864: "messages begin with their length, and 22 looks like the beginning of encryption",
			37308: "the same with another first message",
			19157: "the answer repeats the number and the serial number, and then comes a zero",
			25440: "the serial number was remembered from a message that only comes after a command",
			23500: "turn on, turn off and are you there are said with the same word",
			31892: "the serial number has no digits and looks like a word",
			37677: "the number of a message looked like the brightness",

			2001763: "the bulb showed its token elsewhere within the same millisecond",
		}},
		{true, map[uint64]string{
			12337: "the owner was so far off that a wrong scale looked better",
			16516: "nobody chose 100%, and the bulb refuses 255 because it only goes up to 254",
			16859: "every order was the first one on its connection, so nobody could see that they are numbered",
			22102: "the switch was taken for a part of the color",
			34177: "the company fell silent, and the plug gave up before Afterlife did",

			2000480: "the owner often believed to have switched it off, so what it reported made no sense",
		}},
	} {
		Clumsy = group.clumsy
		t.Run(map[bool]string{false: "careful", true: "clumsy"}[group.clumsy], func(t *testing.T) {
			for n, what := range group.companies {
				t.Run(fmt.Sprint(n), func(t *testing.T) {
					t.Parallel()
					synctest.Test(t, func(t *testing.T) {
						o := Run(t.Context(), pretend.Invent(n))
						time.Sleep(time.Minute)
						if !o.OK() {
							t.Errorf("%s (%s): failed to %s: %s", o.Spec, what, o.Failed, o.Why)
						}
						if x := o.Exam; x != nil && x.Right < x.Of && !group.clumsy {
							t.Errorf("%s (%s): foresaw %d of %d", o.Spec, what, x.Right, x.Of)
						}
					})
				})
			}
		})
	}
}

// TestOne shows everything about a single company: what was said, and what
// was learned from it. Run it with -v -run TestOne -seed 12.
func TestOne(t *testing.T) {
	if *seed < 0 {
		t.Skip("no company chosen")
	}
	Verbose = true
	synctest.Test(t, func(t *testing.T) {
		o := Run(t.Context(), pretend.Invent(uint64(*seed)))
		time.Sleep(time.Minute)
		t.Logf("%s\ndone: %s\nfailed to %s: %s", o.Spec, strings.Join(o.Done, ", "), o.Failed, o.Why)
		if o.Recording != nil {
			var b strings.Builder
			lines := learn.Conversation(o.Recording)
			for _, k := range o.Recording.Marks() {
				lines = append(lines, learn.Line{At: time.Duration(k.At * float64(time.Second)), Name: "   you chose " + k.Control + " " + k.Value})
			}
			if o.Result != nil {
				for _, k := range o.Result.Did {
					lines = append(lines, learn.Line{At: time.Duration(k.At * float64(time.Second)), Name: "   you really chose " + k.Control + " " + k.Value})
				}
			}
			slices.SortStableFunc(lines, func(a, b learn.Line) int { return int(a.At - b.At) })
			for _, l := range lines {
				dir := "<-"
				if l.Up {
					dir = "->"
				}
				fmt.Fprintf(&b, "%8.2f %2d %-8s %s %-12s %-28s %s\n", l.At.Seconds(), l.Conn, l.Server, dir, l.Name, l.Why, l.Text)
			}
			t.Log("\n" + b.String())
		}
		if o.Result != nil {
			t.Logf("%s %q %q", o.Result.Verdict, o.Result.Why, o.Result.Notes)
			if o.Result.Pack != nil {
				var b bytes.Buffer
				o.Result.Pack.Write(&b)
				t.Log(b.String())
			}
		}
		if misses := o.Misses(); len(misses) > 0 {
			t.Log(strings.Join(misses, "\n"))
			var b bytes.Buffer
			o.Exam.Pack.Write(&b)
			t.Logf("the pack that took the test, from the first %s:\n%s", o.Exam.From, b.String())
		}
		if !o.OK() || *full {
			last := 60
			if *full {
				last = len(o.Log)
			}
			t.Log("\n" + strings.Join(o.Log[max(0, len(o.Log)-last):], "\n"))
		}
		if !o.OK() {
			t.Fail()
		}
	})
}

// TestBrands plays it with the companies of the demo.
func TestBrands(t *testing.T) {
	for _, s := range pretend.Brands() {
		t.Run(s.Brand, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				o := Run(t.Context(), s)
				time.Sleep(time.Minute)
				if !o.OK() {
					t.Errorf("%s\nfailed to %s: %s", s, o.Failed, o.Why)
				}
				if x := o.Exam; x != nil && (x.Right < x.Of || x.Of < 5) {
					t.Errorf("foresaw %d of %d: %s", x.Right, x.Of, o.Misses())
				}
				if s.Rescuable() != (o.Result.Pack != nil) {
					t.Errorf("the verdict was %s", o.Result.Verdict)
				}
				t.Log(o.Done, o.Result.Verdict, o.Result.Why, o.Result.Notes)
			})
		})
	}
}
