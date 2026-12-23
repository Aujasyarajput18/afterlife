package home

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/engine"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/record"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// Saved is what is kept about a gadget.
type Saved struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`            // what the family calls it
	Brand    string     `json:"brand,omitempty"` // what it says on the box
	Model    string     `json:"model,omitempty"`
	Kind     string     `json:"kind"`
	Address  netip.Addr `json:"address"`
	Hardware string     `json:"hardware,omitempty"` // the address built into it
	Lost     bool       `json:"lost,omitempty"`     // something else has its address now
	Names    []string   `json:"names,omitempty"`    // what it looks up
	Controls []string   `json:"controls"`           // what its company's app can change
	Mode     relay.Mode `json:"mode"`
	Verdict  string     `json:"verdict,omitempty"` // of the lesson
	Why      []string   `json:"why,omitempty"`
	Notes    []string   `json:"notes,omitempty"`
	From     string     `json:"from,omitempty"`   // where the pack is from: lesson, library or file
	Drill    *Tested    `json:"drill,omitempty"`  // the last shutdown drill
	Company  relay.Past `json:"company,omitzero"` // whether it still works
	Parted   bool       `json:"parted,omitempty"` // it was gone for so long that Afterlife took the gadget for good
	Ports    []int      `json:"ports,omitempty"`  // that had to be searched for
	Added    time.Time  `json:"added"`
}

// Tested is the outcome of a shutdown drill.
type Tested struct {
	At     time.Time         `json:"at"`
	Passed bool              `json:"passed"`
	Worked map[string]bool   `json:"worked,omitempty"` // by control
	Why    map[string]string `json:"why,omitempty"`
}

type file struct {
	Version int        `json:"afterlife_home"`
	Address netip.Addr `json:"address,omitzero"` // where the gadgets last found this computer
	Gadgets []*Saved   `json:"gadgets"`
}

const (
	homeFile   = "home.json"
	packFile   = "pack.yaml"
	memoryFile = "memory.json"
	lessonFile = "lesson.alrec"
	lessonPart = "lesson.alrec.part"
	before     = ".before" // the version before the last change
)

func makeDir(dir string) error { return os.MkdirAll(dir, 0o700) }

func (h *Home) path(id, name string) string { return filepath.Join(h.o.Dir, "gadgets", id, name) }

// write replaces a file in one go, so that a power cut never leaves half of
// one behind. The files can hold passwords of gadgets: they are for the owner
// only.
func write(name string, data []byte) error {
	if err := makeDir(filepath.Dir(name)); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	return err
}

// save writes what has changed, and nothing else: most of these computers run
// from a memory card, which wears out. The memories of the gadgets change all
// the time, so they are only written now and then.
func (h *Home) save(memories bool) error {
	if h.o.Dir == "" {
		return nil
	}
	all := h.list()
	h.mu.Lock()
	defer h.mu.Unlock()
	out := file{Version: 1, Gadgets: []*Saved{}}
	if a := h.asked.Load(); a != nil {
		out.Address = a.address
	}
	var bad []error
	for _, g := range all {
		g.live.Lock()
		g.saved.Names = slices.Sorted(slices.Values(g.names)) // the order changes all the time
		g.live.Unlock()
		g.saved.Company = g.relay.Past()
		out.Gadgets = append(out.Gadgets, g.saved)
		if m, ok := g.relay.Memory(); ok && (memories || g.urgent.Load()) {
			b, err := json.Marshal(m)
			if err == nil && !bytes.Equal(b, g.written) {
				if err = write(h.path(g.saved.ID, memoryFile), b); err == nil {
					g.written = b
					g.urgent.Store(false)
				}
			}
			bad = append(bad, err)
		}
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err == nil && !bytes.Equal(b, h.written) {
		name := filepath.Join(h.o.Dir, homeFile)
		if h.written != nil { // memory cards forget things
			bad = append(bad, write(name+before, append(slices.Clone(h.written), '\n')))
		}
		if err = write(name, append(slices.Clone(b), '\n')); err == nil {
			h.written = b
		}
	}
	return errors.Join(append(bad, err)...)
}

var (
	goodID     = regexp.MustCompile(`^[0-9a-f]{12}$`)
	errDamaged = errors.New("is damaged")
)

// readHome reads the list of gadgets.
func readHome(name string) (in file, b []byte, err error) {
	if b, err = os.ReadFile(name); err != nil {
		return in, nil, err
	}
	if err := json.Unmarshal(b, &in); err != nil || in.Version == 0 {
		return in, nil, fmt.Errorf("%s %w", name, errDamaged)
	}
	if in.Version > 1 {
		return in, nil, errors.New("this home was looked after by a newer Afterlife")
	}
	return in, b, nil
}

// load reads everything back.
func (h *Home) load() error {
	if h.o.Dir == "" {
		return nil
	}
	name := filepath.Join(h.o.Dir, homeFile)
	in, b, err := readHome(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.Is(err, errDamaged):
		// Without Afterlife, everything that asks it for names is offline. An
		// old list is better than that.
		old, _, worse := readHome(name + before)
		if worse != nil {
			return err
		}
		in, b = old, nil
		h.o.Problem(err.Error() + "; Afterlife goes on with the version before it")
	case err != nil:
		return err
	}
	if in.Address.IsValid() {
		h.asked.Store(&asked{address: in.Address})
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.written = bytes.TrimSuffix(b, []byte("\n"))
	for _, s := range in.Gadgets {
		if s == nil || !goodID.MatchString(s.ID) || !s.Address.Is4() || h.gadgets[s.ID] != nil {
			continue
		}
		g := h.settle(s, netip.Addr{}) // it cannot connect before everything is in place
		if b, err := os.ReadFile(h.path(s.ID, packFile)); err == nil {
			if g.pack, err = pack.Read(bytes.NewReader(b)); err != nil {
				g.pack = nil
				s.From, s.Verdict, s.Why, s.Notes, s.Drill = "", "", nil, nil, nil
				h.o.Problem(fmt.Sprintf("the rescue pack of %s: %v", s.Name, err))
			}
		}
		if b, err := os.ReadFile(h.path(s.ID, memoryFile)); err == nil {
			if json.Unmarshal(b, &g.memory) != nil {
				g.memory = engine.Memory{}
			}
			// The computer may have been switched off before the last numbers
			// were written: leave some out rather than use one twice.
			for name := range g.memory.Counts {
				g.memory.Counts[name] += 1000
			}
		}
		if g.pack == nil && (s.Mode == relay.Standby || s.Mode == relay.Local) {
			s.Mode = relay.Watch
		}
		if g.prepare(); !s.Lost {
			h.relay.Move(g.relay, s.Address)
		}
	}
	return nil
}

// prepare gives the relay what it needs for this gadget.
func (g *Gadget) prepare() {
	g.live.Lock()
	g.guide = g.pack
	g.live.Unlock()
	g.h.relay.Open(g.saved.Ports...)
	if g.pack != nil {
		g.relay.Use(g.pack)
		g.relay.Remember(g.memory)
	}
	g.relay.SetMode(g.saved.Mode)
	g.relay.Recall(g.saved.Company)
	g.part()
}

// adopt gives a gadget its rescue pack. h.mu is held.
func (g *Gadget) adopt(p *pack.Pack, from string) error {
	g.pack, g.saved.From, g.saved.Drill = p, from, nil
	g.memory = engine.Memory{}
	if err := g.keepPack(); err != nil {
		return err
	}
	g.live.Lock()
	g.guide = p
	g.live.Unlock()
	g.relay.Use(p)
	return nil
}

// product is what the gadget is called in the shop. Packs are named after it:
// what the family calls the thing is nobody else's business.
func (s *Saved) product(p *pack.Pack) string {
	if name := strings.TrimSpace(s.Brand + " " + s.Model); name != "" {
		return name
	}
	if p != nil {
		for _, server := range slices.Sorted(maps.Keys(p.Servers)) {
			if parts := strings.Split(p.Servers[server].Host, "."); len(parts) > 1 {
				return s.Kind + " of " + strings.Join(parts[len(parts)-2:], ".")
			}
		}
	}
	return s.Kind
}

func (g *Gadget) keepPack() error {
	if g.h.o.Dir == "" {
		return nil
	}
	var b bytes.Buffer
	if err := g.pack.Write(&b); err != nil {
		return err
	}
	return write(g.h.path(g.saved.ID, packFile), b.Bytes())
}

func (h *Home) discard(id string) error {
	if h.o.Dir == "" || !goodID.MatchString(id) {
		return nil
	}
	return os.RemoveAll(filepath.Join(h.o.Dir, "gadgets", id))
}

// Recording returns the last lesson, from memory or from the disk.
func (g *Gadget) Recording() (*record.Recording, error) {
	g.h.mu.Lock()
	r, name := g.recording, g.h.path(g.saved.ID, lessonFile)
	g.h.mu.Unlock()
	if r != nil {
		return r, nil
	}
	if g.h.o.Dir == "" {
		return nil, ErrNoLesson
	}
	f, err := os.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoLesson
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if r, err = record.Read(f); err != nil {
		return nil, err
	}
	g.h.mu.Lock()
	g.recording = r
	g.h.mu.Unlock()
	return r, nil
}

// ErrNoLesson means that nothing was ever recorded for this gadget.
var ErrNoLesson = errors.New("nothing has been recorded for this gadget")
