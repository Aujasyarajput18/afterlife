package home

import (
	"context"
	"io"
	"math/rand/v2"
	"net"
	"regexp"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
	"github.com/Aujasyarajput18/afterlife/internal/vnet"
	"github.com/Aujasyarajput18/afterlife/packs"
)

const day = 24 * time.Hour

// street is one company, and one home with one of its gadgets.
type street struct {
	t      *testing.T
	town   *pretend.Town
	firm   *pretend.Company
	host   *vnet.Host
	house  *pretend.Home
	thing  *pretend.Gadget
	pack   *pack.Pack
	dir    string
	home   *Home
	gadget *Gadget
	unplug func()
}

// onStreet plays a scene in a bubble where years take seconds.
func onStreet(t *testing.T, brand string, scene func(*street)) {
	t.Helper()
	onOtherStreet(t, brand, func(*pretend.Spec) {}, scene)
}

// onOtherStreet does the same with a company that is a little different.
func onOtherStreet(t *testing.T, brand string, change func(*pretend.Spec), scene func(*street)) {
	t.Helper()
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC).Sub(time.Now()))
		st := &street{t: t, town: pretend.NewTown(), dir: dir}
		st.house = st.town.NewHome()
		i := slices.IndexFunc(pretend.Brands(), func(s *pretend.Spec) bool { return s.Brand == brand })
		spec := pretend.Brands()[i]
		change(spec)
		var err error
		if st.firm, st.host, err = st.town.Found(spec); err != nil {
			t.Fatal(err)
		}
		all, err := packs.All()
		if err != nil {
			t.Fatal(err)
		}
		st.pack = all[slices.IndexFunc(all, func(p *pack.Pack) bool { return p.Gadget.Brand == brand })]
		st.thing = st.house.Join(st.firm, rand.New(rand.NewPCG(1, 1)))
		st.house.UseDNS(st.house.Computer().Address().String())
		st.boot()
		if st.gadget, err = st.home.Add(Introduction{Name: "It", Kind: st.pack.Gadget.Kind, Address: st.thing.Address(), Controls: st.firm.Spec.Controls()}); err != nil {
			t.Fatal(err)
		}
		st.plugIn()
		defer func() {
			st.unplug()
			st.home.Close()
			st.firm.Stop()
			time.Sleep(time.Minute) // for the last words
		}()
		scene(st)
	})
}

func (st *street) plugIn() {
	ctx, stop := context.WithCancel(st.t.Context())
	over := make(chan struct{})
	go func() { defer close(over); st.thing.Run(ctx) }()
	st.unplug = func() { stop(); <-over }
}

// pass lets time go by. The gadget is unplugged for most of it, because
// nothing takes as long to simulate as a gadget that is happy.
func (st *street) pass(long time.Duration) {
	st.unplug()
	time.Sleep(long - time.Hour)
	st.plugIn()
	time.Sleep(time.Hour)
}

// off is a power cut in the whole house.
func (st *street) off(long time.Duration) {
	st.t.Helper()
	st.unplug()
	st.home.Close()
	time.Sleep(long)
	st.boot()
}

// boot switches the family's computer on.
func (st *street) boot() {
	st.t.Helper()
	var err error
	if st.home, err = Open(Options{Net: st.house.Computer(), Dir: st.dir, Problem: func(s string) { st.t.Error("problem: " + s) }}); err != nil {
		st.t.Fatal(err)
	}
	if st.gadget != nil {
		if st.gadget, err = st.home.Get(st.gadget.saved.ID); err != nil {
			st.t.Fatal(err)
		}
	}
}

// standBy gives the gadget its pack and waits until all is well.
func (st *street) standBy() {
	st.t.Helper()
	if err := st.gadget.give(st.pack, "library"); err != nil {
		st.t.Fatal(err)
	}
	st.expect("company", time.Minute)
	time.Sleep(time.Minute)
	if v := st.gadget.View(); v.Charge != "company" || v.Gone != nil || v.Strange || v.Trying || !v.Online {
		st.t.Fatalf("a company that works is not left alone: %+v", v)
	}
}

// vanish and comeBack are the company's.
func (st *street) vanish() {
	st.host.Power(false)
	st.named("")
}

func (st *street) comeBack() {
	st.host.Power(true)
	st.firm.Fade("")
	st.named(st.firm.IP)
}

func (st *street) named(ip string) {
	for _, name := range st.firm.Spec.Hosts() {
		st.town.Net.SetName(name, ip)
	}
}

// expect waits until the gadget is happy with whoever should be in charge.
func (st *street) expect(charge string, limit time.Duration) {
	st.t.Helper()
	began := time.Now()
	for {
		v := st.gadget.View()
		if v.Charge == charge && v.Online && st.thing.Online() && (charge != "company" || v.Gone == nil && st.firm.Connected(st.thing.ID)) {
			return
		}
		if time.Since(began) > limit {
			st.t.Fatalf("after %v, %s is not in charge: %+v\nthe gadget says %q", limit, charge, v, st.thing.Trouble())
		}
		time.Sleep(time.Second)
	}
}

// works has Afterlife, or the company's app, switch the gadget.
func (st *street) works(charge string) {
	st.t.Helper()
	st.expect(charge, time.Minute)
	for range 2 {
		value := map[string]string{"on": "off"}[st.thing.State()["power"]]
		if value == "" {
			value = "on"
		}
		var err error
		if charge == "company" {
			err = st.firm.Set(st.thing.ID, "power", value)
		} else {
			err = st.gadget.Set("power", value)
		}
		if err != nil {
			st.t.Fatal(err)
		}
		time.Sleep(10 * time.Second)
		if got := st.thing.State()["power"]; got != value {
			st.t.Fatalf("it is %s, not %s: %+v", got, value, st.gadget.View())
		}
	}
}

func (st *street) happened(kind string) (n int) {
	for _, l := range st.gadget.Lines(0) {
		if l.Kind == kind {
			n++
		}
	}
	return n
}

// stranger is whoever bought the company's names. It counts its visitors.
type stranger struct {
	visits atomic.Int64
	doors  []net.Listener
}

// sell gives the names to a stranger who says nothing sensible to anybody.
func (st *street) sell() *stranger { return st.sellTo("203.0.113.200") }

func (st *street) sellTo(ip string) *stranger {
	x := &stranger{}
	host := st.town.Net.Host(ip)
	ports := map[int]bool{}
	for _, s := range st.pack.Servers {
		ports[s.Port] = true
	}
	for port := range ports {
		l, err := host.Listen(port)
		if err != nil {
			st.t.Fatal(err)
		}
		x.doors = append(x.doors, l)
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				x.visits.Add(1)
				go func() {
					defer c.Close()
					buf := make([]byte, 1000)
					if _, err := c.Read(buf); err == nil {
						io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 24\r\n\r\n<h1>Mine, all mine!</h1>")
					}
				}()
			}
		}()
	}
	st.named(ip)
	return x
}

func (x *stranger) leave() {
	for _, l := range x.doors {
		l.Close()
	}
}

// brands are the pretend companies that can be replaced.
var brands = []string{"Plonk", "Glowbert", "Tinwatt", "Lumpkin"}

func TestOutage(t *testing.T) {
	for _, brand := range brands {
		t.Run(brand, func(t *testing.T) {
			t.Parallel()
			onStreet(t, brand, func(st *street) {
				st.standBy()
				st.works("company")
				st.vanish()
				st.expect("afterlife", time.Minute)
				st.works("afterlife")
				time.Sleep(3 * time.Hour)
				st.works("afterlife")
				st.comeBack()
				st.expect("company", 5*time.Minute)
				st.works("company")
				// It works for a long time, and nobody interferes.
				lines := st.gadget.View().Lines
				time.Sleep(12 * time.Hour)
				st.works("company")
				if v := st.gadget.View(); v.Mode != relay.Standby || v.Parted || st.happened("gone")+st.happened("hollow") > 1 {
					t.Errorf("after the outage: %+v, %d lines", v, v.Lines-lines)
				}
			})
		})
	}
}

// TestOutages is about a company that comes and goes.
func TestOutages(t *testing.T) {
	onStreet(t, "Glowbert", func(st *street) {
		st.standBy()
		for _, how := range []string{"vanish", "error", "goodbye", "parked", "mute", "vanish"} {
			if how == "vanish" {
				st.vanish()
			} else {
				st.firm.Fade(how)
			}
			st.expect("afterlife", 15*time.Minute)
			st.works("afterlife")
			time.Sleep(40 * time.Minute)
			st.expect("afterlife", 5*time.Minute)
			st.comeBack()
			st.expect("company", 3*time.Hour)
			st.works("company")
			time.Sleep(time.Hour)
			st.works("company")
		}
	})
}

func TestFarewell(t *testing.T) {
	onStreet(t, "Glowbert", func(st *street) {
		st.standBy()
		st.vanish()
		st.expect("afterlife", time.Minute)
		gone := *st.gadget.View().Gone

		// Two weeks minus a day: nothing is final yet.
		st.pass(13 * day)
		if v := st.gadget.View(); v.Parted || v.Mode != relay.Standby || v.Charge != "afterlife" || !v.Gone.Equal(gone) {
			t.Fatalf("after 13 days: %+v", v)
		}
		st.comeBack()
		st.expect("company", 5*time.Minute)
		st.works("company")

		// This time it is.
		st.vanish()
		st.expect("afterlife", time.Minute)
		st.pass(14*day + time.Minute)
		if v := st.gadget.View(); !v.Parted || v.Mode != relay.Local || v.Charge != "afterlife" || !v.Online || st.happened("parted") != 1 {
			t.Fatalf("after 14 days: %+v", v)
		}
		x := st.sell()
		st.thing.Replug()
		time.Sleep(time.Hour)
		st.pass(3 * day)
		st.works("afterlife")
		if n := x.visits.Load(); n > 0 {
			t.Errorf("the stranger had %d visits", n)
		}

		// The owner thinks the company is back, but it is somebody else.
		if err := st.gadget.SetMode(relay.Standby); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Minute)
		st.expect("afterlife", 10*time.Minute)
		if v := st.gadget.View(); v.Parted || v.Mode != relay.Standby || x.visits.Load() == 0 {
			t.Errorf("the owner's word means nothing: %+v, %d visits", v, x.visits.Load())
		}
		st.works("afterlife")
		st.pass(14 * day)
		if v := st.gadget.View(); !v.Parted || v.Mode != relay.Local {
			t.Errorf("another two weeks later: %+v", v)
		}
		before := x.visits.Load()
		st.pass(2 * day)
		if n := x.visits.Load() - before; n > 0 {
			t.Errorf("the stranger had %d more visits", n)
		}

		// And then it really is back.
		x.leave()
		st.comeBack()
		st.pass(day)
		if v := st.gadget.View(); v.Charge != "afterlife" {
			t.Errorf("nobody asked the owner: %+v", v)
		}
		if err := st.gadget.SetMode(relay.Standby); err != nil {
			t.Fatal(err)
		}
		st.expect("company", 5*time.Minute)
		st.works("company")
	})
}

// TestInside is about names that suddenly lead into the home. No company lives
// there, so the gadget must not be sent to whoever does.
func TestInside(t *testing.T) {
	onStreet(t, "Glowbert", func(st *street) {
		st.standBy()
		st.vanish()
		st.expect("afterlife", time.Minute)
		x := st.sellTo("192.168.1.66")
		time.Sleep(3 * time.Hour)
		for _, ip := range []string{"127.0.0.1", "169.254.7.7", "0.0.0.0", "224.0.0.1", st.house.Computer().Address().String()} {
			st.named(ip)
			time.Sleep(time.Hour)
		}
		st.works("afterlife")
		if n := x.visits.Load(); n > 0 || st.happened("back") > 0 {
			t.Errorf("somebody at home had %d visits", n)
		}
		x.leave()
		st.comeBack()
		st.expect("company", 10*time.Minute)
		st.works("company")
	})
}

// TestComputerWasOff is about what Afterlife still knows after a restart.
func TestComputerWasOff(t *testing.T) {
	for _, brand := range brands {
		t.Run(brand, func(t *testing.T) {
			t.Parallel()
			onStreet(t, brand, func(st *street) {
				st.standBy()
				st.works("company")
				st.vanish()
				st.expect("afterlife", time.Minute)
				st.works("afterlife")
				gone := *st.gadget.View().Gone
				state := st.thing.State()["power"]
				time.Sleep(2 * time.Minute)

				// Off for five days, and the company is still gone.
				st.off(5 * day)
				if v := st.gadget.View(); v.Parted || v.Gone == nil || !v.Gone.Equal(gone) || v.Charge != "afterlife" || v.Mode != relay.Standby {
					t.Errorf("after five days: %+v", v)
				}
				st.plugIn()
				st.expect("afterlife", 5*time.Minute)
				if got := st.thing.State()["power"]; got != state {
					t.Errorf("after the restart, it is %s, not %s", got, state)
				}
				st.works("afterlife")

				// Off for another month, and a stranger has bought the names.
				x := st.sell()
				st.off(30 * day)
				if v := st.gadget.View(); !v.Parted || v.Mode != relay.Local || !v.Gone.Equal(gone) {
					t.Errorf("after a month: %+v", v)
				}
				st.plugIn()
				st.expect("afterlife", 5*time.Minute)
				st.works("afterlife")
				time.Sleep(time.Hour)
				if n := x.visits.Load(); n > 0 {
					t.Errorf("the stranger had %d visits", n)
				}
				x.leave()
			})
		})
	}
}

// TestDeadBeforeItWasKnown is about owners who hear of Afterlife when it is
// almost too late: the company's servers only say "gone" by now, and all they
// have is somebody else's pack.
func TestDeadBeforeItWasKnown(t *testing.T) {
	for _, brand := range brands {
		t.Run(brand, func(t *testing.T) {
			t.Parallel()
			onStreet(t, brand, func(st *street) {
				st.firm.Fade("error")
				time.Sleep(time.Minute)
				if err := st.gadget.give(st.pack, "library"); err != nil {
					t.Fatal(err)
				}
				// Nobody can know whether the pack is wrong or the company is
				// dead, so the owner has to say it.
				time.Sleep(5 * time.Minute)
				if v := st.gadget.View(); !v.Strange || v.Charge != "company" || v.Gone != nil {
					t.Fatalf("a company that says odd things: %+v", v)
				}
				if err := st.gadget.SetMode(relay.Local); err != nil {
					t.Fatal(err)
				}
				st.expect("afterlife", 2*time.Minute)
				st.works("afterlife")
				// Now that the pack is known to work, this is no question.
				if err := st.gadget.SetMode(relay.Standby); err != nil {
					t.Fatal(err)
				}
				st.expect("afterlife", 15*time.Minute)
				time.Sleep(5 * time.Minute)
				st.expect("afterlife", 15*time.Minute)
				if v := st.gadget.View(); v.Gone == nil || v.Strange {
					t.Errorf("standing by: %+v", v)
				}
				st.works("afterlife")
			})
		})
	}
}

// TestWrongPack is about a pack that does not fit. It must not take a gadget
// away from a company that works.
func TestWrongPack(t *testing.T) {
	onStreet(t, "Plonk", func(st *street) {
		field := regexp.MustCompile(`"(\w+)":`)
		for _, s := range st.pack.Says {
			if s.Answer != nil {
				s.Answer.Text = field.ReplaceAllString(s.Answer.Text, `"not_$1":`)
			}
		}
		for _, c := range st.pack.Commands {
			c.Message.Text = field.ReplaceAllString(c.Message.Text, `"not_$1":`)
		}
		if err := st.gadget.give(st.pack, "library"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		if v := st.gadget.View(); !v.Strange || v.Charge != "company" {
			t.Errorf("a pack that does not fit: %+v", v)
		}
		st.works("company")
		st.vanish()
		time.Sleep(10 * time.Minute)
		if v := st.gadget.View(); v.Charge != "afterlife" || v.Gone == nil {
			t.Errorf("the company is gone: %+v", v)
		}
		st.comeBack()
		st.expect("company", 5*time.Minute)
		st.works("company")
		time.Sleep(time.Hour)
		st.works("company")
	})
}

// TestSideDoor is about servers that nobody misses.
func TestSideDoor(t *testing.T) {
	onStreet(t, "Plonk", func(st *street) {
		st.standBy()
		// It looks for new software now and then, and that server has been
		// switched off long ago.
		st.town.Net.SetName("update.plonk.example", "203.0.113.99")
		for range 5 {
			c, err := st.town.Net.Host(st.thing.Address()).Dial(st.t.Context(), st.house.Computer().Address().String()+":80")
			if err != nil {
				t.Fatal(err)
			}
			io.WriteString(c, "GET /latest HTTP/1.1\r\nHost: update.plonk.example\r\n\r\n")
			io.Copy(io.Discard, c)
			c.Close()
			time.Sleep(time.Minute)
		}
		if v := st.gadget.View(); v.Charge != "company" || v.Gone != nil {
			t.Errorf("an old server is missed: %+v", v)
		}
		st.works("company")
	})
}
