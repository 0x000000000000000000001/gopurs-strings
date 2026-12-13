package unsafe

import "unicode/utf8"

// This module's FFI is emitted independently of Data.String.CodeUnits.
func unsafeUnitAt(str string, idx int64) (string, bool) {
	if idx < 0 {
		return "", false
	}
	var unit int64
	for i := 0; i < len(str); {
		r, size := utf8.DecodeRuneInString(str[i:])
		if size == 1 && i+2 < len(str) && str[i] == 0xed && str[i+1] >= 0xa0 && str[i+1] <= 0xbf && str[i+2]&0xc0 == 0x80 {
			r, size = rune(str[i]&0x0f)<<12|rune(str[i+1]&0x3f)<<6|rune(str[i+2]&0x3f), 3
		}
		if r > 0xffff {
			if idx == unit || idx == unit+1 {
				c := uint16(0xd800 + ((r - 0x10000) >> 10))
				if idx == unit+1 {
					c = uint16(0xdc00 + ((r - 0x10000) & 0x3ff))
				}
				return string([]byte{0xed, 0x80 | byte(c>>6&0x3f), 0x80 | byte(c&0x3f)}), true
			}
			unit++
		} else if idx == unit {
			return str[i : i+size], true
		}
		unit++
		i += size
	}
	return "", false
}

func CharAt(idx int64, str string) string {
	if char, ok := unsafeUnitAt(str, idx); ok {
		return char
	}
	panic("Data.String.Unsafe.charAt: Invalid index.")
}

func Char(str string) string {
	if char, ok := unsafeUnitAt(str, 0); ok && char == str {
		return char
	}
	panic("Data.String.Unsafe.char: Expected string of length 1.")
}
