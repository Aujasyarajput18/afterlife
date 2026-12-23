package pretend

import (
	"context"
	"flag"
	"math/rand/v2"
	"testing"
	"testing/synctest"
	"time"
)

var companies = flag.Int("companies", 300, "how many invented companies to try")

// Before Afterlife is judged by these gadgets, they have to work with their
// own companies.
func TestGadgetsWorkWithTheirCompanies(t *testing.T) {
	for seed := range uint64(*companies) {
		s := Invent(seed)
		t.Run(s.String(), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) { tryCompany(t, s) })
		})
	}
}

func tryCompany(t *testing.T, s *Spec) {
	town := NewTown()
	c, host, err := town.Found(s)
	if err != nil {
		t.Fatal(err)
	}
	// Everything in a synctest bubble has to finish before the test does.
	defer time.Sleep(time.Minute)
	defer c.Stop()
	g := town.NewHome().Join(c, rand.New(rand.NewPCG(s.Seed, 1)))
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { g.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()

	wait := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(limit); !ok(); time.Sleep(200 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: online=%v state=%v trouble=%q", what, g.Online(), g.State(), g.Trouble())
			}
		}
	}
	wait("never came online", 60*time.Second, g.Online)
	time.Sleep(2 * time.Second)
	set := func(control, value string) {
		t.Helper()
		if err := c.Set(g.ID, control, value); err != nil {
			t.Fatalf("setting %s: %v", control, err)
		}
		wait(control+" did not become "+value, 45*time.Second, func() bool { return g.State()[control] == value })
		time.Sleep(3 * time.Second)
	}
	set("power", "on")
	set("power", "off")
	if s.Bright != nil {
		set("brightness", "40")
	}
	if s.Temp != nil {
		set("temperature", "80")
	}
	if s.Color != "" {
		set("color", "#ff0000")
		set("color", "#0000ff")
	}
	g.Press()
	wait("the app did not notice the button", 45*time.Second, func() bool { _, st := c.Seen(g.ID); return st["power"] == "on" })
	time.Sleep(4 * time.Minute)
	if !g.Online() || g.Logins() != 1 {
		t.Fatalf("did not stay connected: %d logins, trouble=%q", g.Logins(), g.Trouble())
	}
	if g.State()["power"] != "on" {
		t.Fatal("the button press was undone")
	}
	host.Power(false)
	wait("did not notice the shutdown", 3*time.Minute, func() bool { return !g.Online() })
	host.Power(true)
	wait("did not come back", 2*time.Minute, g.Online)
}
