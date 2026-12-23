package learn

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
)

// TestNoisy compares encrypted messages with the same ones in the clear.
func TestNoisy(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	dice := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(r.IntN(256))
		}
		return b
	}
	block, err := aes.NewCipher(dice(16))
	if err != nil {
		t.Fatal(err)
	}
	stream := func(clear []byte) []byte {
		out := append(dice(16), clear...)
		cipher.NewCTR(block, out[:16]).XORKeyStream(out[16:], clear)
		return out
	}
	blocks := func(clear []byte) []byte { // every block by itself, as cheap gadgets do it
		clear = append(bytes.Clone(clear), make([]byte, 16-len(clear)%16)...)
		for i := 0; i < len(clear); i += 16 {
			block.Encrypt(clear[i:], clear[i:])
		}
		return clear
	}
	frame := func(b []byte) []byte {
		return append(append([]byte{0, 0, 0x55, 0xaa, 0, 0, 0, byte(r.IntN(200)), 0, 0, 0, 7, 0, 0, 0, byte(len(b))}, b...), 1, 2, 3, 4, 0, 0, 0xaa, 0x55)
	}
	texts := map[string]func() []byte{
		"json": func() []byte {
			return fmt.Appendf(nil, `{"cmd":"set","id":"%012X","seq":%d,"state":{"on":%v,"bri":%d,"rgb":"#%06x"},"ts":%d}`,
				r.IntN(1<<48), r.IntN(1000), r.IntN(2) == 1, r.IntN(100), r.IntN(1<<24), 1793715053364+r.IntN(1e6))
		},
		"token": func() []byte {
			return fmt.Appendf(nil, `{"cmd":"hello","token":"%s","fw":"1.4.2"}`, base64.RawURLEncoding.EncodeToString(dice(18)))
		},
		"long": func() []byte {
			return fmt.Appendf(nil, `{"cmd":"config","server":"mq.example.com","port":8883,"topics":["d/%012x/set","d/%012x/get"],"interval":%d,"schedule":[{"at":"07:00","on":true},{"at":"23:30","on":false}],"name":"Kitchen lamp","zone":"Europe/Berlin","lat":52.5,"lon":13.4,"scene":"cozy evening with friends","wifi":"home network"}`,
				r.IntN(1<<48), r.IntN(1<<48), r.IntN(100))
		},
		"names and a token": func() []byte { // the token is new every time
			b := fmt.Appendf(nil, "PLG1%c\x00\x00\x00%c\x00\x23%s", byte(1+r.IntN(20)), byte(r.IntN(100)), "bf4o6dbixh2tx5pg")
			return append(append(b, dice(4)...), 2, 4, 13, 10)
		},
		"binary": func() []byte {
			return append([]byte{0xa5, 1, 0, 0, byte(r.IntN(256)), 0, 48, 0, 0, 0, 0, 0, byte(r.IntN(2)), 0, 100, 0, 0, 0, 3, 232}, make([]byte, 24)...)
		},
	}
	written := map[string]func([]byte) []byte{
		"as it is":            func(b []byte) []byte { return b },
		"in base64":           func(b []byte) []byte { return []byte(base64.StdEncoding.EncodeToString(b)) },
		"in base64 for links": func(b []byte) []byte { return []byte(base64.RawURLEncoding.EncodeToString(b)) },
		"in hex":              func(b []byte) []byte { return []byte(hex.EncodeToString(b)) },
		"in capital hex":      func(b []byte) []byte { return []byte(fmt.Sprintf("%X", b)) },
		"after a word":        func(b []byte) []byte { return []byte("bfcpysan8drb" + base64.StdEncoding.EncodeToString(b)) },
		"in a frame":          frame,
		"in json": func(b []byte) []byte {
			return fmt.Appendf(nil, `{"v":"3.1","data":"%s"}`, base64.StdEncoding.EncodeToString(b))
		},
	}
	ways := map[string]func([]byte) []byte{"stream": stream, "blocks": blocks}
	for _, what := range slices.Sorted(maps.Keys(texts)) { // always the same order, or the dice fall differently
		for _, how := range slices.Sorted(maps.Keys(written)) {
			for _, way := range slices.Sorted(maps.Keys(ways)) {
				text, write, encrypt := texts[what], written[how], ways[way]
				wrong, missed := 0, 0
				for range 300 {
					clear := text()
					if noisy(write(clear)) == 1 {
						wrong++
					}
					if noisy(write(encrypt(clear))) != 1 {
						missed++
					}
				}
				if wrong > 100 { // a conversation is encrypted if two thirds of it look like it
					t.Errorf("%s, %s: %d of 300 clear messages look encrypted", what, how, wrong)
				}
				if missed > 6 && !(what == "binary" && way == "blocks") { // equal blocks stay equal
					t.Errorf("%s, encrypted as %s, %s: %d of 300 don't look like it", what, way, how, missed)
				}
			}
		}
	}
	for _, short := range []string{"", "ping", `{"cmd":"ping"}`, "RGV2aWNlIGlzIG9rYXkh", "0123456789abcdef0123456789abcdef"} {
		if noisy([]byte(short)) == 1 {
			t.Errorf("%q looks encrypted", short)
		}
	}
}
