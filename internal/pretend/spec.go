// Package pretend is a make-believe industry: companies that never existed,
// their servers, their phone apps, and the plugs and bulbs they sold.
//
// It is how Afterlife is demonstrated and tested without real hardware. A
// Spec is everything one company decided about how its gadgets talk. Some are
// written by hand for the demo; Invent makes up a new one from any number, so
// the learner can be tried on thousands of protocols nobody designed it for.
//
// The gadgets are strict on purpose. Like real firmware they check what they
// are told, ignore what they do not understand and hang up on a server that
// does not behave.
package pretend

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

// Range is the scale a gadget uses for a level that people see as 1 to 100.
type Range struct{ Low, High int }

// Of converts 0–100 to the gadget's own scale.
func (r *Range) Of(percent int) int {
	return r.Low + (percent*(r.High-r.Low)+sign(r.High-r.Low)*50)/100
}

// Percent converts back.
func (r *Range) Percent(v int) int {
	return ((v-r.Low)*200/(r.High-r.Low) + 1) / 2
}

func sign(n int) int {
	if n < 0 {
		return -1
	}
	return 1
}

// Boot is a first call some gadgets make to ask where they should connect.
type Boot struct {
	Host    string
	Port    int
	TLS     bool
	Path    string
	Post    bool // sends JSON; otherwise the serial number goes in the address
	GivesIP bool // answers with a number instead of a name
	Token   bool // answers with a token the gadget must show later
}

// Spec is one company's protocol.
type Spec struct {
	Seed  uint64
	Brand string
	Model string
	Kind  string // plug or bulb

	Host string
	Port int
	TLS  bool
	Boot *Boot

	Wire string // poll, mqtt, websocket, lines, frames
	Path string // poll and websocket; {id} is replaced
	End  string // lines: what ends a message

	Style    string            // json, csv, form or binary
	VerbKey  string            // the field that says what a message is; "" if none does
	VerbPath bool              // the address or topic says it instead
	Words    map[string]string // message kind → its word in this protocol
	NumWords bool              // the words are numbers
	Silent   map[string]bool   // kinds that are sent without their word
	TurnOn   bool              // "turn_on" and "turn_off" are words of their own
	Keys     map[string]string // meaning → field name
	Wrap     string            // values sit in an object of this name
	Stringed bool              // …which is itself written as a string
	Spaced   bool              // {"a": 1} instead of {"a":1}
	Shuffle  uint64            // decides the order of the fields

	Echo    bool   // answers repeat the number of the message they answer
	PushID  string // what numbers the company's own messages: "", count, ms
	Stamp   string // "", s, ms, s-text, ms-text, iso
	Zone    int    // hours the company's written times are ahead of UTC
	Drift   time.Duration
	Token   bool // handed out at login, shown with every later message
	Acks    bool // the company confirms state reports
	Welcome bool // the company answers a login
	Sync    bool // the company sends the wanted state right after login
	PingBy  string
	Every   time.Duration // between pings, or between polls
	Poll    string        // edge, level or hold
	Shifty  bool          // edge: idle answers have a different shape
	Full    bool          // commands carry the whole state
	Noise   bool          // answers contain changing values that mean nothing here
	Nonce   string        // commands carry a long number made up on the spot: "", hex, uuid
	Once    bool          // the gadget ignores a command it has seen before
	IDStyle string        // mac, digits, letters, uuid

	On, Off string // as written in JSON
	Bright  *Range
	Temp    *Range
	Color   string // "", hex, #hex, rgb, hsv, int, hsvhex

	Topics map[string]string // mqtt
	Client string            // mqtt client name, {id} replaced

	Frame Frame

	// What makes a gadget impossible to rescue.
	ChecksCert bool
	Signed     bool // the company signs its messages with a secret
	Sealed     bool // everything inside is encrypted
}

// Frame is how a binary protocol packs messages.
type Frame struct {
	Magic     []byte
	Version   bool
	LenFirst  bool // the length comes before the kind
	Seq       int  // bytes of message number: 0, 1, 2 or 4
	Len       int  // bytes of length
	Little    bool
	LenCounts string // body, rest or all
	ID        bool   // every message carries the serial number
	Check     string // "", sum8, xor8, crc8, crc16-modbus, crc16-ccitt, crc32
	CheckFrom int    // 0 = everything, otherwise after this many bytes
	End       []byte
	JSON      bool // the body is JSON
	TLV       bool // commands name the property they change
	Codes     map[string]byte
}

// Rescuable reports whether a program that only listens could ever stand in
// for this company.
func (s *Spec) Rescuable() bool { return !s.ChecksCert && !s.Signed && !s.Sealed }

// Controls lists what an owner can change.
func (s *Spec) Controls() []string {
	c := []string{"power"}
	if s.Bright != nil {
		c = append(c, "brightness")
	}
	if s.Temp != nil {
		c = append(c, "temperature")
	}
	if s.Color != "" {
		c = append(c, "color")
	}
	return c
}

// Hosts lists the names the gadget looks up.
func (s *Spec) Hosts() []string {
	if s.Boot != nil && s.Boot.Host != s.Host {
		return []string{s.Boot.Host, s.Host}
	}
	return []string{s.Host}
}

func (s *Spec) String() string {
	how := s.Wire
	if s.Wire == "poll" {
		how += "/" + s.Poll
	}
	if s.TLS {
		how += "+tls"
	}
	if s.Boot != nil {
		how += "+boot"
	}
	how += " " + s.Style
	switch {
	case s.ChecksCert:
		how += " (checks certificates)"
	case s.Signed:
		how += " (signed)"
	case s.Sealed:
		how += " (encrypted)"
	}
	return fmt.Sprintf("#%d %s, %s", s.Seed, s.Kind, how)
}

// NewID makes a serial number in the company's style.
func (s *Spec) NewID(r *rand.Rand) string {
	switch s.IDStyle {
	case "mac":
		return letters(r, "0123456789ABCDEF", 12)
	case "colons":
		m := letters(r, "0123456789ABCDEF", 12)
		return strings.Join([]string{m[:2], m[2:4], m[4:6], m[6:8], m[8:10], m[10:]}, ":")
	case "digits":
		return "10" + letters(r, "0123456789", 8)
	case "uuid":
		h := letters(r, "0123456789abcdef", 32)
		return h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-a" + h[17:20] + "-" + h[20:]
	}
	return "bf" + letters(r, "0123456789abcdefghijklmnopqrstuvwxyz", 14)
}

// NewKey makes a gadget's secret.
func (s *Spec) NewKey(r *rand.Rand) string {
	return letters(r, "0123456789abcdef", 32)
}

func letters(r *rand.Rand, from string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = from[r.IntN(len(from))]
	}
	return string(b)
}
