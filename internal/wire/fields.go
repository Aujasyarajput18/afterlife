package wire

import (
	"bytes"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	maxDepth  = 32
	maxFields = 4096
)

// jsonFields finds every value in a JSON document and where it sits. It also
// looks inside strings that contain JSON themselves, which many gadget
// protocols do.
func jsonFields(data []byte, prefix string) ([]Field, bool) {
	s := &jsonScan{src: data}
	s.space()
	if s.i >= len(data) || (data[s.i] != '{' && data[s.i] != '[') {
		return nil, false
	}
	if !s.value(prefix, 0) {
		return nil, false
	}
	for s.i < len(data) && (isSpace(data[s.i]) || data[s.i] == 0) {
		s.i++
	}
	return s.fields, s.i == len(data)
}

// JSONLength returns how many bytes the first JSON document in b takes, or 0
// if it has not all arrived, or -1 if this is not JSON.
func JSONLength(b []byte) int {
	i := 0
	for i < len(b) && (isSpace(b[i]) || b[i] == 0) {
		i++
	}
	if i == len(b) {
		return 0
	}
	if b[i] != '{' && b[i] != '[' {
		return -1
	}
	depth, inText := 0, false
	for ; i < len(b); i++ {
		switch c := b[i]; {
		case inText && c == '\\':
			i++
		case c == '"':
			inText = !inText
		case inText:
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return 0
}

type jsonScan struct {
	src    []byte
	i      int
	where  []int // position of each byte in the outermost document; nil when it is the same
	quotes int
	fields []Field
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (s *jsonScan) space() {
	for s.i < len(s.src) && isSpace(s.src[s.i]) {
		s.i++
	}
}

func (s *jsonScan) at(i int) int {
	if s.where == nil {
		return i
	}
	return s.where[i]
}

func (s *jsonScan) add(path string, kind Kind, value string, start, end int) bool {
	if len(s.fields) >= maxFields {
		return false
	}
	q := s.quotes
	if kind == Text {
		q++
	}
	s.fields = append(s.fields, Field{Path: path, Kind: kind, Value: value, Start: s.at(start), End: s.at(end), Quotes: q})
	return true
}

func (s *jsonScan) value(path string, depth int) bool {
	s.space()
	if s.i >= len(s.src) || depth > maxDepth {
		return false
	}
	switch c := s.src[s.i]; {
	case c == '{':
		return s.object(path, depth)
	case c == '[':
		return s.array(path, depth)
	case c == '"':
		start := s.i + 1
		text, where, ok := s.text()
		if !ok {
			return false
		}
		if t := strings.TrimLeft(text, " \t\r\n"); len(t) > 1 && (t[0] == '{' || t[0] == '[') && depth < maxDepth {
			inner := &jsonScan{src: []byte(text), where: where, quotes: s.quotes + 1}
			if inner.value(path+"~", depth+1) && strings.TrimSpace(text[inner.i:]) == "" && len(inner.fields) > 0 {
				s.fields = append(s.fields, inner.fields...)
				return len(s.fields) <= maxFields
			}
		}
		return s.add(path, Text, text, start, s.i-1)
	case c == 't' || c == 'f' || c == 'n':
		for _, w := range []string{"true", "false", "null"} {
			if bytes.HasPrefix(s.src[s.i:], []byte(w)) {
				kind := Bool
				if w == "null" {
					kind = Null
				}
				start := s.i
				s.i += len(w)
				return s.add(path, kind, w, start, s.i)
			}
		}
		return false
	case c == '-' || (c >= '0' && c <= '9'):
		start := s.i
		for s.i < len(s.src) && strings.IndexByte("+-0123456789.eE", s.src[s.i]) >= 0 {
			s.i++
		}
		n := string(s.src[start:s.i])
		if _, err := strconv.ParseFloat(n, 64); err != nil {
			return false
		}
		return s.add(path, Number, n, start, s.i)
	}
	return false
}

func (s *jsonScan) object(path string, depth int) bool {
	s.i++
	for first := true; ; first = false {
		s.space()
		if s.i >= len(s.src) {
			return false
		}
		if s.src[s.i] == '}' {
			s.i++
			return true
		}
		if !first {
			if s.src[s.i] != ',' {
				return false
			}
			s.i++
			s.space()
		}
		if s.i >= len(s.src) || s.src[s.i] != '"' {
			return false
		}
		key, _, ok := s.text()
		if !ok {
			return false
		}
		s.space()
		if s.i >= len(s.src) || s.src[s.i] != ':' {
			return false
		}
		s.i++
		if !s.value(path+"."+strings.ReplaceAll(key, ".", "·"), depth+1) {
			return false
		}
	}
}

func (s *jsonScan) array(path string, depth int) bool {
	s.i++
	for n := 0; ; n++ {
		s.space()
		if s.i >= len(s.src) {
			return false
		}
		if s.src[s.i] == ']' {
			s.i++
			return true
		}
		if n > 0 {
			if s.src[s.i] != ',' {
				return false
			}
			s.i++
		}
		if !s.value(path+"."+strconv.Itoa(n), depth+1) {
			return false
		}
	}
}

// text reads a JSON string. For every byte of the result it reports where the
// byte came from, plus one last entry for the closing quote.
func (s *jsonScan) text() (string, []int, bool) {
	s.i++
	var out []byte
	var where []int
	put := func(b []byte, from int) {
		for range b {
			where = append(where, s.at(from))
		}
		out = append(out, b...)
	}
	for s.i < len(s.src) {
		from := s.i
		switch c := s.src[s.i]; {
		case c == '"':
			where = append(where, s.at(s.i))
			s.i++
			return string(out), where, true
		case c < ' ':
			return "", nil, false
		case c == '\\':
			s.i++
			if s.i >= len(s.src) {
				return "", nil, false
			}
			e := s.src[s.i]
			s.i++
			switch e {
			case '"', '\\', '/':
				put([]byte{e}, from)
			case 'b':
				put([]byte{'\b'}, from)
			case 'f':
				put([]byte{'\f'}, from)
			case 'n':
				put([]byte{'\n'}, from)
			case 'r':
				put([]byte{'\r'}, from)
			case 't':
				put([]byte{'\t'}, from)
			case 'u':
				r, ok := s.hex4()
				if !ok {
					return "", nil, false
				}
				if utf16.IsSurrogate(r) && s.i+1 < len(s.src) && s.src[s.i] == '\\' && s.src[s.i+1] == 'u' {
					s.i += 2
					r2, ok := s.hex4()
					if !ok {
						return "", nil, false
					}
					r = utf16.DecodeRune(r, r2)
				}
				put(utf8.AppendRune(nil, r), from)
			default:
				return "", nil, false
			}
		default:
			s.i++
			put([]byte{c}, from)
		}
	}
	return "", nil, false
}

func (s *jsonScan) hex4() (rune, bool) {
	if s.i+4 > len(s.src) {
		return 0, false
	}
	v, err := strconv.ParseUint(string(s.src[s.i:s.i+4]), 16, 32)
	s.i += 4
	return rune(v), err == nil
}

var formLike = regexp.MustCompile(`^[\w.\-\[\]%~]+=[^&=\r\n{}]*(&[\w.\-\[\]%~]+=[^&=\r\n{}]*)*$`)

// formFields reads "power=1&level=40". base is where data starts in its part.
func formFields(data []byte, base int, prefix string) ([]Field, bool) {
	if !formLike.Match(data) {
		return nil, false
	}
	var out []Field
	at := 0
	for pair := range strings.SplitSeq(string(data), "&") {
		k, v, _ := strings.Cut(pair, "=")
		value, err := url.QueryUnescape(v)
		if err != nil {
			value = v
		}
		key, err := url.QueryUnescape(k)
		if err != nil {
			key = k
		}
		start := base + at + len(k) + 1
		out = append(out, Field{Path: prefix + "." + key, Kind: Text, Value: value, Start: start, End: start + len(v), URL: true})
		at += len(pair) + 1
	}
	return out, true
}

var tokens = regexp.MustCompile(
	`\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)?` + // a date and time
		`|(?:[0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}` + // a hardware address
		`|[\pL\pN_.+#\-]+`)

// tokenFields splits free text into words and numbers.
func tokenFields(data []byte, prefix string) []Field {
	var out []Field
	for n, m := range tokens.FindAllIndex(data, maxFields) {
		out = append(out, Field{
			Path: prefix + ".t" + strconv.Itoa(n), Kind: Text,
			Value: string(data[m[0]:m[1]]), Start: m[0], End: m[1],
		})
	}
	return out
}

// segments names the parts of a path or topic between slashes.
func segments(text string, base int, prefix string) []Field {
	var out []Field
	at := 0
	for n, seg := range strings.Split(text, "/") {
		out = append(out, Field{Path: prefix + "." + strconv.Itoa(n), Kind: Text, Value: seg, Start: base + at, End: base + at + len(seg)})
		at += len(seg) + 1
	}
	return out
}

// Encode writes a value the way the field it goes into needs it: escaped once
// for every layer of quotes around it.
func Encode(value string, quotes int, percent bool) string {
	if percent {
		return url.QueryEscape(value)
	}
	for range quotes {
		value = escape(value)
	}
	return value
}

func escape(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' || s[i] < ' ' {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < ' ':
			const digits = "0123456789abcdef"
			b.WriteString(`\u00`)
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&15])
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
