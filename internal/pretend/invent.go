package pretend

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"
)

var vocabulary = map[string][]string{
	"id":     {"deviceid", "did", "sn", "mac", "devId", "uuid", "dev", "serial", "gw_id", "thing"},
	"secret": {"key", "apikey", "secret", "pw", "auth", "pass"},
	"seq":    {"seq", "sequence", "mid", "msgid", "n", "rid", "sno", "tid"},
	"stamp":  {"ts", "t", "time", "timestamp", "at", "now", "clock"},
	"token":  {"token", "session", "sid", "tok", "access"},
	"code":   {"error", "code", "ret", "result", "err", "rc"},
	"msg":    {"msg", "reason", "info", "desc"},
	"power":  {"switch", "power", "on", "relay", "out", "sw", "onoff", "p", "lamp"},
	"bright": {"bright", "brightness", "level", "dim", "lum", "bri", "ch"},
	"temp":   {"ct", "temp", "white", "warm", "kelvin"},
	"color":  {"color", "colour", "rgb", "tint", "hsv"},
	"fw":     {"fw", "ver", "version", "fwVersion", "romVersion"},
	"rssi":   {"rssi", "wifi", "signal", "db"},
	"up":     {"uptime", "up", "alive", "secs"},
	"load":   {"load", "q", "weather", "users", "z"},
	"trace":  {"trace", "x", "req", "nonce", "ref"},
	"sign":   {"sign", "signature", "hash", "mic"},
}

var verbs = map[string][]string{
	"hello":   {"register", "login", "hello", "online", "auth", "reg", "init", "devLogin"},
	"welcome": {"registered", "login_ok", "welcome", "auth_ack", "reg_rsp", "init_ok"},
	"state":   {"update", "report", "state", "status", "push", "rep", "attr"},
	"noted":   {"ack", "ok", "received", "rep_rsp", "stored"},
	"ping":    {"ping", "heartbeat", "hb", "keepalive", "date", "tick"},
	"pong":    {"pong", "heartbeat_ack", "hb_rsp", "alive", "date_rsp"},
	"set":     {"set", "control", "command", "write", "do", "cloud_set", "change"},
	"done":    {"set_ack", "done", "control_rsp", "applied", "executed"},
	"beat":    {"check", "are_you_there", "probe", "srv_ping", "poke"},
	"alive":   {"here", "probe_rsp", "yes", "srv_pong", "present"},
	"none":    {"none", "idle", "nop", "noop", "wait"},
}

var onOff = [][2]string{
	{`"on"`, `"off"`}, {`1`, `0`}, {`true`, `false`}, {`"1"`, `"0"`}, {`"ON"`, `"OFF"`},
	{`100`, `0`}, {`"open"`, `"close"`}, {`"TRUE"`, `"FALSE"`}, {`2`, `1`},
}

var ranges = []Range{{0, 100}, {0, 255}, {10, 1000}, {0, 1000}, {0, 254}, {0, 1023}, {0, 65535}}

// Invent makes up a company from a number. The same number always gives the
// same company.
func Invent(seed uint64) *Spec {
	r := rand.New(rand.NewPCG(seed, 0xaf7e211fe))
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	chance := func(percent int) bool { return r.IntN(100) < percent }

	s := &Spec{
		Seed: seed, Brand: fmt.Sprintf("Company %d", seed), Model: "M" + strconv.Itoa(1+r.IntN(9)),
		Kind: pick("plug", "bulb"), Wire: pick("poll", "mqtt", "websocket", "lines", "frames"),
		TLS: chance(50), Shuffle: r.Uint64(), Spaced: chance(25),
		Echo: chance(60), Stamp: pick("", "", "s", "ms", "s-text", "ms-text", "iso"),
		PushID: pick("", "count", "ms"), Token: chance(30), Acks: chance(60), Welcome: chance(80),
		Every: time.Duration(5+r.IntN(40)) * time.Second, Full: chance(40), Noise: chance(35),
		IDStyle: pick("mac", "colons", "digits", "letters", "uuid"),
		Keys:    map[string]string{}, Words: map[string]string{}, Silent: map[string]bool{},
		Drift: time.Duration(r.IntN(5000)-2500) * time.Millisecond,
	}
	if s.Stamp == "iso" && chance(40) {
		s.Zone = []int{8, 1, -5}[r.IntN(3)]
	}
	domain := fmt.Sprintf("company%d.example", seed)
	s.Host = pick("iot.", "device.", "gw.", "api.", "mq.") + domain

	// Names: no two meanings share one.
	used := map[string]bool{}
	word := func(from []string) string {
		for i := 0; ; i++ {
			w := from[r.IntN(len(from))]
			if i > 20 {
				w += strconv.Itoa(i)
			}
			if !used[w] {
				used[w] = true
				return w
			}
		}
	}
	for _, meaning := range []string{"id", "secret", "seq", "stamp", "token", "code", "msg", "power", "bright", "temp", "color", "fw", "rssi", "up", "load", "trace", "sign"} {
		s.Keys[meaning] = word(vocabulary[meaning])
	}
	for i, k := range []string{"r", "g", "b"} {
		s.Keys[k] = [][]string{{"r", "g", "b"}, {"red", "green", "blue"}, {"cr", "cg", "cb"}}[seed%3][i]
	}
	for i, k := range []string{"h", "s", "v"} {
		s.Keys[k] = [][]string{{"h", "s", "v"}, {"hue", "sat", "val"}}[seed%2][i]
	}
	s.VerbKey = word([]string{"action", "cmd", "type", "method", "op", "m", "verb", "what", "event", "f"})
	taken := map[string]bool{}
	s.NumWords = chance(20)
	for i, kind := range []string{"hello", "welcome", "state", "noted", "ping", "pong", "set", "done", "beat", "alive", "none"} {
		w := verbs[kind][r.IntN(len(verbs[kind]))]
		if s.NumWords {
			w = strconv.Itoa(10*(i+1) + r.IntN(5))
		}
		for taken[w] {
			w += "2"
		}
		taken[w] = true
		s.Words[kind] = w
	}
	if chance(35) { // answers do not say what they are
		s.Silent["welcome"], s.Silent["noted"], s.Silent["pong"] = true, true, true
	}
	if chance(60) {
		s.Wrap = word([]string{"params", "data", "payload", "body", "d", "attrs", "desired"})
		s.Stringed = chance(25)
	}

	pair := onOff[r.IntN(len(onOff))]
	s.On, s.Off = pair[0], pair[1]
	if s.Kind == "bulb" {
		b := ranges[r.IntN(len(ranges))]
		s.Bright = &b
		if chance(40) {
			t := []Range{{0, 100}, {0, 255}, {0, 1000}, {2700, 6500}, {500, 153}}[r.IntN(5)]
			s.Temp = &t
		}
		if chance(60) {
			s.Color = pick("hex", "#hex", "rgb", "hsv", "int", "hsvhex")
		}
	}

	s.Style = "json"
	switch s.Wire {
	case "poll":
		s.Port = map[bool]int{false: 80, true: 443}[s.TLS]
		if !s.TLS && chance(30) {
			s.Port = 8080
		}
		s.Poll = pick("edge", "edge", "level", "level", "hold")
		s.Shifty = chance(50)
		s.Every = time.Duration(2+r.IntN(9)) * time.Second
		s.VerbPath = chance(40)
		s.Path = pick("/v1/device", "/api/dev/{id}", "/iot", "/d/{id}/up", "/cgi-bin/dev.fcgi")
		if chance(20) {
			s.Style = "form"
			s.Wrap, s.Stringed = "", false
		}
		s.Acks, s.PingBy = true, ""
	case "mqtt":
		s.Port = map[bool]int{false: 1883, true: 8883}[s.TLS]
		s.VerbPath = chance(50)
		s.Client = pick("{id}", "dev-{id}", "{id}_01", "iot:{id}")
		root := pick("dev/{id}", "v1/{id}", "things/{id}", "$shadow/things/{id}", "home/plug/{id}")
		s.Topics = map[string]string{"up": root + "/" + pick("up", "state", "out", "report"), "down": root + "/" + pick("down", "set", "in", "cmd")}
		if chance(20) {
			s.Topics = map[string]string{"up": pick("u", "report") + "/{id}", "down": pick("c", "command") + "/{id}"}
		}
		s.PingBy = pick("", "", "gadget")
	case "websocket":
		s.Port = map[bool]int{false: 80, true: 443}[s.TLS]
		if !s.TLS && chance(40) {
			s.Port = 8081
		}
		s.Path = pick("/ws", "/api/ws", "/device/{id}", "/")
		s.PingBy = pick("gadget", "gadget", "company", "")
	case "lines":
		s.Port = []int{9123, 5555, 7681, 8900}[r.IntN(4)]
		s.End = []string{"\n", "\r\n", "\x00", ""}[r.IntN(4)]
		if chance(30) && s.End != "" {
			s.Style = "csv"
			s.Wrap, s.Stringed = "", false
		}
		s.PingBy = pick("gadget", "gadget", "company")
	case "frames":
		s.Port = []int{6668, 9988, 8686, 7000}[r.IntN(4)]
		s.PingBy = pick("gadget", "gadget", "company")
		s.frames(r)
	}
	if s.Wire != "poll" {
		s.Sync = chance(25)
		s.TurnOn = s.Style == "json" && !s.VerbPath && !s.Full && chance(15)
	}
	if s.NumWords || s.VerbKey == "" {
		s.TurnOn = false
	}
	if s.Style == "csv" {
		s.Silent = map[string]bool{} // the first word is what a line is about
	}
	if chance(35) && s.Wire != "poll" {
		s.Boot = &Boot{
			Host: pick("api.", "config.", "disp.", "boot.") + domain, Port: 80,
			Path: pick("/v1/config", "/dispatch/device", "/getserver", "/api/device/endpoint"),
			Post: chance(50), GivesIP: chance(40), Token: s.Token,
		}
		if chance(50) {
			s.Boot.TLS, s.Boot.Port = true, 443
		}
	}
	if s.Token && s.Boot == nil {
		s.Welcome = true // or nobody would ever tell the gadget its token
	}
	if chance(12) {
		switch r.IntN(3) {
		case 0:
			if s.TLS {
				s.ChecksCert = true
				if s.Boot != nil {
					s.Boot.GivesIP = false // a certificate needs a name
				}
			}
		case 1:
			s.Signed = s.Style == "json"
		case 2:
			s.Sealed = s.Style == "json"
			if s.Wire == "lines" && s.End == "" {
				s.End = "\n"
			}
		}
	}
	if s.Sealed && s.Wire == "frames" && s.Frame.Len == 1 {
		s.Frame.Len = 2 // encrypted, they have more than 255 bytes as well
	}
	// Later ideas get their own dice, so that older companies stay the same.
	r = rand.New(rand.NewPCG(seed, 0xdecade))
	s.Keys["nonce"] = word([]string{"messageId", "requestId", "cid", "correlation", "unique"})
	if chance(25) && s.Style != "binary" {
		s.Nonce = pick("hex", "uuid")
	}
	s.Once = chance(30)
	return s
}

func (s *Spec) frames(r *rand.Rand) {
	chance := func(percent int) bool { return r.IntN(100) < percent }
	f := &s.Frame
	f.Magic = [][]byte{{0x55, 0xaa}, {0xaa}, {0xfe, 0xed}, {0, 0, 0x55, 0xaa}, []byte("PLG1"), {0x7e}, {}}[r.IntN(7)]
	f.Version, f.LenFirst, f.Little, f.ID = chance(40), chance(40), chance(40), chance(35)
	f.Seq = []int{0, 1, 2, 4}[r.IntN(4)]
	f.Len = []int{1, 2, 2, 4}[r.IntN(4)]
	f.LenCounts = []string{"body", "rest", "all"}[r.IntN(3)]
	f.Check = []string{"", "sum8", "xor8", "crc8", "crc16-modbus", "crc16-ccitt", "crc32"}[r.IntN(7)]
	if chance(50) {
		f.CheckFrom = len(f.Magic)
	}
	if chance(35) {
		f.End = [][]byte{{0x0d, 0x0a}, {0, 0, 0xaa, 0x55}, {0x7e}}[r.IntN(3)]
	}
	f.JSON = chance(40)
	if f.JSON && f.Len == 1 && s.IDStyle == "uuid" {
		f.Len = 2 // their messages have more than 255 bytes
	}
	f.TLV = !f.JSON && chance(40)
	f.Codes = map[string]byte{}
	next := byte(1 + r.IntN(4))
	for _, kind := range []string{"hello", "welcome", "ping", "pong", "state", "noted", "set", "done", "beat", "alive"} {
		if chance(40) && (kind == "welcome" || kind == "pong" || kind == "noted") {
			// Many protocols answer with the same code, or the code plus 128.
			prev := map[string]string{"welcome": "hello", "pong": "ping", "noted": "state"}[kind]
			f.Codes[kind] = f.Codes[prev]
			if chance(50) {
				f.Codes[kind] |= 0x80
			}
			continue
		}
		f.Codes[kind] = next
		next += byte(1 + r.IntN(3))
	}
	if f.JSON {
		s.VerbKey = map[bool]string{true: s.VerbKey, false: ""}[chance(30)]
	} else {
		s.Style, s.Noise = "binary", false
		s.Wrap, s.Stringed = "", false
		if s.Bright != nil {
			b := []Range{{0, 100}, {0, 255}, {0, 1000}}[r.IntN(3)]
			s.Bright = &b
		}
		if s.Temp != nil {
			t := []Range{{0, 100}, {0, 255}, {2700, 6500}}[r.IntN(3)]
			s.Temp = &t
		}
		if s.Color != "" {
			s.Color = "rgb"
		}
		if s.Stamp != "" {
			s.Stamp = "s"
		}
		if f.ID && (s.IDStyle == "uuid" || s.IDStyle == "colons") {
			s.IDStyle = "mac"
		}
		pair := [][2]string{{"1", "0"}, {"255", "0"}, {"2", "1"}}[r.IntN(3)]
		s.On, s.Off = pair[0], pair[1]
	}
	if s.Token { // binary protocols here have no room for one
		s.Token = f.JSON
	}
}

// Topic fills in a topic for one gadget.
func (s *Spec) Topic(dir, kind, id string) string {
	t := strings.ReplaceAll(s.Topics[dir], "{id}", id)
	if s.VerbPath {
		t += "/" + s.Words[kind]
	}
	return t
}

func fill(pattern, id string) string { return strings.ReplaceAll(pattern, "{id}", id) }
