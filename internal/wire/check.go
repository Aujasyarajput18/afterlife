package wire

import (
	"hash/adler32"
	"hash/crc32"
)

// Method is one way of computing a checksum.
type Method struct {
	Name string
	Size int // in bytes
	Sum  func([]byte) uint32
}

// Methods lists the checksums small devices commonly use, most common first.
var Methods = []Method{
	{"crc32", 4, crc32.ChecksumIEEE},
	{"crc16-modbus", 2, crc(16, 0x8005, 0xffff, true, 0)},
	{"crc16-ccitt", 2, crc(16, 0x1021, 0xffff, false, 0)},
	{"crc16-xmodem", 2, crc(16, 0x1021, 0, false, 0)},
	{"crc16-kermit", 2, crc(16, 0x1021, 0, true, 0)},
	{"crc16-arc", 2, crc(16, 0x8005, 0, true, 0)},
	{"crc16-x25", 2, crc(16, 0x1021, 0xffff, true, 0xffff)},
	{"crc32c", 4, func(b []byte) uint32 { return crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli)) }},
	{"adler32", 4, adler32.Checksum},
	{"sum32", 4, func(b []byte) uint32 { return sum(b) }},
	{"sum16", 2, func(b []byte) uint32 { return sum(b) & 0xffff }},
	{"crc8", 1, crc(8, 0x07, 0, false, 0)},
	{"crc8-maxim", 1, crc(8, 0x31, 0, true, 0)},
	{"sum8", 1, func(b []byte) uint32 { return sum(b) & 0xff }},
	{"negative-sum8", 1, func(b []byte) uint32 { return -sum(b) & 0xff }},
	{"inverted-sum8", 1, func(b []byte) uint32 { return ^sum(b) & 0xff }},
	{"xor8", 1, func(b []byte) uint32 {
		var x byte
		for _, c := range b {
			x ^= c
		}
		return uint32(x)
	}},
}

func sum(b []byte) (s uint32) {
	for _, c := range b {
		s += uint32(c)
	}
	return s
}

// Size is how many bytes a checksum takes.
func (c *Check) Size() int { m, _ := FindMethod(c.Method); return m.Size }

// FindMethod returns the checksum with this name.
func FindMethod(name string) (Method, bool) {
	for _, m := range Methods {
		if m.Name == name {
			return m, true
		}
	}
	return Method{}, false
}

// crc builds a cyclic redundancy check of 8 or 16 bits.
func crc(width uint, poly, init uint32, reflect bool, xor uint32) func([]byte) uint32 {
	top, mask := uint32(1)<<(width-1), uint32(1)<<width-1
	if reflect {
		var r uint32
		for i := range width {
			if poly&(1<<i) != 0 {
				r |= 1 << (width - 1 - i)
			}
		}
		poly = r
	}
	return func(b []byte) uint32 {
		c := init
		for _, x := range b {
			if reflect {
				c ^= uint32(x)
				for range 8 {
					if c&1 != 0 {
						c = c>>1 ^ poly
					} else {
						c >>= 1
					}
				}
				continue
			}
			c ^= uint32(x) << (width - 8)
			for range 8 {
				if c&top != 0 {
					c = c<<1 ^ poly
				} else {
					c <<= 1
				}
			}
			c &= mask
		}
		return c&mask ^ xor
	}
}

// Uint reads a whole number of 1 to 8 bytes.
func Uint(b []byte, little bool) (v uint64) {
	for i := range b {
		if little {
			v |= uint64(b[i]) << (8 * i)
		} else {
			v = v<<8 | uint64(b[i])
		}
	}
	return v
}

// PutUint writes a whole number over b.
func PutUint(b []byte, v uint64, little bool) {
	for i := range b {
		if little {
			b[i] = byte(v >> (8 * i))
		} else {
			b[i] = byte(v >> (8 * (len(b) - 1 - i)))
		}
	}
}
