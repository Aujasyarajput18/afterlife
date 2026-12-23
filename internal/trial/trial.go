// Package trial plays a whole life with one pretend company: a gadget is
// bought, taught, orphaned and rescued. It only uses time.Sleep, so inside a
// synctest bubble an afternoon takes a few milliseconds.
package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/engine"
	"github.com/Aujasyarajput18/afterlife/internal/learn"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// Outcome says how a trial went. Every step that worked has its name in Done;
// Failed is the first one that did not.
type Outcome struct {
	Spec      *pretend.Spec
	Recording *record.Recording
	End       string        // how the company ended
	Outage    time.Duration // from then until the gadget worked again
	Result    *learn.Result
	Exam      *learn.Exam
	Done      []string
	Failed    string
	Why       string
	Log       []string // what happened after the recording, when Verbose is on
}

// Verbose keeps a log of everything the gadgets and Afterlife say.
var Verbose bool

// End is how companies end. By default every one has an end of its own.
var End string

// Clumsy makes the owner a real person, who clicks late, misses the exact
// value, forgets steps, and does things that nobody asked for.
var Clumsy bool

// Past makes the company's app talk to the gadget directly, as many apps do
// when the phone is in the same Wi-Fi. Afterlife can rarely learn anything
// then, and has to say so.
var Past bool

// Calm is how long a company works without any trouble after it came back.
// Nobody may interfere.
var Calm time.Duration

// OK reports whether everything worked that should have.
func (o *Outcome) OK() bool { return o.Failed == "" }

type player struct {
	*Outcome
	r  *rand.Rand
	mu sync.Mutex
}

func (p *player) step(name string, err error) bool {
	if err != nil {
		p.Failed, p.Why = name, err.Error()
		return false
	}
	p.Done = append(p.Done, name)
	return true
}

// home is one household with a gadget and a computer that runs Afterlife.
type home struct {
	home   *pretend.Home
	relay  *relay.Relay
	gadget *pretend.Gadget
	watch  *relay.Gadget
	off    func()

	chances atomic.Int64 // that a company got after its end
}

var certs, _ = relay.NewCerts("")

func (p *player) log(e relay.Event) {
	if !Verbose || p.Recording == nil {
		return
	}
	who := "company"
	if e.Local {
		who = "afterlife"
	}
	p.mu.Lock()
	p.Log = append(p.Log, fmt.Sprintf("%s %-7s %2d %-9s %s%s %s=%s %q %s", time.Now().Format("15:04:05.00"), e.Kind, e.Conn, who, e.Host, e.Name, e.Control, e.Value, e.Data, e.Err))
	p.mu.Unlock()
}

func (p *player) moveIn(ctx context.Context, town *pretend.Town, c *pretend.Company, r *rand.Rand) (*home, error) {
	h := &home{home: town.NewHome()}
	computer := h.home.Computer()
	h.relay = relay.New(computer, certs)
	if err := h.relay.Serve(); err != nil {
		return nil, err
	}
	h.relay.Open(c.Spec.Port)
	if c.Spec.Boot != nil {
		h.relay.Open(c.Spec.Boot.Port)
	}
	h.home.UseDNS(computer.Address().String())
	h.gadget = h.home.Join(c, r)
	h.watch = h.relay.Add(netip.MustParseAddr(h.gadget.Address()), func(e relay.Event) {
		if e.Kind == "tried" {
			h.chances.Add(1)
		}
		p.log(e)
	})
	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	h.off = func() { stop(); <-done; h.relay.Close() }
	go func() { h.gadget.Run(ctx); close(done) }()
	return h, nil
}

func until(limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

func (h *home) trouble(what string) error {
	return fmt.Errorf("%s (online %v, state %v, it says: %q)", what, h.gadget.Online(), h.gadget.State(), h.gadget.Trouble())
}

// Action is one thing the owner does.
type Action struct{ Control, Value string }

// Lesson is what the owner does in the company's app while Afterlife watches:
// a first round to learn from and a second one to be tested on.
func Lesson(s []string, r *rand.Rand) (first, second []Action) {
	for _, c := range s {
		show, test := learn.Values(c)
		for _, v := range show {
			first = append(first, Action{c, v})
		}
		for _, v := range test {
			second = append(second, Action{c, v})
		}
	}
	r.Shuffle(len(second), func(i, j int) { second[i], second[j] = second[j], second[i] })
	return first, second
}

// Run plays the whole story. It returns when everything has been switched
// off again.
func Run(ctx context.Context, s *pretend.Spec) *Outcome {
	p := &player{Outcome: &Outcome{Spec: s}, r: rand.New(rand.NewPCG(s.Seed, 99))}
	if now := time.Now(); now.Year() < 2020 { // a bubble starts in the year 2000
		time.Sleep(time.Date(2026, 11, 3, 14, 5, 0, 0, time.UTC).Sub(now) + time.Duration(p.r.IntN(1e9)))
	}
	town := pretend.NewTown()
	c, host, err := town.Found(s)
	if !p.step("found the company", err) {
		return p.Outcome
	}
	defer c.Stop()
	h, err := p.moveIn(ctx, town, c, rand.New(rand.NewPCG(s.Seed, 1)))
	if !p.step("move in", err) {
		return p.Outcome
	}
	defer h.off()

	if !until(3*time.Minute, h.gadget.Online) {
		p.step("work through Afterlife", h.trouble("the gadget cannot reach its company through Afterlife"))
		return p.Outcome
	}
	p.step("work through Afterlife", nil)
	rounds := 0
	err, learned := p.teach(c, h, func() (more []Action, err error) {
		if p.Result, p.Exam, err = learn.Prove(p.Recording, s.Brand, s.Kind, time.Now()); errors.Is(err, learn.ErrNoExam) {
			err = nil
		}
		if err == nil && rounds < learn.Rounds {
			for _, c := range p.Result.Again() {
				for _, v := range learn.More(c, rounds) {
					more = append(more, Action{c, v})
				}
			}
			rounds++
		}
		return more, err
	})
	if !p.step("teach", err) || !p.step("learn", learned) {
		return p.Outcome
	}
	if Past && p.Result.Verdict == learn.Nothing {
		p.step("say that it learned nothing", nil)
		return p.Outcome
	}
	switch p.Result.Verdict {
	case learn.No, learn.Nothing:
		if s.Rescuable() || p.Result.Verdict == learn.Nothing { // the owner would repeat the lesson for nothing
			err = fmt.Errorf("the verdict was %s: %q", p.Result.Verdict, p.Result.Why)
		}
		p.step("say no", err)
		return p.Outcome
	case learn.Partly:
		if err = fmt.Errorf("the verdict was partly: %q", p.Result.Why); Clumsy || Past {
			p.Done = append(p.Done, "say partly") // which is true, and the owner can repeat the lesson
			return p.Outcome
		}
		p.step("find everything", err)
		return p.Outcome
	case learn.Unsure:
		p.step("say unsure", nil)
		if !s.Rescuable() {
			return p.Outcome // nobody promised anything
		}
		if Clumsy && len(p.Result.Pack.Can()) < len(s.Controls()) {
			p.Done = append(p.Done, "say partly") // among the reasons
			return p.Outcome
		}
	}

	if x := p.Exam; x != nil {
		p.Done = append(p.Done, fmt.Sprintf("foresee %d of %d", x.Right, x.Of))
	}

	// The day the company shuts down.
	h.watch.Use(p.Result.Pack)
	if !p.step("stand by", h.watch.SetMode(relay.Standby)) {
		return p.Outcome
	}
	luck := rand.New(rand.NewPCG(s.Seed, 3))
	how := End
	if how == "" {
		how = pretend.Ends[luck.IntN(len(pretend.Ends))]
	}
	if !s.Noticeable(how) {
		how = "vanish"
	}
	time.Sleep(3*s.Every + time.Minute) // it has worked with this pack for a while
	if p.End = how; h.watch.Status().Local || h.watch.Status().Strange || !h.gadget.Online() {
		p.step("leave a company alone that works", h.trouble(fmt.Sprintf("%+v", h.watch.Status())))
		return p.Outcome
	}
	end := func(how string) {
		switch how {
		case "vanish", "refuse", "swallow":
			host.Silent(how == "swallow")
			host.Power(false)
		default:
			c.Fade(how)
		}
		for _, name := range s.Hosts() {
			if how == "vanish" {
				town.Net.SetName(name, "")
			}
		}
	}
	end(how)
	ended := time.Now()
	err = p.takeOver(h)
	p.Outage = time.Since(ended)
	if !p.step("take over", err) || !p.step("control", p.control(h)) || !p.step("stay", p.stay(h)) || !p.step("button", p.button(h)) {
		return p.Outcome
	}
	// The computer restarts: only what was written to its disk is left.
	var disk struct {
		Memory  engine.Memory
		Company relay.Past
	}
	disk.Memory, _ = h.watch.Memory()
	disk.Company = h.watch.Past()
	saved, err := json.Marshal(disk)
	if err == nil {
		disk.Memory, disk.Company = engine.Memory{}, relay.Past{}
		if err = json.Unmarshal(saved, &disk); err == nil {
			h.watch.Use(p.Result.Pack)
			h.watch.Remember(disk.Memory)
			h.watch.SetMode(relay.Standby)
			h.watch.Recall(disk.Company)
		}
	}
	if !p.step("restart", err) {
		return p.Outcome
	}
	time.Sleep(time.Second)
	if !p.step("come back", p.takeOver(h)) || !p.step("control again", p.control(h)) {
		return p.Outcome
	}
	// It was not the end after all…
	c.Fade("")
	host.Silent(false)
	host.Power(true)
	for _, name := range s.Hosts() {
		town.Net.SetName(name, c.IP)
	}
	if !p.step("give back", p.giveBack(c, h)) {
		return p.Outcome
	}
	// …but now it is.
	end("vanish")

	// Somebody else, with the same model, who never recorded anything.
	if p.Result.Pack.Gadget.Single {
		var err error
		if s.Rescuable() {
			err = fmt.Errorf("the pack is said to work for one gadget only: %q", p.Result.Notes)
		}
		p.step("say it cannot be shared", err)
		return p.Outcome
	}
	other, err := p.moveIn(ctx, town, c, rand.New(rand.NewPCG(s.Seed, 2)))
	if !p.step("second home", err) {
		return p.Outcome
	}
	defer other.off()
	other.watch.Use(p.Result.Pack)
	other.watch.SetMode(relay.Local)
	if p.step("share", p.takeOver(other)) && p.step("control the shared", p.control(other)) {
		p.step("stay shared", p.stay(other))
	}
	return p.Outcome
}

// Misses lists what the pack did not foresee in its exam.
func (o *Outcome) Misses() (out []string) {
	if o.Exam == nil {
		return nil
	}
	for _, c := range o.Exam.Checks {
		if !c.Right && !c.New {
			out = append(out, fmt.Sprintf("%.1fs %s: %s\n  company:   %s\n  afterlife: %s", c.At.Seconds(), c.Name, c.Why, c.Want, c.Got))
		}
	}
	return out
}

// teach records the gadget while the owner uses the company's app. learn says
// what is still to be done after that.
func (p *player) teach(c *pretend.Company, h *home, learn func() ([]Action, error)) (err, learned error) {
	rec, err := record.NewRecorder(p.Spec.Brand, nil)
	if err != nil {
		return err, nil
	}
	h.watch.Record(rec)
	defer h.watch.Record(nil)
	h.gadget.Replug() // so that its first words are part of the recording
	nap := func(from, to float64) {
		time.Sleep(time.Duration((from + p.r.Float64()*(to-from)) * float64(time.Second)))
	}
	time.Sleep(time.Second)
	if !until(3*time.Minute, h.gadget.Online) {
		return h.trouble("the gadget did not come back when the recording began"), nil
	}
	nap(5, 9)
	first, second := Lesson(p.Spec.Controls(), p.r)
	set := func(control, value string) error {
		if Past {
			h.gadget.Tell(control, value)
			return nil
		}
		return c.Set(h.gadget.ID, control, value)
	}
	choose := func(control, value string) error {
		var err error
		if !until(time.Minute, func() bool { err = set(control, value); return err == nil }) {
			return fmt.Errorf("the company's app: %w", err)
		}
		for range 10 {
			if until(6*time.Second, func() bool { return pack.SameValue(control, h.gadget.State()[control], value) }) {
				return nil
			}
			if Past { // the company did not know of it yet, and took it back
				set(control, value)
			}
		}
		return h.trouble("the gadget did not obey its own company")
	}
	slips := rand.New(rand.NewPCG(p.Spec.Seed, 4))
	oops := func(percent int) bool { return Clumsy && slips.IntN(100) < percent }
	act := func(a Action) error {
		if h.gadget.State()[a.Control] == a.Value && !oops(50) {
			return nil // nothing would happen
		}
		since := time.Now()
		nap(0.5, 4) // the owner takes out the phone
		if oops(4) {
			return nil // forgets about it
		}
		if oops(5) { // switches the wrong thing first
			was := h.gadget.State()["power"]
			for _, v := range []string{map[string]string{"on": "off", "off": "on"}[was], was} {
				if err := choose("power", v); err != nil {
					return err
				}
				nap(0.7, 3)
			}
		}
		if oops(4) { // meanwhile, somebody plays with the button
			h.gadget.Press()
			nap(1, 3)
			h.gadget.Press()
			nap(1, 3)
		}
		value := a.Value
		if a.Control != "power" && oops(50) {
			value = nearly(value, slips)
		}
		if a.Control != "power" && oops(40) { // the finger slides over other values
			for range 1 + slips.IntN(3) {
				if err := set(a.Control, anything(a.Control, slips)); err != nil {
					return fmt.Errorf("the company's app: %w", err)
				}
				nap(0.3, 0.9)
			}
		}
		if !oops(4) { // or only believes to have done it
			if err := choose(a.Control, value); err != nil {
				return err
			}
		}
		nap(0.5, 3) // and sees that it worked
		if oops(15) {
			nap(10, 40)
		}
		rec.Mark(a.Control, a.Value, since)
		nap(2, 8)
		return nil
	}
	replug := map[int]bool{len(first) / 3: true, len(first) * 2 / 3: true, len(first) + len(second)/2: true}
	for i, a := range append(first, second...) {
		if replug[i] {
			h.gadget.Replug()
			time.Sleep(time.Second)
			if !until(3*time.Minute, h.gadget.Online) {
				return h.trouble("the gadget did not come back after it was unplugged"), nil
			}
			nap(2, 5)
		}
		if err := act(a); err != nil {
			return fmt.Errorf("%s %s: %w", a.Control, a.Value, err), nil
		}
		if i == len(first)-1 {
			time.Sleep(2*p.Spec.Every + 20*time.Second)
		}
	}
	for {
		time.Sleep(3 * p.Spec.Every)
		p.Recording = rec.Recording()
		more, err := learn()
		if err != nil || len(more) == 0 {
			return nil, err
		}
		for _, a := range more {
			if err := act(a); err != nil {
				return fmt.Errorf("again %s %s: %w", a.Control, a.Value, err), nil
			}
		}
	}
}

// nearly is what people choose who were asked for a value: close enough.
func nearly(value string, r *rand.Rand) string {
	if n, err := strconv.Atoi(value); err == nil {
		return strconv.Itoa(min(max(n+r.IntN(7)-3, 0), 100))
	}
	var c [3]int
	fmt.Sscanf(value, "#%02x%02x%02x", &c[0], &c[1], &c[2])
	for i := range c {
		c[i] = min(max(c[i]+r.IntN(37)-18, 0), 255)
	}
	return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2])
}

func anything(control string, r *rand.Rand) string {
	if control == "color" {
		return fmt.Sprintf("#%02x%02x%02x", r.IntN(256), r.IntN(256), r.IntN(256))
	}
	return strconv.Itoa(1 + r.IntN(100))
}

// same reports whether the gadget did what it should. Whoever teaches by
// rough values can't expect exact ones.
func same(control, got, want string) bool {
	if !Clumsy || control == "power" {
		return pack.SameValue(control, got, want)
	}
	if x, err := strconv.Atoi(got); err == nil {
		y, _ := strconv.Atoi(want)
		return x-y <= 4 && y-x <= 4
	}
	var a, b [3]int
	fmt.Sscanf(got, "#%02x%02x%02x", &a[0], &a[1], &a[2])
	fmt.Sscanf(want, "#%02x%02x%02x", &b[0], &b[1], &b[2])
	for i := range a {
		if a[i]-b[i] > 24 || b[i]-a[i] > 24 {
			return false
		}
	}
	return len(got) == 7
}

// giveBack waits until the company has its gadget back.
func (p *player) giveBack(c *pretend.Company, h *home) error {
	if !until(time.Hour, func() bool {
		s := h.watch.Status()
		return !s.Local && s.Gone.IsZero() && h.gadget.Online() && c.Connected(h.gadget.ID)
	}) {
		return h.trouble("the company does not get its gadget back")
	}
	time.Sleep(3 * time.Second)
	v := map[string]string{"on": "off", "off": "on"}[h.gadget.State()["power"]]
	if err := c.Set(h.gadget.ID, "power", v); err != nil {
		return err
	}
	if !until(time.Minute, func() bool { return h.gadget.State()["power"] == v }) {
		return h.trouble("the gadget no longer obeys its own company")
	}
	for end := time.Now().Add(max(Calm, 3*p.Spec.Every+time.Minute)); time.Now().Before(end); {
		time.Sleep(min(time.Until(end), 5*time.Minute))
		if s := h.watch.Status(); s.Local || s.Strange || !s.Gone.IsZero() {
			return h.trouble("Afterlife interferes although the company works")
		}
	}
	return nil
}

func (p *player) takeOver(h *home) error {
	if !until(15*time.Minute, func() bool { return h.gadget.Online() && h.watch.Status().Local }) {
		return h.trouble("the gadget does not accept Afterlife")
	}
	time.Sleep(3 * time.Second)
	return nil
}

// control changes everything to values nobody used before.
func (p *player) control(h *home) error {
	for _, control := range p.Spec.Controls() {
		for range 2 {
			v := ""
			switch control {
			case "power":
				v = map[string]string{"on": "off", "off": "on"}[h.gadget.State()["power"]]
			case "color":
				v = fmt.Sprintf("#%02x%02x%02x", p.r.IntN(256), p.r.IntN(256), p.r.IntN(256))
			default:
				v = fmt.Sprint(1 + p.r.IntN(100))
			}
			if err := h.watch.Set(control, v); err != nil {
				return err
			}
			if !until(45*time.Second, func() bool { return same(control, h.gadget.State()[control], v) }) {
				return h.trouble(fmt.Sprintf("%s did not become %s", control, v))
			}
			if !until(time.Minute, func() bool { return same(control, h.watch.Status().Is[control], v) }) {
				return h.trouble(fmt.Sprintf("Afterlife shows %s %s after setting %s", control, h.watch.Status().Is[control], v))
			}
		}
	}
	return nil
}

func (p *player) stay(h *home) error {
	before, chances := h.gadget.Logins(), h.chances.Load()
	time.Sleep(5*p.Spec.Every + time.Minute)
	if n := h.chances.Load() - chances; n > 2 {
		return h.trouble(fmt.Sprintf("the company had %d chances in a few minutes", n))
	} else if n > 0 || h.watch.Status().Trying { // that takes the gadget away for a moment
		return p.takeOver(h)
	}
	if !h.gadget.Online() || h.gadget.Logins() != before {
		return h.trouble(fmt.Sprintf("it lost the connection (%d new logins)", h.gadget.Logins()-before))
	}
	return nil
}

func (p *player) button(h *home) error {
	h.gadget.Press()
	time.Sleep(time.Second)
	now := h.gadget.State()["power"]
	if !until(4*time.Minute, func() bool { return h.watch.Status().Is["power"] == now }) {
		return h.trouble("Afterlife did not notice the button")
	}
	time.Sleep(p.Spec.Every)
	if h.gadget.State()["power"] != now {
		return h.trouble("Afterlife undid the button press")
	}
	return nil
}
