package pack

import (
	"encoding/hex"
	"maps"
	"slices"
	"strings"
)

// Texts visits everything in a pack that was copied from a recording, except
// what fills the holes from somewhere else. This is what could give away
// something personal.
func (p *Pack) Texts(f func(where, text string)) {
	for _, name := range slices.Sorted(maps.Keys(p.Servers)) {
		f("server "+name, p.Servers[name].Host)
	}
	for _, s := range p.Says {
		f(s.Name, s.Head)
		for _, path := range slices.Sorted(maps.Keys(s.With)) {
			f(s.Name, s.With[path])
		}
	}
	p.each(func(where string, m *Message) {
		literal := func(text string) {
			if text = strings.TrimSpace(text); text != "" {
				f(where, text)
			}
		}
		skip := func(string) {}
		for _, h := range m.Headers {
			Walk(h, literal, skip)
		}
		Walk(m.Topic, literal, skip)
		Walk(m.Text, literal, skip)
		Walk(m.Bytes, func(text string) {
			b, err := hex.DecodeString(strings.ReplaceAll(text, " ", ""))
			if err != nil || len(b) == 0 {
				return
			}
			f(where, string(b))
		}, skip)
		for _, name := range slices.Sorted(maps.Keys(m.Holes)) {
			h := m.Holes[name]
			if h.Unknown != nil {
				f(where, *h.Unknown)
			}
			for _, on := range slices.Sorted(maps.Keys(h.Values)) {
				f(where, h.Values[on])
			}
		}
	})
}

// Mentioned finds the places in a pack where one of these values is written
// out, as text, as hex, or as the bytes that the hex stands for.
func (p *Pack) Mentioned(values []string) map[string][]string {
	out := map[string][]string{}
	p.Texts(func(where, text string) {
		plain := strings.ToLower(text)
		asHex := hex.EncodeToString([]byte(text))
		for _, v := range values {
			low := strings.ToLower(v)
			digits := strings.NewReplacer(":", "", "-", "").Replace(low)
			if strings.Contains(plain, low) || strings.Contains(asHex, hex.EncodeToString([]byte(v))) ||
				len(digits) >= 8 && hexText.MatchString(digits) && strings.Contains(asHex, digits) {
				if !slices.Contains(out[where], v) {
					out[where] = append(out[where], v)
				}
			}
		}
	})
	return out
}
