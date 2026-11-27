package Regex

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func TestWholeMatchProjection(t *testing.T) {
	patterns := []string{
		`^(?:--[^\r\n]*)`, `^(?:#![^\r\n]*)`, `^(?: +)`, "^(?:\n+)", "^(?:(?:\r\n)+)",
		`^(?:(?:(?:\p{Lu}[\p{L}0-9_']*)\.)*)`, `^(?:\p{Lu}[\p{L}0-9_']*)`, `^(?:[\p{Ll}_][\p{L}0-9_']*)`,
		`^(?:[a-fA-F0-9]{1,6})`, `^(?:\\[ \r\n]+\\)`, `^(?:[^"\\]+)`, `^(?:""""{0,2}([^"]+"{1,2})*[^"]*""")`,
		`^(?:(0|[1-9][0-9_]*))`, `^(?:[0-9_]+)`, `^(?:[a-fA-F0-9]+)`,
		`^(?:(?:[:!#$%&*+./<=>?@\\^|~-]|(?!\p{P})\p{S})+)`, `^(?:\{-(-(?!\})|[^-]+)*(-\}|$))`,
		`(x)?(a+)`, `.`, `^`, `(?<word>[a-z]+)`,
	}
	cases := []string{"", "abc123 rest", "Abc.Def.name", "{- hi -}tail", "--comment\r\nrest", "#!test\n", "\n\nrest", "\r\n\r\nrest", "\"\"\"hello\"\"\"x", "0_123", "123_4x", "   x", "λλ§😀", "é\xed\xa0\x80", "a\xed\xb0\x80", "\\ \r\n\\x", "aaax"}
	rng := rand.New(rand.NewSource(1))
	alphabet := []rune("aAZ09_' .!#-{}\\\"\r\nλΩ漢😀")
	for n := 0; n < 500; n++ {
		rs := make([]rune, rng.Intn(64))
		for i := range rs {
			rs[i] = alphabet[rng.Intn(len(alphabet))]
		}
		cases = append(cases, string(rs))
	}
	count := 0
	for _, source := range patterns {
		flags := []string{"u"}
		if source == "." || source == "^" || source == "(x)?(a+)" {
			flags = append(flags, "", "g", "gu", "y", "uy")
		}
		for _, flag := range flags {
			compiled := RegexImpl(func(err string) any { t.Fatalf("compile %q/%s: %s", source, flag, err); return nil }, func(v any) any { return v }, source, flag).(*GoRegex)
			for _, s := range cases {
				raw := _Match(func(v any) any { return v }, nil, compiled, s)
				expected := WholeMatchResult{}
				if raw != nil {
					values := raw.([]any)
					if len(values) > 0 && values[0] != nil {
						expected = WholeMatchResult{Text: values[0].(string), Matched: true}
					}
				}
				actual := MatchWholeImpl(compiled, s)
				if actual != expected {
					t.Fatalf("%q/%s on %q: got%#v expected%#v", source, flag, s, actual, expected)
				}
				count++
			}
		}
	}
	t.Logf("verified %d projections including Unicode, isolated surrogates, captures, empty/global/sticky matches", count)
}

func TestWholeMatchGlobalKeepsLaterTimeout(t *testing.T) {
	source := `b|(?:(?:a+)+)$`
	compiled := RegexImpl(func(err string) any { t.Fatalf("compile: %s", err); return nil }, func(v any) any { return v }, source, "g").(*GoRegex)
	compiled.Re.MatchTimeout = time.Millisecond
	input := "b" + strings.Repeat("a", 65536) + "X"
	panicText := func(f func()) (result string) {
		defer func() {
			if v := recover(); v != nil {
				result = fmt.Sprint(v)
			}
		}()
		f()
		return
	}
	baseline := panicText(func() { _Match(func(v any) any { return v }, nil, compiled, input) })
	projected := panicText(func() { MatchWholeImpl(compiled, input) })
	if !strings.Contains(baseline, "timeout") || !strings.Contains(projected, "timeout") {
		t.Fatalf("later global timeout changed: baseline=%q projected=%q", baseline[:min(len(baseline), 100)], projected[:min(len(projected), 100)])
	}
}
