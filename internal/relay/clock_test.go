package relay

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"golang.org/x/net/dns/dnsmessage"
)

// TestClocks looks after gadgets that want to know the time. Public clocks
// stay reachable whatever happens. A clock of the company's own must not lead
// back to whoever has its names now.
func TestClocks(t *testing.T) {
	p := newProvider(t)
	n, r := startLittle(t, p.address)
	rescue, err := pack.Read(strings.NewReader(`
afterlife: 1
gadget: {name: Test plug, kind: plug}
servers:
  main: {host: mq.eu.lamp.example, port: 4001, speaks: raw, split: {by: line, end: "\n"}}
says:
  - {name: hello, to: main, type: line, has: [body.id]}
`))
	if err != nil {
		t.Fatal(err)
	}
	g := r.Add(netip.MustParseAddr("127.0.0.1"), nil)
	g.Use(rescue)
	const own, public = "192.168.7.7", "203.0.113.1"
	for mode, want := range map[Mode]map[string]string{
		Watch:   {"pool.ntp.org": public, "time.google.com": public, "time.lamp.example": public, "ntp1.lamp.example": public, "mq.eu.lamp.example": own},
		Standby: {"pool.ntp.org": public, "time.google.com": public, "time.lamp.example": public, "ntp1.lamp.example": public, "mq.eu.lamp.example": own},
		Local: {"pool.ntp.org": public, "time.google.com": public, "time.lamp.example": own, "ntp1.lamp.example": own, "mq.eu.lamp.example": own,
			"update.lamp.example": own, "tracker.example": own},
	} {
		if err := g.SetMode(mode); err != nil {
			t.Fatal(err)
		}
		for len(p.asked) > 0 {
			<-p.asked
		}
		for name, address := range want {
			m := ask1(t, "udp4", n.udp, name)
			got := "nothing"
			if len(m.Answers) == 1 {
				if a, ok := m.Answers[0].Body.(*dnsmessage.AResource); ok {
					got = netip.AddrFrom4(a.A).String()
				}
			}
			if got != address {
				t.Errorf("%s: %s leads to %s, not %s", mode, name, got, address)
			}
		}
		for mode == Local && len(p.asked) > 0 {
			if name := <-p.asked; !strings.Contains(name, "ntp.org") && !strings.Contains(name, "google") {
				t.Errorf("although the company is gone for good, somebody was asked about %q", name)
			}
		}
	}
}
