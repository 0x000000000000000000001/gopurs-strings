package CodePoints

import (
	"encoding/binary"
	"strings"
	"unicode/utf8"
)

// A PureScript String has UTF-16 semantics. A surrogate pair may arrive either
// as one UTF-8 scalar or as two WTF-8 units after concatenating strings.
func decodeCodePoint(s string) (rune, int) {
	if len(s) == 0 {
		return utf8.RuneError, 0
	}
	b0 := s[0]
	if b0 < utf8.RuneSelf {
		return rune(b0), 1
	}
	if b0 < 0xC2 {
		return utf8.RuneError, 1
	}
	if b0 < 0xE0 {
		if len(s) >= 2 && s[1]&0xC0 == 0x80 {
			return rune(b0&0x1F)<<6 | rune(s[1]&0x3F), 2
		}
		return utf8.RuneError, 1
	}
	if b0 < 0xF0 {
		if len(s) >= 3 && s[1]&0xC0 == 0x80 && s[2]&0xC0 == 0x80 && (b0 != 0xE0 || s[1] >= 0xA0) {
			r := rune(b0&0x0F)<<12 | rune(s[1]&0x3F)<<6 | rune(s[2]&0x3F)
			if b0 == 0xED && s[1] >= 0xA0 && s[1] <= 0xAF &&
				len(s) >= 6 && s[3] == 0xED && s[4] >= 0xB0 && s[4] <= 0xBF && s[5]&0xC0 == 0x80 {
				low := rune(s[3]&0x0F)<<12 | rune(s[4]&0x3F)<<6 | rune(s[5]&0x3F)
				return 0x10000 + (r-0xD800)*0x400 + low - 0xDC00, 6
			}
			return r, 3
		}
		return utf8.RuneError, 1
	}
	if b0 <= 0xF4 {
		if len(s) >= 4 && s[1]&0xC0 == 0x80 && s[2]&0xC0 == 0x80 && s[3]&0xC0 == 0x80 &&
			(b0 != 0xF0 || s[1] >= 0x90) && (b0 != 0xF4 || s[1] <= 0x8F) {
			return rune(b0&0x07)<<18 | rune(s[1]&0x3F)<<12 | rune(s[2]&0x3F)<<6 | rune(s[3]&0x3F), 4
		}
	}
	return utf8.RuneError, 1
}

func Length(s string) int64 {
	count := int64(0)
	n := len(s)
	i := 0
	for i+4 <= n {
		b := s[i]
		if b < utf8.RuneSelf {
			count++
			i++
			if i < n && s[i] < utf8.RuneSelf {
				for i+8 <= n && binary.LittleEndian.Uint64([]byte(s[i:i+8]))&0x8080808080808080 == 0 {
					i += 8
					count += 8
				}
			}
			continue
		}
		count++
		if b < 0xE0 {
			if b >= 0xC2 && s[i+1]&0xC0 == 0x80 {
				i += 2
				continue
			}
		} else if b < 0xF0 {
			if s[i+1]&0xC0 == 0x80 && s[i+2]&0xC0 == 0x80 && (b != 0xE0 || s[i+1] >= 0xA0) {
				if b == 0xED && s[i+1] >= 0xA0 && s[i+1] <= 0xAF &&
					i+5 < n && s[i+3] == 0xED && s[i+4] >= 0xB0 && s[i+4] <= 0xBF && s[i+5]&0xC0 == 0x80 {
					i += 6
					continue
				}
				i += 3
				continue
			}
		} else if b <= 0xF4 {
			if s[i+1]&0xC0 == 0x80 && s[i+2]&0xC0 == 0x80 && s[i+3]&0xC0 == 0x80 &&
				(b != 0xF0 || s[i+1] >= 0x90) && (b != 0xF4 || s[i+1] <= 0x8F) {
				i += 4
				continue
			}
		}
		i++
	}
	for i < n {
		b := s[i]
		count++
		if b >= 0xC2 && b < 0xE0 && i+1 < n && s[i+1]&0xC0 == 0x80 {
			i += 2
		} else if b >= 0xE0 && b < 0xF0 && i+2 < n && s[i+1]&0xC0 == 0x80 && s[i+2]&0xC0 == 0x80 && (b != 0xE0 || s[i+1] >= 0xA0) {
			i += 3
		} else {
			i++
		}
	}
	return count
}

func decodeWTF8(s string) []rune {
	var res []rune
	for i := 0; i < len(s); {
		r, size := decodeCodePoint(s[i:])
		res = append(res, r)
		i += size
	}
	return res
}

func encodeWTF8(runes []rune) string {
	var bytes []byte
	buf := make([]byte, 4)
	for _, r := range runes {
		if r >= 0xD800 && r <= 0xDFFF {
			bytes = append(bytes, 0xED, byte(0xA0|((r>>6)&0x3F)), byte(0x80|(r&0x3F)))
		} else {
			n := utf8.EncodeRune(buf, r)
			bytes = append(bytes, buf[:n]...)
		}
	}
	return string(bytes)
}

func _UnsafeCodePointAt0(fallback interface{}, str string) int64 {
	if len(str) == 0 {
		return 0
	}
	r, _ := decodeCodePoint(str)
	return int64(r)
}

func _CodePointAt(fallback interface{}, just func(interface{}) interface{}, nothing interface{}, unsafeCodePointAt0 interface{}, index int64, str string) interface{} {
	if index < 0 {
		return nothing
	}
	for offset, i := 0, int64(0); offset < len(str); i++ {
		r, width := decodeCodePoint(str[offset:])
		if i == index {
			return just(int64(r))
		}
		offset += width
	}
	return nothing
}

func _CountPrefix(fallback interface{}, unsafeCodePointAt0 interface{}, pred func(int64) bool, str string) int64 {
	count := int64(0)
	for offset := 0; offset < len(str); {
		r, width := decodeCodePoint(str[offset:])
		if !pred(int64(r)) {
			break
		}
		count++
		offset += width
	}
	return count
}

func _FromCodePointArray(singleton interface{}, cps []interface{}) string {
	runes := make([]rune, len(cps))
	for i, cp := range cps {
		switch v := cp.(type) {
		case int64:
			runes[i] = rune(v)
		case float64:
			runes[i] = rune(v)
		case int:
			runes[i] = rune(v)
		}
	}
	return encodeWTF8(runes)
}

func _Singleton(fallback interface{}, cp int64) string {
	return encodeWTF8([]rune{rune(cp)})
}

func _Take(fallback interface{}, n int64, str string) string {
	if n <= 0 {
		return ""
	}
	offset := 0
	malformed := false
	for count := int64(0); count < n && offset < len(str); count++ {
		r, width := decodeCodePoint(str[offset:])
		malformed = malformed || (r == utf8.RuneError && width == 1)
		offset += width
	}
	if offset == len(str) {
		return str
	}
	if malformed {
		// Preserve the existing replacement-character policy for malformed
		// bytes inside a proper prefix. Bytes beyond the prefix are irrelevant.
		return encodeWTF8(decodeWTF8(str[:offset]))
	}
	// A proper prefix continues to own its storage, avoiding retention of a
	// potentially much larger input string.
	return strings.Clone(str[:offset])
}

func _ToCodePointArray(fallback interface{}, unsafeCodePointAt0 interface{}, str string) []int64 {
	res := make([]int64, Length(str))
	for offset, i := 0, 0; offset < len(str); i++ {
		r, width := decodeCodePoint(str[offset:])
		res[i] = int64(r)
		offset += width
	}
	return res
}
