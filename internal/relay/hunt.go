package relay

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

const (
	batch = 2000             // ports that are open at the same time
	stay  = 25 * time.Second // long enough for most gadgets to try again
)

// ErrNoPort means the hunt was in vain.
var ErrNoPort = errors.New("the gadget did not try any port; perhaps it was switched off, or it has given up for a while")

// Hunt finds out which port a gadget tries to connect to, when it is none of
// the usual ones: it opens all of them for a moment, one batch after the
// other, and waits for the gadget to knock. Nobody else is let in. progress
// is told how far it is, from 0 to 1.
func (r *Relay) Hunt(ctx context.Context, ip netip.Addr, progress func(float64)) (int, error) {
	// The ports people picked by hand come first.
	var order []int
	for _, span := range [][2]int{{1024, 10240}, {1, 1023}, {10241, 65535}} {
		for p := span[0]; p <= span[1]; p++ {
			order = append(order, p)
		}
	}
	for n := 0; n < len(order); n += batch {
		progress(float64(n) / float64(len(order)))
		if port, err := r.knock(ctx, ip, order[n:min(n+batch, len(order))]); port != 0 || err != nil {
			return port, err
		}
	}
	return 0, ErrNoPort
}

func (r *Relay) knock(ctx context.Context, ip netip.Addr, ports []int) (int, error) {
	ctx, stop := context.WithTimeout(ctx, stay)
	defer stop()
	knocked := make(chan int, 1)
	var doors []net.Listener
	defer func() {
		for _, d := range doors {
			d.Close()
		}
	}()
	for _, port := range ports {
		r.mu.Lock()
		taken := r.doors[port] != nil
		r.mu.Unlock()
		if taken {
			continue
		}
		l, err := r.net.Listen(port)
		if err != nil {
			continue // somebody else has it, or the system allows no more
		}
		doors = append(doors, l)
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				from, err := netip.ParseAddrPort(c.RemoteAddr().String())
				c.Close()
				if err == nil && from.Addr().Unmap() == ip {
					select {
					case knocked <- port:
					default:
					}
				}
			}
		}()
	}
	select {
	case port := <-knocked:
		return port, nil
	case <-ctx.Done():
		if parent := context.Cause(ctx); errors.Is(parent, context.Canceled) {
			return 0, parent
		}
		return 0, nil
	}
}
