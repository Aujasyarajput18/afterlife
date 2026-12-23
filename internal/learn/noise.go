package learn

import (
	"bytes"
	"math"
	"strings"
	"unicode/utf8"
)

// This file recognizes conversations that are encrypted inside.

// secret says why there is nothing to learn from an encrypted conversation, or
// nothing if it is not one.
func (s *story) secret() string {
	count, noise, clear := 0, 0, 0
	for _, m := range s.msgs {
		b := m.Body()
		if m.Housekeeping() || b == nil || m.Type == "connect" || m.Type == "subscribe" {
			continue
		}
		switch noisy(b.Data) {
		case 1:
			count, noise = count+1, noise+len(b.Data)
		case -1:
			clear += len(b.Data)
		}
	}
	if count >= 6 && noise > clear*2 {
		return "What the gadget and its company say to each other is encrypted with a key that only they have. There is nothing to learn from."
	}
	return ""
}

// noisy looks at a single message. It says 1 if most of it might as well have
// been thrown with dice, like everything that is encrypted, -1 if it makes
// sense, and 0 if it is too short to tell.
func noisy(data []byte) int {
	from, to := 0, 0 // the longest stretch that could be bytes written as letters
	for i := 0; i < len(data); i++ {
		j := i
		for j < len(data) && sextet(data[j]) >= 0 {
			j++
		}
		if j-i > to-from {
			from, to = i, j
		}
		i = j
	}
	if run := data[from:to]; len(run)*2 > len(data) {
		if bits := spelling(run); bits > 0 {
			sure := 1
			for skip := range bits - 2 { // it may begin with something else
				sure = min(sure, random(unwrite(run[skip:], bits)))
			}
			return sure
		}
	}
	if !bytes.ContainsFunc(data, func(r rune) bool { return r == utf8.RuneError || r < ' ' && r != '\n' && r != '\r' && r != '\t' }) {
		return -1 // a text
	}
	// Bytes as they are, perhaps after a head and before a checksum.
	best := random(data)
	for _, cut := range [][2]int{{4, 0}, {8, 4}, {16, 8}, {24, 8}} {
		if rest := len(data) - cut[0] - cut[1]; rest >= fewest && rest*10 >= len(data)*6 {
			best = max(best, random(data[cut[0]:len(data)-cut[1]]))
		}
	}
	return best
}

// spelling says how many bits every letter stands for: 4 in hex, 6 in base64,
// and 0 if this is more likely to be a long word.
func spelling(run []byte) int {
	upper, lower, digits, hex := false, false, false, true
	for _, c := range run {
		upper = upper || c >= 'A' && c <= 'Z'
		lower = lower || c >= 'a' && c <= 'z'
		digits = digits || c >= '0' && c <= '9'
		hex = hex && strings.IndexByte("0123456789abcdefABCDEF", c) >= 0
	}
	switch {
	case hex && digits && upper != lower:
		return 4
	case upper && lower && digits:
		return 6
	}
	return 0
}

// sextet is what a letter stands for in base64, or -1.
func sextet(c byte) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 26
	case c >= '0' && c <= '9':
		return int(c-'0') + 52
	case c == '+' || c == '-':
		return 62
	case c == '/' || c == '_':
		return 63
	}
	return -1
}

// unwrite turns letters back into bytes.
func unwrite(run []byte, bits int) (out []byte) {
	have, n := 0, 0
	for _, c := range run {
		v := sextet(c)
		if bits == 4 {
			v = strings.IndexByte("0123456789abcdef", c|0x20)
			if c <= '9' {
				v = int(c - '0')
			}
		}
		have, n = have<<bits|v, n+bits
		if n >= 8 {
			n -= 8
			out = append(out, byte(have>>n))
			have &= 1<<n - 1
		}
	}
	return out
}

// fewest is how many bytes it takes to tell dice from sense.
const fewest = 32

// random compares bytes with what dice would give. It says 1 if there is no
// difference, -1 if there is one, and 0 if there are too few to tell.
func random(data []byte) int {
	switch {
	case len(data) < fewest:
		return 0
	case entropy(data) > dice(len(data))*0.92 && even(data):
		return 1
	}
	return -1
}

// even reports whether bytes are spread over the whole range, as dice would do
// it. Names, numbers and zeros are not, however few there are.
func even(data []byte) bool {
	var n [8]float64
	for _, c := range data {
		n[c>>5]++
	}
	off, want := 0.0, float64(len(data))/8
	for _, k := range n {
		off += (k - want) * (k - want) / want
	}
	return off < 26 // chi-squared: one in 2,000 random messages is above
}

// dice is the entropy of so many random bytes. It is less than 8, because
// they cannot all be there equally often.
func dice(n int) float64 {
	const p = 1.0 / 256
	sum, chance := 0.0, math.Pow(1-p, float64(n)) // that a certain byte is there k times
	for k := range min(n, n/16+64) {
		if k > 1 {
			sum += chance * float64(k) * math.Log2(float64(k))
		}
		chance *= float64(n-k) / float64(k+1) * p / (1 - p)
	}
	return math.Log2(float64(n)) - 256/float64(n)*sum
}
