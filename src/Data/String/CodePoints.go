package CodePoints

import (
	"encoding/binary"
	"strings"
	"unicode/utf8"
	"unsafe"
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
	// Batched 8-byte SWAR UTF-8 validator & code-point counter. Validates exact
	// RFC 3629 continuation structure and rejects overlongs and rare/WTF-8 lead
	// bytes (0xC0..0xC1, 0xE0, 0xED, 0xF0<0x90, 0xF4..0xFF), accumulating
	// continuation counts across up to 1024-byte blocks with one integer
	// multiply popcount and one validation check per block.
	if n >= 8 {
		const (
			hi   = uint64(0x8080808080808080)
			ones = uint64(0x0101010101010101)
			m7f  = uint64(0x7F7F7F7F7F7F7F7F)
			c0C  = uint64(0x0C0C0C0C0C0C0C0C)
			c1E  = uint64(0x1E1E1E1E1E1E1E1E)
			c7E  = uint64(0x7E7E7E7E7E7E7E7E)
		)
		buf := unsafe.Slice(unsafe.StringData(s), n)
		var carry, need90 uint64
		for i <= n-8 {
			// Max 30 words (240 bytes) so the horizontal byte sum of contSum
			// across all 8 lanes is at most 240 <= 255 and never overflows byte 7.
			end := i + 240
			if end > n {
				end = n
			}
			chunk := buf[i:end]
			savedCarry, savedNeed90 := carry, need90
			var contSum, badAcc uint64
			j := 0
			for ; j <= len(chunk)-8; j += 8 {
				w := binary.LittleEndian.Uint64(chunk[j:])
				if carry == 0 && w&hi == 0 {
					continue
				}
				w1 := w << 1
				cont := w &^ w1 & hi
				l2 := w & w1
				l3 := l2 & (w << 2)
				l4 := l3 & (w << 3)
				lead234 := l2 & hi
				lead34 := l3 & hi
				lead4 := l4 & hi
				expect := carry | (lead234 << 8) | (lead34 << 16) | (lead4 << 24)
				isF0 := lead4 &^ ((w << 6) | (w << 7))
				bad := (cont ^ expect) |
					(((w & m7f) + c0C) & lead4) |
					((lead234 &^ lead34) &^ ((w & c1E) + c7E)) |
					((need90 | (isF0 << 8)) &^ ((w << 2) | (w << 3)))
				if lead34 != lead4 {
					xED := w ^ 0xEDEDEDEDEDEDEDED
					bad |= (((xED - ones) &^ xED) & hi) |
						((lead34 &^ lead4) &^ ((w & 0x0F0F0F0F0F0F0F0F) + m7f))
				}
				badAcc |= bad
				contSum += cont >> 7
				carry = (lead234 >> 56) | (lead34 >> 48) | (lead4 >> 40)
				need90 = isF0 >> 56
			}
			if badAcc != 0 {
				carry, need90 = savedCarry, savedNeed90
				break
			}
			count += int64(j) - int64((contSum*ones)>>56)
			i += j
		}
		if carry != 0 {
			count--
			if s[i-1]&0xC0 != 0x80 {
				i -= 1
			} else if s[i-2]&0xC0 != 0x80 {
				i -= 2
			} else {
				i -= 3
			}
		}
	}
	for i <= n-4 {
		c := s[i : i+4]
		b := c[0]
		count++
		if b < utf8.RuneSelf {
			i++
			continue
		}
		if b < 0xE0 {
			if b >= 0xC2 && c[1]&0xC0 == 0x80 {
				i += 2
				continue
			}
		} else if b < 0xF0 {
			if ((c[1]^0x80)|(c[2]^0x80)) < 0x40 && (b != 0xE0 || c[1] >= 0xA0) {
				if b == 0xED && c[1] >= 0xA0 && c[1] <= 0xAF &&
					i+5 < n && s[i+3] == 0xED && s[i+4] >= 0xB0 && s[i+4] <= 0xBF && s[i+5]&0xC0 == 0x80 {
					i += 6
					continue
				}
				i += 3
				continue
			}
		} else if b <= 0xF4 {
			if ((c[1]^0x80)|(c[2]^0x80)|(c[3]^0x80)) < 0x40 &&
				(b != 0xF0 || c[1] >= 0x90) && (b != 0xF4 || c[1] <= 0x8F) {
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
