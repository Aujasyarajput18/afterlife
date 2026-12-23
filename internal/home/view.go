package home

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// View is everything the dashboard shows at one moment.
type View struct {
	Now       time.Time      `json:"now"`
	Address   string         `json:"address"` // of this computer
	Was       string         `json:"was"`     // where the gadgets still look for it, if that is somewhere else
	Asked     *time.Time     `json:"asked"`   // when a device last asked for a name
	Detour    bool           `json:"detour"`  // the router asks in place of the gadgets
	Ports     []PortView     `json:"ports"`
	Gadgets   []GadgetView   `json:"gadgets"`
	Strangers []StrangerView `json:"strangers"`
}

// PortView is one door that Afterlife opened, or could not open.
type PortView struct {
	Port    int    `json:"port"`
	Packets bool   `json:"packets,omitempty"` // UDP
	Error   string `json:"error,omitempty"`
}

// StrangerView is a device that nobody has introduced yet.
type StrangerView struct {
	Address string    `json:"address"`
	Names   []string  `json:"names"`
	Seen    time.Time `json:"seen"`
	Match   *Match    `json:"match,omitempty"`
}

// Match is a pack that fits a gadget.
type Match struct {
	Pack string `json:"pack"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	From string `json:"from,omitempty"` // the gadget of this home that it was learned from
}

// GadgetView is a gadget on the dashboard.
type GadgetView struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Brand   string            `json:"brand"`
	Model   string            `json:"model"`
	Kind    string            `json:"kind"`
	Address string            `json:"address"`
	Lost    bool              `json:"lost"`     // another device has its address now
	App     []string          `json:"app"`      // what its company's app can change
	Can     []string          `json:"can"`      // what Afterlife can change
	Mode    relay.Mode        `json:"mode"`     //
	Online  bool              `json:"online"`   //
	Charge  string            `json:"charge"`   // who answers it: company, afterlife or nobody
	Gone    *time.Time        `json:"gone"`     // since when the company is out of reach
	Parted  bool              `json:"parted"`   // it was gone for too long to get the gadget back by itself
	Strange bool              `json:"strange"`  // it answers, but not the way the pack says
	Trying  bool              `json:"trying"`   // it can be reached again, and has to show that it is really back
	Heard   *time.Time        `json:"heard"`    // when the gadget last said something
	Is      map[string]string `json:"is"`       // what it says it does
	Want    map[string]string `json:"want"`     //
	Result  map[string]string `json:"result"`   // of the last command: done or failed
	Verdict string            `json:"verdict"`  //
	Why     []string          `json:"why"`      //
	Notes   []string          `json:"notes"`    //
	From    string            `json:"from"`     // where the pack is from
	Pack    bool              `json:"pack"`     //
	Single  bool              `json:"single"`   //
	Proof   *pack.Proof       `json:"proof"`    //
	Tested  *Tested           `json:"tested"`   // the last drill
	Refused string            `json:"refused"`  // the server whose certificate it insists on
	Hosts   []string          `json:"hosts"`    // whom it talks to
	Silent  bool              `json:"silent"`   // it asks for names but does not connect
	Lessons bool              `json:"recorded"` //
	Lesson  *LessonView       `json:"lesson"`   //
	Drill   *DrillView        `json:"drill"`    //
	Hunt    *float64          `json:"hunt"`     // how far the search for its port is
	Match   *Match            `json:"match"`    //
	Ups     int               `json:"ups"`      // messages from it
	Downs   int               `json:"downs"`    // …and to it
	Lines   int               `json:"lines"`    //
}

// LessonView is a lesson on the dashboard.
type LessonView struct {
	Steps   []Step    `json:"steps"`
	At      int       `json:"at"`
	Since   time.Time `json:"since"`
	Wait    float64   `json:"wait,omitempty"`   // seconds that this step takes
	Manual  bool      `json:"manual,omitempty"` // the owner has to say when the gadget is back
	Known   []string  `json:"known"`
	Deaf    bool      `json:"deaf,omitempty"` // Afterlife does not hear what the owner does
	State   string    `json:"state"`
	Problem string    `json:"problem,omitempty"`
}

// DrillView is a drill on the dashboard.
type DrillView struct {
	Trials []Trial `json:"trials"`
	At     int     `json:"at"`
	State  string  `json:"state"`
	Stay   float64 `json:"stay"` // seconds that the last part takes
}

func when(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func list[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return slices.Clone(s)
}

func table(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return maps.Clone(m)
}

// View takes a snapshot.
func (h *Home) View() View {
	v := View{Now: time.Now(), Address: h.o.Net.Address().String(), Ports: []PortView{}, Gadgets: []GadgetView{}, Strangers: []StrangerView{}}
	ports := h.relay.Ports()
	for _, p := range slices.SortedFunc(maps.Keys(ports), func(a, b int) int { return cmp.Compare(max(a, -a), max(b, -b)) }) {
		x := PortView{Port: max(p, -p), Packets: p < 0}
		if err := ports[p]; err != nil {
			x.Error = err.Error()
		}
		v.Ports = append(v.Ports, x)
	}
	for _, g := range h.list() {
		v.Gadgets = append(v.Gadgets, g.View())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if a := h.asked.Load(); a != nil {
		v.Asked = when(a.at)
		if own := h.o.Net.Address(); a.address != own && own.IsValid() {
			v.Was = a.address.String()
		}
	}
	v.Detour = !h.detour.IsZero() && (v.Asked == nil || v.Asked.Before(h.detour))
	shelf := h.shelf()
	for _, s := range slices.SortedFunc(maps.Values(h.strangers), func(a, b *Stranger) int { return b.Seen.Compare(a.Seen) }) {
		v.Strangers = append(v.Strangers, StrangerView{Address: s.Address.String(), Names: list(s.Names), Seen: s.Seen, Match: match(shelf, s.Names, "")})
	}
	return v
}

func match(shelf []shelved, names []string, self string) *Match {
	for _, x := range shelf {
		if x.from != "" && x.from == self {
			continue
		}
		if fits(x.pack, names) {
			return &Match{Pack: x.name, Name: x.pack.Gadget.Name, Kind: x.pack.Gadget.Kind, From: x.home}
		}
	}
	return nil
}

// View takes a snapshot of one gadget.
func (g *Gadget) View() GadgetView {
	s := g.relay.Status()
	g.h.mu.Lock()
	defer g.h.mu.Unlock()
	d := g.saved
	verdict, why := d.judge()
	v := GadgetView{
		ID: d.ID, Name: d.Name, Brand: d.Brand, Model: d.Model, Kind: d.Kind, Address: d.Address.String(), Lost: d.Lost, App: list(d.Controls), Can: []string{},
		Mode: s.Mode, Online: s.Online, Is: table(s.Is), Want: table(s.Want), Gone: when(s.Gone), Parted: d.Parted, Strange: s.Strange, Trying: s.Trying,
		Verdict: verdict, Why: list(why), Notes: list(d.Notes), From: d.From, Tested: d.Drill, Hosts: []string{},
		Lessons: d.Verdict != "" && d.From == "lesson" || g.recording != nil,
	}
	for name := range s.Distrust {
		v.Refused = name
	}
	if g.pack != nil {
		v.Pack, v.Can, v.Single, v.Proof = true, g.pack.Can(), g.pack.Gadget.Single, g.pack.Proof
		for _, name := range slices.Sorted(maps.Keys(g.pack.Servers)) {
			v.Hosts = append(v.Hosts, g.pack.Servers[name].Host)
		}
	}
	g.live.Lock()
	v.Heard, v.Ups, v.Downs, v.Lines, v.Result = when(g.heard), g.ups, g.downs, g.said, table(g.facts)
	names := slices.Clone(g.names)
	v.Silent = !g.looked.IsZero() && time.Since(g.looked) > 10*time.Second
	g.live.Unlock()
	if len(v.Hosts) == 0 {
		v.Hosts = list(names)
	}
	switch {
	case s.Local:
		v.Charge = "afterlife"
	case v.Gone != nil:
		v.Charge = "nobody"
	default:
		v.Charge = "company"
	}
	if g.pack == nil || g.saved.From != "lesson" {
		v.Match = match(g.h.shelf(), append(names, v.Hosts...), d.ID)
		if g.pack != nil {
			v.Match = nil
		}
	}
	if l := g.lesson; l != nil {
		x := &LessonView{Steps: slices.Clone(l.steps), At: l.at, Since: l.since, Manual: l.manual, Known: list(l.known), Deaf: l.deaf, State: l.state, Problem: l.problem}
		if l.at < len(l.steps) && l.steps[l.at].Do == "wait" {
			x.Wait = g.quiet(l.steps[l.at]).Seconds()
		}
		v.Lesson = x
	}
	if t := g.drill; t != nil {
		v.Drill = &DrillView{Trials: slices.Clone(t.trials), At: t.at, State: t.state, Stay: g.h.o.Quiet.Seconds()}
	}
	if g.hunt != nil {
		far := g.hunt.far
		v.Hunt = &far
	}
	return v
}
