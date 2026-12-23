package relay

import (
	"encoding/hex"
	"net"
	"net/netip"
	"strings"
	"syscall"

	"golang.org/x/net/route"
)

// macOS does not show the list of nearby devices to the arp program when
// another program starts it, so the system is asked directly.

func table(kind route.RIBType, arg int) (out []*route.RouteMessage) {
	b, err := route.FetchRIB(syscall.AF_INET, kind, arg)
	if err != nil {
		return nil
	}
	all, err := route.ParseRIB(kind, b)
	if err != nil {
		return nil
	}
	for _, m := range all {
		if r, ok := m.(*route.RouteMessage); ok && len(r.Addrs) > 1 {
			out = append(out, r)
		}
	}
	return out
}

func systemRouter() netip.Addr {
	for _, r := range table(route.RIBTypeRoute, 0) {
		to, ok := r.Addrs[0].(*route.Inet4Addr)
		by, ok2 := r.Addrs[1].(*route.Inet4Addr)
		if !ok || !ok2 || to.IP != [4]byte{} || r.Flags&syscall.RTF_GATEWAY == 0 || r.Flags&syscall.RTF_IFSCOPE != 0 {
			continue
		}
		if card, err := net.InterfaceByIndex(r.Index); err == nil && !notHome.MatchString(card.Name) {
			return netip.AddrFrom4(by.IP)
		}
	}
	return netip.Addr{}
}

func systemDevices() map[netip.Addr]string {
	var b strings.Builder
	for _, r := range table(route.RIBType(syscall.NET_RT_FLAGS), syscall.RTF_LLINFO) {
		ip, ok := r.Addrs[0].(*route.Inet4Addr)
		built, ok2 := r.Addrs[1].(*route.LinkAddr)
		if !ok || !ok2 || len(built.Addr) != 6 {
			continue
		}
		var parts []string
		for _, x := range built.Addr {
			parts = append(parts, hex.EncodeToString([]byte{x}))
		}
		b.WriteString(netip.AddrFrom4(ip.IP).String() + " " + strings.Join(parts, ":") + "\n")
	}
	return neighbors(b.String())
}
