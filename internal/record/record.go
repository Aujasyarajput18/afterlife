// Package record keeps what a gadget and its company said to each other, in a
// file that people can read: one small JSON object per line.
package record

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync"
	"time"
	"unicode/utf8"
)

// Format is the version of the file format.
const Format = 1

// What can happen in a recording.
const (
	Open    = "open"    // the gadget connected
	Up      = "up"      // the gadget said something
	Down    = "down"    // the company said something
	Close   = "close"   // the connection ended
	Mark    = "mark"    // the owner changed something in the company's app
	DNS     = "dns"     // the gadget looked up a name
	Refused = "refused" // the gadget did not trust Afterlife's certificate
)

// Event is one line of a recording.
type Event struct {
	At      float64 `json:"t"` // seconds since the recording began
	Kind    string  `json:"e"`
	Conn    int     `json:"c,omitempty"`
	Host    string  `json:"host,omitempty"`
	Port    int     `json:"port,omitempty"`
	TLS     bool    `json:"tls,omitempty"`
	Since   float64 `json:"since,omitempty"` // a mark: the action happened between then and t
	Control string  `json:"control,omitempty"`
	Value   string  `json:"value,omitempty"`
	By      string  `json:"by,omitempty"` // who closed a connection: gadget, company or afterlife
	Text    string  `json:"text,omitempty"`
	Hex     string  `json:"hex,omitempty"`
}

// Data returns the bytes that were sent.
func (e *Event) Data() []byte {
	if e.Hex != "" {
		b, _ := hex.DecodeString(e.Hex)
		return b
	}
	return []byte(e.Text)
}

func (e *Event) setData(b []byte) {
	readable := utf8.Valid(b)
	for _, c := range b {
		readable = readable && (c >= ' ' || c == '\n' || c == '\r' || c == '\t') && c != 0x7f
	}
	if readable {
		e.Text = string(b)
	} else {
		e.Hex = hex.EncodeToString(b)
	}
}

// Recording is everything one gadget and its company said for a while.
type Recording struct {
	Gadget  string
	Started time.Time
	Events  []Event
}

type header struct {
	Format  int       `json:"afterlife_recording"`
	Gadget  string    `json:"gadget,omitempty"`
	Started time.Time `json:"started"`
}

// Time is the moment an event happened.
func (r *Recording) Time(e *Event) time.Time {
	return r.Started.Add(time.Duration(math.Round(e.At*1e6)) * time.Microsecond)
}

// Length says how long the recording is.
func (r *Recording) Length() time.Duration {
	if len(r.Events) == 0 {
		return 0
	}
	return time.Duration(r.Events[len(r.Events)-1].At * float64(time.Second))
}

// Marks lists what the owner did in the company's app.
func (r *Recording) Marks() (out []Event) {
	for _, e := range r.Events {
		if e.Kind == Mark {
			out = append(out, e)
		}
	}
	return out
}

// With returns a copy of a recording in which the owner did something else.
func (r *Recording) With(marks []Event) *Recording {
	events := slices.DeleteFunc(slices.Clone(r.Events), func(e Event) bool { return e.Kind == Mark })
	events = append(events, marks...)
	slices.SortStableFunc(events, func(a, b Event) int { return cmp.Compare(a.At, b.At) })
	return &Recording{Gadget: r.Gadget, Started: r.Started, Events: events}
}

// Until returns the part of a recording before a moment.
func (r *Recording) Until(at float64) *Recording {
	n := slices.IndexFunc(r.Events, func(e Event) bool { return e.At >= at })
	if n < 0 {
		n = len(r.Events)
	}
	return &Recording{Gadget: r.Gadget, Started: r.Started, Events: r.Events[:n]}
}

// Write saves a recording.
func (r *Recording) Write(w io.Writer) error {
	b := bufio.NewWriter(w)
	enc := json.NewEncoder(b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(header{Format, r.Gadget, r.Started}); err != nil {
		return err
	}
	for i := range r.Events {
		if err := enc.Encode(&r.Events[i]); err != nil {
			return err
		}
	}
	return b.Flush()
}

const maxLine = 4 << 20

// Read loads a recording. A half-written last line, left by a computer that
// lost power, is ignored.
func Read(from io.Reader) (*Recording, error) {
	in := bufio.NewReader(from)
	r := &Recording{}
	for n := 1; ; n++ {
		line, err := readLine(in)
		last := errors.Is(err, io.EOF)
		if err != nil && !last {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if line = bytes.TrimSpace(line); len(line) > 0 {
			if n == 1 {
				var h header
				if err := json.Unmarshal(line, &h); err != nil || h.Format == 0 {
					return nil, errors.New("this is not an Afterlife recording")
				}
				if h.Format > Format {
					return nil, fmt.Errorf("this recording was made by a newer Afterlife (format %d)", h.Format)
				}
				r.Gadget, r.Started = h.Gadget, h.Started
			} else {
				var e Event
				if err := json.Unmarshal(line, &e); err != nil {
					if last {
						break
					}
					return nil, fmt.Errorf("line %d: %w", n, err)
				}
				if e.At < 0 || e.At > 1e9 || e.Since < 0 || e.Since > e.At {
					return nil, fmt.Errorf("line %d: impossible time", n)
				}
				r.Events = append(r.Events, e)
			}
		}
		if last {
			break
		}
	}
	if r.Started.IsZero() {
		return nil, errors.New("this is not an Afterlife recording")
	}
	slices.SortStableFunc(r.Events, func(a, b Event) int {
		switch {
		case a.At < b.At:
			return -1
		case a.At > b.At:
			return 1
		}
		return 0
	})
	return r, nil
}

func readLine(in *bufio.Reader) ([]byte, error) {
	var out []byte
	for {
		part, err := in.ReadSlice('\n')
		if out = append(out, part...); len(out) > maxLine {
			return nil, errors.New("the line is too long")
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return out, err
		}
	}
}

// Recorder writes down what happens as it happens. It is safe to use from
// many connections at once.
type Recorder struct {
	mu    sync.Mutex
	r     Recording
	conns int
	size  int
	limit int
	to    io.Writer // every event also goes here, when set
	watch func(Event)
}

// NewRecorder starts a recording. When to is not nil each event is written
// there at once, so nothing is lost if the computer is switched off.
func NewRecorder(gadget string, to io.Writer) (*Recorder, error) {
	c := &Recorder{r: Recording{Gadget: gadget, Started: time.Now().Truncate(time.Millisecond)}, to: to, limit: 64 << 20}
	if to == nil {
		return c, nil
	}
	b, err := json.Marshal(header{Format, gadget, c.r.Started})
	if err == nil {
		_, err = to.Write(append(b, '\n'))
	}
	return c, err
}

// Watch calls f with every new event.
func (c *Recorder) Watch(f func(Event)) {
	c.mu.Lock()
	c.watch = f
	c.mu.Unlock()
}

func (c *Recorder) add(e Event) {
	c.mu.Lock()
	if c.size += len(e.Text) + len(e.Hex); c.size > c.limit {
		c.mu.Unlock()
		return
	}
	e.At = math.Round(time.Since(c.r.Started).Seconds()*1000) / 1000
	c.r.Events = append(c.r.Events, e)
	if c.to != nil {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if enc.Encode(&e) == nil {
			c.to.Write(b.Bytes())
		}
	}
	f := c.watch
	c.mu.Unlock()
	if f != nil {
		f(e)
	}
}

// Open notes a new connection and returns its number.
func (c *Recorder) Open(host string, port int, tls bool) int {
	c.mu.Lock()
	c.conns++
	n := c.conns
	c.mu.Unlock()
	c.add(Event{Kind: Open, Conn: n, Host: host, Port: port, TLS: tls})
	return n
}

// Said notes bytes that were sent. kind is Up or Down.
func (c *Recorder) Said(conn int, kind string, data []byte) {
	e := Event{Kind: kind, Conn: conn}
	e.setData(data)
	c.add(e)
}

// Closed notes the end of a connection.
func (c *Recorder) Closed(conn int, by string) { c.add(Event{Kind: Close, Conn: conn, By: by}) }

// Mark notes that the owner changed something in the company's app at some
// moment since then. The control "button" is the one on the gadget itself.
func (c *Recorder) Mark(control, value string, since time.Time) {
	at := math.Round(max(0, since.Sub(c.r.Started).Seconds())*1000) / 1000
	c.add(Event{Kind: Mark, Control: control, Value: value, Since: at})
}

// Lookup notes a name the gadget asked for.
func (c *Recorder) Lookup(name string) { c.add(Event{Kind: DNS, Host: name}) }

// Refused notes that the gadget hung up when it saw Afterlife's certificate.
func (c *Recorder) Refused(host string, port int) {
	c.add(Event{Kind: Refused, Host: host, Port: port, TLS: true})
}

// Recording returns everything so far.
func (c *Recorder) Recording() *Recording {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.r
	r.Events = slices.Clone(r.Events)
	return &r
}
