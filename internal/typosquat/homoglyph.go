package typosquat

import (
	"strings"
	"unicode"
)

// confusables maps a rune commonly used to visually impersonate a Latin
// ASCII letter/digit onto that letter/digit — Cyrillic and Greek
// lookalikes, full-width Latin, and plain ASCII leetspeak digit-for-
// letter substitutions all fold through the same mechanism, since both
// are "looks the same, isn't" attacks that only differ in which Unicode
// code points are involved (see docs/squatting.md). Not exhaustive —
// Unicode's own confusables.txt (UTS #39) has thousands of entries; this
// covers the high-value cases attackers actually use against short
// package names. Extend as real incidents surface a gap, rather than
// importing the whole table up front.
var confusables = map[rune]rune{
	// Cyrillic. Every source rune here is non-ASCII (code point > 0x7F), so
	// adding to this set can never fold two distinct ASCII names together —
	// a pure-ASCII name contains none of these runes. (The ASCII leetspeak
	// block below is the deliberate exception and must not grow.)
	'а': 'a', 'А': 'a',
	'е': 'e', 'Е': 'e',
	'о': 'o', 'О': 'o',
	'р': 'p', 'Р': 'p',
	'с': 'c', 'С': 'c',
	'х': 'x', 'Х': 'x',
	'у': 'y', 'У': 'y',
	'і': 'i', 'І': 'i',
	'ѕ': 's', 'Ѕ': 's',
	'ј': 'j', 'Ј': 'j',
	'ԁ': 'd', 'Ԁ': 'd', 'һ': 'h', 'Һ': 'h', 'ԛ': 'q', 'ԝ': 'w',
	'ѵ': 'v', 'ԍ': 'g', 'ӏ': 'l',
	'м': 'm', 'М': 'm', 'т': 't', 'Т': 't',
	'в': 'b', 'В': 'b', 'н': 'h', 'Н': 'h',
	'к': 'k', 'К': 'k',

	// Greek
	'ο': 'o', 'Ο': 'o',
	'α': 'a', 'Α': 'a',
	'ρ': 'p', 'Ρ': 'p',
	'υ': 'u', 'Υ': 'u',
	'κ': 'k', 'Κ': 'k',
	'ι': 'i', 'Ι': 'i',
	'ν': 'v', 'Ν': 'n', 'τ': 't', 'Τ': 't',
	'β': 'b', 'Β': 'b', 'γ': 'y', 'η': 'n',
	'μ': 'u', 'Μ': 'm', 'χ': 'x', 'Χ': 'x',
	'ε': 'e', 'Ε': 'e', 'Ζ': 'z', 'Η': 'h',

	// Latin small-letter IPA/phonetic lookalikes used in real homograph squats
	'ɑ': 'a', 'ɡ': 'g', 'ɩ': 'i', 'ɪ': 'i', 'ⅼ': 'l', 'ⅰ': 'i',

	// Full-width Latin/digits (commonly used to bypass naive ASCII checks)
	'０': '0', '１': '1', '２': '2', '３': '3', '４': '4',
	'５': '5', '６': '6', '７': '7', '８': '8', '９': '9',
	'ａ': 'a', 'ｂ': 'b', 'ｃ': 'c', 'ｄ': 'd', 'ｅ': 'e',
	'ｆ': 'f', 'ｇ': 'g', 'ｈ': 'h', 'ｉ': 'i', 'ｊ': 'j',
	'ｋ': 'k', 'ｌ': 'l', 'ｍ': 'm', 'ｎ': 'n', 'ｏ': 'o',
	'ｐ': 'p', 'ｑ': 'q', 'ｒ': 'r', 'ｓ': 's', 'ｔ': 't',
	'ｕ': 'u', 'ｖ': 'v', 'ｗ': 'w', 'ｘ': 'x', 'ｙ': 'y', 'ｚ': 'z',

	// ASCII leetspeak — the "p0wer-shell" vs "powershell" case
	'0': 'o',
	'1': 'l',
	'3': 'e',
	'4': 'a',
	'5': 's',
	'8': 'b',
	'$': 's',
	'@': 'a',
	'!': 'i',
	'|': 'l',
}

// Skeleton normalizes name for lookalike comparison: lowercase, every
// confusable rune folded to the ASCII letter/digit it impersonates (see
// confusables), and '-'/'_'/'.' separators stripped entirely — a
// separator-insertion/removal is as common a disguise as a lookalike
// character (e.g. "p0wer-shell" adds a hyphen "powershell" doesn't have,
// on top of the leetspeak substitution). Two different-looking names
// with the same Skeleton are the same name to a reader glancing at
// either — see docs/squatting.md for the false-positive tradeoff this
// accepts.
func Skeleton(name string) string {
	var b strings.Builder
	for _, r := range name {
		r = unicode.ToLower(r)
		if r == '-' || r == '_' || r == '.' {
			continue
		}
		if repl, ok := confusables[r]; ok {
			r = repl
		}
		b.WriteRune(r)
	}
	return b.String()
}
