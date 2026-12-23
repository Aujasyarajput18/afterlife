package pack

import (
	"encoding/base64"
	"encoding/hex"
	"html"
	"maps"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
	"golang.org/x/net/publicsuffix"
)

// Link is an address on the internet that a pack tells the gadget, although
// Afterlife does not stand in for it.
type Link struct {
	Text  string `json:"text"`
	Where string `json:"where"` // the message
	File  bool   `json:"file"`  // something to fetch from the company itself
}

// Links finds addresses that do not belong into a pack: those of somebody
// other than the company, and files to fetch from the company, which are
// mostly new software. In the worst case, somebody made the pack in order to
// get their own software into the gadget.
//
// It reads the messages the way the gadget will, so it makes no difference how
// an address is written. It cannot see through a secret language, though.
func (p *Pack) Links() (out []Link) {
	domains := map[string]bool{}
	for _, s := range p.Servers {
		domains[Domain(s.Host)] = true
	}
	seen := map[string]bool{}
	p.each(func(where string, m *Message) {
		look := func(text string) {
			for _, at := range addresses(text, 3) {
				host, file := at, false
				if u, err := url.Parse(at); err == nil && u.Host != "" {
					host, file = u.Hostname(), software.MatchString(u.Path)
				}
				own := domains[Domain(host)]
				if !seen[at] && (!own || file) {
					out = append(out, Link{Text: at, Where: where, File: own})
				}
				seen[at] = true
			}
		}
		for _, on := range []string{"on", "off"} {
			fill := func(text string) string {
				return FillHoles(text, func(name string) string { return m.Holes[name].likely(on) })
			}
			for _, h := range m.Headers {
				if name, value, _ := strings.Cut(h, ":"); !plumbing[strings.ToLower(strings.TrimSpace(name))] {
					look(fill(value))
				}
			}
			look(fill(m.Topic))
			look(fill(m.Text))
			b, _ := hex.DecodeString(strings.ReplaceAll(FillHoles(m.Bytes, func(name string) string {
				h := m.Holes[name]
				v := h.likely(on)
				if hexText.MatchString(v) && h.Invent == nil {
					return v
				}
				return hex.EncodeToString([]byte(v))
			}), " ", ""))
			look(string(b))
		}
	})
	return out
}

// likely is what a hole will hold, as far as the pack decides that.
func (h Hole) likely(on string) string {
	switch {
	case h.Unknown != nil:
		return *h.Unknown
	case h.Values != nil:
		return h.Values[on]
	case len(h.Scale) == 2 && on == "on":
		return strconv.Itoa(h.Scale[1])
	case len(h.Scale) == 2:
		return strconv.Itoa(h.Scale[0])
	case h.Count != "":
		return strconv.Itoa(h.Start)
	case h.Clock != "" && h.Clock != "s" && h.Clock != "ms" && h.Clock != "http":
		return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Format(h.Clock) // anything can stand in there
	case h.Invent != nil && strings.Trim(h.Invent.Letters, h.Invent.Letters[:1]) == "":
		return strings.Repeat(h.Invent.Letters[:1], h.Invent.Length)
	}
	return "0"
}

// plumbing are headers that say how a web page got here. Gadgets do not care.
var plumbing = map[string]bool{
	"via": true, "server": true, "nel": true, "report-to": true, "reporting-endpoints": true, "set-cookie": true, "alt-svc": true,
	"content-security-policy": true, "content-security-policy-report-only": true, "strict-transport-security": true, "expect-ct": true, "p3p": true,
	"access-control-allow-origin": true, "x-powered-by": true, "x-cache": true, "x-served-by": true, "content-type": true, "date": true, "etag": true,
}

var (
	anyURL   = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]{1,15}://[^\s"'<>\\{}|\x00-\x1f\x7f]{1,300}`)
	anyHost  = regexp.MustCompile(`(?i)\b(?:[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9])?\.)+[a-z]{2,24}\b`)
	anyIP    = regexp.MustCompile(`(?i)\b\d{1,3}(?:\.\d{1,3}){3}\b|(?:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}`)
	escaped  = regexp.MustCompile(`\\+(u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|.)|%[0-9a-fA-F]{2}`)
	software = regexp.MustCompile(`(?i)\.(bin|img|fw|ota|hex|rbl|ufw|dat|pkg|upd|rom|elf|zip|gz|xz|tgz|tar)$`)
)

// unescape undoes what programs do to letters, however many times they did it.
func unescape(text string) string {
	return html.UnescapeString(escaped.ReplaceAllStringFunc(text, func(s string) string {
		s = strings.TrimLeft(s, `\`)
		if s == "" {
			return ""
		}
		if n, err := strconv.ParseUint(s[1:], 16, 32); err == nil && len(s) > 1 {
			return string(rune(n))
		}
		if strings.Contains("nrtbf", s) {
			return " "
		}
		return s
	}))
}

// real reports whether somebody could own a name. thing.property.set has the
// looks of one, but nobody can.
func real(host string) bool {
	host = strings.ToLower(host)
	switch host[strings.LastIndex(host, ".")+1:] {
	case "example", "test", "local", "lan", "internal":
		return true
	case "post": // a common last word of commands, and only for post offices
		return false
	}
	suffix, known := publicsuffix.PublicSuffix(host)
	return known || strings.Contains(suffix, ".")
}

// addresses finds everything in a text that a gadget could connect to. It
// also looks inside of texts that hold another text.
func addresses(text string, deep int) (out []string) {
	add := func(s string) {
		if s = strings.TrimRight(s, ".,;:)]"); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	plain := unescape(text)
	rest := anyURL.ReplaceAllStringFunc(plain, func(s string) string { add(s); return " " })
	for _, s := range anyIP.FindAllString(rest, -1) {
		if ip, err := netip.ParseAddr(s); err == nil && !ip.IsUnspecified() {
			add(s)
		}
	}
	for _, s := range anyHost.FindAllString(rest, -1) {
		if real(s) {
			add(s)
		}
	}
	if deep == 0 {
		return out
	}
	inner := map[string]bool{}
	for _, f := range wire.NewBody("body", []byte(text)).Fields {
		if !strings.HasPrefix(f.Path, "body.t") || f.Value != text[f.Start:f.End] {
			inner[f.Value] = true
		}
	}
	for _, f := range wire.NewBody("body", []byte(rest)).Fields {
		inner[f.Value] = true
	}
	if len(text) >= 8 {
		for _, code := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if b, err := code.DecodeString(text); err == nil {
				inner[string(b)] = true
			}
		}
		if b, err := hex.DecodeString(text); err == nil {
			inner[string(b)] = true
		}
	}
	delete(inner, "")
	delete(inner, text)
	delete(inner, plain)
	for _, s := range slices.Sorted(maps.Keys(inner)) {
		for _, at := range addresses(s, deep-1) {
			add(at)
		}
	}
	return out
}
