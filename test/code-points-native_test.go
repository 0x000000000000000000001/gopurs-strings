package CodePoints

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// Compare observable UTF-16 units, allowing canonical UTF-8 or separate WTF-8
// units to represent the same PureScript string.
func stringUnits(s string) []uint16 {
	out := []uint16{}
	for offset := 0; offset < len(s); {
		r, width := utf8.DecodeRuneInString(s[offset:])
		if r == utf8.RuneError && width == 1 && offset+2 < len(s) && s[offset] == 0xed && s[offset+1] >= 0xa0 && s[offset+1] <= 0xbf && s[offset+2]&0xc0 == 0x80 {
			r = rune(int64(s[offset]&15)<<12 | int64(s[offset+1]&63)<<6 | int64(s[offset+2]&63))
			width = 3
		}
		if r > 0xffff {
			high, low := utf16.EncodeRune(r)
			out = append(out, uint16(high), uint16(low))
		} else {
			out = append(out, uint16(r))
		}
		offset += width
	}
	return out
}

func TestCodePointsAgainstJS(t *testing.T) {
	var cases []struct {
		Input string
		Cps   []int64
		Takes []struct {
			N    int64
			Want []uint16
		}
		Indices []struct {
			Index int64
			Want  *int64
		}
		Prefix int64
	}
	data, err := os.ReadFile("fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for index, c := range cases {
		bytes, err := hex.DecodeString(c.Input)
		if err != nil {
			t.Fatal(err)
		}
		s := string(bytes)
		if got := Length(s); got != int64(len(c.Cps)) {
			t.Fatalf("case %d length: %d != %d", index, got, len(c.Cps))
		}
		if got := _ToCodePointArray(nil, nil, s); !reflect.DeepEqual(got, c.Cps) {
			t.Fatalf("case %d array: %v != %v", index, got, c.Cps)
		}
		if len(c.Cps) > 0 && _UnsafeCodePointAt0(nil, s) != c.Cps[0] {
			t.Fatalf("case %d first code point", index)
		}
		if got := _CountPrefix(nil, nil, func(cp int64) bool { return cp != 97 }, s); got != c.Prefix {
			t.Fatalf("case %d prefix: %d != %d", index, got, c.Prefix)
		}
		for _, test := range c.Takes {
			if got := stringUnits(_Take(nil, test.N, s)); !reflect.DeepEqual(got, test.Want) {
				t.Fatalf("case %d take %d: %v != %v", index, test.N, got, test.Want)
			}
		}
		for _, test := range c.Indices {
			got := _CodePointAt(nil, func(v interface{}) interface{} { return v }, nil, nil, test.Index, s)
			if test.Want == nil {
				if got != nil {
					t.Fatalf("case %d index %d: got %v, want Nothing", index, test.Index, got)
				}
			} else if got != *test.Want {
				t.Fatalf("case %d index %d: %v != %d", index, test.Index, got, *test.Want)
			}
		}
		if s != string(bytes) {
			t.Fatalf("case %d mutated its input", index)
		}
	}
}

// Keep the pre-optimization malformed-byte policy as an independent reference.
// WTF-8 surrogate pairs have a separate JS oracle above.
func oldDecode(s string) []rune {
	var out []rune
	for offset := 0; offset < len(s); {
		r, width := utf8.DecodeRuneInString(s[offset:])
		if r == utf8.RuneError && width == 1 && offset+2 < len(s) && s[offset] == 0xed && s[offset+1] >= 0xa0 && s[offset+1] <= 0xbf && s[offset+2]&0xc0 == 0x80 {
			r = rune(int64(s[offset]&15)<<12 | int64(s[offset+1]&63)<<6 | int64(s[offset+2]&63))
			width = 3
		}
		out = append(out, r)
		offset += width
	}
	return out
}

func TestMalformedBytePolicy(t *testing.T) {
	inputs := []string{"\xffabc", "a\xe2\x82x", "\xc0\x80x", "\xf4\x90\x80\x80x", "\xed\xa0\x80\x80x"}
	for b := 0; b < 256; b++ {
		inputs = append(inputs, string([]byte{byte(b), 'a', byte(b), 'z'}))
	}
	for _, s := range inputs {
		cps := oldDecode(s)
		if got := _UnsafeCodePointAt0(nil, s); got != int64(cps[0]) {
			t.Fatalf("malformed %x first: %d != %d", s, got, cps[0])
		}
		for index := int64(-1); index <= int64(len(cps)); index++ {
			var want interface{}
			if index >= 0 && index < int64(len(cps)) {
				want = int64(cps[index])
			}
			got := _CodePointAt(nil, func(v interface{}) interface{} { return v }, nil, nil, index, s)
			if got != want {
				t.Fatalf("malformed %x index %d: %v != %v", s, index, got, want)
			}
		}
		var calls []rune
		count := _CountPrefix(nil, nil, func(cp int64) bool {
			calls = append(calls, rune(cp))
			return cp != 'a'
		}, s)
		wantCount := 0
		for wantCount < len(cps) && cps[wantCount] != 'a' {
			wantCount++
		}
		wantCalls := wantCount
		if wantCalls < len(cps) {
			wantCalls++
		}
		if count != int64(wantCount) || !reflect.DeepEqual(calls, cps[:wantCalls]) {
			t.Fatalf("malformed %x prefix count/callback order: %d, %v", s, count, calls)
		}
		if got := Length(s); got != int64(len(cps)) {
			t.Fatalf("malformed %x length: %d != %d", s, got, len(cps))
		}
		array := _ToCodePointArray(nil, nil, s)
		for i, cp := range cps {
			if array[i] != int64(cp) {
				t.Fatalf("malformed %x array at %d", s, i)
			}
		}
		for n := int64(-1); n <= int64(len(cps)+1); n++ {
			count := n
			if count < 0 {
				count = 0
			}
			want := s
			if count < int64(len(cps)) {
				want = encodeWTF8(cps[:count])
			}
			if got := _Take(nil, n, s); got != want {
				t.Fatalf("malformed %x take %d: %x != %x", s, n, got, want)
			}
		}
	}
}

var lengthSink int64
var arraySink []int64

func TestConstantSpaceLengthAndOwnedPrefix(t *testing.T) {
	input := strings.Repeat("a😀é", 1000)
	if got := _UnsafeCodePointAt0(nil, ""); got != 0 {
		t.Fatalf("empty first code point: %d", got)
	}
	if got := testing.AllocsPerRun(100, func() { lengthSink = _UnsafeCodePointAt0(nil, input) }); got != 0 {
		t.Fatalf("UnsafeCodePointAt0 allocated %v times", got)
	}
	if got := testing.AllocsPerRun(100, func() {
		lengthSink = _CountPrefix(nil, nil, func(cp int64) bool { return cp != 'é' }, input)
	}); got != 0 {
		t.Fatalf("CountPrefix allocated %v times", got)
	}
	if got := testing.AllocsPerRun(100, func() { lengthSink = Length(input) }); got != 0 {
		t.Fatalf("Length allocated %v times", got)
	}
	if got := testing.AllocsPerRun(100, func() { arraySink = _ToCodePointArray(nil, nil, input) }); got != 1 {
		t.Fatalf("ToCodePointArray allocated %v times", got)
	}
	prefix := _Take(nil, 1, input)
	if prefix != "a" || unsafe.StringData(prefix) == unsafe.StringData(input) {
		t.Fatal("proper prefix must retain its own storage")
	}
	whole := _Take(nil, 3000, input)
	if whole != input || unsafe.StringData(whole) != unsafe.StringData(input) {
		t.Fatal("whole string should be returned unchanged")
	}
}
