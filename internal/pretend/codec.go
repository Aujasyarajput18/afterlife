package pretend

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// values maps a meaning ("power", "seq", "stamp") to plain text. Levels are
// percentages, power is on or off, colors are #rrggbb: the same on every
// protocol. The codec turns them into what this one company sends.
type values map[string]string

var controlKeys = []string{"power", "brightness", "temperature", "color"}

type item struct {
	key, text string
	quoted    bool
	inside    bool // belongs in the wrapper object
}

// encode writes a message of this kind. The text is what goes on the wire
// before any transport adds its own framing.
func (s *Spec) encode(kind string, v values, secret string) []byte {
	if s.Style == "binary" {
		return s.binary(kind, v)
	}
	items := s.items(kind, v)
	if s.Signed && slices.Contains([]string{"welcome", "noted", "pong", "set", "beat", "none"}, kind) {
		items = append(items, item{key: s.Keys["sign"], text: sign256(secret, items), quoted: true})
	}
	var out []byte
	switch s.Style {
	case "csv":
		words := []string{}
		for _, it := range items {
			if slices.Contains([]string{s.VerbKey, s.Keys["seq"], s.Keys["stamp"], s.Keys["id"], s.Keys["token"], s.Keys["code"]}, it.key) {
				words = append(words, it.text)
			} else {
				words = append(words, it.key, it.text)
			}
		}
		out = []byte(strings.Join(words, ","))
	case "form":
		pairs := []string{}
		for _, it := range items {
			pairs = append(pairs, it.key+"="+url.QueryEscape(it.text))
		}
		out = []byte(strings.Join(pairs, "&"))
	default:
		out = s.json(items)
	}
	if s.Sealed {
		out = seal(secret, out)
	}
	return out
}

func (s *Spec) json(items []item) []byte {
	colon, comma := ":", ","
	if s.Spaced {
		colon, comma = ": ", ", "
	}
	object := func(list []item) string {
		var b strings.Builder
		b.WriteByte('{')
		for i, it := range list {
			if i > 0 {
				b.WriteString(comma)
			}
			b.WriteString(quote(it.key) + colon)
			if it.quoted {
				b.WriteString(quote(it.text))
			} else {
				b.WriteString(it.text)
			}
		}
		b.WriteByte('}')
		return b.String()
	}
	var top, in []item
	where := -1
	for _, it := range items {
		if it.inside && s.Wrap != "" {
			if where < 0 {
				where = len(top)
				top = append(top, item{key: s.Wrap})
			}
			in = append(in, it)
			continue
		}
		top = append(top, it)
	}
	if where >= 0 {
		top[where].text, top[where].quoted = object(in), s.Stringed
	}
	return []byte(object(top))
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// items lists what a message of this kind contains, in this company's order.
func (s *Spec) items(kind string, v values) []item {
	var out []item
	put := func(meaning, text string, quoted, inside bool) {
		out = append(out, item{key: s.Keys[meaning], text: text, quoted: quoted, inside: inside})
	}
	word := s.Words[kind]
	if kind == "set" && s.TurnOn && v["power"] != "" {
		word = "turn_" + v["power"]
	}
	var verb []item
	if s.VerbKey != "" && !s.Silent[kind] && !s.VerbPath {
		verb = []item{{key: s.VerbKey, text: word, quoted: !s.NumWords}}
	}
	if t := v["id"]; t != "" {
		put("id", t, true, false)
	}
	if t := v["seq"]; t != "" {
		put("seq", t, s.Shuffle&1 == 0, false)
	}
	if t := v["stamp"]; t != "" {
		put("stamp", t, strings.HasSuffix(s.Stamp, "text") || s.Stamp == "iso", false)
	}
	if t := v["token"]; t != "" {
		put("token", t, true, false)
	}
	if t := v["code"]; t != "" {
		put("code", t, false, false)
	}
	if t := v["power"]; t != "" && !(kind == "set" && s.TurnOn) {
		lit := s.Off
		if t == "on" {
			lit = s.On
		}
		put("power", strings.Trim(lit, `"`), lit[0] == '"', true)
	}
	if t := v["brightness"]; t != "" && s.Bright != nil {
		put("bright", strconv.Itoa(s.Bright.Of(atoi(t))), false, true)
	}
	if t := v["temperature"]; t != "" && s.Temp != nil {
		put("temp", strconv.Itoa(s.Temp.Of(atoi(t))), false, true)
	}
	if t := v["color"]; t != "" && s.Color != "" {
		s.color(t, put)
	}
	for _, extra := range []struct {
		meaning string
		quoted  bool
		inside  bool
	}{{"secret", true, true}, {"fw", true, true}, {"rssi", false, true}, {"up", false, true}, {"load", false, true}, {"trace", true, false}, {"nonce", true, false}, {"msg", true, false}} {
		if t := v[extra.meaning]; t != "" {
			put(extra.meaning, t, extra.quoted, extra.inside)
		}
	}
	r := rand.New(rand.NewPCG(s.Shuffle, uint64(len(kind))*31+uint64(kind[0])))
	if s.Style != "csv" {
		r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	}
	if len(verb) > 0 && s.Style != "csv" && r.IntN(3) == 0 {
		return append(out, verb...)
	}
	return append(verb, out...)
}

func (s *Spec) color(hexText string, put func(meaning, text string, quoted, inside bool)) {
	r, g, b := rgbOf(hexText)
	h, sat, val := hsv(r, g, b)
	switch s.Color {
	case "hex":
		put("color", strings.ToUpper(strings.TrimPrefix(hexText, "#")), true, true)
	case "#hex":
		put("color", hexText, true, true)
	case "int":
		put("color", strconv.Itoa(r<<16|g<<8|b), false, true)
	case "hsvhex":
		put("color", fmt.Sprintf("%04x%04x%04x", h, sat*10, val*10), true, true)
	case "rgb":
		put("r", strconv.Itoa(r), false, true)
		put("g", strconv.Itoa(g), false, true)
		put("b", strconv.Itoa(b), false, true)
	case "hsv":
		put("h", strconv.Itoa(h), false, true)
		put("s", strconv.Itoa(sat), false, true)
		put("v", strconv.Itoa(val), false, true)
	}
}

// decode reads a message. Kind is "" when the message does not say.
func (s *Spec) decode(data []byte, secret string) (kind string, v values, err error) {
	if s.Style == "binary" {
		return "", nil, errors.New("binary messages are read whole")
	}
	if s.Sealed {
		if data, err = unseal(secret, data); err != nil {
			return "", nil, err
		}
	}
	flat := map[string]string{}
	switch s.Style {
	case "csv":
		words := strings.Split(string(data), ",")
		kind = s.kindOf(words[0])
		if kind == "" {
			return "", nil, fmt.Errorf("unknown word %q", words[0])
		}
		// The fixed columns come first, in the order the company chose, then
		// pairs of name and value.
		want := s.items(kind, s.example(kind))
		i := 1
		for _, it := range want[1:] {
			if i < len(words) && slices.Contains([]string{s.Keys["seq"], s.Keys["stamp"], s.Keys["id"], s.Keys["token"], s.Keys["code"]}, it.key) {
				flat[it.key] = words[i]
				i++
			}
		}
		for ; i+1 < len(words); i += 2 {
			flat[words[i]] = words[i+1]
		}
	case "form":
		q, err := url.ParseQuery(string(data))
		if err != nil {
			return "", nil, err
		}
		for k := range q {
			flat[k] = q.Get(k)
		}
	default:
		if err := flatten(data, s.Wrap, flat); err != nil {
			return "", nil, err
		}
	}
	v = values{}
	if s.Signed {
		// What was signed is the text as it came, not what it means.
		var signed []item
		for k, t := range flat {
			if k != s.Keys["sign"] {
				signed = append(signed, item{key: k, text: t})
			}
		}
		v["#sum"] = sign256(secret, signed)
	}
	if word, ok := flat[s.VerbKey]; ok && s.VerbKey != "" && s.Style != "csv" {
		if strings.HasPrefix(word, "turn_") && s.TurnOn {
			kind = "set"
			flat[s.Keys["power"]] = strings.Trim(map[string]string{"turn_on": s.On, "turn_off": s.Off}[word], `"`)
		} else if kind = s.kindOf(word); kind == "" {
			return "", nil, fmt.Errorf("unknown word %q", word)
		}
	}
	for _, meaning := range []string{"id", "seq", "stamp", "token", "code", "secret", "fw", "rssi", "up", "load", "trace", "nonce", "msg", "sign"} {
		if t, ok := flat[s.Keys[meaning]]; ok {
			v[meaning] = t
		}
	}
	if err := s.readControls(flat, v); err != nil {
		return kind, v, err
	}
	return kind, v, nil
}

// example has every column a kind of message can have, for csv decoding.
func (s *Spec) example(kind string) values {
	v := values{}
	for _, m := range s.contents(kind) {
		v[m] = "1"
	}
	return v
}

func (s *Spec) kindOf(word string) string {
	for kind, w := range s.Words {
		if w == word {
			return kind
		}
	}
	return ""
}

func (s *Spec) readControls(flat map[string]string, v values) error {
	if t, ok := flat[s.Keys["power"]]; ok {
		switch t {
		case strings.Trim(s.On, `"`):
			v["power"] = "on"
		case strings.Trim(s.Off, `"`):
			v["power"] = "off"
		default:
			return fmt.Errorf("power cannot be %q", t)
		}
	}
	level := func(name, control string, r *Range) error {
		t, ok := flat[s.Keys[name]]
		if !ok || r == nil {
			return nil
		}
		n, err := strconv.Atoi(t)
		if err != nil || n < min(r.Low, r.High) || n > max(r.Low, r.High) {
			return fmt.Errorf("%s cannot be %q", control, t)
		}
		v[control] = strconv.Itoa(r.Percent(n))
		return nil
	}
	if err := level("bright", "brightness", s.Bright); err != nil {
		return err
	}
	if err := level("temp", "temperature", s.Temp); err != nil {
		return err
	}
	c, has := flat[s.Keys["color"]]
	switch s.Color {
	case "hex", "#hex":
		if has {
			want := 6
			if s.Color == "#hex" {
				want = 7
			}
			if len(c) != want {
				return fmt.Errorf("the color cannot be %q", c)
			}
			v["color"] = "#" + strings.ToLower(strings.TrimPrefix(c, "#"))
		}
	case "int":
		if has {
			n, err := strconv.Atoi(c)
			if err != nil || n < 0 || n > 0xffffff {
				return fmt.Errorf("the color cannot be %q", c)
			}
			v["color"] = fmt.Sprintf("#%06x", n)
		}
	case "hsvhex":
		if has {
			b, err := hex.DecodeString(c)
			if err != nil || len(b) != 6 {
				return fmt.Errorf("the color cannot be %q", c)
			}
			h, sat, val := int(b[0])<<8|int(b[1]), int(b[2])<<8|int(b[3]), int(b[4])<<8|int(b[5])
			if h > 360 || sat > 1000 || val > 1000 {
				return fmt.Errorf("the color cannot be %q", c)
			}
			v["color"] = rgbHex(fromHSV(h, sat/10, val/10))
		}
	case "rgb":
		r, ok1 := flat[s.Keys["r"]]
		g, ok2 := flat[s.Keys["g"]]
		b, ok3 := flat[s.Keys["b"]]
		if ok1 && ok2 && ok3 {
			v["color"] = rgbHex(atoi(r), atoi(g), atoi(b))
		}
	case "hsv":
		h, ok1 := flat[s.Keys["h"]]
		sat, ok2 := flat[s.Keys["s"]]
		val, ok3 := flat[s.Keys["v"]]
		if ok1 && ok2 && ok3 {
			v["color"] = rgbHex(fromHSV(atoi(h), atoi(sat), atoi(val)))
		}
	}
	return nil
}

func flatten(data []byte, wrap string, out map[string]string) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var top map[string]any
	if err := d.Decode(&top); err != nil {
		return err
	}
	for k, val := range top {
		switch x := val.(type) {
		case map[string]any:
			if k == wrap {
				b, _ := json.Marshal(x)
				if err := flatten(b, "", out); err != nil {
					return err
				}
			}
		case string:
			if k == wrap && strings.HasPrefix(x, "{") {
				if err := flatten([]byte(x), "", out); err != nil {
					return err
				}
				continue
			}
			out[k] = x
		default:
			out[k] = fmt.Sprint(x)
		}
	}
	return nil
}

// stamp writes the company's time.
func (s *Spec) stamp(t time.Time) string {
	t = t.Add(s.Drift)
	switch s.Stamp {
	case "s", "s-text":
		return strconv.FormatInt(t.Unix(), 10)
	case "ms", "ms-text":
		return strconv.FormatInt(t.UnixMilli(), 10)
	case "iso":
		if s.Zone != 0 {
			return t.In(time.FixedZone("", s.Zone*3600)).Format("2006-01-02 15:04:05")
		}
		return t.UTC().Format("2006-01-02T15:04:05Z")
	}
	return ""
}

// stampOK is the gadget's own check that a message is fresh.
func (s *Spec) stampOK(text string, now time.Time) bool {
	var t time.Time
	n, _ := strconv.ParseInt(text, 10, 64)
	switch s.Stamp {
	case "s", "s-text":
		t = time.Unix(n, 0)
	case "ms", "ms-text":
		t = time.UnixMilli(n)
	case "iso":
		layout, zone := "2006-01-02T15:04:05Z", time.UTC
		if s.Zone != 0 {
			layout, zone = "2006-01-02 15:04:05", time.FixedZone("", s.Zone*3600)
		}
		var err error
		if t, err = time.ParseInLocation(layout, text, zone); err != nil {
			return false
		}
	default:
		return true
	}
	return t.Sub(now).Abs() < 5*time.Minute
}

func sign256(secret string, items []item) string {
	h := hmac.New(sha256.New, []byte(secret))
	list := slices.Clone(items)
	slices.SortFunc(list, func(a, b item) int { return strings.Compare(a.key, b.key) })
	for _, it := range list {
		fmt.Fprintf(h, "%s=%s;", it.key, it.text)
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func seal(secret string, data []byte) []byte {
	key := sha256.Sum256([]byte(secret))
	block, _ := aes.NewCipher(key[:16])
	iv := make([]byte, 16)
	crand.Read(iv)
	out := make([]byte, len(data))
	cipher.NewCTR(block, iv).XORKeyStream(out, data)
	return []byte(base64.StdEncoding.EncodeToString(append(iv, out...)))
}

func unseal(secret string, data []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil || len(raw) < 17 {
		return nil, errors.New("this cannot be decrypted")
	}
	key := sha256.Sum256([]byte(secret))
	block, _ := aes.NewCipher(key[:16])
	out := make([]byte, len(raw)-16)
	cipher.NewCTR(block, raw[:16]).XORKeyStream(out, raw[16:])
	return out, nil
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func rgbOf(hexText string) (r, g, b int) {
	n, _ := strconv.ParseUint(strings.TrimPrefix(hexText, "#"), 16, 32)
	return int(n >> 16 & 255), int(n >> 8 & 255), int(n & 255)
}

func rgbHex(r, g, b int) string { return fmt.Sprintf("#%02x%02x%02x", r&255, g&255, b&255) }

// hsv gives degrees and percentages.
func hsv(r, g, b int) (h, s, v int) {
	hi, lo := max(r, g, b), min(r, g, b)
	d := float64(hi - lo)
	if hi > lo {
		var x float64
		switch hi {
		case r:
			x = math.Mod(float64(g-b)/d+6, 6)
		case g:
			x = float64(b-r)/d + 2
		default:
			x = float64(r-g)/d + 4
		}
		h = int(math.Round(x*60)) % 360
		s = int(math.Round(d / float64(hi) * 100))
	}
	return h, s, int(math.Round(float64(hi) / 255 * 100))
}

func fromHSV(h, s, v int) (r, g, b int) {
	c := float64(v) / 100 * float64(s) / 100
	x := c * (1 - math.Abs(math.Mod(float64(h)/60, 2)-1))
	m := float64(v)/100 - c
	p := [][3]float64{{c, x, 0}, {x, c, 0}, {0, c, x}, {0, x, c}, {x, 0, c}, {c, 0, x}}[h/60%6]
	to := func(f float64) int { return int(math.Round((f + m) * 255)) }
	return to(p[0]), to(p[1]), to(p[2])
}

// binary writes a whole binary message.
func (s *Spec) binary(kind string, v values) []byte {
	var b []byte
	level := func(control string, r *Range) {
		if r == nil {
			return
		}
		n := r.Of(atoi(v[control]))
		if max(r.Low, r.High) > 255 {
			b = binary.BigEndian.AppendUint16(b, uint16(n))
		} else {
			b = append(b, byte(n))
		}
	}
	power := func() {
		lit := s.Off
		if v["power"] == "on" {
			lit = s.On
		}
		b = append(b, byte(atoi(lit)))
	}
	stamp := func() {
		if t := v["stamp"]; t != "" {
			b = binary.BigEndian.AppendUint32(b, uint32(atoi(t)))
		}
	}
	switch kind {
	case "hello":
		if !s.Frame.ID {
			b = append(b, v["#id"]...)
		}
		k, _ := hex.DecodeString(v["secret"][:8])
		b = append(append(b, k...), 2, 4)
	case "welcome":
		b = append(b, 0)
		stamp()
	case "noted", "done":
		b = append(b, 0)
	case "pong":
		stamp()
	case "state", "set":
		if s.Frame.TLV && kind == "set" {
			for i, c := range controlKeys {
				if v[c] == "" {
					continue
				}
				was := len(b)
				b = append(b, byte(i+1), 0)
				switch c {
				case "power":
					power()
				case "brightness":
					level(c, s.Bright)
				case "temperature":
					level(c, s.Temp)
				case "color":
					r, g, bl := rgbOf(v[c])
					b = append(b, byte(r), byte(g), byte(bl))
				}
				b[was+1] = byte(len(b) - was - 2)
			}
			break
		}
		power()
		level("brightness", s.Bright)
		level("temperature", s.Temp)
		if s.Color != "" {
			r, g, bl := rgbOf(v["color"])
			b = append(b, byte(r), byte(g), byte(bl))
		}
		if kind == "state" {
			b = append(b, byte(200+atoi(v["rssi"])%50))
		}
	}
	return s.frame(kind, v, b)
}

// frame wraps a body the way this company does. The number and the serial
// number in the wrapping are "#seq" and "#id", apart from those in the body.
func (s *Spec) frame(kind string, v values, body []byte) []byte {
	f := s.Frame
	out := append([]byte(nil), f.Magic...)
	if f.Version {
		out = append(out, 3)
	}
	var id []byte
	if f.ID {
		id = []byte(v["#id"])
	}
	check := map[string]int{"": 0, "sum8": 1, "xor8": 1, "crc8": 1, "crc16-modbus": 2, "crc16-ccitt": 2, "crc32": 4}[f.Check]
	seq := make([]byte, f.Seq)
	f.put(seq, uint64(atoi(v["#seq"])))
	size := make([]byte, f.Len)
	mid := []byte{f.Codes[kind]}
	n := len(id) + len(body)
	switch f.LenCounts {
	case "rest": // everything after the length itself
		n += check + len(f.End)
		if f.LenFirst {
			n += len(mid) + len(seq)
		}
	case "all":
		n += len(out) + len(mid) + len(seq) + len(size) + check + len(f.End)
	}
	f.put(size, uint64(n))
	if f.LenFirst {
		out = append(append(append(out, size...), mid...), seq...)
	} else {
		out = append(append(append(out, mid...), seq...), size...)
	}
	out = append(append(out, id...), body...)
	if check > 0 {
		sum := make([]byte, check)
		f.put(sum, uint64(checksum(f.Check, out[f.CheckFrom:])))
		out = append(out, sum...)
	}
	return append(out, f.End...)
}

func (f *Frame) put(b []byte, v uint64) {
	for i := range b {
		if f.Little {
			b[i] = byte(v >> (8 * i))
		} else {
			b[i] = byte(v >> (8 * (len(b) - 1 - i)))
		}
	}
}

func (f *Frame) get(b []byte) (v int) {
	for i := range b {
		if f.Little {
			v |= int(b[i]) << (8 * i)
		} else {
			v = v<<8 | int(b[i])
		}
	}
	return v
}

// unframe checks and opens a binary message that has arrived whole. It
// returns 0 bytes used when more have to come.
func (s *Spec) unframe(b []byte, fromGadget bool, idLen int) (used int, kind string, v values, body []byte, err error) {
	f := s.Frame
	at := len(f.Magic)
	if len(b) < at {
		return 0, "", nil, nil, nil
	}
	if !bytes.Equal(b[:at], f.Magic) {
		return 0, "", nil, nil, fmt.Errorf("a message begins with % x", b[:min(4, len(b))])
	}
	if f.Version {
		at++
	}
	head := at + 1 + f.Seq + f.Len
	if len(b) < head {
		return 0, "", nil, nil, nil
	}
	var code byte
	var seq, size []byte
	if f.LenFirst {
		size, code, seq = b[at:at+f.Len], b[at+f.Len], b[at+f.Len+1:head]
	} else {
		code, seq, size = b[at], b[at+1:at+1+f.Seq], b[at+1+f.Seq:head]
	}
	check := map[string]int{"": 0, "sum8": 1, "xor8": 1, "crc8": 1, "crc16-modbus": 2, "crc16-ccitt": 2, "crc32": 4}[f.Check]
	n := f.get(size)
	switch f.LenCounts {
	case "body":
		used = head + n + check + len(f.End)
	case "rest":
		used = head + n
		if f.LenFirst {
			used -= 1 + f.Seq
		}
	case "all":
		used = n
	}
	if used < head+check+len(f.End) || used > 5000 {
		return 0, "", nil, nil, fmt.Errorf("a message claims to have %d bytes", used)
	}
	if len(b) < used {
		return 0, "", nil, nil, nil
	}
	end := used - len(f.End) - check
	if !bytes.Equal(b[used-len(f.End):used], f.End) {
		return 0, "", nil, nil, errors.New("a message has the wrong ending")
	}
	if check > 0 && f.get(b[end:end+check]) != int(checksum(f.Check, b[f.CheckFrom:end])) {
		return 0, "", nil, nil, errors.New("a checksum is wrong")
	}
	v = values{}
	if f.Seq > 0 {
		v["#seq"] = strconv.Itoa(f.get(seq))
	}
	body = b[head:end]
	if f.ID {
		if len(body) < idLen {
			return 0, "", nil, nil, errors.New("a message has no serial number")
		}
		v["#id"], body = string(body[:idLen]), body[idLen:]
	}
	ups, downs := []string{"hello", "ping", "state", "done", "alive"}, []string{"welcome", "pong", "noted", "set", "beat"}
	if !fromGadget {
		ups = downs
	}
	for _, k := range ups {
		if f.Codes[k] == code {
			return used, k, v, body, nil
		}
	}
	return used, "", v, body, fmt.Errorf("unknown message %#x", code)
}

// openBinary reads the body of a binary message.
func (s *Spec) openBinary(kind string, body []byte, v values, idLen int) error {
	short := errors.New("a message is too short")
	next := func(n int) []byte {
		if len(body) < n {
			return nil
		}
		x := body[:n]
		body = body[n:]
		return x
	}
	level := func(control string, r *Range) error {
		n := 1
		if max(r.Low, r.High) > 255 {
			n = 2
		}
		b := next(n)
		if b == nil {
			return short
		}
		x := int(b[0])
		if n == 2 {
			x = x<<8 | int(b[1])
		}
		if x < min(r.Low, r.High) || x > max(r.Low, r.High) {
			return fmt.Errorf("%s cannot be %d", control, x)
		}
		v[control] = strconv.Itoa(r.Percent(x))
		return nil
	}
	one := func(c string) error {
		switch c {
		case "power":
			b := next(1)
			switch {
			case b == nil:
				return short
			case int(b[0]) == atoi(s.On):
				v[c] = "on"
			case int(b[0]) == atoi(s.Off):
				v[c] = "off"
			default:
				return fmt.Errorf("power cannot be %d", b[0])
			}
		case "brightness":
			return level(c, s.Bright)
		case "temperature":
			return level(c, s.Temp)
		case "color":
			b := next(3)
			if b == nil {
				return short
			}
			v[c] = rgbHex(int(b[0]), int(b[1]), int(b[2]))
		}
		return nil
	}
	switch kind {
	case "hello":
		if !s.Frame.ID {
			if len(body) < idLen {
				return short
			}
			v["#id"] = string(next(idLen))
		}
		v["secret"] = hex.EncodeToString(next(4))
		next(2) // its version
	case "welcome", "pong":
		if kind == "welcome" {
			b := next(1)
			if b == nil {
				return short
			}
			v["code"] = strconv.Itoa(int(b[0]))
		}
		if s.Stamp != "" {
			b := next(4)
			if b == nil {
				return short
			}
			v["stamp"] = strconv.Itoa(int(binary.BigEndian.Uint32(b)))
		}
	case "noted", "done":
		b := next(1)
		if b == nil {
			return short
		}
		v["code"] = strconv.Itoa(int(b[0]))
	case "set", "state":
		if s.Frame.TLV && kind == "set" {
			for len(body) > 0 {
				b := next(2)
				if b == nil || b[0] < 1 || int(b[0]) > len(controlKeys) || int(b[1]) > len(body) {
					return errors.New("a command is malformed")
				}
				if err := one(controlKeys[b[0]-1]); err != nil {
					return err
				}
			}
			break
		}
		for _, c := range s.Controls() {
			if err := one(c); err != nil {
				return err
			}
		}
		if kind == "state" {
			next(1)
		}
	}
	if len(body) != 0 {
		return errors.New("a message is too long")
	}
	return nil
}

// checksum is written out again here, apart from the code under test.
func checksum(name string, b []byte) uint32 {
	switch name {
	case "sum8":
		var s byte
		for _, c := range b {
			s += c
		}
		return uint32(s)
	case "xor8":
		var s byte
		for _, c := range b {
			s ^= c
		}
		return uint32(s)
	case "crc8":
		var c byte
		for _, x := range b {
			c ^= x
			for range 8 {
				if c&0x80 != 0 {
					c = c<<1 ^ 7
				} else {
					c <<= 1
				}
			}
		}
		return uint32(c)
	case "crc16-modbus":
		c := uint16(0xffff)
		for _, x := range b {
			c ^= uint16(x)
			for range 8 {
				if c&1 != 0 {
					c = c>>1 ^ 0xa001
				} else {
					c >>= 1
				}
			}
		}
		return uint32(c)
	case "crc16-ccitt":
		c := uint16(0xffff)
		for _, x := range b {
			c ^= uint16(x) << 8
			for range 8 {
				if c&0x8000 != 0 {
					c = c<<1 ^ 0x1021
				} else {
					c <<= 1
				}
			}
		}
		return uint32(c)
	case "crc32":
		c := ^uint32(0)
		for _, x := range b {
			c ^= uint32(x)
			for range 8 {
				if c&1 != 0 {
					c = c>>1 ^ 0xedb88320
				} else {
					c >>= 1
				}
			}
		}
		return ^c
	}
	return 0
}
