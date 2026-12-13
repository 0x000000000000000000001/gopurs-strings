package codepoints

import (
	// Uses gopurs_runtime SIMD/WTF-8 code-point scanning fast paths.
	gopurs_runtime "gopurs/output/gopurs_runtime"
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
	return gopurs_runtime.CountUTF8CodePoints(s)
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
	offset, _ := gopurs_runtime.AdvanceUTF8CodePoints(str, index)
	if offset >= len(str) {
		return nothing
	}
	r, _ := decodeCodePoint(str[offset:])
	return just(int64(r))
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

func _FromCodePointArray(singleton interface{}, cps []int64) string {
	if len(cps) == 0 {
		return ""
	}
	buf := make([]byte, 0, len(cps))
	for _, cp := range cps {
		if uint64(cp) < 0x80 {
			buf = append(buf, byte(cp))
		} else if cp >= 0xD800 && cp <= 0xDFFF {
			buf = append(buf, 0xED, byte(0xA0|((cp>>6)&0x3F)), byte(0x80|(cp&0x3F)))
		} else {
			buf = utf8.AppendRune(buf, rune(cp))
		}
	}
	return unsafe.String(unsafe.SliceData(buf), len(buf))
}

func _Singleton(fallback interface{}, cp int64) string {
	return encodeWTF8([]rune{rune(cp)})
}

func _Take(fallback interface{}, n int64, str string) string {
	if n <= 0 {
		return ""
	}
	offset, malformed := gopurs_runtime.AdvanceUTF8CodePoints(str, n)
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
