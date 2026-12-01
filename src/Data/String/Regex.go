package Regex

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
)

// regexp2 v1.11.5 supports Go 1.13 and preserves gopurs' Go 1.22 minimum.
// ECMAScript mode is a compatibility subset, not a complete JS RegExp engine.
// See docs/go-regex.md for the qualified cases and explicit limitations.
type asciiDFA struct {
	trans         [][128]uint8
	accept        []bool
	hasNonASCII   []bool
	firstBytes    asciiByteSet
	nonASCIIStart bool
}

// matchPrefix returns >= 0 for exact ASCII match length, -1 for definite no-match,
// and -2 if a non-ASCII byte was encountered in a state with non-ASCII transitions
// (caller must fall back to the full Unicode engine).
func (d *asciiDFA) matchPrefix(s string) int {
	state := uint8(1)
	last := -1
	accept := d.accept
	if accept[1] {
		last = 0
	}
	trans := d.trans
	hasNonASCII := d.hasNonASCII
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 128 {
			if hasNonASCII[state] {
				return -2
			}
			break
		}
		state = trans[state][c]
		if state == 0 {
			break
		}
		if accept[state] {
			last = i + 1
		}
	}
	return last
}

// findFirst finds the leftmost match of an unanchored non-nullable DFA.
// Returns (start, end) >= 0 on match, (-1, -1) on definite no-match, or (-2, -2) to fall back.
func (d *asciiDFA) findFirst(s string) (int, int) {
	first := d.firstBytes
	nonASCIIStart := d.nonASCIIStart
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 128 {
			if nonASCIIStart {
				return -2, -2
			}
			continue
		}
		if !first.has(c) {
			continue
		}
		m := d.matchPrefix(s[i:])
		if m == -2 {
			return -2, -2
		}
		if m >= 0 {
			return i, i + m
		}
	}
	return -1, -1
}

type GoRegex struct {
	Re             *regexp2.Regexp
	Global         bool
	Flags          string
	Source         string
	names          map[string]int
	cst            *regexp.Regexp
	cstPrefix      string
	re2            *regexp.Regexp
	dfa            *asciiDFA
	searchDFA      *asciiDFA
	linearCaptures *linearCapturePlan
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Matching runs on UTF-16 units without u, and Unicode scalars with u. Keep
// isolated surrogates in canonical WTF-8, as in the native CodeUnits module.
func regexRunes(s string, unicode bool) []rune {
	out := make([]rune, 0, len(s))
	for len(s) > 0 {
		var r rune
		var size int
		if len(s) >= 3 && s[0] == 0xed && s[1] >= 0xa0 && s[1] <= 0xbf && s[2]&0xc0 == 0x80 {
			r, size = rune(s[0]&15)<<12|rune(s[1]&63)<<6|rune(s[2]&63), 3
		} else {
			r, size = utf8.DecodeRuneInString(s)
		}
		if !unicode && r > 0xffff {
			a, b := utf16.EncodeRune(r)
			out = append(out, a, b)
		} else {
			out = append(out, r)
		}
		s = s[size:]
	}
	return out
}

func regexString(rs []rune) string {
	var b strings.Builder
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r >= 0xd800 && r <= 0xdbff && i+1 < len(rs) && rs[i+1] >= 0xdc00 && rs[i+1] <= 0xdfff {
			r = utf16.DecodeRune(r, rs[i+1])
			i++
		}
		if r >= 0xd800 && r <= 0xdfff {
			b.Write([]byte{0xed, 0x80 | byte(r>>6&63), 0x80 | byte(r&63)})
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Name every capture by its JS ordinal, including named captures. This avoids
// .NET's "unnamed groups first" numbering while retaining named references.
func regexPattern(source string, unicode bool, multiline bool, dotAll bool) (string, map[string]int, error) {
	names := make(map[string]int)
	var b strings.Builder
	inClass, ordinal := false, 0
	rs := regexRunes(source, unicode)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		if c == '\\' && i+1 < len(rs) {
			next := rs[i+1]
			if unicode && next == 'u' && i+11 < len(rs) && rs[i+6] == '\\' && rs[i+7] == 'u' {
				hi, e1 := strconv.ParseUint(string(rs[i+2:i+6]), 16, 16)
				lo, e2 := strconv.ParseUint(string(rs[i+8:i+12]), 16, 16)
				if e1 == nil && e2 == nil && hi >= 0xd800 && hi <= 0xdbff && lo >= 0xdc00 && lo <= 0xdfff {
					b.WriteRune(utf16.DecodeRune(rune(hi), rune(lo)))
					i += 11
					continue
				}
			}
			if next >= 'A' && next <= 'Z' || next >= 'a' && next <= 'z' {
				known := strings.ContainsRune("bBcdDfnrsStuvwWxk", next) || unicode && (next == 'p' || next == 'P')
				if !known {
					if unicode {
						return "", nil, fmt.Errorf("invalid Unicode identity escape \\%c", next)
					}
					b.WriteRune(next)
					i++
					continue
				}
			}
			b.WriteRune(c)
			i++
			b.WriteRune(rs[i])
			continue
		}
		if c == '[' && !inClass {
			inClass = true
		} else if c == ']' && inClass {
			inClass = false
		}
		if !inClass {
			switch c {
			case '.':
				if !dotAll {
					b.WriteString(`[^\r\n\u2028\u2029]`)
					continue
				}
			case '^':
				if multiline {
					b.WriteString(`(?:\A|(?<=[\r\n\u2028\u2029]))`)
					continue
				}
			case '$':
				if multiline {
					b.WriteString(`(?:\z|(?=[\r\n\u2028\u2029]))`)
					continue
				}
			}
		}
		if c == '(' && !inClass {
			if i+1 < len(rs) && rs[i+1] == '?' {
				if i+2 >= len(rs) {
					return "", nil, fmt.Errorf("incomplete group")
				}
				switch rs[i+2] {
				case ':', '=', '!':
				case '<':
					if i+3 < len(rs) && (rs[i+3] == '=' || rs[i+3] == '!') {
						break
					}
					end := i + 3
					for end < len(rs) && rs[end] != '>' {
						end++
					}
					if end == len(rs) {
						return "", nil, fmt.Errorf("unterminated capture name")
					}
					name := string(rs[i+3 : end])
					if name == "" {
						return "", nil, fmt.Errorf("empty capture name")
					}
					for n, r := range name {
						if !(r == '_' || r == '$' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || n > 0 && r >= '0' && r <= '9') {
							return "", nil, fmt.Errorf("unsupported capture name %q", name)
						}
					}
					if _, exists := names[name]; exists {
						return "", nil, fmt.Errorf("duplicate capture name %q", name)
					}
					ordinal++
					names[name] = ordinal
					fmt.Fprintf(&b, "(?<%d>", ordinal)
					i = end
					continue
				default:
					return "", nil, fmt.Errorf("unsupported group construct")
				}
			} else {
				ordinal++
				fmt.Fprintf(&b, "(?<%d>", ordinal)
				continue
			}
		}
		if c >= 0xd800 && c <= 0xdfff {
			fmt.Fprintf(&b, `\u%04x`, c)
		} else {
			b.WriteRune(c)
		}
	}
	pattern := b.String()
	// Resolve named backreferences only outside escaped text and character classes.
	b.Reset()
	inClass = false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		if c == '\\' && i+1 < len(pattern) {
			if !inClass && strings.HasPrefix(pattern[i:], `\k<`) {
				end := strings.IndexByte(pattern[i+3:], '>')
				if end < 0 {
					return "", nil, fmt.Errorf("unterminated named reference")
				}
				name := pattern[i+3 : i+3+end]
				n, exists := names[name]
				if !exists {
					return "", nil, fmt.Errorf("unknown capture name %q", name)
				}
				fmt.Fprintf(&b, `\%d`, n)
				i += 3 + end
				continue
			}
			b.WriteByte(c)
			i++
			b.WriteByte(pattern[i])
			continue
		}
		if c == '[' {
			inClass = true
		} else if c == ']' {
			inClass = false
		}
		b.WriteByte(c)
	}
	return b.String(), names, nil
}

// regexp2 retains captures from earlier repetitions where JS clears them.
// Reject repeating groups containing nested captures rather than silently
// returning stale captures or using them in a later backreference.
func regexCheckRepeatingCaptures(source string) error {
	stack := []int{}
	captures := 0
	inClass := false
	for i := 0; i < len(source); i++ {
		c := source[i]
		if c == '\\' {
			i++
			continue
		}
		if c == '[' {
			inClass = true
		}
		if c == ']' {
			inClass = false
			continue
		}
		if inClass {
			continue
		}
		if c == '(' {
			capturing := i+1 == len(source) || source[i+1] != '?'
			if strings.HasPrefix(source[i:], "(?<") && i+3 < len(source) && source[i+3] != '=' && source[i+3] != '!' {
				capturing = true
			}
			if capturing {
				captures++
			}
			stack = append(stack, captures)
		}
		if c == ')' && len(stack) > 0 {
			start := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if captures > start && i+1 < len(source) && strings.ContainsRune("*+{", rune(source[i+1])) {
				return fmt.Errorf("repeated groups with nested captures are not supported by the native regex engine")
			}
		}
	}
	return nil
}

func RegexImpl(left func(string) any, right func(any) any, source string, flags string) any {
	if err := regexCheckRepeatingCaptures(source); err != nil {
		return left(err.Error())
	}
	opts := regexp2.RegexOptions(regexp2.ECMAScript)
	seen := make(map[rune]bool)
	for _, f := range flags {
		if seen[f] {
			return left(fmt.Sprintf("duplicate regex flag %q", f))
		}
		seen[f] = true
		switch f {
		case 'g', 'y':
		case 'i':
			opts |= regexp2.IgnoreCase
		case 'm':
			opts |= regexp2.Multiline
		case 's':
			opts |= regexp2.Singleline
		case 'u':
			opts |= regexp2.Unicode
		default:
			return left(fmt.Sprintf("unsupported regex flag %q", f))
		}
	}
	pattern, names, err := regexPattern(source, seen['u'], seen['m'], seen['s'])
	if err != nil {
		return left(err.Error())
	}
	re, err := regexp2.Compile(pattern, opts)
	if err != nil {
		return left(err.Error())
	}
	// Pure Regex operations have no Either error channel. Surface timeout as an
	// exception, never as false/Nothing/a partial result. The clock is approximate.
	re.MatchTimeout = time.Second
	canonicalFlags := ""
	for _, f := range "gimsuy" {
		if seen[f] {
			canonicalFlags += string(f)
		}
	}
	cst := regexCST(source, canonicalFlags)
	re2 := regexPureASCIIRE2(source, canonicalFlags)
	dfaSource := regexDFASource(source, canonicalFlags)
	dfa := compileAnchoredASCIIDFA(dfaSource, canonicalFlags)
	var searchDFA *asciiDFA
	if dfa == nil {
		searchDFA = compileUnanchoredASCIIDFA(dfaSource, canonicalFlags)
	}
	var linearCaptures *linearCapturePlan
	if re2 != nil {
		linearCaptures = compileLinearASCIICaptures(source, canonicalFlags)
	}
	return right(&GoRegex{Re: re, Global: seen['g'], Flags: canonicalFlags, Source: source, names: names, cst: cst, cstPrefix: regexCSTPrefix(cst), re2: re2, dfa: dfa, searchDFA: searchDFA, linearCaptures: linearCaptures})
}

// Only these exact, Unicode-only lexer expressions use Go's linear engine.
// Their syntax and captures have a direct translation; the two reductions are
// checked separately. General RE2 compile success is not a compatibility proof.
// This avoids converting the entire remaining source to runes at every token.
func isSafePureASCIIRE2(re *syntax.Regexp) bool {
	if re == nil {
		return false
	}
	switch re.Op {
	case syntax.OpEmptyMatch, syntax.OpBeginText, syntax.OpEndText:
		return true
	case syntax.OpLiteral:
		if re.Flags&syntax.FoldCase != 0 {
			return false
		}
		for _, r := range re.Rune {
			if r < 0 || r >= 0x80 {
				return false
			}
		}
		return true
	case syntax.OpCharClass:
		if re.Flags&syntax.FoldCase != 0 || len(re.Rune) == 0 {
			return false
		}
		for _, r := range re.Rune {
			if r < 0 || r >= 0x80 {
				return false
			}
		}
		return true
	case syntax.OpCapture, syntax.OpConcat, syntax.OpAlternate, syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		for _, sub := range re.Sub {
			if !isSafePureASCIIRE2(sub) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isSupportedUnicodeProperty(prop string) bool {
	switch prop {
	case "Lu", "Ll", "L", "N", "Nd", "P", "S", "Z", "Zs":
		return true
	default:
		return false
	}
}

func hasOnlyJSIdenticalEscapes(source string, allowUnicodeProp bool) bool {
	for i := 0; i < len(source); i++ {
		if source[i] == '[' && i+1 < len(source) && source[i+1] == ':' {
			return false
		}
		if source[i] == '(' && i+1 < len(source) && source[i+1] == '?' {
			// Allow non-capturing groups (?:...); reject lookarounds, flags, named groups.
			if i+2 >= len(source) || source[i+2] != ':' {
				return false
			}
			i += 2
			continue
		}
		if source[i] == '\\' {
			i++
			if i >= len(source) {
				return false
			}
			switch source[i] {
			case 'd', 'w', 't', 'n', 'r', 'f',
				'\\', '^', '$', '.', '*', '+', '?', '(', ')', '[', ']', '{', '}', '|', '/', '-':
			case 'p':
				if !allowUnicodeProp || i+1 >= len(source) || source[i+1] != '{' {
					return false
				}
				closeIdx := strings.IndexByte(source[i+2:], '}')
				if closeIdx < 0 || !isSupportedUnicodeProperty(source[i+2:i+2+closeIdx]) {
					return false
				}
				i += 2 + closeIdx
			default:
				return false
			}
		}
	}
	return true
}

func regexDFASource(source, flags string) string {
	if flags == "u" && source == `^(?:(?:[:!#$%&*+./<=>?@\\^|~-]|(?!\p{P})\p{S})+)` {
		// P and S are disjoint; the negative lookahead is redundant.
		return `^(?:(?:[:!#$%&*+./<=>?@\\^|~-]|\p{S})+)`
	}
	return source
}

type asciiByteSet [2]uint64

func (b *asciiByteSet) set(c byte) {
	if c < 64 {
		b[0] |= 1 << c
	} else if c < 128 {
		b[1] |= 1 << (c - 64)
	}
}

func (b asciiByteSet) has(c byte) bool {
	if c < 64 {
		return b[0]&(1<<c) != 0
	}
	if c < 128 {
		return b[1]&(1<<(c-64)) != 0
	}
	return false
}

func (b asciiByteSet) overlaps(other asciiByteSet) bool {
	return (b[0]&other[0]) != 0 || (b[1]&other[1]) != 0
}

func (b asciiByteSet) union(other asciiByteSet) asciiByteSet {
	return asciiByteSet{b[0] | other[0], b[1] | other[1]}
}

// Verify that an unanchored sub-expression uses only greedy constructs with
// pairwise-disjoint non-nullable alternation first-byte sets on ASCII, guaranteeing
// that DFA longest-match equals JS leftmost-first semantics on every ASCII input
// (while any non-ASCII byte hitting a non-ASCII transition returns -2 to fall back).
func isGreedyUnambiguousASCII(re *syntax.Regexp) (bool, asciiByteSet, bool, bool) {
	var zero asciiByteSet
	if re == nil || re.Flags&(syntax.NonGreedy|syntax.FoldCase) != 0 {
		return false, zero, false, false
	}
	switch re.Op {
	case syntax.OpEmptyMatch:
		return true, zero, false, true
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return true, zero, false, true
		}
		for _, r := range re.Rune {
			if r < 0 || r >= 128 {
				return false, zero, false, false
			}
		}
		var fs asciiByteSet
		fs.set(byte(re.Rune[0]))
		return false, fs, false, true
	case syntax.OpCharClass:
		if len(re.Rune) == 0 || len(re.Rune)%2 != 0 {
			return false, zero, false, false
		}
		var fs asciiByteSet
		hasNonASCII := false
		for i := 0; i < len(re.Rune); i += 2 {
			lo, hi := re.Rune[i], re.Rune[i+1]
			if lo < 0 || lo > hi {
				return false, zero, false, false
			}
			if hi >= 128 {
				hasNonASCII = true
			}
			asciiHi := hi
			if asciiHi >= 128 {
				asciiHi = 127
			}
			for r := lo; r <= asciiHi; r++ {
				fs.set(byte(r))
			}
		}
		return false, fs, hasNonASCII, true
	case syntax.OpCapture:
		if len(re.Sub) != 1 {
			return false, zero, false, false
		}
		return isGreedyUnambiguousASCII(re.Sub[0])
	case syntax.OpQuest, syntax.OpStar:
		if len(re.Sub) != 1 {
			return false, zero, false, false
		}
		_, fs, na, ok := isGreedyUnambiguousASCII(re.Sub[0])
		return true, fs, na, ok
	case syntax.OpPlus:
		if len(re.Sub) != 1 {
			return false, zero, false, false
		}
		return isGreedyUnambiguousASCII(re.Sub[0])
	case syntax.OpRepeat:
		if len(re.Sub) != 1 || re.Min < 0 {
			return false, zero, false, false
		}
		null, fs, na, ok := isGreedyUnambiguousASCII(re.Sub[0])
		return re.Min == 0 || null, fs, na, ok
	case syntax.OpConcat:
		null := true
		var fs asciiByteSet
		na := false
		for _, sub := range re.Sub {
			sn, sf, sna, ok := isGreedyUnambiguousASCII(sub)
			if !ok {
				return false, zero, false, false
			}
			if null {
				fs = fs.union(sf)
				na = na || sna
			}
			null = null && sn
		}
		return null, fs, na, true
	case syntax.OpAlternate:
		var fs asciiByteSet
		na := false
		for _, sub := range re.Sub {
			sn, sf, sna, ok := isGreedyUnambiguousASCII(sub)
			if !ok || sn || fs.overlaps(sf) || (na && sna) {
				return false, zero, false, false
			}
			fs = fs.union(sf)
			na = na || sna
		}
		return false, fs, na, true
	default:
		return false, zero, false, false
	}
}

func compileASCIIDFAFromBody(body *syntax.Regexp, firstBytes asciiByteSet, nonASCIIStart bool) *asciiDFA {
	prog, err := syntax.Compile(body.Simplify())
	if err != nil || len(prog.Inst) == 0 || len(prog.Inst) > 64 {
		return nil
	}
	nInst := len(prog.Inst)
	var matchMask uint64
	var nonASCIIMask uint64
	byteSets := make([]asciiByteSet, nInst)
	isRuneInst := make([]bool, nInst)
	for pc := 0; pc < nInst; pc++ {
		inst := &prog.Inst[pc]
		switch inst.Op {
		case syntax.InstFail, syntax.InstNop, syntax.InstCapture, syntax.InstAlt:
		case syntax.InstMatch:
			matchMask |= 1 << uint(pc)
		case syntax.InstRune1:
			if syntax.Flags(inst.Arg)&syntax.FoldCase != 0 || len(inst.Rune) != 1 || inst.Rune[0] < 0 {
				return nil
			}
			if inst.Rune[0] >= 128 {
				nonASCIIMask |= 1 << uint(pc)
			} else {
				byteSets[pc].set(byte(inst.Rune[0]))
			}
			isRuneInst[pc] = true
		case syntax.InstRune:
			if syntax.Flags(inst.Arg)&syntax.FoldCase != 0 || len(inst.Rune) == 0 || len(inst.Rune)%2 != 0 {
				return nil
			}
			for i := 0; i < len(inst.Rune); i += 2 {
				lo, hi := inst.Rune[i], inst.Rune[i+1]
				if lo < 0 || lo > hi {
					return nil
				}
				if hi >= 128 {
					nonASCIIMask |= 1 << uint(pc)
				}
				asciiHi := hi
				if asciiHi >= 128 {
					asciiHi = 127
				}
				for r := lo; r <= asciiHi; r++ {
					byteSets[pc].set(byte(r))
				}
			}
			isRuneInst[pc] = true
		default:
			return nil
		}
	}
	epsClosure := func(mask uint64) uint64 {
		queue := mask
		visited := mask
		for queue != 0 {
			bit := queue & -queue
			queue ^= bit
			pc := 0
			for tmp := bit; tmp > 1; tmp >>= 1 {
				pc++
			}
			inst := &prog.Inst[pc]
			switch inst.Op {
			case syntax.InstNop, syntax.InstCapture:
				next := uint64(1) << inst.Out
				if visited&next == 0 {
					visited |= next
					queue |= next
				}
			case syntax.InstAlt:
				n1 := uint64(1) << inst.Out
				if visited&n1 == 0 {
					visited |= n1
					queue |= n1
				}
				n2 := uint64(1) << inst.Arg
				if visited&n2 == 0 {
					visited |= n2
					queue |= n2
				}
			}
		}
		return visited
	}
	nextAfterRune := make([]uint64, nInst)
	for pc := 0; pc < nInst; pc++ {
		if isRuneInst[pc] {
			nextAfterRune[pc] = epsClosure(uint64(1) << prog.Inst[pc].Out)
		}
	}
	startMask := epsClosure(uint64(1) << uint(prog.Start))
	stateOf := map[uint64]uint8{startMask: 1}
	masks := []uint64{0, startMask}
	trans := make([][128]uint8, 2)
	accept := []bool{false, (startMask & matchMask) != 0}
	hasNonASCII := []bool{false, (startMask & nonASCIIMask) != 0}
	for s := 1; s < len(masks); s++ {
		m := masks[s]
		for c := 0; c < 128; c++ {
			var next uint64
			for tmp := m; tmp != 0; {
				bit := tmp & -tmp
				tmp ^= bit
				pc := 0
				for b := bit; b > 1; b >>= 1 {
					pc++
				}
				if isRuneInst[pc] && byteSets[pc].has(byte(c)) {
					next |= nextAfterRune[pc]
				}
			}
			if next == 0 {
				continue
			}
			id, ok := stateOf[next]
			if !ok {
				if len(masks) >= 255 {
					return nil
				}
				id = uint8(len(masks))
				stateOf[next] = id
				masks = append(masks, next)
				trans = append(trans, [128]uint8{})
				accept = append(accept, (next&matchMask) != 0)
				hasNonASCII = append(hasNonASCII, (next&nonASCIIMask) != 0)
			}
			trans[s][c] = id
		}
	}
	return &asciiDFA{trans: trans, accept: accept, hasNonASCII: hasNonASCII, firstBytes: firstBytes, nonASCIIStart: nonASCIIStart}
}

func compileAnchoredASCIIDFA(source, flags string) *asciiDFA {
	if (flags != "" && flags != "u") || !hasOnlyJSIdenticalEscapes(source, flags == "u") {
		return nil
	}
	parsed, err := syntax.Parse(source, syntax.Perl)
	if err != nil {
		return nil
	}
	// Strip a single leading ^ anchor; reject unanchored or multi-anchor expressions.
	var body *syntax.Regexp
	switch parsed.Op {
	case syntax.OpBeginText:
		body = &syntax.Regexp{Op: syntax.OpEmptyMatch}
	case syntax.OpConcat:
		if len(parsed.Sub) == 0 || parsed.Sub[0].Op != syntax.OpBeginText {
			return nil
		}
		if len(parsed.Sub) == 1 {
			body = &syntax.Regexp{Op: syntax.OpEmptyMatch}
		} else if len(parsed.Sub) == 2 {
			body = parsed.Sub[1]
		} else {
			body = &syntax.Regexp{Op: syntax.OpConcat, Sub: parsed.Sub[1:]}
		}
	default:
		return nil
	}
	_, fs, na, ok := isGreedyUnambiguousASCII(body)
	if !ok {
		return nil
	}
	return compileASCIIDFAFromBody(body, fs, na)
}

func compileUnanchoredASCIIDFA(source, flags string) *asciiDFA {
	isUnicode := strings.Contains(flags, "u")
	if (flags != "" && flags != "g" && flags != "u" && flags != "gu") || !hasOnlyJSIdenticalEscapes(source, isUnicode) {
		return nil
	}
	parsed, err := syntax.Parse(source, syntax.Perl)
	if err != nil {
		return nil
	}
	null, fs, na, ok := isGreedyUnambiguousASCII(parsed)
	if !ok || null {
		return nil
	}
	return compileASCIIDFAFromBody(parsed, fs, na)
}

func regexPureASCIIRE2(source, flags string) *regexp.Regexp {
	if flags != "" && flags != "g" && flags != "u" && flags != "gu" {
		return nil
	}
	if !hasOnlyJSIdenticalEscapes(source, false) {
		return nil
	}
	parsed, err := syntax.Parse(source, syntax.Perl)
	if err != nil || !isSafePureASCIIRE2(parsed) {
		return nil
	}
	re, err := regexp.Compile(source)
	if err != nil {
		return nil
	}
	return re
}

func regexCST(source, flags string) *regexp.Regexp {
	if flags == "" || flags == "u" {
		// Reject inline RE2 flag groups, POSIX classes, and escapes not identical in JS (e.g. \s, \A, \z).
		if hasOnlyJSIdenticalEscapes(source, false) {
			if parsed, err := syntax.Parse(source, syntax.Perl); err == nil && isSafePureASCIIRE2(parsed) {
				if re, err := regexp.Compile(source); err == nil {
					return re
				}
			}
		}
	}
	if flags != "u" {
		return nil
	}
	pattern := source
	switch source {
	case `^(?:--[^\r\n]*)`, `^(?:#![^\r\n]*)`, `^(?: +)`, "^(?:\n+)", "^(?:(?:\r\n)+)",
		`^(?:(?:(?:\p{Lu}[\p{L}0-9_']*)\.)*)`, `^(?:\p{Lu}[\p{L}0-9_']*)`, `^(?:[\p{Ll}_][\p{L}0-9_']*)`,
		`^(?:[a-fA-F0-9]{1,6})`, `^(?:\\[ \r\n]+\\)`, `^(?:[^"\\]+)`, `^(?:""""{0,2}([^"]+"{1,2})*[^"]*""")`,
		`^(?:(0|[1-9][0-9_]*))`, `^(?:[0-9_]+)`, `^(?:[a-fA-F0-9]+)`:
	case `^(?:(?:[:!#$%&*+./<=>?@\\^|~-]|(?!\p{P})\p{S})+)`:
		// P and S are disjoint; the negative lookahead is redundant.
		pattern = `^(?:(?:[:!#$%&*+./<=>?@\\^|~-]|\p{S})+)`
	case `^(?:\{-(-(?!\})|[^-]+)*(-\}|$))`:
		// Prefer the closing delimiter before repeating. Preserve both captures.
		pattern = `^(?:\{-(-|[^-]+)*?(-\}|$))`
	default:
		return nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		panic(fmt.Errorf("invalid qualified CST expression: %w", err))
	}
	return re
}

// Reject impossible anchored matches before Go's regexp engine prepares state
// for the complete remaining input. Prog.Prefix normally stops at the leading
// anchor; skip only mandatory captures, no-ops and the beginning-of-text check.
func regexCSTPrefix(re *regexp.Regexp) string {
	if re == nil {
		return ""
	}
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		panic(fmt.Errorf("invalid qualified CST expression: %w", err))
	}
	prog, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		panic(fmt.Errorf("invalid qualified CST expression: %w", err))
	}
	if prog.StartCond()&syntax.EmptyBeginText == 0 {
		return ""
	}
	for {
		inst := &prog.Inst[prog.Start]
		if inst.Op == syntax.InstNop || inst.Op == syntax.InstCapture ||
			inst.Op == syntax.InstEmptyWidth && syntax.EmptyOp(inst.Arg) == syntax.EmptyBeginText {
			prog.Start = int(inst.Out)
			continue
		}
		break
	}
	prefix, _ := prog.Prefix()
	return prefix
}

func regexFind(r *GoRegex, input []rune, start int, sticky bool) *regexp2.Match {
	m, err := r.Re.FindRunesMatchStartingAt(input, start)
	if err != nil {
		panic(fmt.Errorf("Data.String.Regex: %w", err))
	}
	if sticky && m != nil && m.Index != start {
		return nil
	}
	return m
}

func regexMatches(r *GoRegex, input []rune, all bool) []*regexp2.Match {
	var matches []*regexp2.Match
	sticky := strings.Contains(r.Flags, "y")
	for pos := 0; pos <= len(input); {
		m := regexFind(r, input, pos, sticky)
		if m == nil {
			break
		}
		matches = append(matches, m)
		if !all {
			break
		}
		pos = m.Index + m.Length
		if m.Length == 0 {
			pos++
		}
	}
	return matches
}

func regexGroups(m *regexp2.Match, just func(any) any, nothing any) []any {
	groups := m.Groups()
	out := make([]any, len(groups))
	for i, g := range groups {
		if len(g.Captures) == 0 {
			out[i] = nothing
		} else {
			out[i] = just(regexString(g.Runes()))
		}
	}
	return out
}

func _Match(just func(any) any, nothing any, r *GoRegex, s string) any {
	if !r.Global && r.Re.MatchTimeout == time.Second && len(r.Re.GetGroupNumbers()) == 1 {
		if r.dfa != nil {
			end := r.dfa.matchPrefix(s)
			if end == -1 {
				return nothing
			}
			if end >= 0 {
				return just([]any{just(s[:end])})
			}
		} else if r.searchDFA != nil {
			start, end := r.searchDFA.findFirst(s)
			if start == -1 {
				return nothing
			}
			if start >= 0 {
				return just([]any{just(s[start:end])})
			}
		}
	}
	if r.cst != nil {
		if !strings.HasPrefix(s, r.cstPrefix) {
			return nothing
		}
		locs := r.cst.FindStringSubmatchIndex(s)
		if locs == nil {
			return nothing
		}
		out := make([]any, len(locs)/2)
		for i := range out {
			if locs[2*i] < 0 {
				out[i] = nothing
			} else {
				out[i] = just(s[locs[2*i]:locs[2*i+1]])
			}
		}
		return just(out)
	}
	if r.re2 != nil && r.Re.MatchTimeout == time.Second && isPureASCII(s) {
		if !r.Global {
			locs := r.re2.FindStringSubmatchIndex(s)
			if locs == nil {
				return nothing
			}
			out := make([]any, len(locs)/2)
			for i := range out {
				if locs[2*i] < 0 {
					out[i] = nothing
				} else {
					out[i] = just(s[locs[2*i]:locs[2*i+1]])
				}
			}
			return just(out)
		}
		allLocs := r.re2.FindAllStringIndex(s, -1)
		if len(allLocs) == 0 {
			return nothing
		}
		out := make([]any, len(allLocs))
		for i, loc := range allLocs {
			out[i] = just(s[loc[0]:loc[1]])
		}
		return just(out)
	}
	input := regexRunes(s, strings.Contains(r.Flags, "u"))
	matches := regexMatches(r, input, r.Global)
	if len(matches) == 0 {
		return nothing
	}
	if !r.Global {
		return just(regexGroups(matches[0], just, nothing))
	}
	out := make([]any, len(matches))
	for i, m := range matches {
		out[i] = just(regexString(m.Runes()))
	}
	return just(out)
}

// WholeMatchResult is the structural record returned to demand-specialized
// match consumers. It does not expose the regex engine or its capture layout.
type WholeMatchResult struct {
	Matched bool
	Text    string
}

func (r *GoRegex) MatchWhole(s string) (string, bool) {
	if r.dfa != nil {
		end := r.dfa.matchPrefix(s)
		if end >= 0 {
			return s[:end], true
		}
		if end == -1 {
			return "", false
		}
	}
	res := MatchWholeImpl(r, s)
	return res.Text, res.Matched
}

func MatchWholeImpl(r *GoRegex, s string) WholeMatchResult {
	if r.dfa != nil {
		end := r.dfa.matchPrefix(s)
		if end >= 0 {
			return WholeMatchResult{Matched: true, Text: s[:end]}
		}
		if end == -1 {
			return WholeMatchResult{}
		}
	}
	if r.searchDFA != nil && !r.Global {
		start, end := r.searchDFA.findFirst(s)
		if start >= 0 {
			return WholeMatchResult{Matched: true, Text: s[start:end]}
		}
		if start == -1 {
			return WholeMatchResult{}
		}
	}
	if r.cst != nil {
		if !strings.HasPrefix(s, r.cstPrefix) {
			return WholeMatchResult{}
		}
		locs := r.cst.FindStringIndex(s)
		if locs == nil {
			return WholeMatchResult{}
		}
		return WholeMatchResult{Matched: true, Text: s[locs[0]:locs[1]]}
	}
	if !r.Global {
		input := regexRunes(s, strings.Contains(r.Flags, "u"))
		m := regexFind(r, input, 0, strings.Contains(r.Flags, "y"))
		if m == nil {
			return WholeMatchResult{}
		}
		return WholeMatchResult{Matched: true, Text: regexString(m.Runes())}
	}
	// Do not stop at the first global match: a later match may time out.
	result := _Match(func(v any) any { return v }, nil, r, s)
	if result == nil {
		return WholeMatchResult{}
	}
	values := result.([]any)
	if len(values) == 0 || values[0] == nil {
		return WholeMatchResult{}
	}
	return WholeMatchResult{Matched: true, Text: values[0].(string)}
}

func _Search(just func(any) any, nothing any, r *GoRegex, s string) any {
	if r.re2 != nil && r.Re.MatchTimeout == time.Second && isPureASCII(s) {
		loc := r.re2.FindStringIndex(s)
		if loc == nil {
			return nothing
		}
		return just(loc[0])
	}
	input := regexRunes(s, strings.Contains(r.Flags, "u"))
	m := regexFind(r, input, 0, strings.Contains(r.Flags, "y"))
	if m == nil {
		return nothing
	}
	index := m.Index
	if strings.Contains(r.Flags, "u") {
		for _, c := range input[:m.Index] {
			if c > 0xffff {
				index++
			}
		}
	}
	return just(index)
}

func regexReplace(r *GoRegex, s string, replacement func(*regexp2.Match, []rune) string) string {
	input := regexRunes(s, strings.Contains(r.Flags, "u"))
	matches := regexMatches(r, input, r.Global)
	var b strings.Builder
	end := 0
	for _, m := range matches {
		b.WriteString(regexString(input[end:m.Index]))
		b.WriteString(replacement(m, input))
		end = m.Index + m.Length
	}
	b.WriteString(regexString(input[end:]))
	return regexString(regexRunes(b.String(), false))
}

func _ReplaceBy(just func(any) any, nothing any, r *GoRegex, f func(string) func([]any) string, s string) string {
	if res, ok := r.ReplaceBySpan(s, func(src string, spans []int) string {
		nGroups := len(spans)/2 - 1
		groups := make([]any, nGroups)
		for g := 1; g <= nGroups; g++ {
			lo, hi := spans[2*g], spans[2*g+1]
			if lo < 0 {
				groups[g-1] = nothing
			} else {
				groups[g-1] = just(src[lo:hi])
			}
		}
		return f(src[spans[0]:spans[1]])(groups)
	}); ok {
		return res
	}
	return regexReplace(r, s, func(m *regexp2.Match, _ []rune) string {
		return f(regexString(m.Runes()))(regexGroups(m, just, nothing)[1:])
	})
}

type linearCaptureStep struct {
	isLit     bool
	lit       string
	set       asciiByteSet
	min       int
	max       int // -1 means unbounded
	startCaps uint16
	endCaps   uint16
}

type linearCapturePlan struct {
	steps         []linearCaptureStep
	nGroups       int
	firstBytes    asciiByteSet
	hasSingleByte bool
	firstByte     byte
}

func compileLinearASCIICaptures(source, flags string) *linearCapturePlan {
	if flags != "" && flags != "g" && flags != "u" && flags != "gu" {
		return nil
	}
	if !hasOnlyJSIdenticalEscapes(source, strings.Contains(flags, "u")) {
		return nil
	}
	parsed, err := syntax.Parse(source, syntax.Perl)
	if err != nil {
		return nil
	}
	var steps []linearCaptureStep
	maxCap := 0
	var seenCaps uint16
	var appendNode func(re *syntax.Regexp, activeCap int) bool
	extractClass := func(re *syntax.Regexp) (asciiByteSet, bool) {
		var bs asciiByteSet
		if re.Flags&syntax.FoldCase != 0 {
			return bs, false
		}
		switch re.Op {
		case syntax.OpLiteral:
			if len(re.Rune) != 1 || re.Rune[0] < 0 || re.Rune[0] >= 128 {
				return bs, false
			}
			bs.set(byte(re.Rune[0]))
			return bs, true
		case syntax.OpCharClass:
			if len(re.Rune) == 0 || len(re.Rune)%2 != 0 {
				return bs, false
			}
			for i := 0; i < len(re.Rune); i += 2 {
				lo, hi := re.Rune[i], re.Rune[i+1]
				if lo < 0 || hi >= 128 || lo > hi {
					return bs, false
				}
				for r := lo; r <= hi; r++ {
					bs.set(byte(r))
				}
			}
			return bs, true
		default:
			return bs, false
		}
	}
	appendNode = func(re *syntax.Regexp, activeCap int) bool {
		if re.Flags&syntax.FoldCase != 0 || re.Flags&syntax.NonGreedy != 0 {
			return false
		}
		switch re.Op {
		case syntax.OpConcat:
			for _, sub := range re.Sub {
				if !appendNode(sub, activeCap) {
					return false
				}
			}
			return true
		case syntax.OpCapture:
			if len(re.Sub) != 1 || activeCap != 0 || re.Cap <= 0 || re.Cap > 15 {
				return false
			}
			bit := uint16(1) << uint(re.Cap)
			if seenCaps&bit != 0 {
				return false
			}
			seenCaps |= bit
			if re.Cap > maxCap {
				maxCap = re.Cap
			}
			startIdx := len(steps)
			if !appendNode(re.Sub[0], re.Cap) {
				return false
			}
			if len(steps) == startIdx {
				return false
			}
			steps[startIdx].startCaps |= bit
			steps[len(steps)-1].endCaps |= bit
			return true
		case syntax.OpLiteral:
			if len(re.Rune) == 0 {
				return false
			}
			buf := make([]byte, len(re.Rune))
			for i, r := range re.Rune {
				if r < 0 || r >= 128 {
					return false
				}
				buf[i] = byte(r)
			}
			var bs asciiByteSet
			bs.set(buf[0])
			steps = append(steps, linearCaptureStep{
				isLit: true,
				lit:   string(buf),
				set:   bs,
				min:   len(buf),
				max:   len(buf),
			})
			return true
		case syntax.OpCharClass:
			bs, ok := extractClass(re)
			if !ok {
				return false
			}
			steps = append(steps, linearCaptureStep{set: bs, min: 1, max: 1})
			return true
		case syntax.OpPlus:
			if len(re.Sub) != 1 {
				return false
			}
			bs, ok := extractClass(re.Sub[0])
			if !ok {
				return false
			}
			steps = append(steps, linearCaptureStep{set: bs, min: 1, max: -1})
			return true
		case syntax.OpStar:
			if len(re.Sub) != 1 {
				return false
			}
			bs, ok := extractClass(re.Sub[0])
			if !ok {
				return false
			}
			steps = append(steps, linearCaptureStep{set: bs, min: 0, max: -1})
			return true
		case syntax.OpQuest:
			if len(re.Sub) != 1 {
				return false
			}
			bs, ok := extractClass(re.Sub[0])
			if !ok {
				return false
			}
			steps = append(steps, linearCaptureStep{set: bs, min: 0, max: 1})
			return true
		case syntax.OpRepeat:
			if len(re.Sub) != 1 || re.Min < 0 {
				return false
			}
			bs, ok := extractClass(re.Sub[0])
			if !ok {
				return false
			}
			steps = append(steps, linearCaptureStep{set: bs, min: re.Min, max: re.Max})
			return true
		default:
			return false
		}
	}
	if !appendNode(parsed, 0) || len(steps) == 0 || maxCap == 0 {
		return nil
	}
	// Verify every capture 1..maxCap was seen and step 0 is non-nullable.
	for c := 1; c <= maxCap; c++ {
		if seenCaps&(uint16(1)<<uint(c)) == 0 {
			return nil
		}
	}
	if steps[0].min <= 0 {
		return nil
	}
	// Soundness check: every variable-length step must have a byte set disjoint
	// from the first-byte set of all following steps up to the next required step.
	for i := 0; i < len(steps); i++ {
		if steps[i].max == steps[i].min {
			continue
		}
		var follow asciiByteSet
		for j := i + 1; j < len(steps); j++ {
			follow = follow.union(steps[j].set)
			if steps[j].min > 0 {
				break
			}
		}
		if steps[i].set.overlaps(follow) {
			return nil
		}
	}
	p := &linearCapturePlan{
		steps:      steps,
		nGroups:    maxCap,
		firstBytes: steps[0].set,
	}
	if steps[0].isLit {
		p.hasSingleByte = true
		p.firstByte = steps[0].lit[0]
	}
	return p
}

func (p *linearCapturePlan) matchAt(s string, pos int, spans []int) (end int, failStep int, failCur int, ok bool) {
	cur := pos
	n := len(s)
	for i := range p.steps {
		st := &p.steps[i]
		if st.startCaps != 0 {
			for m := st.startCaps; m != 0; {
				bit := m & -m
				m ^= bit
				c := 0
				for t := bit; t > 1; t >>= 1 {
					c++
				}
				spans[2*c] = cur
			}
		}
		if st.isLit {
			l := len(st.lit)
			if cur+l > n || s[cur:cur+l] != st.lit {
				return 0, i, cur, false
			}
			cur += l
		} else {
			start := cur
			limit := n
			if st.max >= 0 && start+st.max < limit {
				limit = start + st.max
			}
			for cur < limit && st.set.has(s[cur]) {
				cur++
			}
			if cur-start < st.min {
				return 0, i, cur, false
			}
		}
		if st.endCaps != 0 {
			for m := st.endCaps; m != 0; {
				bit := m & -m
				m ^= bit
				c := 0
				for t := bit; t > 1; t >>= 1 {
					c++
				}
				spans[2*c+1] = cur
			}
		}
	}
	spans[0] = pos
	spans[1] = cur
	return cur, -1, cur, true
}

func (r *GoRegex) ReplaceBySpan(s string, cb func(s string, spans []int) string) (string, bool) {
	if r.Re.MatchTimeout != time.Second || !isPureASCII(s) {
		return "", false
	}
	if p := r.linearCaptures; p != nil {
		var spanBuf [32]int
		spans := spanBuf[:2*(p.nGroups+1)]
		var b strings.Builder
		matched := false
		outASCII := true
		lastEnd := 0
		pos := 0
		n := len(s)
		step0UnboundedClass := !p.steps[0].isLit && p.steps[0].max < 0
		for pos < n {
			if p.hasSingleByte {
				idx := strings.IndexByte(s[pos:], p.firstByte)
				if idx < 0 {
					break
				}
				pos += idx
			} else {
				for pos < n && !p.firstBytes.has(s[pos]) {
					pos++
				}
				if pos >= n {
					break
				}
			}
			mEnd, failStep, failCur, ok := p.matchAt(s, pos, spans)
			if !ok {
				if failStep == 1 && step0UnboundedClass && failCur > pos {
					pos = failCur
				} else {
					pos++
				}
				continue
			}
			if !matched {
				b.Grow(n)
				matched = true
			}
			b.WriteString(s[lastEnd:pos])
			rep := cb(s, spans)
			if outASCII && !isPureASCII(rep) {
				outASCII = false
			}
			b.WriteString(rep)
			lastEnd = mEnd
			pos = mEnd
			if !r.Global {
				break
			}
		}
		if !matched {
			return s, true
		}
		b.WriteString(s[lastEnd:])
		out := b.String()
		if outASCII {
			return out, true
		}
		return regexString(regexRunes(out, false)), true
	}
	if r.re2 != nil {
		var allLocs [][]int
		if r.Global {
			allLocs = r.re2.FindAllStringSubmatchIndex(s, -1)
		} else if loc := r.re2.FindStringSubmatchIndex(s); loc != nil {
			allLocs = [][]int{loc}
		}
		if len(allLocs) == 0 {
			return s, true
		}
		var b strings.Builder
		b.Grow(len(s))
		end := 0
		outASCII := true
		for _, loc := range allLocs {
			b.WriteString(s[end:loc[0]])
			rep := cb(s, loc)
			if outASCII && !isPureASCII(rep) {
				outASCII = false
			}
			b.WriteString(rep)
			end = loc[1]
		}
		b.WriteString(s[end:])
		out := b.String()
		if outASCII {
			return out, true
		}
		return regexString(regexRunes(out, false)), true
	}
	return "", false
}

func (r *GoRegex) ReplaceFast(replacement, s string) string {
	return Replace(r, replacement, s)
}

func (r *GoRegex) TestFast(s string) bool {
	return Test(r, s)
}

func Replace(r *GoRegex, replacement string, s string) string {
	if !strings.Contains(replacement, "$") {
		if r.searchDFA != nil {
			if !r.Global {
				start, end := r.searchDFA.findFirst(s)
				if start == -1 {
					return s
				}
				if start >= 0 {
					return s[:start] + replacement + s[end:]
				}
			} else {
				var b strings.Builder
				pos := 0
				ok := true
				matched := false
				for pos < len(s) {
					start, end := r.searchDFA.findFirst(s[pos:])
					if start == -2 {
						ok = false
						break
					}
					if start == -1 {
						break
					}
					if !matched {
						b.Grow(len(s))
						matched = true
					}
					b.WriteString(s[pos : pos+start])
					b.WriteString(replacement)
					pos += end
				}
				if ok {
					if !matched {
						return s
					}
					b.WriteString(s[pos:])
					return b.String()
				}
			}
		} else if r.dfa != nil && !r.Global {
			end := r.dfa.matchPrefix(s)
			if end == -1 {
				return s
			}
			if end >= 0 {
				return replacement + s[end:]
			}
		} else if r.re2 != nil && isPureASCII(s) && isPureASCII(replacement) && r.Re.MatchTimeout == time.Second {
			if !r.Global {
				loc := r.re2.FindStringIndex(s)
				if loc == nil {
					return s
				}
				return s[:loc[0]] + replacement + s[loc[1]:]
			}
			return r.re2.ReplaceAllLiteralString(s, replacement)
		}
		return regexReplace(r, s, func(_ *regexp2.Match, _ []rune) string {
			return replacement
		})
	}
	return regexReplace(r, s, func(m *regexp2.Match, input []rune) string {
		var b strings.Builder
		groups := m.Groups()
		for i := 0; i < len(replacement); i++ {
			if replacement[i] != '$' || i+1 == len(replacement) {
				b.WriteByte(replacement[i])
				continue
			}
			next := replacement[i+1]
			switch next {
			case '$':
				b.WriteByte('$')
				i++
			case '&':
				b.WriteString(regexString(m.Runes()))
				i++
			case '`':
				b.WriteString(regexString(input[:m.Index]))
				i++
			case '\'':
				b.WriteString(regexString(input[m.Index+m.Length:]))
				i++
			case '<':
				end := strings.IndexByte(replacement[i+2:], '>')
				if len(r.names) == 0 || end < 0 {
					b.WriteByte('$')
					continue
				}
				name := replacement[i+2 : i+2+end]
				if n, ok := r.names[name]; ok {
					b.WriteString(regexString(groups[n].Runes()))
				}
				i += end + 2
			default:
				if next < '0' || next > '9' {
					b.WriteByte('$')
					continue
				}
				n, width := int(next-'0'), 1
				if i+2 < len(replacement) && replacement[i+2] >= '0' && replacement[i+2] <= '9' {
					n2 := n*10 + int(replacement[i+2]-'0')
					if n2 > 0 && n2 < len(groups) {
						n, width = n2, 2
					}
				}
				if n == 0 || n >= len(groups) {
					b.WriteByte('$')
					continue
				}
				if len(groups[n].Captures) > 0 {
					b.WriteString(regexString(groups[n].Runes()))
				}
				i += width
			}
		}
		return b.String()
	})
}

func Split(r *GoRegex, s string) []string {
	input := regexRunes(s, strings.Contains(r.Flags, "u"))
	if len(input) == 0 {
		if regexFind(r, input, 0, true) != nil {
			return []string{}
		}
		return []string{""}
	}
	out := []string{}
	last, pos := 0, 0
	for pos < len(input) {
		m := regexFind(r, input, pos, true)
		if m == nil {
			pos++
			continue
		}
		end := m.Index + m.Length
		if end == last {
			pos++
			continue
		}
		out = append(out, regexString(input[last:m.Index]))
		for _, g := range m.Groups()[1:] {
			if len(g.Captures) == 0 {
				panic("Data.String.Regex.split: unmatched captures cannot inhabit Array String")
			}
			out = append(out, regexString(g.Runes()))
		}
		last, pos = end, end
	}
	return append(out, regexString(input[last:]))
}

func Test(r *GoRegex, s string) bool {
	if r.Re.MatchTimeout == time.Second {
		if r.dfa != nil {
			end := r.dfa.matchPrefix(s)
			if end >= 0 {
				return true
			}
			if end == -1 {
				return false
			}
		} else if r.searchDFA != nil {
			start, _ := r.searchDFA.findFirst(s)
			if start >= 0 {
				return true
			}
			if start == -1 {
				return false
			}
		} else if r.re2 != nil && isPureASCII(s) {
			return r.re2.MatchString(s)
		}
	}
	return regexFind(r, regexRunes(s, strings.Contains(r.Flags, "u")), 0, strings.Contains(r.Flags, "y")) != nil
}

func FlagsImpl(r *GoRegex) map[string]any {
	return map[string]any{"global": r.Global, "ignoreCase": strings.Contains(r.Flags, "i"), "multiline": strings.Contains(r.Flags, "m"), "dotAll": strings.Contains(r.Flags, "s"), "sticky": strings.Contains(r.Flags, "y"), "unicode": strings.Contains(r.Flags, "u")}
}

func Source(r *GoRegex) string {
	if r.Source == "" {
		return "(?:)"
	}
	var b strings.Builder
	escaped := false
	for _, c := range regexRunes(r.Source, true) {
		switch c {
		case '/':
			if !escaped {
				b.WriteByte('\\')
			}
			b.WriteRune(c)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case 0x2028, 0x2029:
			b.WriteString(`\u` + strconv.FormatInt(int64(c), 16))
		default:
			b.WriteString(regexString([]rune{c}))
		}
		if c == '\\' {
			escaped = !escaped
		} else {
			escaped = false
		}
	}
	return b.String()
}

func ShowRegexImpl(r *GoRegex) string { return "/" + Source(r) + "/" + r.Flags }
