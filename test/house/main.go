// Command house plays a whole neighborhood in containers: the internet,
// companies, their gadgets, and a family that wants to keep them. Together
// with run.sh it rescues gadgets on a real network, through the real ports,
// with the real program and in real time.
package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/home"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
	"github.com/Aujasyarajput18/afterlife/internal/vnet"
)

const control = ":9000" // where run.sh and the family can pull the strings

func main() {
	log.SetFlags(log.Ltime)
	args := os.Args[1:]
	if len(args) < 3 {
		log.Fatal("this is part of run.sh")
	}
	var err error
	switch args[0] {
	case "internet":
		err = internet(args[1:])
	case "company":
		err = company(args[1], args[2])
	case "gadget":
		err = gadget(args[1], args[2])
	case "family":
		err = family(args[1], args[2:])
	default:
		err = fmt.Errorf("nobody can play %q", args[0])
	}
	if err != nil {
		log.Fatal(err)
	}
}

// born returns a brand, and the number and the key of the one gadget that it
// has sold.
func born(brand string) (*pretend.Spec, string, string) {
	for i, s := range pretend.Brands() {
		if s.Brand == brand {
			r := rand.New(rand.NewPCG(42, uint64(i)))
			return s, s.NewID(r), s.NewKey(r)
		}
	}
	log.Fatalf("nobody makes %s", brand)
	return nil, "", ""
}

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	json.NewEncoder(w).Encode(v)
}

// internet knows every name and the time.
func internet(companies []string) error {
	n := vnet.New()
	n.SetName("example.com", "203.0.113.80")
	first := map[string]string{}
	for _, c := range companies {
		brand, ip, _ := strings.Cut(c, "=")
		first[brand] = ip
		s, _, _ := born(brand)
		for _, name := range s.Hosts() {
			n.SetName(name, ip)
		}
	}
	names := pretend.PublicDNS(n)
	if _, err := (&relay.Real{}).Packets(53, names); err != nil {
		return err
	}
	http.HandleFunc("/name", func(w http.ResponseWriter, r *http.Request) {
		s, _, _ := born(r.FormValue("brand"))
		ip := cmp.Or(r.FormValue("ip"), first[s.Brand])
		for _, name := range s.Hosts() {
			n.SetName(name, ip)
		}
		log.Printf("%s now leads to %s", s.Brand, ip)
		reply(w, "done", nil)
	})
	return http.ListenAndServe(control, nil)
}

type building struct{}

func (building) Listen(port int) (net.Listener, error) {
	return net.Listen("tcp4", ":"+strconv.Itoa(port))
}

// shop is what the family can see of a company in its app.
type shop struct {
	Connected bool
	State     map[string]string
}

// company has one customer.
func company(brand, ip string) error {
	s, id, key := born(brand)
	c := pretend.NewCompany(s, ip)
	c.Sell(pretend.NewGadget(s, id, key, nil))
	if err := c.Start(building{}); err != nil {
		return err
	}
	http.HandleFunc("/state", func(w http.ResponseWriter, _ *http.Request) {
		_, state := c.Seen(id)
		reply(w, shop{c.Connected(id), state}, nil)
	})
	http.HandleFunc("/set", func(w http.ResponseWriter, r *http.Request) {
		reply(w, "done", c.Set(id, r.FormValue("control"), r.FormValue("value")))
	})
	http.HandleFunc("/end", func(w http.ResponseWriter, r *http.Request) {
		how := r.FormValue("how")
		log.Printf("the end: %s", how)
		if how == "refuse" {
			c.Stop()
		} else {
			c.Fade(how)
		}
		reply(w, "done", nil)
	})
	http.HandleFunc("/return", func(w http.ResponseWriter, _ *http.Request) {
		log.Print("back in business")
		c.Fade("")
		c.Stop()
		reply(w, "done", c.Start(building{}))
	})
	return http.ListenAndServe(control, nil)
}

// wall is a gadget's Wi-Fi. All it knows is the DNS server.
type wall struct{ dns string }

func (w wall) Dial(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp4", address)
}

func (w wall) Lookup(ctx context.Context, name string) (netip.Addr, error) {
	return pretend.LookupAt(ctx, name, func(q []byte) ([]byte, error) {
		return (&relay.Real{DNS: []string{w.dns + ":53"}}).Ask(ctx, q)
	})
}

// thing is what anybody can see who looks at a gadget.
type thing struct {
	Online  bool
	State   map[string]string
	Trouble string
}

func gadget(brand, dns string) error {
	s, id, key := born(brand)
	g := pretend.NewGadget(s, id, key, wall{dns})
	go g.Run(context.Background())
	http.HandleFunc("/state", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, thing{g.Online(), g.State(), g.Trouble()}, nil)
	})
	http.HandleFunc("/replug", func(w http.ResponseWriter, _ *http.Request) {
		g.Replug()
		reply(w, "done", nil)
	})
	http.HandleFunc("/press", func(w http.ResponseWriter, _ *http.Request) {
		g.Press()
		reply(w, "done", nil)
	})
	http.HandleFunc("/clock", func(w http.ResponseWriter, _ *http.Request) {
		now, err := clock(dns)
		reply(w, now, err)
	})
	return http.ListenAndServe(control, nil)
}

// item is one gadget that the family has.
type item struct {
	brand            string
	gadget, internet string
	company          string
	end              string // how its company ends
	returns          bool   // …and whether it comes back
	says             *log.Logger
	base             string
	id               string
}

type state struct {
	Gadgets   []home.GadgetView
	Strangers []home.StrangerView
	Ports     []home.PortView
	Version   string
}

var client = &http.Client{Timeout: 20 * time.Second}

// call talks to Afterlife or pulls a string. Everything is JSON.
func call(method, url string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequest(method, url, body)
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+os.Getenv("AFTERLIFE_KEY"))
	a, err := client.Do(r)
	if err != nil {
		return err
	}
	defer a.Body.Close()
	b, err := io.ReadAll(a.Body)
	if err != nil {
		return err
	}
	if a.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %s: %s", method, url, a.Status, bytes.TrimSpace(b))
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, out)
}

func (i *item) act(what string, in any) error {
	return call("POST", i.base+"/api/gadgets/"+i.id+"/"+what, in, nil)
}

func (i *item) view() (v home.GadgetView, err error) {
	return v, call("GET", i.base+"/api/gadgets/"+i.id, nil, &v)
}

func (i *item) look() (t thing) {
	call("GET", "http://"+i.gadget+control+"/state", nil, &t)
	return t
}

func (i *item) app() (s shop) {
	call("GET", "http://"+i.company+control+"/state", nil, &s)
	return s
}

func (i *item) pull(whose, what string) error {
	return call("POST", "http://"+whose+control+"/"+what, nil, nil)
}

// until waits for something, and complains if it takes too long.
func (i *item) until(limit time.Duration, what string, ok func() bool) error {
	began := time.Now()
	for !ok() {
		if time.Since(began) > limit {
			v, _ := i.view()
			b, _ := json.Marshal(v)
			return fmt.Errorf("after %v, still not: %s\nAfterlife: %s\nthe gadget: %+v\nthe app: %+v", limit, what, b, i.look(), i.app())
		}
		time.Sleep(500 * time.Millisecond)
	}
	i.says.Printf("%s (%.0f s)", what, time.Since(began).Seconds())
	return nil
}

// family plays through everything. The first part ends with the companies;
// the second begins after the computer has lost its power.
func family(at string, args []string) error {
	part, args := args[0], args[1:]
	var all []*item
	for _, a := range args {
		f := strings.Split(a, ",")
		all = append(all, &item{
			brand: f[0], gadget: f[1], company: f[2], end: f[3], returns: f[4] == "returns", internet: f[5],
			says: log.New(os.Stdout, fmt.Sprintf("%-9s ", f[0]), log.Ltime|log.Lmsgprefix), base: "http://" + at,
		})
	}
	if err := doors(at); err != nil {
		return err
	}
	var wait sync.WaitGroup
	wrong := make([]error, len(all))
	for n, i := range all {
		wait.Go(func() {
			play := i.first
			if part == "second" {
				play = i.second
			}
			if err := play(); err != nil {
				wrong[n] = fmt.Errorf("%s: %w", i.brand, err)
				i.says.Print("something went wrong")
			}
		})
	}
	wait.Wait()
	return errors.Join(wrong...)
}

// doors looks at Afterlife from outside.
func doors(at string) error {
	base := "http://" + at
	var s state
	for began := time.Now(); ; time.Sleep(time.Second) {
		err := call("GET", base+"/api/state", nil, &s)
		if err == nil {
			break
		}
		if time.Since(began) > 30*time.Second {
			return err
		}
	}
	for _, p := range s.Ports {
		if p.Error != "" {
			return fmt.Errorf("port %d: %s", p.Port, p.Error)
		}
	}
	r, _ := http.NewRequest("GET", base+"/api/state", nil)
	a, err := client.Do(r)
	if err != nil {
		return err
	}
	a.Body.Close()
	if a.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("without the key: %s", a.Status)
	}
	r.Host = "evil.example"
	if a, err = client.Do(r); err != nil {
		return err
	}
	a.Body.Close()
	if a.StatusCode != http.StatusMisdirectedRequest {
		return fmt.Errorf("under a strange name: %s", a.Status)
	}
	host, _, _ := net.SplitHostPort(at)
	if _, err := clock(host); err == nil {
		return errors.New("the clock is only for gadgets, but it answers everybody")
	}
	log.Printf("Afterlife %s has %d doors open, and asks for its key", s.Version, len(s.Ports))
	return nil
}

// clock asks a computer what time it is.
func clock(host string) (now time.Time, err error) {
	c, err := net.Dial("udp4", net.JoinHostPort(host, "123"))
	if err != nil {
		return now, err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	b := make([]byte, 48)
	b[0] = 4<<3 | 3
	if _, err := c.Write(b); err != nil {
		return now, err
	}
	if n, err := c.Read(b); err != nil || n < 48 {
		return now, fmt.Errorf("the clock does not answer: %v", err)
	}
	return time.Unix(int64(binary.BigEndian.Uint32(b[40:]))-2208988800, 0), nil
}

func (i *item) first() error {
	s, _, _ := born(i.brand)
	if err := i.until(time.Minute, "it works with its company", func() bool { return i.look().Online && i.app().Connected }); err != nil {
		return err
	}
	if err := i.until(30*time.Second, "Afterlife has noticed it", func() bool {
		var all state
		call("GET", i.base+"/api/state", nil, &all)
		return slices.ContainsFunc(all.Strangers, func(v home.StrangerView) bool { return v.Address == i.gadget && len(v.Names) > 0 })
	}); err != nil {
		return err
	}
	var v home.GadgetView
	in := home.Introduction{Name: "Our " + i.brand, Brand: i.brand, Model: s.Model, Kind: s.Kind, Address: i.gadget, Controls: s.Controls()}
	if err := call("POST", i.base+"/api/gadgets", in, &v); err != nil {
		return err
	}
	i.id = v.ID
	if err := i.pull(i.gadget, "replug"); err != nil {
		return err
	}
	if err := i.until(time.Minute, "it still does, and now everything goes through Afterlife", func() bool {
		v, _ := i.view()
		return v.Online && v.Ups > 0 && v.Downs > 0 && v.Charge == "company" && i.look().Online && i.app().Connected
	}); err != nil {
		return err
	}
	if err := i.lesson(); err != nil {
		return err
	}
	if err := i.drill(); err != nil {
		return err
	}
	if err := i.until(time.Minute, "it is back with its company", func() bool {
		v, _ := i.view()
		return v.Charge == "company" && v.Mode == relay.Standby && i.app().Connected
	}); err != nil {
		return err
	}
	if i.end == "vanish" { // the names lead to an address where nobody is
		if err := i.pull(i.internet, "name?ip=203.0.113.99&brand="+i.brand); err != nil {
			return err
		}
	}
	if err := i.pull(i.company, "end?how="+strings.Replace(i.end, "vanish", "refuse", 1)); err != nil {
		return err
	}
	return i.kept("its company is gone (" + i.end + "), and Afterlife has taken over")
}

// kept checks that the gadget works without its company.
func (i *item) kept(how string) error {
	if err := i.until(10*time.Minute, how, func() bool {
		v, _ := i.view()
		return v.Charge == "afterlife" && v.Online && i.look().Online
	}); err != nil {
		return err
	}
	var now time.Time
	if err := call("GET", "http://"+i.gadget+control+"/clock", nil, &now); err != nil {
		return err
	}
	if off := time.Since(now).Abs(); off > 5*time.Second {
		return fmt.Errorf("the clock is %v off", off)
	}
	for _, to := range []string{"on", "off", "on"} {
		if err := i.act("set", map[string]string{"control": "power", "value": to}); err != nil {
			return err
		}
		if err := i.until(45*time.Second, "Afterlife has switched it "+to, func() bool {
			v, _ := i.view()
			return i.look().State["power"] == to && v.Is["power"] == to
		}); err != nil {
			return err
		}
	}
	return nil
}

// lesson does what Afterlife asks for.
func (i *item) lesson() error {
	if err := i.act("lesson", map[string]string{"do": "start"}); err != nil {
		return err
	}
	began, unplugged := time.Now(), -1
	for time.Since(began) < 15*time.Minute {
		time.Sleep(500 * time.Millisecond)
		v, err := i.view()
		if err != nil {
			return err
		}
		l := v.Lesson
		if l == nil || l.State == "finished" || l.State == "failed" {
			if v.Verdict != "ready" || v.Proof == nil || v.Proof.Right != v.Proof.Of {
				return fmt.Errorf("the lesson: %+v %s %q %+v", l, v.Verdict, v.Why, v.Proof)
			}
			i.says.Printf("the lesson is over (%.0f s): %d of %d hidden messages foreseen", time.Since(began).Seconds(), v.Proof.Right, v.Proof.Of)
			return nil
		}
		if l.State != "running" {
			continue
		}
		switch s := l.Steps[l.At]; {
		case s.Do == "replug" && unplugged != l.At:
			unplugged = l.At
			time.Sleep(time.Second)
			err = i.pull(i.gadget, "replug")
		case s.Do == "replug" && l.Manual && i.look().Online:
			err = i.act("lesson", map[string]any{"do": "did", "step": l.At})
		case s.Do == "set":
			time.Sleep(time.Duration(800+rand.IntN(1500)) * time.Millisecond)
			if err = i.pull(i.company, "set?control="+s.Control+"&value="+strings.Replace(s.Value, "#", "%23", 1)); err == nil {
				time.Sleep(time.Duration(2000+rand.IntN(1000)) * time.Millisecond)
				err = i.act("lesson", map[string]any{"do": "did", "step": l.At})
			}
		}
		if err != nil {
			return err
		}
	}
	return errors.New("the lesson never ends")
}

// drill tries it without the company, and looks closely.
func (i *item) drill() error {
	if err := i.act("drill", map[string]string{"do": "start"}); err != nil {
		return err
	}
	worked := map[string]bool{}
	seen := -1
	var d *home.DrillView
	if err := i.until(8*time.Minute, "the shutdown drill has run", func() bool {
		v, _ := i.view()
		if d = v.Drill; d == nil {
			return false
		}
		for n, t := range d.Trials {
			if t.Do == "set" && t.State == "done" && n > seen {
				seen = n
				got := i.look().State[t.Control]
				ok := pack.SameValue(t.Control, got, t.Value)
				if !ok {
					i.says.Printf("%s should be %s, but it is %s", t.Control, t.Value, got)
				}
				before, known := worked[t.Control]
				worked[t.Control] = ok && (before || !known)
			}
		}
		return d.State != "running"
	}); err != nil {
		return err
	}
	if d.State != "asking" || slices.ContainsFunc(d.Trials, func(t home.Trial) bool { return t.State != "done" }) {
		return fmt.Errorf("the drill: %+v", d)
	}
	if len(worked) == 0 {
		return errors.New("nothing was tried in the drill")
	}
	for control, ok := range worked {
		if !ok {
			return fmt.Errorf("the drill did not really change the %s", control)
		}
	}
	return i.act("drill", map[string]any{"do": "saw", "worked": worked})
}

// second is the time after the power cut.
func (i *item) second() error {
	var all state
	if err := call("GET", i.base+"/api/state", nil, &all); err != nil {
		return err
	}
	n := slices.IndexFunc(all.Gadgets, func(v home.GadgetView) bool { return v.Brand == i.brand })
	if n < 0 {
		return errors.New("Afterlife has forgotten it")
	}
	i.id = all.Gadgets[n].ID
	if err := i.kept("after a power cut, Afterlife looks after it again"); err != nil {
		return err
	}
	if err := i.pull(i.gadget, "press"); err != nil {
		return err
	}
	if err := i.until(20*time.Second, "somebody pressed its button, and Afterlife knows", func() bool {
		v, _ := i.view()
		return i.look().State["power"] == "off" && v.Is["power"] == "off"
	}); err != nil {
		return err
	}
	if !i.returns {
		return nil
	}
	// This takes a while: Afterlife looks every minute, and gives nothing back
	// within two minutes after somebody has used the gadget.
	if err := i.pull(i.internet, "name?brand="+i.brand); err != nil {
		return err
	}
	if err := i.pull(i.company, "return"); err != nil {
		return err
	}
	if err := i.until(6*time.Minute, "its company is back and looks after it again", func() bool {
		v, _ := i.view()
		return v.Charge == "company" && !v.Trying && i.app().Connected
	}); err != nil {
		return err
	}
	if err := i.pull(i.company, "set?control=power&value=on"); err != nil {
		return err
	}
	return i.until(20*time.Second, "its app switches it on, as in the old days", func() bool { return i.look().State["power"] == "on" })
}
