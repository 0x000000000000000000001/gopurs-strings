package codeunits

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	r "gopurs/output/gopurs_runtime"
	"math/rand"
	"os"
	"reflect"
	"strings"
	"testing"
)

type indexCase struct {
	Index                     int
	Char, UnsafeAt            *string
	Take, Drop, Before, After string
}
type searchCase struct {
	Pattern     string
	First, Last *int
	Starts      []struct {
		Index       int
		First, Last *int
	}
}
type unitCase struct {
	Input            string
	Length           int
	Char, UnsafeChar *string
	Chars            []string
	Joined           string
	CountPrefix      int
	Indices          []indexCase
	Slices           []struct {
		Start, End int
		Want       string
	}
	Searches []searchCase
}

func decodeHex(t *testing.T, s string) string {
	t.Helper()
	b, e := hex.DecodeString(s)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
func maybeStringHex(v any) *string {
	if v == nil {
		return nil
	}
	s := hex.EncodeToString([]byte(v.(string)))
	return &s
}
func callUnsafe(f func() any) (result *string) {
	defer func() {
		if recover() != nil {
			result = nil
		}
	}()
	return maybeStringHex(f())
}
func check(t *testing.T, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %#v want %#v", name, got, want)
	}
}
func TestCodeUnitsAgainstJavaScript(t *testing.T) {
	data, e := os.ReadFile("fixtures.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []unitCase
	if e = json.Unmarshal(data, &cases); e != nil {
		t.Fatal(e)
	}
	for _, c := range cases {
		t.Run(c.Input, func(t *testing.T) {
			input := decodeHex(t, c.Input)
			justS := func(s string) any { return s }
			justI := func(i int) any { return i }
			check(t, "length", int(Length(r.Str(input))), c.Length)
			check(t, "toChar", maybeStringHex(_ToChar(justS, nil, input)), c.Char)
			check(t, "unsafe char", callUnsafe(func() any { return Char(input) }), c.UnsafeChar)
			chars := ToCharArray(input)
			gotChars := make([]string, len(chars))
			for i, s := range chars {
				gotChars[i] = hex.EncodeToString([]byte(s))
			}
			check(t, "toCharArray", gotChars, c.Chars)
			check(t, "fromCharArray", hex.EncodeToString([]byte(FromCharArray(chars))), c.Joined)
			check(t, "countPrefix", CountPrefix(func(s string) bool { return s != "x" }, input), c.CountPrefix)
			// CoreFn.Json.decodeLiteral checks UTF-16 length before taking the first Char.
			var literal any
			if Length(r.Str(input)) == 1 {
				literal = chars[0]
			}
			check(t, "TAST CharLiteral", maybeStringHex(literal), c.Char)
			for _, i := range c.Indices {
				check(t, "charAt", maybeStringHex(_CharAt(justS, nil, i.Index, input)), i.Char)
				check(t, "unsafe charAt", callUnsafe(func() any { return CharAt(int64(i.Index), input) }), i.UnsafeAt)
				check(t, "take", hex.EncodeToString([]byte(Take(i.Index, input))), i.Take)
				check(t, "drop", hex.EncodeToString([]byte(Drop(i.Index, input))), i.Drop)
				split := SplitAt(i.Index, input)
				check(t, "splitAt.before", hex.EncodeToString([]byte(split["before"].(string))), i.Before)
				check(t, "splitAt.after", hex.EncodeToString([]byte(split["after"].(string))), i.After)
			}
			for _, s := range c.Slices {
				check(t, "slice", hex.EncodeToString([]byte(Slice(s.Start, s.End, input))), s.Want)
			}
			checkIndex := func(label string, got any, want *int) {
				var actual *int
				if got != nil {
					v := got.(int)
					actual = &v
				}
				check(t, label, actual, want)
			}
			for _, s := range c.Searches {
				p := decodeHex(t, s.Pattern)
				checkIndex("indexOf", _IndexOf(justI, nil, p, input), s.First)
				checkIndex("lastIndexOf", _LastIndexOf(justI, nil, p, input), s.Last)
				for _, i := range s.Starts {
					checkIndex("indexOfStartingAt", _IndexOfStartingAt(justI, nil, p, i.Index, input), i.First)
					checkIndex("lastIndexOfStartingAt", _LastIndexOfStartingAt(justI, nil, p, i.Index, input), i.Last)
				}
			}
		})
	}
}

func decodedUnitLength(s string) int {
	units := 0
	for len(s) > 0 {
		r, size := decodeUnitRune(s)
		units++
		if r > 0xffff {
			units++
		}
		s = s[size:]
	}
	return units
}

func TestLengthMatchesDecoding(t *testing.T) {
	compare := func(s string) {
		t.Helper()
		if got, want := Length(r.Str(s)), int64(decodedUnitLength(s)); got != want {
			t.Fatalf("length of %x: got %d, want %d", s, got, want)
		}
	}
	// All short byte pairs include overlong encodings, isolated continuation
	// bytes and truncated sequences, which must retain their decoder behavior.
	for first := 0; first < 256; first++ {
		compare(string([]byte{byte(first)}))
		for second := 0; second < 256; second++ {
			compare(string([]byte{byte(first), byte(second)}))
		}
	}
	for _, value := range []string{
		"\xe0\x9f\xbf", "\xe0\xa0\x80", "\xed\x9f\xbf", "\xed\xa0\x80", "\xed\xbf\xbf",
		"\xf0\x8f\xbf\xbf", "\xf0\x90\x80\x80", "\xf4\x8f\xbf\xbf", "\xf4\x90\x80\x80", "\xf5\x80\x80\x80",
	} {
		compare(value)
	}
	random := rand.New(rand.NewSource(1))
	for i := 0; i < 10000; i++ {
		bytes := make([]byte, random.Intn(256))
		_, _ = random.Read(bytes)
		compare(string(bytes))
	}
}

func TestLengthAndIndexOfScanBoundaries(t *testing.T) {
	just := func(i int) any { return i }
	for before := 0; before <= 65; before++ {
		for after := 0; after <= 65; after++ {
			for _, middle := range []string{"", "é", "😀", "é😀", "\xed\xa0\x80", "\xed\xbf\xbf", "\xf0\x80\x80"} {
				prefix := strings.Repeat("a", before) + middle + strings.Repeat("b", after)
				want := before + decodedUnitLength(middle) + after
				check(t, "length across ASCII word boundary", Length(r.Str(prefix)), int64(want))
				check(t, "indexOf across ASCII word boundary", _IndexOf(just, nil, "needle", prefix+"needle"), want)
			}
		}
	}
}

var unitBenchmarkResult int64
var indexBenchmarkResult any
var joinedBenchmarkResult r.Value

func TestJoinedCodeUnitsMetadata(t *testing.T) {
	for _, tc := range []struct {
		separator string
		parts     []string
	}{
		{"", nil}, {"😀", []string{""}}, {"é", []string{"a", "😀", "z"}},
		{"", []string{"\xc3", "\xa9"}}, {"", []string{"\xf0\x9f", "\x98\x80"}},
		{"\x9f", []string{"\xf0", "\x98\x80"}},
		{"", []string{"\xed\xa0\x80", "\xed\xb0\x80"}},
		{"", []string{"\xff", "a", "\xc0\xaf"}},
	} {
		want := strings.Join(tc.parts, tc.separator)
		value := JoinWith(tc.separator, tc.parts)
		check(t, "joined bytes", value.StrVal(), want)
		check(t, "joined length", Length(value), int64(decodedUnitLength(want)))
		units, ok := r.CachedStringCodeUnits(value)
		if !ok || units != decodedUnitLength(want) {
			t.Fatalf("missing or incorrect joined length: %x", want)
		}
		check(t, "metadata through generic FFI", Length(r.Box(any(value))), int64(units))
	}
}

func BenchmarkJoinedCodeUnits(b *testing.B) {
	parts := make([]string, 1000)
	for i := range parts {
		parts[i] = "a😀é"
	}
	for _, variant := range []struct {
		name   string
		join   func(string, []string) r.Value
		length func(r.Value) int64
	}{
		{"without-metadata", func(sep string, values []string) r.Value {
			return r.Str(strings.Join(values, sep))
		}, func(value r.Value) int64 { return int64(r.CountStringCodeUnits(value.StrVal())) }},
		{"with-metadata", JoinWith, Length},
	} {
		for _, reads := range []int{0, 1, 10} {
			b.Run(fmt.Sprintf("%s/construction-plus-%d-reads", variant.name, reads), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					value := variant.join("", parts)
					joinedBenchmarkResult = value
					for j := 0; j < reads; j++ {
						unitBenchmarkResult = variant.length(value)
					}
				}
			})
		}
	}
}

func BenchmarkCodeUnitsLength(b *testing.B) {
	for _, input := range []struct{ name, value string }{
		{"ASCII", strings.Repeat("a", 10000)},
		{"Unicode", strings.Repeat("a😀é", 1000)},
		{"BMP", strings.Repeat("é世界", 1000)},
		{"ASCIISuffix", "😀" + strings.Repeat("a", 10000)},
		{"Mixed", strings.Repeat("a", 5000) + "é" + strings.Repeat("a", 5000)},
	} {
		b.Run(input.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				unitBenchmarkResult = Length(r.Str(input.value))
			}
		})
	}
}

func BenchmarkCodeUnitsIndexOf(b *testing.B) {
	input := strings.Repeat("a", 10000) + "needle"
	just := func(i int) any { return i }
	for _, pattern := range []string{"needle", "absent"} {
		b.Run(pattern, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				indexBenchmarkResult = _IndexOf(just, nil, pattern, input)
			}
		})
	}
}
