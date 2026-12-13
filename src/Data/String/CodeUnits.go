package codeunits

import (
	// Uses gopurs_runtime packed-string metadata and SIMD UTF-16 code-unit scan fast paths.
	gopurs_runtime "gopurs/output/gopurs_runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// PureScript Char and CodeUnits indices denote UTF-16 units. Native strings
// use UTF-8, with WTF-8 for isolated surrogates (including halves of a slice).
func decodeUnitRune(s string) (rune, int) {
	if len(s) >= 3 && s[0] == 0xed && s[1] >= 0xa0 && s[1] <= 0xbf && s[2]&0xc0 == 0x80 {
		return rune(s[0]&0x0f)<<12 | rune(s[1]&0x3f)<<6 | rune(s[2]&0x3f), 3
	}
	return utf8.DecodeRuneInString(s)
}

func unitString(c uint16) string {
	if c >= 0xd800 && c <= 0xdfff {
		return string([]byte{0xed, 0x80 | byte(c>>6&0x3f), 0x80 | byte(c&0x3f)})
	}
	return string(rune(c))
}

func stringUnits(s string) []uint16 {
	units := make([]uint16, 0, gopurs_runtime.CountStringCodeUnits(s))
	for i := 0; i < len(s); {
		r, size := decodeUnitRune(s[i:])
		if r > 0xffff {
			hi, lo := utf16.EncodeRune(r)
			units = append(units, uint16(hi), uint16(lo))
		} else {
			units = append(units, uint16(r))
		}
		i += size
	}
	return units
}

func isIsolatedSurrogateWTF8(s string) bool {
	for i := 0; i+2 < len(s); i++ {
		if s[i] == 0xed && s[i+1] >= 0xa0 && s[i+1] <= 0xbf && s[i+2]&0xc0 == 0x80 {
			return true
		}
	}
	return false
}

func FromCharArray(a []string) string {
	totalBytes := 0
	hasSurrogate := false
	for _, c := range a {
		totalBytes += len(c)
		if len(c) >= 3 && !hasSurrogate && isIsolatedSurrogateWTF8(c) {
			hasSurrogate = true
		}
	}
	if !hasSurrogate {
		var b strings.Builder
		b.Grow(totalBytes)
		for _, c := range a {
			b.WriteString(c)
		}
		return b.String()
	}
	var units []uint16
	for _, c := range a {
		units = append(units, stringUnits(c)...)
	}
	var b strings.Builder
	b.Grow(totalBytes)
	for i := 0; i < len(units); i++ {
		c := units[i]
		if c >= 0xd800 && c <= 0xdbff && i+1 < len(units) && units[i+1] >= 0xdc00 && units[i+1] <= 0xdfff {
			b.WriteRune(utf16.DecodeRune(rune(c), rune(units[i+1])))
			i++
		} else {
			b.WriteString(unitString(c))
		}
	}
	return b.String()
}

func ToCharArray(str string) []string {
	arr := make([]string, 0, gopurs_runtime.CountStringCodeUnits(str))
	for i := 0; i < len(str); {
		if str[i] < 0x80 {
			arr = append(arr, str[i:i+1])
			i++
			continue
		}
		r, size := decodeUnitRune(str[i:])
		if r > 0xffff {
			hi, lo := utf16.EncodeRune(r)
			arr = append(arr, unitString(uint16(hi)), unitString(uint16(lo)))
		} else {
			arr = append(arr, str[i:i+size])
		}
		i += size
	}
	return arr
}

func Singleton(c string) string {
	return c
}

// Return the byte boundary for a UTF-16 index. split marks the midpoint of a
// supplementary scalar, where slicing must produce an isolated surrogate.
func unitBoundary(s string, index int) (offset int, split bool) {
	if index <= 0 {
		return 0, false
	}
	limit := index
	if limit > len(s) {
		limit = len(s)
	}
	ascii := gopurs_runtime.FirstNonASCII(s[:limit])
	if ascii >= index {
		return index, false
	}
	for i, unit := ascii, ascii; i < len(s); {
		if unit == index {
			return i, false
		}
		r, size := decodeUnitRune(s[i:])
		if r > 0xffff {
			if unit+1 == index {
				return i, true
			}
			unit++
		}
		unit++
		i += size
	}
	return len(s), false
}

func _CharAt(just func(string) interface{}, nothing interface{}, idx int, str string) interface{} {
	if idx < 0 {
		return nothing
	}
	offset, split := unitBoundary(str, idx)
	if offset == len(str) {
		return nothing
	}
	r, size := decodeUnitRune(str[offset:])
	if r > 0xffff {
		hi, lo := utf16.EncodeRune(r)
		if split {
			return just(unitString(uint16(lo)))
		}
		return just(unitString(uint16(hi)))
	}
	return just(str[offset : offset+size])
}

func _ToChar(just func(string) interface{}, nothing interface{}, str string) interface{} {
	if len(str) > 0 {
		r, size := decodeUnitRune(str)
		if size == len(str) && r <= 0xffff {
			return just(str)
		}
	}
	return nothing
}

// The boxed string may carry immutable UTF-16 length metadata. Native strings
// without metadata retain the same UTF-8/WTF-8 scan.
func Length(value gopurs_runtime.Value) int64 {
	if value.Type == gopurs_runtime.TypeString && value.IntVal < 0 {
		return ^value.IntVal & 0x7fffffff
	}
	return gopurs_runtime.StringCodeUnitsLengthSlow(value)
}

func CountPrefix(p func(string) bool, str string) int {
	count := 0
	for i := 0; i < len(str); {
		if str[i] < 0x80 {
			if !p(str[i : i+1]) {
				return count
			}
			count++
			i++
			continue
		}
		r, size := decodeUnitRune(str[i:])
		if r > 0xffff {
			hi, lo := utf16.EncodeRune(r)
			if !p(unitString(uint16(hi))) {
				return count
			}
			count++
			if !p(unitString(uint16(lo))) {
				return count
			}
		} else if !p(str[i : i+size]) {
			return count
		}
		count++
		i += size
	}
	return count
}

func findUnits(pattern, input []uint16, start int, backwards bool) int {
	if start > len(input)-len(pattern) {
		start = len(input) - len(pattern)
	}
	for i := start; i >= 0 && i+len(pattern) <= len(input); {
		match := true
		for j, c := range pattern {
			if input[i+j] != c {
				match = false
				break
			}
		}
		if match {
			return i
		}
		if backwards {
			i--
		} else {
			i++
		}
	}
	return -1
}

func _IndexOf(just func(int) interface{}, nothing interface{}, x string, s string) interface{} {
	return _IndexOfStartingAt(just, nothing, x, 0, s)
}

// A pattern made only of BMP, non-surrogate code points is encoded the same way
// in UTF-8/WTF-8 wherever its code units match, so a byte search is exact for
// it. Supplementary scalars and isolated surrogates must use the code-unit path
// because the same UTF-16 units can have two encodings.
func isBMPText(s string) bool {
	n := len(s)
	for i := 0; i < n; i++ {
		b := s[i]
		if b >= 0xED {
			if b == 0xED && i+2 < n && s[i+1] >= 0xA0 && s[i+1] <= 0xBF && s[i+2]&0xC0 == 0x80 {
				return false
			}
			if b >= 0xF0 && b <= 0xF4 && i+3 < n &&
				((s[i+1]^0x80)|(s[i+2]^0x80)|(s[i+3]^0x80)) < 0x40 &&
				(b != 0xF0 || s[i+1] >= 0x90) && (b != 0xF4 || s[i+1] <= 0x8F) {
				return false
			}
		}
	}
	return true
}

// Adaptive byte substring search with fused single-pass prefix ASCII check.
// Uses SIMD IndexByteASCII on x[0] first so ASCII prefixes avoid a second
// pass for UTF-16 code-unit counting; when x[0] suffers repeated false
// positives, pivots to a distinct anchor byte and falls back to strings.Index
// if that anchor also saturates, preserving O(n) worst-case.
func indexBytesAdaptive(s, x string) (int, bool) {
	m := len(x)
	if m == 0 {
		return 0, true
	}
	if len(s) < m {
		return -1, false
	}
	if m == 1 {
		return gopurs_runtime.IndexByteASCII(s, x[0])
	}
	if len(s) <= 64 {
		return strings.Index(s, x), false
	}
	first := x[0]
	limit := len(s) - m
	pos := 0
	misses := 0
	allASCII := true
	for pos <= limit {
		rel, chunkASCII := gopurs_runtime.IndexByteASCII(s[pos:limit+1], first)
		if rel < 0 {
			return -1, false
		}
		allASCII = allASCII && chunkASCII
		cand := pos + rel
		if s[cand:cand+m] == x {
			return cand, allASCII
		}
		allASCII = allASCII && first < 0x80
		pos = cand + 1
		misses++
		if misses >= 4 {
			// Pick a distinct anchor byte from the end of x (Horspool-style).
			anchor := -1
			for k := m - 1; k >= 1; k-- {
				if x[k] != first {
					anchor = k
					break
				}
			}
			if anchor < 0 {
				rest := strings.Index(s[pos:], x)
				if rest < 0 {
					return -1, false
				}
				return pos + rest, false
			}
			anchorByte := x[anchor]
			anchorMisses := 0
			for pos <= limit {
				r, _ := gopurs_runtime.IndexByteASCII(s[pos+anchor:limit+anchor+1], anchorByte)
				if r < 0 {
					return -1, false
				}
				cand := pos + r
				if s[cand:cand+m] == x {
					return cand, false
				}
				pos = cand + 1
				anchorMisses++
				if anchorMisses >= 8 {
					rest := strings.Index(s[pos:], x)
					if rest < 0 {
						return -1, false
					}
					return pos + rest, false
				}
			}
			return -1, false
		}
	}
	return -1, false
}

func _IndexOfStartingAt(just func(int) interface{}, nothing interface{}, x string, startIdx int, str string) interface{} {
	if startIdx >= 0 {
		begin, split := unitBoundary(str, startIdx)
		if !split && isBMPText(x) {
			if startIdx > 0 && begin == len(str) && startIdx != gopurs_runtime.CountStringCodeUnits(str) {
				return nothing
			}
			off, prefixASCII := indexBytesAdaptive(str[begin:], x)
			if off < 0 {
				return nothing
			}
			if prefixASCII {
				return just(startIdx + off)
			}
			return just(startIdx + gopurs_runtime.CountStringCodeUnits(str[begin:begin+off]))
		}
	}
	input, pattern := stringUnits(str), stringUnits(x)
	if startIdx < 0 || startIdx > len(input) || startIdx+len(pattern) > len(input) {
		return nothing
	}
	idx := findUnits(pattern, input, startIdx, false)
	if idx == -1 {
		return nothing
	}
	return just(idx)
}

func _LastIndexOf(just func(int) interface{}, nothing interface{}, x string, s string) interface{} {
	input, pattern := stringUnits(s), stringUnits(x)
	idx := findUnits(pattern, input, len(input), true)
	if idx == -1 {
		return nothing
	}
	return just(idx)
}

func _LastIndexOfStartingAt(just func(int) interface{}, nothing interface{}, x string, startIdx int, str string) interface{} {
	input, pattern := stringUnits(str), stringUnits(x)
	if startIdx < 0 {
		startIdx = 0
	}
	idx := findUnits(pattern, input, startIdx, true)
	if idx == -1 {
		return nothing
	}
	return just(idx)
}

func sliceUnits(str string, start, end int) string {
	if start >= end {
		return ""
	}
	begin, splitBegin := unitBoundary(str, start)
	finish, splitEnd := unitBoundary(str, end)
	if !splitBegin && !splitEnd {
		return str[begin:finish]
	}
	var b strings.Builder
	if splitBegin {
		r, size := decodeUnitRune(str[begin:])
		_, lo := utf16.EncodeRune(r)
		b.WriteString(unitString(uint16(lo)))
		begin += size
	}
	b.WriteString(str[begin:finish])
	if splitEnd {
		r, _ := decodeUnitRune(str[finish:])
		hi, _ := utf16.EncodeRune(r)
		b.WriteString(unitString(uint16(hi)))
	}
	return b.String()
}

func Take(idx int, str string) string {
	if idx <= 0 {
		return ""
	}
	return sliceUnits(str, 0, idx)
}

func Drop(idx int, str string) string {
	if idx <= 0 {
		return str
	}
	// Dropping a prefix only needs the boundary of the cut: computing
	// gopurs_runtime.CountStringCodeUnits(str) here made every drop O(len(str)), which turned token-by-token
	// lexing into quadratic work. unitBoundary already handles a cut inside a
	// supplementary scalar, which must keep the low surrogate.
	begin, split := unitBoundary(str, idx)
	if begin >= len(str) {
		return ""
	}
	if !split {
		return str[begin:]
	}
	r, size := decodeUnitRune(str[begin:])
	_, lo := utf16.EncodeRune(r)
	return unitString(uint16(lo)) + str[begin+size:]
}

func Slice(start int, end int, str string) string {
	length := gopurs_runtime.CountStringCodeUnits(str)
	if start < 0 {
		start += length
	}
	if end < 0 {
		end += length
	}
	if start < 0 {
		start = 0
	}
	if end < 0 {
		end = 0
	}
	if start > length {
		start = length
	}
	if end > length {
		end = length
	}
	return sliceUnits(str, start, end)
}

func SplitAt(idx int, str string) map[string]interface{} {
	return map[string]interface{}{"before": Take(idx, str), "after": Drop(idx, str)}
}
