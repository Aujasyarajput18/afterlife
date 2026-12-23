package learn

import (
	"bytes"
	"encoding/hex"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Aujasyarajput18/afterlife/internal/wire"
)

// inferSplit works out where one message ends and the next begins in a
// protocol nobody has described.
func inferSplit(talks []*talk) *wire.Split {
	var streams [][]byte
	var chunks []chunk
	for _, t := range talks {
		var s [2][]byte
		for _, c := range t.raw {
			s[c.dir] = append(s[c.dir], c.data...)
			chunks = append(chunks, c)
		}
		for _, b := range s {
			if len(b) > 0 {
				streams = append(streams, b)
			}
		}
	}
	if len(chunks) == 0 {
		return nil
	}
	if s := jsonStream(streams); s != nil {
		return s
	}
	if s := lineStream(streams, chunks); s != nil {
		return s
	}
	if f := inferFrame(streams, chunks); f != nil {
		return &wire.Split{By: "frame", Frame: f}
	}
	return &wire.Split{By: "piece"}
}

// jsonStream recognizes JSON documents one after another.
func jsonStream(streams [][]byte) *wire.Split {
	gaps := map[string]int{}
	docs := 0
	for _, b := range streams {
		for len(b) > 0 {
			n := wire.JSONLength(b)
			if n < 0 {
				return nil
			}
			if n == 0 {
				break // cut off by the end of the recording, or only blanks left
			}
			docs++
			b = b[n:]
			i := bytes.IndexAny(b, "{[")
			if i < 0 {
				i = len(b)
			}
			gaps[string(b[:i])]++
			b = b[i:]
		}
	}
	if docs == 0 {
		return nil
	}
	for gap, n := range gaps {
		if gap != "" && len(gap) <= 4 && n*10 >= docs*9 {
			return &wire.Split{By: "line", End: gap}
		}
	}
	return &wire.Split{By: "json"}
}

// lineStream recognizes text messages that all end the same way.
func lineStream(streams [][]byte, chunks []chunk) *wire.Split {
	for _, b := range streams {
		if !utf8.Valid(b) || bytes.ContainsFunc(b, func(c rune) bool {
			return c < ' ' && c != '\n' && c != '\r' && c != '\t' && c != 0 || c == 0x7f
		}) {
			return nil
		}
	}
	for _, end := range []string{"\r\n", "\n", "\r", "\x00", ";", "#", "$"} {
		n := 0
		for _, c := range chunks {
			if bytes.HasSuffix(c.data, []byte(end)) {
				n++
			}
		}
		if n*10 >= len(chunks)*9 {
			return &wire.Split{By: "line", End: end}
		}
	}
	return nil
}

// inferFrame works out how a binary protocol packs its messages: what they
// begin with, where the length is, which byte says what they are, and how the
// checksum is computed.
func inferFrame(streams [][]byte, chunks []chunk) *wire.Frame {
	// Small gadgets often send one message at a time, so many chunks are
	// whole messages. That is only a starting point: a guess counts when it
	// takes every stream apart without anything left over.
	if len(chunks) < 4 {
		return nil
	}
	shortest, longest := len(chunks[0].data), 0
	for _, c := range chunks {
		shortest, longest = min(shortest, len(c.data)), max(longest, len(c.data))
	}
	f := &wire.Frame{Start: startMark(chunks)}
	fits := func(l *wire.Length) bool {
		try := &wire.Frame{Start: f.Start, Length: l}
		for _, b := range streams {
			for len(b) > 0 {
				n, err := try.Next(b)
				if err != nil {
					return false
				}
				if n == 0 {
					if len(b) > longest {
						return false
					}
					break
				}
				b = b[n:]
			}
		}
		return true
	}
	type option struct {
		*wire.Length
		whole int // how many chunks are exactly one message
	}
	var found []option
	for _, size := range []int{1, 2, 4} {
		for at := 0; at+size <= min(shortest, 32); at++ {
			for _, little := range []bool{false, true} {
				if size == 1 && little {
					continue
				}
				adds := map[int]int{}
				lengths := map[int]map[int]bool{}
				for _, c := range chunks {
					if v := wire.Uint(c.data[at:at+size], little); v < 1<<20 {
						add := len(c.data) - int(v)
						adds[add]++
						if lengths[add] == nil {
							lengths[add] = map[int]bool{}
						}
						lengths[add][len(c.data)] = true
					}
				}
				for _, add := range slices.Sorted(maps.Keys(adds)) {
					n := adds[add]
					if len(lengths[add]) < 2 {
						continue // a number that never changes proves nothing
					}
					if l := (&wire.Length{At: at, Size: size, Little: little, Add: add}); n*3 >= len(chunks) && add >= -64 && add <= 64 && fits(l) {
						found = append(found, option{l, n})
					}
				}
			}
		}
	}
	varies := slices.ContainsFunc(chunks, func(c chunk) bool { return len(c.data) != longest })
	switch {
	case len(found) > 0 && varies:
		best := found[0]
		for _, o := range found {
			if o.whole > best.whole || o.whole == best.whole && longest >= 200 && o.Size > best.Size {
				best = o // a long message may well need the second byte one day
			}
		}
		f.Length = best.Length
	case !varies && longest > 0:
		f.Size = longest
	default:
		return nil
	}

	// From here on only whole messages count.
	var whole []chunk
	for _, c := range chunks {
		for b := c.data; len(b) > 0; {
			n, err := f.Next(b)
			if err != nil || n == 0 {
				break
			}
			whole = append(whole, chunk{c.dir, b[:n], c.at, c.n})
			b = b[n:]
		}
	}
	if len(whole) == 0 {
		return nil
	}
	end := endMark(whole)
	f.Check = findCheck(whole, end)
	if end > 0 && (f.Check == nil || f.Check.Before > end) {
		last := whole[0].data
		f.End = hex.EncodeToString(last[len(last)-end:])
	}
	f.Kind = findKind(f, whole)
	return f
}

// startMark finds the bytes every message begins with. Zeros at the end of
// them could just as well be the top half of a number that is still small.
func startMark(chunks []chunk) string {
	start := chunks[0].data
	for _, c := range chunks {
		n := 0
		for n < min(len(start), len(c.data)) && start[n] == c.data[n] {
			n++
		}
		start = start[:n]
	}
	start = bytes.TrimRight(start[:min(len(start), 8)], "\x00")
	return hex.EncodeToString(start)
}

// endMark finds how many bytes at the end are always the same.
func endMark(whole []chunk) int {
	n := 0
	first := whole[0].data
	for ; n < 4; n++ {
		if slices.ContainsFunc(whole, func(c chunk) bool {
			return n >= len(c.data)-2 || n >= len(first) || c.data[len(c.data)-1-n] != first[len(first)-1-n]
		}) {
			break
		}
	}
	// JSON always ends in a brace. That one is not part of the mark.
	for k := range n {
		f, docs := &wire.Frame{End: strings.Repeat("00", k)}, 0
		for _, c := range whole {
			if at, _ := f.JSONBody(c.data); at > 0 {
				docs++
			}
		}
		if docs*2 > len(whole) {
			return k
		}
	}
	return n
}

// findCheck tries every common checksum in every plausible place.
func findCheck(whole []chunk, end int) *wire.Check {
	seen := map[string]bool{}
	var samples [][]byte
	for _, c := range whole {
		if !seen[string(c.data)] {
			seen[string(c.data)] = true
			if samples = append(samples, c.data); len(samples) == 40 {
				break
			}
		}
	}
	if len(samples) < 4 {
		return nil
	}
	for skip := end; skip >= 0; skip-- {
		for _, m := range wire.Methods {
			for from := range 9 {
				for _, little := range []bool{false, true} {
					if m.Size == 1 && little {
						continue
					}
					c := &wire.Check{Method: m.Name, Before: skip + m.Size, From: from, Until: skip + m.Size, Little: little}
					if !slices.ContainsFunc(samples, func(b []byte) bool { return !c.Fits(b) }) {
						return c
					}
				}
			}
		}
	}
	return nil
}

// findKind looks for the byte that says what a message is: the one that best
// predicts, for each side, what a message looks like. A running number seems to
// do that perfectly, as long as no value comes twice. So what counts most is how
// often a value was right again.
func findKind(f *wire.Frame, whole []chunk) *wire.Span {
	shortest := len(whole[0].data)
	for _, c := range whole {
		shortest = min(shortest, len(c.data))
	}
	limit := min(shortest-f.Tail(), 24)
	shape := make([]string, len(whole))
	for i, c := range whole {
		if at, end := f.JSONBody(c.data); at > 0 {
			limit = min(limit, at)
			shape[i] = "json" + jsonShape(c.data[at:end])
		} else {
			shape[i] = "bytes" + strconv.Itoa(len(c.data))
		}
	}
	score := func(at int) (again, right, values int) {
		groups := map[[2]int]map[string]int{}
		distinct := map[byte]bool{}
		for i, c := range whole {
			key := [2]int{int(c.dir), -1}
			if at >= 0 {
				key[1] = int(c.data[at])
				distinct[c.data[at]] = true
			}
			if groups[key] == nil {
				groups[key] = map[string]int{}
			}
			groups[key][shape[i]]++
		}
		for _, g := range groups {
			best := 0
			for _, n := range g {
				best = max(best, n)
			}
			right += best
			again += best - 1
		}
		return again, right, len(distinct)
	}
	_, base, _ := score(-1)
	at, best := -1, [3]int{}
	for i := len(f.Start) / 2; i < limit; i++ {
		if l := f.Length; l != nil && i >= l.At && i < l.At+l.Size {
			continue
		}
		again, right, values := score(i)
		if values < 2 || values > 24 || right <= base {
			continue
		}
		if x := [3]int{again, right, -values}; at < 0 || slices.Compare(x[:], best[:]) > 0 {
			at, best = i, x
		}
	}
	if at < 0 {
		return nil
	}
	return &wire.Span{At: at, Size: 1}
}

func jsonShape(b []byte) string {
	out := ""
	for _, f := range wire.NewBody("body", b).Fields {
		out += " " + f.Path
	}
	return out
}
