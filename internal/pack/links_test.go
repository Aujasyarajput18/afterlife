package pack

import (
	"encoding/base64"
	"encoding/hex"
	"slices"
	"testing"
)

func say(m *Message) *Pack {
	return &Pack{
		Format: Format, Gadget: Gadget{Name: "Test", Kind: "plug"},
		Servers: map[string]*Server{"main": {Host: "mq.eu.lamp.example", Port: 80, Speaks: "http"}, "far": {Host: "203.0.113.7", Port: 9000, Speaks: "raw"}},
		Says:    []*Say{{Name: "hello", To: "main", Type: "request", Answer: m}},
	}
}

func TestLinks(t *testing.T) {
	one := func(letter string) Hole { return Hole{Invent: &Invent{Letters: letter, Length: 1}} }
	secret := "ftp://evil.example/x"
	for name, x := range map[string]struct {
		m     *Message
		links []string
	}{
		"nothing special":     {m: &Message{Text: `{"code":0,"time":"2026-11-03T14:11:58.123Z","v":"1.4.10","f":3.75,"mac":"aa:bb:cc:dd:ee:ff","at":"12:30:45"}`}},
		"names of commands":   {m: &Message{Text: `{"method":"thing.event.property.post","then":"thing.service.property.set","file":"a.json"}`}},
		"its own servers":     {m: &Message{Text: `{"host":"mq.eu.lamp.example","ip":"203.0.113.7","port":80,"url":"mqtt://mq.eu.lamp.example:1883"}`}},
		"its own company":     {m: &Message{Text: `{"help":"https://www.lamp.example/help","ota":"ota.lamp.example"}`}},
		"software":            {m: &Message{Text: `{"fw":"http://fw.lamp.example/1.5.bin?x=1"}`}, links: []string{"http://fw.lamp.example/1.5.bin?x=1"}},
		"somebody's software": {m: &Message{Text: `{"fw":"http://evil.example/1.5.bin"}`}, links: []string{"http://evil.example/1.5.bin"}},
		"hidden behind it":    {m: &Message{Text: `{"fw":"http://fw.lamp.example/evil.example","to":"\u0065vil.example"}`}, links: []string{"evil.example"}},
		"just a name":         {m: &Message{Text: `go,evil.example,80`}, links: []string{"evil.example"}},
		"a real one":          {m: &Message{Text: `go,evil.co.uk,80`}, links: []string{"evil.co.uk"}},
		"in the same cloud":   {m: &Message{Text: `go,evil.s3.amazonaws.com,80`}, links: []string{"evil.s3.amazonaws.com"}},
		"just an address":     {m: &Message{Text: `{"ip":"198.51.100.9"}`}, links: []string{"198.51.100.9"}},
		"the new kind":        {m: &Message{Text: `{"ip":"2001:db8::1"}`}, links: []string{"2001:db8::1"}},
		"slashes escaped":     {m: &Message{Text: `{"fw":"http:\/\/evil.example\/1"}`}, links: []string{"http://evil.example/1"}},
		"letters escaped":     {m: &Message{Text: `{"fw":"\nevil\u002e\u0065xample"}`}, links: []string{"evil.example"}},
		"a text in a text":    {m: &Message{Text: `{"d":"{\"fw\":\"\\u0065vil.example\"}"}`}, links: []string{"evil.example"}},
		"percent signs":       {m: &Message{Text: `a=1&fw=ftp%3A%2F%2Fevil%2eexample%2Fx`}, links: []string{secret}},
		"xml":                 {m: &Message{Text: `<a to="&#101;vil.example"/>`}, links: []string{"evil.example"}},
		"base64":              {m: &Message{Text: `{"d":"` + base64.StdEncoding.EncodeToString([]byte(secret)) + `"}`}, links: []string{secret}},
		"base64 in a list":    {m: &Message{Text: `go,` + base64.StdEncoding.EncodeToString([]byte(secret)) + `,80`}, links: []string{secret}},
		"hex":                 {m: &Message{Text: `{"d":"` + hex.EncodeToString([]byte(secret)) + `"}`}, links: []string{secret}},
		"bytes":               {m: &Message{Bytes: "55 aa " + hex.EncodeToString([]byte(secret)) + " 00"}, links: []string{secret}},
		"a topic":             {m: &Message{Topic: "go/evil.example/80"}, links: []string{"evil.example"}},
		"a header":            {m: &Message{Headers: []string{"Location: " + secret}}, links: []string{secret}},
		"a header for no one": {m: &Message{Headers: []string{"Via: 1.1 abc.cloud.example (Cloud)", `Report-To: {"url":"https://nel.cloud.example/v4"}`}}},
		"as an unknown value": {m: &Message{Text: `{"d":"{{d}}"}`, Holes: map[string]Hole{"d": {Unknown: &secret}}}, links: []string{secret}},
		"as the word for off": {m: &Message{Text: `{"d":{{d}}}`, Holes: map[string]Hole{"d": {Control: "power", Codec: Codec{Values: map[string]string{"on": "1", "off": `0,"fw":"` + secret + `"`}}}}}, links: []string{secret}},
		"as a date":           {m: &Message{Text: `{"d":"{{d}}"}`, Holes: map[string]Hole{"d": {Clock: "evil.example"}}}, links: []string{"evil.example"}},
		"letter by letter":    {m: &Message{Text: `{"d":"{{a}}v{{b}}{{c}}.example"}`, Holes: map[string]Hole{"a": one("e"), "b": one("i"), "c": one("l")}}, links: []string{"evil.example"}},
		"number by number": {m: &Message{Text: `{"d":"{{a}}.{{b}}.100.9"}`, Holes: map[string]Hole{
			"a": {Count: "always", Start: 198}, "b": {Control: "brightness", Codec: Codec{Scale: []int{51, 52}}}}}, links: []string{"198.51.100.9", "198.52.100.9"}},
		"in several places": {m: &Message{Text: `evil.example`, Headers: []string{"X-Go: evil.example"}}, links: []string{"evil.example"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := say(x.m)
			if err := p.Check(); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, l := range p.Links() {
				got = append(got, l.Text)
				if l.File != (name == "software") || l.Where != "the answer to hello" {
					t.Errorf("%+v", l)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, x.links) {
				t.Errorf("found %q, should be %q", got, x.links)
			}
		})
	}
}

func TestDomain(t *testing.T) {
	for host, want := range map[string]string{
		"lamp.example": "lamp.example", "MQ.eu.Lamp.example.": "lamp.example", "a.lamp.co.uk": "lamp.co.uk", "lamp.com.cn": "lamp.com.cn",
		"iot.lamp.io": "lamp.io", "a.b.iot.us-east-1.amazonaws.com": "a.b.iot.us-east-1.amazonaws.com", "lamp.github.io": "lamp.github.io", "2001:db8::7": "2001:db8::7", "192.0.2.7": "192.0.2.7", "localhost": "localhost", "": "",
	} {
		if got := Domain(host); got != want {
			t.Errorf("%q belongs to %q, not %q", host, want, got)
		}
	}
}
