package common

import (
	// Uses gopurs_runtime packed-string metadata helpers for cached UTF-16 length on joined strings.
	gopurs_runtime "gopurs/output/gopurs_runtime"
	"strings"
	"unsafe"
)

func _LocaleCompare(lt interface{}, eq interface{}, gt interface{}, s1 string, s2 string) interface{} {
	cmp := strings.Compare(s1, s2)
	if cmp < 0 {
		return lt
	} else if cmp > 0 {
		return gt
	}
	return eq
}

func Replace(s1 string, s2 string, s3 string) string {
	return strings.Replace(s3, s1, s2, 1)
}

func ReplaceAll(s1 string, s2 string, s3 string) string {
	return strings.ReplaceAll(s3, s1, s2)
}

func Split(sep string, s string) []string {
	return strings.Split(s, sep)
}

func ToLower(s string) string {
	n := len(s)
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 0x80 {
			return strings.ToLower(s)
		}
		if c >= 'A' && c <= 'Z' {
			buf := make([]byte, n)
			copy(buf[:i], s[:i])
			buf[i] = c + ('a' - 'A')
			for j := i + 1; j < n; j++ {
				b := s[j]
				if b >= 0x80 {
					return strings.ToLower(s)
				}
				if b >= 'A' && b <= 'Z' {
					b += 'a' - 'A'
				}
				buf[j] = b
			}
			return unsafe.String(unsafe.SliceData(buf), n)
		}
	}
	return s
}

func ToUpper(s string) string {
	n := len(s)
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 0x80 {
			return strings.ToUpper(s)
		}
		if c >= 'a' && c <= 'z' {
			buf := make([]byte, n)
			copy(buf[:i], s[:i])
			buf[i] = c - ('a' - 'A')
			for j := i + 1; j < n; j++ {
				b := s[j]
				if b >= 0x80 {
					return strings.ToUpper(s)
				}
				if b >= 'a' && b <= 'z' {
					b -= 'a' - 'A'
				}
				buf[j] = b
			}
			return unsafe.String(unsafe.SliceData(buf), n)
		}
	}
	return s
}

func Trim(s string) string {
	return strings.TrimSpace(s)
}

func JoinWith(s string, xs []string) gopurs_runtime.Value {
	result := strings.Join(xs, s)
	// Count the resulting bytes, not the fragments: malformed fragments can
	// form a valid UTF-8 sequence when joined. The immutable metadata travels
	// with this value; ordinary native-string boxing still performs no scan.
	return gopurs_runtime.StrWithCodeUnits(result, gopurs_runtime.CountStringCodeUnits(result))
}
