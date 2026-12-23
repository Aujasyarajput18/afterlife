// Package learn works out how to replace a gadget's company, from nothing but
// a recording of the two talking.
//
// It knows no brands and no field names. It compares messages with each other
// and with what the owner did in the company's app: what is always the same,
// what is repeated from the question, what follows the clock, what changes
// exactly when the owner presses something. What it cannot explain it says.
package learn

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
)

// Verdicts.
const (
	Ready   = "ready"   // everything the owner tried can be done without the company
	Partly  = "partly"  // some of it
	Unsure  = "unsure"  // perhaps: only a try with the real gadget can tell
	Nothing = "nothing" // nothing was learned, but another lesson may change that
	No      = "no"      // this gadget cannot be rescued
)

// Result is what came out.
type Result struct {
	Pack    *pack.Pack // nil when the verdict is nothing or no
	Verdict string
	Why     []string       // the reasons, in plain sentences
	Notes   []string       // things worth knowing
	Did     []record.Event // what the owner really did, if it is not what they said

	missing  []string // controls that the owner used, but nobody understands
	hopeless bool     // no lesson in the world could change the verdict
	messy    bool     // the owner did other things than they said
	shaky    []string // controls that should be seen a few more times
	tries    int      // how often the owner did something
	alone    bool     // the company never gave two orders in a row
	spoke    bool     // the company mostly said something then
}

// ErrTooLittle means there was nothing to learn from.
var ErrTooLittle = errors.New("the recording holds too little to learn from")

// Learn makes a rescue pack from a recording.
func Learn(r *record.Recording, name, kind string) (*Result, error) {
	res, _, err := study(r, name, kind)
	return res, err
}

// examine takes the owner's word for what they did. It also returns what it
// found out about every message. rough means that nothing the owner said is
// taken too literally.
func examine(r *record.Recording, name, kind string, rough bool) (*Result, *story, error) {
	s := readStory(r)
	s.rough = rough
	if len(s.refused) > 0 && !slices.ContainsFunc(s.servers, func(v *server) bool { return !slices.Contains(s.refused, v.host) && messages(v) > 10 }) {
		return &Result{Verdict: No, Why: []string{fmt.Sprintf(
			"The gadget checks that it is really talking to %s and hangs up on anyone else. That is good security, but it means nobody can stand in for the company.",
			strings.Join(s.refused, " and "))}, hopeless: true}, s, nil
	}
	if len(s.msgs) < 4 || len(s.servers) == 0 {
		return nil, nil, ErrTooLittle
	}
	b := s.build(name, kind)
	res := &Result{Pack: b.p, Verdict: Ready, Notes: b.notes, alone: s.alone()}
	if kind == "" {
		b.p.Gadget.Kind = "plug"
		if len(b.p.Can()) > 1 {
			b.p.Gadget.Kind = "bulb"
		}
	}
	if err := b.p.Check(); err != nil {
		return nil, nil, fmt.Errorf("the pack that was learned is not valid: %w", err)
	}
	tried := map[string]bool{}
	for _, k := range s.marks {
		if k.control != "button" {
			tried[k.control] = true
			res.tries++
		}
	}
	can := b.p.Can()
	for _, c := range pack.Controls {
		if tried[c] && !slices.Contains(can, c) {
			res.Verdict, res.missing = Partly, append(res.missing, c)
			res.Why = append(res.Why, fmt.Sprintf("The way the company changes the %s could not be found in the recording.", c))
		}
	}
	signs, secret := b.signs(), s.secret()
	switch {
	case secret != "" && (signs != "" || len(can) == 0):
		res.Verdict, res.Why, res.hopeless = No, []string{secret}, true
	case len(can) == 0 && len(tried) == 0:
		res.Verdict = Nothing
		res.Why = []string{"Nothing was changed in the company's app during the recording, so there was nothing to learn commands from."}
	case len(can) == 0:
		res.Verdict, res.spoke = Nothing, s.spoke()
		res.Why = []string{"Nothing in the recording shows how the company changes the gadget. When the phone is in the same Wi-Fi as the gadget, many apps talk to it directly. Switch the phone's Wi-Fi off and repeat the lesson. If it was off, they speak in a way that Afterlife does not understand yet."}
	case signs != "":
		res.Verdict = Unsure
		res.Why = append(res.Why, signs+" The shutdown drill will tell: if the gadget still does what you want, it doesn't mind.")
	}
	// Whatever the reason, a name or key of this one gadget must not end up in
	// something that is meant to be shared.
	var own []string
	for v := range s.own {
		if len(v) >= 6 {
			own = append(own, v)
		}
	}
	slices.Sort(own)
	for where := range b.p.Mentioned(own) {
		if len(b.single[where]) == 0 {
			b.single[where] = []string{"a value"}
		}
	}
	if len(b.single) > 0 {
		b.p.Gadget.Single = true
		for where, fields := range b.single {
			for _, f := range fields {
				res.Notes = append(res.Notes, fmt.Sprintf("In %s, %s looks like it was made for this one gadget. The pack will probably not work for anybody else.", where, pack.FieldName(f)))
			}
		}
	}
	for where, fields := range b.unsure {
		for _, f := range fields {
			res.Notes = append(res.Notes, fmt.Sprintf("In %s, nothing explains %s. %s", where, pack.FieldName(f), "Afterlife uses the recorded value, or makes one up that looks like it."))
		}
	}
	for _, l := range b.p.Links() {
		where := strings.ToUpper(l.Where[:1]) + l.Where[1:]
		if l.File {
			res.Notes = append(res.Notes, fmt.Sprintf("%s offers the file %s, which is probably new software. Let the gadget install it, and repeat the lesson. Otherwise it will look for it forever.", where, l.Text))
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("%s mentions %s, which does not look like a part of the company. If you give this pack to others, Afterlife will warn them about it.", where, l.Text))
		}
	}
	slices.Sort(res.Notes)
	if res.Verdict == Nothing || res.Verdict == No {
		res.Pack = nil
	}
	return res, s, nil
}

// signs says why the company's messages could be signed with a key that only
// it has, or nothing.
func (b *builder) signs() string {
	made := func(m *pack.Message, name string) bool {
		h := m.Holes[name]
		return h.Guess && h.Invent != nil && h.Invent.Length >= 24
	}
	carries := func(m *pack.Message) bool {
		return m != nil && slices.ContainsFunc(pack.Controls, func(c string) bool { return m.Mentions(c) })
	}
	var orders, rest []*pack.Message
	for _, c := range b.p.Commands {
		orders = append(orders, c.Message)
	}
	for _, s := range b.p.Says {
		for _, m := range append([]*pack.Message{s.Answer}, s.Then...) {
			if carries(m) {
				orders = append(orders, m)
			} else if m != nil {
				rest = append(rest, m)
			}
		}
	}
	for _, m := range orders {
		if b.vague[m] {
			return "Every command carries a long code that is different each time. Either it means nothing, or it is a signature that only the company can make."
		}
	}
	for _, m := range orders {
		for name, h := range m.Holes {
			if madeUp(h.Values["on"]) && slices.ContainsFunc(rest, func(r *pack.Message) bool { return made(r, name) }) {
				return "The company seems to sign its messages. Commands can be repeated with the signature from the recording, but Afterlife cannot sign anything new, and the gadget may notice."
			}
		}
	}
	return ""
}

// entropy is how many bits it takes to say which letter comes next.
func entropy(b []byte) float64 {
	var n [256]float64
	for _, c := range b {
		n[c]++
	}
	e := 0.0
	for _, k := range n {
		if k > 0 {
			p := k / float64(len(b))
			e -= p * math.Log2(p)
		}
	}
	return e
}
