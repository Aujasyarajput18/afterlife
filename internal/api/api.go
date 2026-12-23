// Package api serves the dashboard, and the interface behind it that other
// programs at home can use too.
//
// Whoever can use it can switch things on and off in somebody's home, so it
// is careful: it only listens to this computer unless the owner sets a key,
// and it ignores everything that other websites try through the browser.
package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/demo"
	"github.com/Aujasyarajput18/afterlife/internal/home"
	"github.com/Aujasyarajput18/afterlife/internal/relay"
)

// Options say what the server shows.
type Options struct {
	Home    *home.Home
	World   *demo.World // the pretend house, in a demo
	Pages   fs.FS
	Version string
	Key     string   // asked from everybody who is not at this computer
	Names   []string // more names this computer goes by, such as pi.local
}

// Server is the dashboard's server.
type Server struct {
	o   Options
	mux *http.ServeMux

	mu    sync.Mutex
	home  *home.Home
	world *demo.World
	fresh chan struct{} // closed when the demo starts over

	guard sync.Mutex
	wrong map[netip.Addr]time.Time // when a device last had a wrong key
}

// New prepares a server.
func New(o Options) *Server {
	s := &Server{o: o, mux: http.NewServeMux(), home: o.Home, world: o.World, fresh: make(chan struct{}), wrong: map[netip.Addr]time.Time{}}
	s.routes()
	return s
}

func (s *Server) now() (*home.Home, *demo.World, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.home, s.world, s.fresh
}

// ServeHTTP answers one request, if it may be answered.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	if !s.known(r.Host) {
		// Somebody's website could have a name that leads to this computer.
		fail(w, http.StatusMisdirectedRequest, fmt.Errorf("this dashboard is not known as %q; open it by its address", r.Host))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !s.ours(r) {
		fail(w, http.StatusForbidden, errors.New("this request came from another website"))
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/login" {
		if err := s.allowed(w, r); err != nil {
			refuse(w, err)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// known reports whether a request was meant for this computer.
func (s *Server) known(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	return host == "localhost" || slices.ContainsFunc(s.o.Names, func(n string) bool { return strings.EqualFold(n, host) })
}

// ours reports whether a request that changes something comes from the
// dashboard itself, or from a program, but not from another website.
func (s *Server) ours(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
		return false
	}
	// Forms on other websites cannot send these.
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return kind == "application/json" || kind == "application/yaml"
}

const cookie = "afterlife"

func pass(key string) string {
	sum := sha256.Sum256([]byte("afterlife dashboard\x00" + key))
	return hex.EncodeToString(sum[:])
}

var (
	errNoKey    = errors.New("this dashboard needs its key")
	errWrongKey = errors.New("that is not the key")
	errTooFast  = errors.New("that was a wrong key; wait a second before you try again")
)

func refuse(w http.ResponseWriter, err error) {
	if err == errTooFast {
		w.Header().Set("Retry-After", "1")
		fail(w, http.StatusTooManyRequests, err)
		return
	}
	fail(w, http.StatusUnauthorized, err)
}

func (s *Server) allowed(w http.ResponseWriter, r *http.Request) error {
	if s.o.Key == "" {
		return nil
	}
	if a, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && a.Addr().Unmap().IsLoopback() && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("Forwarded") == "" {
		return nil
	}
	if given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return s.fits(r, given, s.o.Key)
	}
	c, err := r.Cookie(cookie)
	if err != nil {
		return errNoKey
	}
	if err = s.fits(r, c.Value, pass(s.o.Key)); err == errWrongKey { // the key was changed
		http.SetCookie(w, &http.Cookie{Name: cookie, Path: "/", MaxAge: -1})
	}
	return err
}

// fits compares a key with the right one. After a wrong key, a device has to
// wait for a second, so guessing takes forever.
func (s *Server) fits(r *http.Request, given, right string) error {
	a, _ := netip.ParseAddrPort(r.RemoteAddr)
	s.guard.Lock()
	defer s.guard.Unlock()
	now := time.Now()
	maps.DeleteFunc(s.wrong, func(_ netip.Addr, at time.Time) bool { return now.Sub(at) >= time.Second })
	if _, ok := s.wrong[a.Addr()]; ok || len(s.wrong) >= 20 { // a device can have many addresses
		return errTooFast
	}
	if !same(given, right) {
		s.wrong[a.Addr()] = now
		return errWrongKey
	}
	return nil
}

func same(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Key string }
	if !read(w, r, &in) {
		return
	}
	if s.o.Key != "" {
		if err := s.fits(r, in.Key, s.o.Key); err != nil {
			refuse(w, err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: pass(s.o.Key), Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 365 * 24 * 3600, Secure: r.TLS != nil})
	send(w, map[string]bool{"ok": true})
}

func fail(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, fmt.Errorf("this request makes no sense: %w", err))
		return false
	}
	return true
}

// done answers a request that changed something.
func done(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		send(w, map[string]bool{"ok": true})
	case errors.Is(err, home.ErrUnknown), errors.Is(err, home.ErrNoLesson), errors.Is(err, home.ErrNoPack):
		fail(w, http.StatusNotFound, err)
	case errors.Is(err, home.ErrBusy):
		fail(w, http.StatusConflict, err)
	default:
		fail(w, http.StatusBadRequest, err)
	}
}

// State is everything a page shows.
type State struct {
	home.View
	Version string     `json:"version"`
	Demo    *demo.View `json:"demo,omitempty"`
}

func (s *Server) state() State {
	h, w, _ := s.now()
	v := State{View: h.View(), Version: s.o.Version}
	if w != nil {
		d := w.View()
		v.Demo = &d
	}
	return v
}

// events keeps a page up to date: it sends the whole state whenever something
// has changed, at most ten times a second.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	out := http.NewResponseController(w)
	for r.Context().Err() == nil {
		h, _, fresh := s.now()
		changes, stop := h.Watch()
		beat := time.NewTicker(20 * time.Second)
		for again := true; again; {
			b, err := json.Marshal(s.state())
			if err == nil {
				_, err = fmt.Fprintf(w, "data: %s\n\n", b)
			}
			if err != nil || out.Flush() != nil {
				stop()
				beat.Stop()
				return
			}
			time.Sleep(100 * time.Millisecond)
			select {
			case <-changes:
			case <-beat.C:
			case <-fresh:
				again = false
			case <-r.Context().Done():
				again = false
			}
		}
		stop()
		beat.Stop()
	}
}

type act func(g *home.Gadget, w http.ResponseWriter, r *http.Request)

func (s *Server) gadget(f act) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, _, _ := s.now()
		g, err := h.Get(r.PathValue("id"))
		if err != nil {
			fail(w, http.StatusNotFound, err)
			return
		}
		f(g, w, r)
	}
}

// show answers with something that a gadget can tell about itself.
func show[T any](f func(*home.Gadget) (T, error)) act {
	return func(g *home.Gadget, w http.ResponseWriter, _ *http.Request) {
		v, err := f(g)
		if err != nil {
			done(w, err)
			return
		}
		send(w, v)
	}
}

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("POST /api/login", s.login)
	m.HandleFunc("GET /api/state", func(w http.ResponseWriter, _ *http.Request) { send(w, s.state()) })
	m.HandleFunc("GET /api/events", s.events)
	m.HandleFunc("POST /api/gadgets", func(w http.ResponseWriter, r *http.Request) {
		var in home.Introduction
		if !read(w, r, &in) {
			return
		}
		h, _, _ := s.now()
		g, err := h.Add(in)
		if err != nil {
			done(w, err)
			return
		}
		send(w, g.View())
	})
	m.HandleFunc("GET /api/gadgets/{id}", s.gadget(func(g *home.Gadget, w http.ResponseWriter, _ *http.Request) { send(w, g.View()) }))
	m.HandleFunc("PATCH /api/gadgets/{id}", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		var in struct{ Name, Brand, Model, Address *string }
		if !read(w, r, &in) {
			return
		}
		if in.Address != nil {
			if err := g.Relocate(*in.Address); err != nil {
				done(w, err)
				return
			}
		}
		is := g.View()
		for from, to := range map[*string]*string{in.Name: &is.Name, in.Brand: &is.Brand, in.Model: &is.Model} {
			if from != nil {
				*to = *from
			}
		}
		done(w, g.Rename(is.Name, is.Brand, is.Model))
	}))
	m.HandleFunc("DELETE /api/gadgets/{id}", func(w http.ResponseWriter, r *http.Request) {
		h, _, _ := s.now()
		done(w, h.Remove(r.PathValue("id")))
	})
	m.HandleFunc("POST /api/gadgets/{id}/set", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		var in struct{ Control, Value string }
		if read(w, r, &in) {
			done(w, g.Set(in.Control, in.Value))
		}
	}))
	m.HandleFunc("POST /api/gadgets/{id}/mode", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		var in struct{ Mode relay.Mode }
		if read(w, r, &in) {
			done(w, g.SetMode(in.Mode))
		}
	}))
	m.HandleFunc("POST /api/gadgets/{id}/lesson", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		var in struct {
			Do    string
			Step  int
			Value string
		}
		if !read(w, r, &in) {
			return
		}
		switch in.Do {
		case "start":
			done(w, g.Teach())
		case "did":
			done(w, g.Did(in.Step, in.Value, false))
		case "skip":
			done(w, g.Did(in.Step, "", true))
		case "finish":
			done(w, g.Finish())
		case "cancel":
			done(w, g.Cancel())
		default:
			done(w, fmt.Errorf("a lesson cannot %q", in.Do))
		}
	}))
	m.HandleFunc("POST /api/gadgets/{id}/drill", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		var in struct {
			Do     string
			Worked map[string]bool
		}
		if !read(w, r, &in) {
			return
		}
		switch in.Do {
		case "start":
			done(w, g.Drill())
		case "saw":
			done(w, g.Saw(in.Worked))
		case "stop":
			done(w, g.Undrill())
		default:
			done(w, fmt.Errorf("a drill cannot %q", in.Do))
		}
	}))
	m.HandleFunc("POST /api/gadgets/{id}/hunt", s.gadget(func(g *home.Gadget, w http.ResponseWriter, _ *http.Request) { done(w, g.Hunt()) }))
	m.HandleFunc("POST /api/gadgets/{id}/borrow", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		var in struct{ Pack string }
		if read(w, r, &in) {
			done(w, g.Borrow(in.Pack))
		}
	}))
	m.HandleFunc("GET /api/gadgets/{id}/lines", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		send(w, g.Lines(after))
	}))
	m.HandleFunc("GET /api/gadgets/{id}/learned", s.gadget(show(func(g *home.Gadget) (home.Learned, error) {
		if p := g.Pack(); p != nil {
			return home.Explain(p), nil
		}
		return home.Learned{}, home.ErrNoPack
	})))
	m.HandleFunc("GET /api/gadgets/{id}/exam", s.gadget(show((*home.Gadget).Exam)))
	m.HandleFunc("GET /api/gadgets/{id}/conversation", s.gadget(show((*home.Gadget).Conversation)))
	m.HandleFunc("GET /api/gadgets/{id}/share", s.gadget(show((*home.Gadget).Share)))
	m.HandleFunc("GET /api/gadgets/{id}/pack.yaml", s.gadget(func(g *home.Gadget, w http.ResponseWriter, _ *http.Request) {
		p := g.Pack()
		if p == nil {
			done(w, home.ErrNoPack)
			return
		}
		attach(w, "application/yaml", slug(p.Gadget.Name)+".yaml")
		p.Write(w)
	}))
	m.HandleFunc("PUT /api/gadgets/{id}/pack", s.gadget(func(g *home.Gadget, w http.ResponseWriter, r *http.Request) {
		err := g.Import(http.MaxBytesReader(w, r.Body, 2<<20), r.URL.Query().Get("sure") == "yes")
		if odd := (*home.Suspicious)(nil); errors.As(err, &odd) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnprocessableEntity)
			json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "links": odd.Links})
			return
		}
		done(w, err)
	}))
	m.HandleFunc("GET /api/gadgets/{id}/lesson.alrec", s.gadget(func(g *home.Gadget, w http.ResponseWriter, _ *http.Request) {
		rec, err := g.Recording()
		if err != nil {
			done(w, err)
			return
		}
		attach(w, "application/x-ndjson", slug(rec.Gadget)+".alrec")
		rec.Write(w)
	}))
	m.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, http.StatusNotFound, errors.New("there is nothing here"))
	})
	if s.world != nil {
		s.demo()
	}
	pages := http.FileServerFS(s.o.Pages)
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead || strings.HasSuffix(r.URL.Path, ".go") {
			http.NotFound(w, r)
			return
		}
		pages.ServeHTTP(w, r)
	})
}

func attach(w http.ResponseWriter, kind, name string) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
}

func slug(name string) string {
	s := strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return '-'
	}, name), "-")
	if s == "" {
		return "gadget"
	}
	return s
}

// demo adds what only exists in the pretend house.
func (s *Server) demo() {
	do := func(name string, f func(w *demo.World, thing, control, value string, on bool) error) {
		s.mux.HandleFunc("POST /api/demo/"+name, func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Thing, Control, Value string
				On                    bool
			}
			if read(w, r, &in) {
				_, world, _ := s.now()
				done(w, f(world, in.Thing, in.Control, in.Value, in.On))
			}
		})
	}
	do("tap", func(w *demo.World, thing, control, value string, _ bool) error { return w.Tap(thing, control, value) })
	do("press", func(w *demo.World, thing, _, _ string, _ bool) error { return w.Press(thing) })
	do("replug", func(w *demo.World, thing, _, _ string, _ bool) error { return w.Replug(thing) })
	do("power", func(w *demo.World, thing, _, _ string, on bool) error { return w.Power(thing, on) })
	do("teach", func(w *demo.World, thing, _, _ string, _ bool) error { return w.Teach(thing) })
	do("reset", func(*demo.World, string, string, string, bool) error { return s.reset() })
}

// reset starts the demo over.
func (s *Server) reset() error {
	w, err := demo.Start()
	if err != nil {
		return err
	}
	s.mu.Lock()
	old, fresh := s.world, s.fresh
	s.world, s.home, s.fresh = w, w.Home, make(chan struct{})
	s.mu.Unlock()
	close(fresh)
	old.Close()
	return nil
}

// Close ends whatever the server is showing.
func (s *Server) Close() error {
	h, w, _ := s.now()
	if w != nil {
		w.Close()
		return nil
	}
	return h.Close()
}

var _ io.Closer = (*Server)(nil)
