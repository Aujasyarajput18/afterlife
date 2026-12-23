// Package pack is the rescue pack: everything Afterlife needs to stand in for
// one kind of gadget's company, written as data that people can read.
//
// A pack never contains code. It says what the gadget says, what to answer,
// and how to ask it for something. Text is kept exactly as the company wrote
// it, with holes like {{time}} where a value has to be filled in.
package pack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
	"go.yaml.in/yaml/v3"
	"golang.org/x/net/publicsuffix"
)

// Format is the version of the pack format.
const Format = 1

// Controls lists everything an owner can change, in the order it is shown.
var Controls = []string{"power", "brightness", "temperature", "color"}

// Pack is one rescue pack.
type Pack struct {
	Format   int                `yaml:"afterlife"`
	Gadget   Gadget             `yaml:"gadget"`
	Servers  map[string]*Server `yaml:"servers"`
	Says     []*Say             `yaml:"says"`
	Commands []*Command         `yaml:"commands"`
	Beats    []*Beat            `yaml:"beats,omitempty"`
	Proof    *Proof             `yaml:"proof,omitempty"`
}

// Gadget says what the pack is for.
type Gadget struct {
	Name    string `yaml:"name"`
	Brand   string `yaml:"brand,omitempty"`
	Model   string `yaml:"model,omitempty"`
	Kind    string `yaml:"kind"`              // plug or bulb
	Pretend bool   `yaml:"pretend,omitempty"` // made up, for demos and tests
	Single  bool   `yaml:"single,omitempty"`  // only works for the one gadget it was learned from
	Notes   string `yaml:"notes,omitempty"`
}

// Server is one of the company's servers that the gadget talks to.
type Server struct {
	Host   string      `yaml:"host"` // the name the gadget looks up
	Port   int         `yaml:"port"`
	TLS    bool        `yaml:"tls,omitempty"`
	Speaks string      `yaml:"speaks"` // http, websocket, mqtt or raw
	Split  *wire.Split `yaml:"split,omitempty"`
}

// Say is something the gadget says, and what happens then.
type Say struct {
	Name string            `yaml:"name"`
	To   string            `yaml:"to"`
	Type string            `yaml:"type"`           // as in wire.Message
	Head string            `yaml:"head,omitempty"` // "POST /v1/poll" or a topic; * is any one part
	With map[string]string `yaml:"with,omitempty"` // fields and the values they must have
	Has  []string          `yaml:"has,omitempty"`  // fields that must be there

	Reports  []Report   `yaml:"reports,omitempty"`  // what it says about itself
	Answer   *Message   `yaml:"answer,omitempty"`   // nil: the company says nothing
	Hold     Duration   `yaml:"hold,omitempty"`     // wait this long for news before answering
	Delivers bool       `yaml:"delivers,omitempty"` // commands travel as the answer to this
	Then     []*Message `yaml:"then,omitempty"`     // said right after the answer
	Seen     int        `yaml:"seen,omitempty"`     // how often it was in the recording
}

// Report is where a message says how the gadget is doing.
type Report struct {
	Control string `yaml:"control"`
	At      string `yaml:"at"`
	Codec   `yaml:",inline"`
	Little  bool `yaml:"little,omitempty"` // bytes: least significant first
}

// Command is how the company changes something on the gadget.
type Command struct {
	Sets    []string `yaml:"sets"`
	To      string   `yaml:"to"`
	Message *Message `yaml:"message"`
	Seen    int      `yaml:"seen,omitempty"`
}

// Beat is something the company says again and again.
type Beat struct {
	To      string   `yaml:"to"`
	Every   Duration `yaml:"every"`
	Message *Message `yaml:"message"`
	Seen    int      `yaml:"seen,omitempty"`
}

// Message is a template for something the company says.
type Message struct {
	Status  string          `yaml:"status,omitempty"`  // http: "200 OK"
	Headers []string        `yaml:"headers,omitempty"` // http, in the company's own order
	Topic   string          `yaml:"topic,omitempty"`   // mqtt
	QoS     int             `yaml:"qos,omitempty"`
	Retain  bool            `yaml:"retain,omitempty"`
	Bytes   string          `yaml:"bytes,omitempty"` // binary, as hex; comes before the text
	Text    string          `yaml:"text,omitempty"`
	Holes   map[string]Hole `yaml:"holes,omitempty"`
}

// Hole says where a value comes from. Exactly one source is set.
type Hole struct {
	Copy    string  `yaml:"copy,omitempty"`    // a field of the message being answered
	Recall  string  `yaml:"recall,omitempty"`  // a field of something the gadget said before…
	From    string  `yaml:"from,omitempty"`    // …under this name
	Control string  `yaml:"control,omitempty"` // what the owner wants
	Clock   string  `yaml:"clock,omitempty"`   // s, ms, http, or a date layout
	Count   string  `yaml:"count,omitempty"`   // one more each time: per connection, or always
	Invent  *Invent `yaml:"invent,omitempty"`  // made up when it is needed
	Address bool    `yaml:"address,omitempty"` // where Afterlife itself can be reached
	Unknown *string `yaml:"unknown,omitempty"` // nobody knows what it means; this one was in the recording

	Codec  `yaml:",inline"`
	Zone   int  `yaml:"zone,omitempty"`   // clock: seconds ahead of UTC
	Start  int  `yaml:"start,omitempty"`  // count: the first number
	Size   int  `yaml:"size,omitempty"`   // bytes: how many this takes
	Little bool `yaml:"little,omitempty"` // bytes: least significant first
	Guess  bool `yaml:"guess,omitempty"`  // the learner could not be sure
}

// UUID as the letters of an Invent makes up a UUID.
const UUID = "uuid"

// Invent describes a value the company makes up, such as a session token.
type Invent struct {
	Letters string `yaml:"letters"`
	Length  int    `yaml:"length"`
	Keep    string `yaml:"keep,omitempty"` // use the same one wherever this name appears
}

// Codec is how a control's value is written.
type Codec struct {
	Values map[string]string `yaml:"values,omitempty"`     // on and off
	Scale  []int             `yaml:"scale,omitempty,flow"` // the number at 0% and at 100%
	Color  string            `yaml:"color,omitempty"`
}

// Proof records how well the pack did on conversations it had not seen.
type Proof struct {
	Date     string `yaml:"date" json:"date"`
	Minutes  int    `yaml:"minutes" json:"minutes"` // length of the recording
	Actions  int    `yaml:"actions" json:"actions"` // things the owner did in the company's app
	Hidden   string `yaml:"hidden" json:"hidden"`   // the share of the recording kept back for the test
	Right    int    `yaml:"right" json:"right"`
	Of       int    `yaml:"of" json:"of"`
	Drill    string `yaml:"drill,omitempty" json:"drill,omitempty"` // when a real gadget last passed the shutdown drill
	Guesses  int    `yaml:"guesses,omitempty" json:"guesses,omitempty"`
	Recorder string `yaml:"recorder,omitempty" json:"recorder,omitempty"`
}

// Duration is written the way people write it: 20s, 1m30s.
type Duration time.Duration

// MarshalYAML writes it.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// UnmarshalYAML reads it.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	*d = Duration(v)
	return err
}

const maxPack = 1 << 20

// Read loads a pack and checks it.
func Read(from io.Reader) (*Pack, error) {
	b, err := io.ReadAll(io.LimitReader(from, maxPack+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxPack {
		return nil, errors.New("this pack is too large")
	}
	var head struct {
		Format int `yaml:"afterlife"`
	}
	if err := yaml.Unmarshal(b, &head); err != nil || head.Format == 0 {
		return nil, errors.New("this is not an Afterlife rescue pack")
	}
	if head.Format > Format {
		return nil, fmt.Errorf("this pack needs a newer Afterlife (format %d)", head.Format)
	}
	p := &Pack{}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(p); err != nil {
		return nil, fmt.Errorf("this pack is damaged: %w", err)
	}
	return p, p.Check()
}

// Write saves a pack.
func (p *Pack) Write(w io.Writer) error {
	var n yaml.Node
	if err := n.Encode(p); err != nil {
		return err
	}
	readable(&n)
	e := yaml.NewEncoder(w)
	e.SetIndent(2)
	if err := e.Encode(&n); err != nil {
		return err
	}
	return e.Close()
}

// readable writes text that would be invisible, such as the end of a line, in
// a way that people can see.
func readable(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!str" && strings.TrimSpace(n.Value) == "" {
		n.Style = yaml.DoubleQuotedStyle
	}
	for _, c := range n.Content {
		readable(c)
	}
}

// Can lists what the owner will be able to change.
func (p *Pack) Can() (out []string) {
	for _, c := range Controls {
		if p.Settles(c) || slices.ContainsFunc(p.Commands, func(x *Command) bool { return slices.Contains(x.Sets, c) }) {
			out = append(out, c)
		}
	}
	return out
}

// Settles reports whether ordinary answers already tell the gadget what this
// control should be, so nothing has to be sent when it changes.
func (p *Pack) Settles(control string) bool {
	return slices.ContainsFunc(p.Says, func(s *Say) bool { return s.Answer.Mentions(control) })
}

// Main lists the servers that tell the gadget what to do. Without them it is
// of no use, whatever the others say.
func (p *Pack) Main() (out []string) {
	for _, name := range slices.Sorted(maps.Keys(p.Servers)) {
		if slices.ContainsFunc(p.Commands, func(c *Command) bool { return c.To == name }) ||
			slices.ContainsFunc(p.Says, func(s *Say) bool {
				return s.To == name && slices.ContainsFunc(Controls, s.Answer.Mentions)
			}) {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return slices.Sorted(maps.Keys(p.Servers))
	}
	return out
}

// clouds rent names to everybody, so neighbors have nothing in common.
var clouds = regexp.MustCompile(`\.(amazonaws\.com(\.cn)?|aliyuncs\.com|azure-devices\.net|windows\.net|googleapis\.com|myqcloud\.com)$`)

// Domain is the part of a host name that its owner has paid for:
// lamp.example for mq.eu.lamp.example.
func Domain(host string) string {
	host = strings.ToLower(strings.Trim(host, "."))
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil && !isAddress(host) && !clouds.MatchString(host) {
		return d
	}
	return host
}

// Mentions reports whether a message tells the gadget what a control should be.
func (m *Message) Mentions(control string) bool {
	if m == nil {
		return false
	}
	for _, h := range m.Holes {
		if h.Control == control {
			return true
		}
	}
	return false
}

// Guesses counts the values the learner was not sure about.
func (p *Pack) Guesses() (n int) {
	p.each(func(_ string, m *Message) {
		for _, h := range m.Holes {
			if h.Guess {
				n++
			}
		}
	})
	return n
}

func (p *Pack) each(f func(where string, m *Message)) {
	for _, s := range p.Says {
		if s.Answer != nil {
			f("the answer to "+s.Name, s.Answer)
		}
		for _, m := range s.Then {
			f("what follows "+s.Name, m)
		}
	}
	for _, c := range p.Commands {
		if c.Message != nil {
			f("the command for "+strings.Join(c.Sets, " and "), c.Message)
		}
	}
	for _, b := range p.Beats {
		if b.Message != nil {
			f("a regular message", b.Message)
		}
	}
}

var (
	holeName = regexp.MustCompile(`\{\{([a-z][a-z0-9_]*)\}\}`)
	hostName = regexp.MustCompile(`^[a-zA-Z0-9_]([a-zA-Z0-9_.-]{0,250}[a-zA-Z0-9])?$`)
	hexText  = regexp.MustCompile(`^([0-9a-fA-F]{2})*$`)
	named    = regexp.MustCompile(`^[a-z0-9][a-z0-9 _-]{0,59}$`)
)

// HoleNames lists the holes in a text, in order.
func HoleNames(text string) (out []string) {
	for _, m := range holeName.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

// Walk goes through a text, telling holes from what is written out.
func Walk(text string, literal, hole func(string)) {
	at := 0
	for _, r := range holeName.FindAllStringIndex(text, -1) {
		literal(text[at:r[0]])
		hole(text[r[0]+2 : r[1]-2])
		at = r[1]
	}
	literal(text[at:])
}

// FillHoles replaces every hole in a text.
func FillHoles(text string, with func(name string) string) string {
	var b strings.Builder
	Walk(text, func(s string) { b.WriteString(s) }, func(name string) { b.WriteString(with(name)) })
	return b.String()
}

// Check looks for anything in a pack that could not work or should not be
// trusted. Packs come from strangers.
func (p *Pack) Check() error {
	var bad []error
	fail := func(format string, a ...any) { bad = append(bad, fmt.Errorf(format, a...)) }
	if p.Format != Format {
		fail("the format should be %d", Format)
	}
	if p.Gadget.Name == "" || len(p.Gadget.Name) > 100 {
		fail("the gadget needs a name of at most 100 letters")
	}
	if p.Gadget.Kind != "plug" && p.Gadget.Kind != "bulb" {
		fail("the gadget's kind should be plug or bulb, not %q", p.Gadget.Kind)
	}
	if len(p.Servers) == 0 || len(p.Servers) > 20 {
		fail("a pack needs between 1 and 20 servers")
	}
	if len(p.Says) == 0 || len(p.Says) > 200 || len(p.Commands) > 100 || len(p.Beats) > 20 {
		fail("a pack needs between 1 and 200 things the gadget says, at most 100 commands and 20 beats")
	}
	for name, s := range p.Servers {
		switch {
		case s == nil || !named.MatchString(name):
			fail("a server has no proper name")
			continue
		case !hostName.MatchString(s.Host) && !isAddress(s.Host):
			fail("server %s: %q is not a host name", name, s.Host)
		case s.Port < 1 || s.Port > 65535:
			fail("server %s: port %d does not exist", name, s.Port)
		case !slices.Contains([]string{"http", "websocket", "mqtt", "raw"}, s.Speaks):
			fail("server %s: unknown language %q", name, s.Speaks)
		}
		if err := checkSplit(s.Split); err != nil {
			fail("server %s: %w", name, err)
		}
	}
	names := map[string]bool{}
	for i, s := range p.Says {
		if s == nil || !named.MatchString(s.Name) {
			fail("message %d has no proper name", i+1)
			continue
		}
		if names[s.Name] {
			fail("two messages are called %q", s.Name)
		}
		names[s.Name] = true
		if p.Servers[s.To] == nil {
			fail("%s: there is no server %q", s.Name, s.To)
		}
		if s.Hold < 0 || time.Duration(s.Hold) > 10*time.Minute {
			fail("%s: holding an answer for %v is not possible", s.Name, time.Duration(s.Hold))
		}
		for _, r := range s.Reports {
			if !slices.Contains(Controls, r.Control) || r.At == "" {
				fail("%s: a report is incomplete", s.Name)
			}
			if err := r.Codec.check(r.Control); err != nil {
				fail("%s: %w", s.Name, err)
			}
		}
	}
	for _, c := range p.Commands {
		if c == nil || c.Message == nil || len(c.Sets) == 0 || p.Servers[c.To] == nil {
			fail("a command is incomplete")
			continue
		}
		for _, x := range c.Sets {
			if !slices.Contains(Controls, x) {
				fail("nothing is called %q", x)
			}
		}
	}
	for _, b := range p.Beats {
		if b == nil || b.Message == nil || p.Servers[b.To] == nil || time.Duration(b.Every) < time.Second || time.Duration(b.Every) > 24*time.Hour {
			fail("a regular message is incomplete, or comes more than once a second")
		}
	}
	if len(bad) == 0 {
		p.each(func(where string, m *Message) {
			if err := m.check(names); err != nil {
				fail("%s: %w", where, err)
			}
		})
	}
	return errors.Join(bad...)
}

func isAddress(s string) bool { _, err := netip.ParseAddr(s); return err == nil }

func checkSplit(s *wire.Split) error {
	if s == nil {
		return nil
	}
	switch s.By {
	case "line":
		if s.End == "" || len(s.End) > 8 {
			return errors.New("lines need an ending")
		}
	case "json", "piece":
	case "frame":
		f := s.Frame
		if f == nil || !hexText.MatchString(f.Start) || !hexText.MatchString(f.End) || len(f.Start) > 32 || len(f.End) > 32 {
			return errors.New("the message format is incomplete")
		}
		if l := f.Length; l != nil && (l.At < 0 || l.At > 256 || l.Size < 1 || l.Size > 4 || l.Add < -65536 || l.Add > 65536) {
			return errors.New("the length field is impossible")
		}
		if k := f.Kind; k != nil && (k.At < 0 || k.At > 256 || k.Size < 1 || k.Size > 4) {
			return errors.New("the kind field is impossible")
		}
		if f.Length == nil && f.End == "" && (f.Size < 1 || f.Size > 65536) {
			return errors.New("nothing says how long a message is")
		}
		if c := f.Check; c != nil {
			if _, ok := wire.FindMethod(c.Method); !ok || c.Before < 1 || c.Before > 64 || c.From < 0 || c.From > 256 || c.Until < 0 || c.Until > 64 {
				return errors.New("the checksum is impossible")
			}
		}
	default:
		return fmt.Errorf("cannot split messages by %q", s.By)
	}
	return nil
}

func (m *Message) check(says map[string]bool) error {
	if len(m.Text) > 64<<10 || len(m.Bytes) > 128<<10 || len(m.Headers) > 100 || len(m.Holes) > 200 {
		return errors.New("the message is too large")
	}
	if strings.ContainsAny(m.Status, "\r\n") || strings.ContainsAny(m.Topic, "\x00+#") || m.QoS < 0 || m.QoS > 1 {
		return errors.New("the message is malformed")
	}
	used := map[string]bool{}
	for _, h := range m.Headers {
		if strings.ContainsAny(h, "\r\n") || !strings.Contains(h, ":") {
			return fmt.Errorf("%q is not a header", h)
		}
	}
	for _, text := range append([]string{m.Bytes, m.Text, m.Topic}, m.Headers...) {
		for _, name := range HoleNames(text) {
			used[name] = true
			if _, ok := m.Holes[name]; !ok {
				return fmt.Errorf("nothing says what goes into {{%s}}", name)
			}
		}
	}
	if !hexText.MatchString(strings.ReplaceAll(FillHoles(m.Bytes, func(string) string { return "" }), " ", "")) {
		return errors.New("the bytes are not written as hex")
	}
	for _, name := range HoleNames(m.Bytes) {
		if v := m.Holes[name].Unknown; v != nil && !hexText.MatchString(*v) {
			return fmt.Errorf("{{%s}} is not written as hex", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(m.Holes)) {
		h := m.Holes[name]
		if !used[name] {
			return fmt.Errorf("{{%s}} is not used", name)
		}
		sources := 0
		for _, set := range []bool{h.Copy != "", h.Recall != "", h.Control != "", h.Clock != "", h.Count != "", h.Invent != nil, h.Address, h.Unknown != nil} {
			if set {
				sources++
			}
		}
		switch {
		case sources != 1:
			return fmt.Errorf("{{%s}} needs exactly one source", name)
		case h.Recall != "" && !says[h.From]:
			return fmt.Errorf("{{%s}} remembers %q, which the gadget never says", name, h.From)
		case h.Control != "" && !slices.Contains(Controls, h.Control):
			return fmt.Errorf("{{%s}}: nothing is called %q", name, h.Control)
		case h.Count != "" && h.Count != "connection" && h.Count != "always":
			return fmt.Errorf("{{%s}} counts per %q", name, h.Count)
		case h.Invent != nil && (h.Invent.Length < 1 || h.Invent.Length > 1024 || h.Invent.Letters == "" || len(h.Invent.Letters) > 256):
			return fmt.Errorf("{{%s}} cannot be made up like that", name)
		case h.Size < 0 || h.Size > 8 || h.Zone < -86400 || h.Zone > 86400:
			return fmt.Errorf("{{%s}} has an impossible size or time zone", name)
		}
		if h.Control != "" {
			if err := h.Codec.check(h.Control); err != nil {
				return fmt.Errorf("{{%s}}: %w", name, err)
			}
		}
	}
	return nil
}
