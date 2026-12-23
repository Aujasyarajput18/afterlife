package pack

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Colors and levels look different in every protocol. Inside Afterlife,
// power is on or off, levels are percentages, and colors are #rrggbb.

// Color styles.
const (
	ColorHex      = "rrggbb"
	ColorUpper    = "RRGGBB"
	ColorHash     = "#rrggbb"
	ColorHashUp   = "#RRGGBB"
	ColorNumber   = "number"
	ColorHSV      = "hhhhssssvvvv"
	ColorList     = "r,g,b"
	partRed       = "red"
	partGreen     = "green"
	partBlue      = "blue"
	partHue       = "hue"
	partSat       = "saturation"
	partValue     = "value"
	colorStyleSep = ","
)

// ColorStyles lists the ways a whole color is written in one field.
var ColorStyles = []string{ColorHex, ColorUpper, ColorHash, ColorHashUp, ColorNumber, ColorHSV, ColorList}

// ColorParts lists the ways a color is spread over several fields.
var ColorParts = []string{partRed, partGreen, partBlue, partHue, partSat, partValue}

func (c *Codec) check(control string) error {
	switch control {
	case "power":
		if c.Values["on"] == c.Values["off"] || len(c.Values) != 2 {
			return errors.New("power needs a value for on and one for off")
		}
	case "color":
		part := slices.Contains(ColorParts, c.Color)
		if !part && !slices.Contains(ColorStyles, c.Color) {
			return fmt.Errorf("unknown color style %q", c.Color)
		}
		if part && (len(c.Scale) != 2 || c.Scale[0] == c.Scale[1]) {
			return errors.New("part of a color needs a scale")
		}
	default:
		if len(c.Scale) != 2 || c.Scale[0] == c.Scale[1] {
			return fmt.Errorf("%s needs a scale", control)
		}
	}
	return nil
}

// Valid reports whether a control can have this value.
func Valid(control, value string) bool {
	switch control {
	case "power":
		return value == "on" || value == "off"
	case "brightness", "temperature":
		n, err := strconv.Atoi(value)
		return err == nil && n >= 0 && n <= 100 && strconv.Itoa(n) == value
	case "color":
		_, _, _, ok := rgb(value)
		return ok && strings.ToLower(value) == value
	}
	return false
}

// Encode writes a control's value the company's way.
func (c *Codec) Encode(value string) (string, bool) {
	switch {
	case c.Values != nil:
		v, ok := c.Values[value]
		return v, ok
	case c.Color != "":
		r, g, b, ok := rgb(value)
		if !ok {
			return "", false
		}
		h, s, v := toHSV(r, g, b)
		switch c.Color {
		case ColorHex:
			return fmt.Sprintf("%02x%02x%02x", r, g, b), true
		case ColorUpper:
			return fmt.Sprintf("%02X%02X%02X", r, g, b), true
		case ColorHash:
			return fmt.Sprintf("#%02x%02x%02x", r, g, b), true
		case ColorHashUp:
			return fmt.Sprintf("#%02X%02X%02X", r, g, b), true
		case ColorNumber:
			return strconv.Itoa(r<<16 | g<<8 | b), true
		case ColorHSV:
			return fmt.Sprintf("%04x%04x%04x", round(h), round(s*1000), round(v*1000)), true
		case ColorList:
			return fmt.Sprintf("%d,%d,%d", r, g, b), true
		}
		share := map[string]float64{
			partRed: float64(r) / 255, partGreen: float64(g) / 255, partBlue: float64(b) / 255,
			partHue: h / 360, partSat: s, partValue: v,
		}[c.Color]
		return strconv.Itoa(c.scale(share)), true
	case len(c.Scale) == 2:
		n, err := strconv.Atoi(value)
		if err != nil {
			return "", false
		}
		return strconv.Itoa(c.scale(float64(n) / 100)), true
	}
	return "", false
}

func round(f float64) int { return int(math.Round(f)) }

func (c *Codec) scale(share float64) int {
	return round(float64(c.Scale[0]) + share*float64(c.Scale[1]-c.Scale[0]))
}

func (c *Codec) share(text string) (float64, bool) {
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || len(c.Scale) != 2 || c.Scale[0] == c.Scale[1] {
		return 0, false
	}
	s := (n - float64(c.Scale[0])) / float64(c.Scale[1]-c.Scale[0])
	return s, s >= -0.02 && s <= 1.02
}

// Decode reads a value that sits in one field. Colors spread over several
// fields are put together by DecodeParts.
func (c *Codec) Decode(text string) (string, bool) {
	switch {
	case c.Values != nil:
		for value, t := range c.Values {
			if t == text {
				return value, true
			}
		}
	case c.Color != "":
		switch c.Color {
		case ColorHex, ColorUpper:
			if _, _, _, ok := rgb("#" + text); ok {
				return "#" + strings.ToLower(text), true
			}
		case ColorHash, ColorHashUp:
			if _, _, _, ok := rgb(text); ok {
				return strings.ToLower(text), true
			}
		case ColorNumber:
			if n, err := strconv.Atoi(text); err == nil && n >= 0 && n <= 0xffffff {
				return fmt.Sprintf("#%06x", n), true
			}
		case ColorHSV:
			if b, err := hex.DecodeString(text); err == nil && len(b) == 6 {
				h, s, v := int(b[0])<<8|int(b[1]), int(b[2])<<8|int(b[3]), int(b[4])<<8|int(b[5])
				if h <= 360 && s <= 1000 && v <= 1000 {
					return fromHSV(float64(h), float64(s)/1000, float64(v)/1000), true
				}
			}
		case ColorList:
			p := strings.Split(text, colorStyleSep)
			if len(p) == 3 {
				var n [3]int
				for i := range p {
					v, err := strconv.Atoi(strings.TrimSpace(p[i]))
					if err != nil || v < 0 || v > 255 {
						return "", false
					}
					n[i] = v
				}
				return fmt.Sprintf("#%02x%02x%02x", n[0], n[1], n[2]), true
			}
		}
	default:
		if s, ok := c.share(text); ok {
			return strconv.Itoa(min(100, max(0, round(s*100)))), true
		}
	}
	return "", false
}

// DecodeParts puts a color together from the fields it was spread over.
func DecodeParts(parts map[string]string, codecs map[string]*Codec) (string, bool) {
	get := func(names ...string) (out [3]float64, ok bool) {
		for i, name := range names {
			c, text := codecs[name], parts[name]
			if c == nil {
				return out, false
			}
			s, fits := c.share(text)
			if !fits {
				return out, false
			}
			out[i] = min(1, max(0, s))
		}
		return out, true
	}
	if v, ok := get(partRed, partGreen, partBlue); ok {
		return fmt.Sprintf("#%02x%02x%02x", round(v[0]*255), round(v[1]*255), round(v[2]*255)), true
	}
	if v, ok := get(partHue, partSat, partValue); ok {
		return fromHSV(v[0]*360, v[1], v[2]), true
	}
	return "", false
}

func rgb(s string) (r, g, b int, ok bool) {
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0, false
	}
	n, err := strconv.ParseUint(s[1:], 16, 32)
	return int(n >> 16), int(n >> 8 & 255), int(n & 255), err == nil
}

// toHSV gives the hue in degrees and the rest from 0 to 1.
func toHSV(r, g, b int) (h, s, v float64) {
	hi, lo := float64(max(r, g, b)), float64(min(r, g, b))
	if d := hi - lo; d > 0 {
		switch int(hi) {
		case r:
			h = math.Mod(float64(g-b)/d+6, 6) * 60
		case g:
			h = (float64(b-r)/d + 2) * 60
		default:
			h = (float64(r-g)/d + 4) * 60
		}
		s = d / hi
	}
	return h, s, hi / 255
}

func fromHSV(h, s, v float64) string {
	h = math.Mod(h, 360)
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
	p := [][3]float64{{c, x, 0}, {x, c, 0}, {0, c, x}, {0, x, c}, {x, 0, c}, {c, 0, x}}[max(0, int(h/60))%6]
	to := func(f float64) int { return min(255, max(0, round((f+m)*255))) }
	return fmt.Sprintf("#%02x%02x%02x", to(p[0]), to(p[1]), to(p[2]))
}

// SameValue reports whether two values of a control look the same to a
// person. Levels and colors lose a little on the way through a protocol.
func SameValue(control, a, b string) bool {
	if a == b {
		return true
	}
	switch control {
	case "brightness", "temperature":
		x, err1 := strconv.Atoi(a)
		y, err2 := strconv.Atoi(b)
		return err1 == nil && err2 == nil && x-y >= -1 && x-y <= 1
	case "color":
		r1, g1, b1, ok1 := rgb(a)
		r2, g2, b2, ok2 := rgb(b)
		near := func(x, y int) bool { return x-y >= -6 && x-y <= 6 }
		return ok1 && ok2 && near(r1, r2) && near(g1, g2) && near(b1, b2)
	}
	return false
}
