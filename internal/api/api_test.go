package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/demo"
	"github.com/Aujasyarajput18/afterlife/internal/home"
	"github.com/Aujasyarajput18/afterlife/internal/pack"
	"github.com/Aujasyarajput18/afterlife/internal/pretend"
	"github.com/Aujasyarajput18/afterlife/packs"
	"github.com/Aujasyarajput18/afterlife/web"
)

// empty is a home in which nothing has happened yet.
func empty(t *testing.T, o Options) *Server {
	t.Helper()
	h, err := home.Open(home.Options{Net: pretend.NewTown().NewHome().Computer()})
	if err != nil {
		t.Fatal(err)
	}
	o.Home, o.Pages = h, web.Files
	s := New(o)
	t.Cleanup(func() { s.Close() })
	return s
}

type request struct {
	method, path, body string
	host, from         string
	header             map[string]string
}

func send1(s http.Handler, q request) *httptest.ResponseRecorder {
	if q.method == "" {
		q.method = "GET"
	}
	r := httptest.NewRequest(q.method, "http://localhost:5252"+q.path, strings.NewReader(q.body))
	r.Host = "localhost:5252"
	if q.host != "" {
		r.Host = q.host
	}
	r.RemoteAddr = "127.0.0.1:50000"
	if q.from != "" {
		r.RemoteAddr = q.from + ":50000"
	}
	if q.method != "GET" {
		r.Header.Set("Content-Type", "application/json")
	}
	for k, v := range q.header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

const lamp = `{"name":"Lamp","kind":"bulb","address":"192.168.1.40","controls":["power","color"]}`

func TestPages(t *testing.T) {
	s := empty(t, Options{})
	for path, kind := range map[string]string{"/": "text/html", "/app.js": "text/javascript", "/style.css": "text/css", "/icon.svg": "image/svg+xml", "/api/state": "application/json"} {
		w := send1(s, request{path: path})
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), kind) {
			t.Errorf("%s: %d %s", path, w.Code, w.Header().Get("Content-Type"))
		}
		if c := w.Header().Get("Content-Security-Policy"); !strings.Contains(c, "default-src 'none'") || strings.Contains(c, "unsafe") {
			t.Errorf("%s: content policy %q", path, c)
		}
	}
	for _, path := range []string{"/web.go", "/nothing", "/api/nothing", "/api/demo/tap", "/../go.mod"} {
		if w := send1(s, request{path: path}); w.Code == 200 {
			t.Errorf("%s is served", path)
		}
	}
}

// TestIntruders tries what other websites and other devices could try.
func TestIntruders(t *testing.T) {
	s := empty(t, Options{Key: "right key", Names: []string{"pi.local"}})
	const outside = "192.168.1.77"
	add := request{method: "POST", path: "/api/gadgets", body: lamp}
	with := func(q request, change func(*request)) request {
		q.header = map[string]string{}
		change(&q)
		return q
	}
	for name, c := range map[string]struct {
		q    request
		code int
	}{
		"another website's name leads here":  {with(add, func(q *request) { q.host = "evil.example" }), 421},
		"…even for reading":                  {request{path: "/api/state", host: "evil.example:5252"}, 421},
		"…and to an address on the internet": {request{path: "/api/state", host: "203.0.113.9"}, 421},
		"a page of another website asks":     {with(add, func(q *request) { q.header["Origin"] = "https://evil.example" }), 403},
		"a page in a sandbox asks":           {with(add, func(q *request) { q.header["Origin"] = "null" }), 403},
		"the browser says it is cross-site":  {with(add, func(q *request) { q.header["Sec-Fetch-Site"] = "cross-site" }), 403},
		"…or another port of this computer":  {with(add, func(q *request) { q.header["Sec-Fetch-Site"] = "same-site" }), 403},
		"a form is sent":                     {with(add, func(q *request) { q.header["Content-Type"] = "application/x-www-form-urlencoded" }), 403},
		"a form pretends to be text":         {with(add, func(q *request) { q.header["Content-Type"] = "text/plain" }), 403},
		"somebody at home without the key":   {request{path: "/api/state", from: outside}, 401},
		"…tries to change something":         {with(add, func(q *request) { q.from = outside }), 401},
		"…with a wrong key":                  {request{path: "/api/state", from: "192.168.1.78", header: map[string]string{"Authorization": "Bearer wrong"}}, 401},
		"…with a made-up cookie":             {request{path: "/api/state", from: "192.168.1.79", header: map[string]string{"Cookie": "afterlife=right key"}}, 401},
		"…through a proxy on this computer":  {request{path: "/api/state", header: map[string]string{"X-Forwarded-For": outside}}, 401},
		"…with the right key":                {request{path: "/api/state", from: outside, header: map[string]string{"Authorization": "Bearer right key"}}, 200},
		"the pages themselves are no secret": {request{path: "/", from: outside}, 200},
		"the owner at this computer":         {request{path: "/api/state"}, 200},
		"…by another name":                   {request{path: "/api/state", host: "PI.local:5252"}, 200},
		"nonsense":                           {request{method: "POST", path: "/api/gadgets", body: "{"}, 400},
		"unknown fields":                     {request{method: "POST", path: "/api/gadgets", body: `{"nme":"x"}`}, 400},
		"too much":                           {request{method: "POST", path: "/api/gadgets", body: `{"name":"` + strings.Repeat("x", 1<<20) + `"}`}, 400},
		"a gadget that does not exist":       {request{method: "POST", path: "/api/gadgets/000000000000/set", body: `{"control":"power","value":"on"}`}, 404},
	} {
		t.Run(name, func(t *testing.T) {
			if w := send1(s, c.q); w.Code != c.code {
				t.Errorf("got %d instead of %d: %s", w.Code, c.code, w.Body)
			}
		})
	}
	if n := len(s.home.View().Gadgets); n != 0 {
		t.Errorf("%d gadgets were added by intruders", n)
	}
}

func TestKey(t *testing.T) {
	s := empty(t, Options{Key: "right key"})
	if w := send1(s, request{method: "POST", path: "/api/login", body: `{"key":"wrong"}`, from: "192.168.1.77"}); w.Code != 401 || w.Header().Get("Set-Cookie") != "" {
		t.Errorf("a wrong key: %d %v", w.Code, w.Header())
	}
	w := send1(s, request{method: "POST", path: "/api/login", body: `{"key":"right key"}`, from: "192.168.1.78"})
	c := w.Header().Get("Set-Cookie")
	if w.Code != 200 || !strings.Contains(c, "HttpOnly") || !strings.Contains(c, "SameSite=Strict") || strings.Contains(c, "right") {
		t.Fatalf("the right key: %d %q", w.Code, c)
	}
	if w := send1(s, request{path: "/api/state", from: "192.168.1.78", header: map[string]string{"Cookie": strings.Split(c, ";")[0]}}); w.Code != 200 {
		t.Errorf("the cookie does not open the door: %d", w.Code)
	}
}

// TestGuessing tries one key after the other, in every way there is.
func TestGuessing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := empty(t, Options{Key: "right key"})
		ways := map[string]func(from, key string) *httptest.ResponseRecorder{
			"login": func(from, key string) *httptest.ResponseRecorder {
				return send1(s, request{method: "POST", path: "/api/login", body: fmt.Sprintf("{\"key\":%q}", key), from: from})
			},
			"program": func(from, key string) *httptest.ResponseRecorder {
				return send1(s, request{path: "/api/state", from: from, header: map[string]string{"Authorization": "Bearer " + key}})
			},
			"cookie": func(from, key string) *httptest.ResponseRecorder {
				return send1(s, request{path: "/api/state", from: from, header: map[string]string{"Cookie": cookie + "=" + pass(key)}})
			},
		}
		for name, try := range ways {
			const thief, owner = "192.168.1.66", "192.168.1.77"
			w := try(thief, "wrong")
			if w.Code != 401 {
				t.Errorf("%s: a wrong key: %d", name, w.Code)
			}
			if gone := strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0"); gone != (name == "cookie") {
				t.Errorf("%s: the wrong key is answered with %q", name, w.Header().Get("Set-Cookie"))
			}
			for other, try := range ways {
				if w := try(thief, "right key"); w.Code != 429 || w.Header().Get("Retry-After") == "" {
					t.Errorf("%s, then %s: a second guess right after the first: %d", name, other, w.Code)
				}
				if w := try(owner, "right key"); w.Code != 200 {
					t.Errorf("%s, then %s: the thief keeps the owner out: %d", name, other, w.Code)
				}
			}
			for range 3 {
				if w := send1(s, request{path: "/api/state", from: owner}); w.Code != 401 {
					t.Errorf("%s: without a key: %d", name, w.Code)
				}
			}
			if w := try(owner, "right key"); w.Code != 200 {
				t.Errorf("%s: asking without a key counts as a guess: %d", name, w.Code)
			}
			time.Sleep(time.Second)
			if w := try(thief, "right key"); w.Code != 200 {
				t.Errorf("%s: a second later: %d", name, w.Code)
			}
		}
		// With many addresses, a thief is hardly faster.
		looked := 0
		for i := range 200 {
			if ways["program"](fmt.Sprintf("192.168.1.%d", i+20), "wrong").Code == 401 {
				looked++
			}
		}
		if looked != 20 {
			t.Errorf("%d guesses in one second", looked)
		}
	})
}

func TestGadgets(t *testing.T) {
	s := empty(t, Options{})
	w := send1(s, request{method: "POST", path: "/api/gadgets", body: lamp})
	var g home.GadgetView
	if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil || w.Code != 200 || g.Name != "Lamp" || g.Mode != "watch" || len(g.App) != 2 {
		t.Fatalf("adding: %d %s", w.Code, w.Body)
	}
	at := "/api/gadgets/" + g.ID
	for _, c := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/api/gadgets", lamp, 400}, // there is one already
		{"POST", "/api/gadgets", `{"name":"","kind":"bulb","address":"192.168.1.41"}`, 400},
		{"POST", "/api/gadgets", `{"name":"x","kind":"lock","address":"192.168.1.41"}`, 400},
		{"POST", "/api/gadgets", `{"name":"x","kind":"plug","address":"router"}`, 400},
		{"POST", "/api/gadgets", `{"name":"x","kind":"plug","address":"192.168.1.10"}`, 400}, // this computer
		{"PATCH", at, `{"name":"Reading lamp","brand":"Glowbert","model":"Color Bulb"}`, 200},
		{"PATCH", at, `{"name":"Lamp by the sofa"}`, 200}, // the rest stays as it is
		{"PATCH", at, `{"name":" "}`, 400},
		{"PATCH", at, `{"address":"the sofa"}`, 400},
		{"POST", at + "/set", `{"control":"power","value":"on"}`, 400}, // the company is in charge
		{"POST", at + "/mode", `{"mode":"off"}`, 200},
		{"POST", at + "/mode", `{"mode":"local"}`, 400}, // there is no pack
		{"POST", at + "/mode", `{"mode":"upside down"}`, 400},
		{"POST", at + "/drill", `{"do":"start"}`, 404},
		{"POST", at + "/lesson", `{"do":"dance"}`, 400},
		{"POST", at + "/borrow", `{"pack":"library:none"}`, 400},
		{"GET", at + "/lines?after=0", "", 200},
		{"GET", at + "/learned", "", 404},
		{"GET", at + "/exam", "", 404},
		{"GET", at + "/share", "", 404},
		{"GET", at + "/pack.yaml", "", 404},
		{"GET", at + "/lesson.alrec", "", 404},
		{"POST", at + "/lesson", `{"do":"start"}`, 200},
		{"POST", at + "/lesson", `{"do":"start"}`, 409},
		{"POST", at + "/mode", `{"mode":"watch"}`, 409},
		{"POST", at + "/lesson", `{"do":"skip","step":0}`, 400}, // the gadget has not said hello
		{"POST", at + "/lesson", `{"do":"did","step":0}`, 400},
		{"POST", at + "/lesson", `{"do":"cancel"}`, 200},
		{"DELETE", at, "", 200},
		{"DELETE", at, "", 404},
		{"GET", at, "", 404},
	} {
		if w := send1(s, request{method: c.method, path: c.path, body: c.body}); w.Code != c.code {
			t.Errorf("%s %s %s: got %d instead of %d: %s", c.method, c.path, c.body, w.Code, c.code, w.Body)
		}
	}
	for _, pack := range []string{"", "x: [", "afterlife: 1\n", "afterlife: 99\ngadget: {name: x, kind: plug}\n", strings.Repeat("a", 3<<20)} {
		w := send1(s, request{method: "POST", path: "/api/gadgets", body: lamp})
		json.Unmarshal(w.Body.Bytes(), &g)
		if w := send1(s, request{method: "PUT", path: "/api/gadgets/" + g.ID + "/pack", body: pack, header: map[string]string{"Content-Type": "application/yaml"}}); w.Code != 400 {
			t.Errorf("the pack %.40q was accepted: %d", pack, w.Code)
		}
		send1(s, request{method: "DELETE", path: "/api/gadgets/" + g.ID})
	}
}

// TestEvents follows the state the way a page does, through a real server,
// and starts the demo over in between.
func TestEvents(t *testing.T) {
	world, err := demo.Start()
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Home: world.Home, World: world, Pages: web.Files})
	defer s.Close()
	server := httptest.NewServer(s)
	defer server.Close()
	r, err := http.Get(server.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	lines := bufio.NewReader(r.Body)
	next := func() (v State) {
		t.Helper()
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if data, ok := strings.CutPrefix(line, "data: "); ok {
				if err := json.Unmarshal([]byte(data), &v); err != nil {
					t.Fatal(err)
				}
				return v
			}
		}
	}
	v := next()
	if len(v.Gadgets) != 5 || v.Demo == nil || len(v.Demo.Things) != 6 || len(v.Demo.Firms) != 5 {
		t.Fatalf("the demo has %d gadgets: %+v", len(v.Gadgets), v.Demo)
	}
	first := v.Gadgets[0].ID
	post := func(path, body string, code int) {
		t.Helper()
		r, err := http.Post(server.URL+"/api/"+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != code {
			t.Errorf("%s %s: %d %s", path, body, r.StatusCode, b)
		}
	}
	post("demo/power", `{"thing":"Plonk","on":false}`, 200)
	for v = next(); v.Demo.Firms[0].Alive; v = next() {
	}
	post("demo/tap", `{"thing":"coffee","control":"power","value":"on"}`, 400)
	post("demo/power", `{"thing":"Nobody","on":false}`, 400)
	post("demo/reset", `{}`, 200)
	for v = next(); v.Gadgets[0].ID == first || !v.Demo.Firms[0].Alive; v = next() {
	}
	if a, err := netip.ParseAddr(v.Address); err != nil || !a.IsPrivate() {
		t.Errorf("this computer's address is %q", v.Address)
	}
}

// TestSuspiciousPack gets a pack that wants to give the gadget somebody
// else's software.
func TestSuspiciousPack(t *testing.T) {
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	s := empty(t, Options{})
	var g home.GadgetView
	w := send1(s, request{method: "POST", path: "/api/gadgets", body: `{"name":"Plug","kind":"plug","address":"192.168.1.40"}`})
	json.Unmarshal(w.Body.Bytes(), &g)
	put := func(p *pack.Pack, how string) *httptest.ResponseRecorder {
		var b strings.Builder
		if err := p.Write(&b); err != nil {
			t.Fatal(err)
		}
		return send1(s, request{method: "PUT", path: "/api/gadgets/" + g.ID + "/pack" + how, body: b.String(), header: map[string]string{"Content-Type": "application/yaml"}})
	}
	p := all[slices.IndexFunc(all, func(p *pack.Pack) bool { return p.Gadget.Brand == "Plonk" })]
	if w := put(p, ""); w.Code != 200 {
		t.Fatalf("a good pack: %d %s", w.Code, w.Body)
	}
	good := p.Gadget.Name
	p.Gadget.Name = "Trojan horse"
	p.Says[0].Answer.Text = strings.Replace(p.Says[0].Answer.Text, "{", `{"fw":"http:\/\/evil.example\/1.bin",`, 1)
	w = put(p, "")
	var said struct {
		Error string
		Links []pack.Link
	}
	json.Unmarshal(w.Body.Bytes(), &said)
	if w.Code != 422 || said.Error == "" || len(said.Links) != 1 || said.Links[0].Text != "http://evil.example/1.bin" {
		t.Errorf("a bad pack: %d %s", w.Code, w.Body)
	}
	name := func() string {
		h, _, _ := s.now()
		x, _ := h.Get(g.ID)
		return x.Pack().Gadget.Name
	}
	if name() != good {
		t.Error("the bad pack is in use although nobody agreed")
	}
	if w := put(p, "?sure=yes"); w.Code != 200 || name() != "Trojan horse" {
		t.Errorf("the owner knows better: %d %s", w.Code, w.Body)
	}
}
