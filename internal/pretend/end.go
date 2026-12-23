package pretend

import (
	"bufio"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// Ends are the ways in which a company can stop looking after its gadgets.
// The first three are honest: nothing is there any more. After the others,
// something still takes the calls.
var Ends = []string{
	"vanish",  // the names lead nowhere
	"refuse",  // the names lead to a computer that is off
	"swallow", // …or that does not even refuse
	"error",   // every question is answered with an error
	"goodbye", // the same, but it looks like a proper answer
	"parked",  // the name leads to an advertisement
	"mute",    // calls are taken, but nobody speaks
	"hollow",  // the front door works, and there is nobody behind it
}

// Fade leaves the company's servers running, but nobody at home.
func (c *Company) Fade(how string) {
	c.mu.Lock()
	c.fate = how
	conns := slices.Collect(maps.Keys(c.conns))
	c.mu.Unlock()
	for _, conn := range conns {
		conn.Close()
	}
}

// Noticeable reports whether anybody could tell this end from a company that
// works, just by listening. Some companies never say anything unless the
// owner presses a button.
func (s *Spec) Noticeable(how string) bool {
	speaks := s.Wire == "poll" || s.Welcome || s.Acks || s.PingBy != ""
	switch how {
	case "mute":
		return speaks || s.Wire == "mqtt" || s.Wire == "websocket"
	case "hollow":
		return speaks
	}
	return true
}

// ghost is what is left of a server.
func (c *Company) ghost(conn net.Conn, how string, web bool) {
	s := c.Spec
	r := bufio.NewReader(conn)
	switch {
	case how == "mute", how == "hollow" && !web && s.Wire != "mqtt":
		io.Copy(io.Discard, r)
	case web:
		for {
			req, err := http.ReadRequest(r)
			if err != nil {
				return
			}
			io.Copy(io.Discard, req.Body)
			kind, code, body := "application/json", 410, `{"error":"This service has been discontinued."}`
			switch {
			case how == "hollow" && req.Header.Get("Upgrade") != "":
				fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", wire.WSAccept(req.Header.Get("Sec-WebSocket-Key")))
				io.Copy(io.Discard, r)
				return
			case how == "parked":
				kind, code, body = "text/html", 200, "<html><head><title>"+s.Host+"</title></head><body><h1>This domain is for sale!</h1></body></html>"
			case how == "goodbye":
				code, body = 200, `{"code":410,"msg":"This service has been discontinued."}`
			case s.Seed%3 == 0:
				kind, code, body = "text/html", 503, "<html><h1>503 Service Temporarily Unavailable</h1></html>"
			case s.Seed%3 == 1:
				kind, code, body = "text/plain", 404, "404 page not found\n"
			}
			fmt.Fprintf(conn, "HTTP/1.1 %d %s\r\nContent-Type: %s\r\nContent-Length: %d\r\n\r\n%s", code, http.StatusText(code), kind, len(body), body)
		}
	case s.Wire == "mqtt":
		var talk wire.Talk
		for buf := make([]byte, 4096); ; {
			n, err := r.Read(buf)
			if err != nil {
				return
			}
			list, err := talk.Feed(wire.Up, buf[:n], time.Now())
			if err != nil {
				return
			}
			for _, m := range list {
				var a *wire.Packet
				switch p := m.Packet; p.Type {
				case wire.Connect:
					a = &wire.Packet{Type: wire.Connack}
					if how != "hollow" {
						a.Codes = []byte{5}
						conn.Write(a.Bytes())
						return
					}
				case wire.Subscribe:
					a = &wire.Packet{Type: wire.Suback, ID: p.ID, Codes: p.Asked}
				case wire.Pingreq:
					a = &wire.Packet{Type: wire.Pingresp}
				}
				if a != nil {
					conn.Write(a.Bytes())
				}
			}
		}
	}
}
