package relay

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

// alone is a home without a connection to the internet.
type alone struct{ Real }

func (*alone) Ask(context.Context, []byte) ([]byte, error) { return nil, errors.New("nobody there") }

// FuzzPackets sends rubbish to the two servers that anything at home can
// reach. What comes back must be an answer to what was asked.
func FuzzPackets(f *testing.F) {
	for _, name := range []string{"mq.lamp.example", "time.lamp.example", "x"} {
		q, err := question(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(q)
	}
	clock := make([]byte, 48)
	clock[0] = 0x23
	f.Add(clock)
	certs, err := NewCerts("")
	if err != nil {
		f.Fatal(err)
	}
	r := New(&alone{Real{Own: netip.MustParseAddr("192.168.7.7")}}, certs)
	f.Cleanup(r.Close)
	gadget, guest := netip.MustParseAddrPort("192.168.7.20:999"), netip.MustParseAddrPort("192.168.7.21:999")
	r.Add(gadget.Addr(), nil)
	f.Fuzz(func(t *testing.T, packet []byte) {
		for _, from := range []netip.AddrPort{gadget, guest} {
			out := r.answerPacket(from, packet)
			if len(out) > 4096 {
				t.Fatalf("%d bytes for a packet of %d", len(out), len(packet))
			}
			if len(out) > 0 {
				var m dnsmessage.Message
				if err := m.Unpack(out); err != nil || !m.Response || len(packet) < 2 || m.ID != uint16(packet[0])<<8|uint16(packet[1]) {
					t.Fatalf("the answer is %x: %v", out, err)
				}
			}
			if out := r.answerTime(from, packet); len(out) != 0 && len(out) != 48 {
				t.Fatalf("the clock says %x", out)
			}
		}
	})
}
