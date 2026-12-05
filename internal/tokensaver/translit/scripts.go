// Package translit converts text written in a non-Latin script into a Latin-script
// rendering of the SAME words.
//
// This is transliteration, not translation: a Russian sentence comes back as
// Russian written in Latin letters, and a Chinese sentence as Chinese written
// in pinyin. The meaning is never converted into another language, so the
// reader still reads the source language — only the letters change.
//
// The package is deliberately split into mechanical layers that cost no tokens
// and one optional model layer that does:
//
//   - Detect: does this text carry letters from a script that English and
//     Indonesian cannot be written in? (scripts.go, zero tokens)
//   - Classify: is this text prose, code, an identifier, a log line, or
//     structured data? Only prose is transliterated. (classify.go, zero tokens)
//   - Segment: split the response into blocks, keeping a fenced code block
//     whole. (segment.go, zero tokens)
//   - Romanize: convert the characters of one script into their Latin form.
//     (romanize.go, zero tokens)
//   - Gloss: an optional model pass that makes the mechanical rendering read
//     naturally. It may correct a romanization; it may not translate.
//
// Every layer that can decide something without a model does, so the model is
// consulted only for text that actually needs it.
package translit

import (
	"unicode"
)

// scriptRange is one contiguous block of code points belonging to a script.
//
// The detector is driven by this table and nothing else: adding a script is a
// data change, never a code change. Every range here names a script that
// English and Indonesian CANNOT be written in, which is the whole rule — the
// user asked for text in languages other than English and Indonesian, and both
// of those are Latin script.
type scriptRange struct {
	lo, hi rune
	script Script
}

// translatableRanges is the single table the detector reads.
//
// The ranges are the Unicode blocks of each script. Ranges that hold no
// LETTERS are deliberately absent (see ignorableRanges): the detector requires
// real letters, so a decorative fullwidth bracket or an ideographic space
// cannot make a Latin-only segment translatable.
var translatableRanges = []scriptRange{
	{0x0370, 0x03FF, ScriptGreek},      // Greek and Coptic
	{0x0400, 0x04FF, ScriptCyrillic},   // Cyrillic
	{0x0530, 0x058F, ScriptArmenian},   // Armenian
	{0x0590, 0x05FF, ScriptHebrew},     // Hebrew
	{0x0600, 0x06FF, ScriptArabic},     // Arabic
	{0x0700, 0x074F, ScriptArabic},     // Syriac
	{0x0750, 0x077F, ScriptArabic},     // Arabic Supplement
	{0x0780, 0x07BF, ScriptThaana},     // Thaana
	{0x07C0, 0x07FF, ScriptNKo},        // NKo
	{0x0900, 0x097F, ScriptDevanagari}, // Devanagari
	{0x0980, 0x09FF, ScriptBengali},    // Bengali
	{0x0A00, 0x0A7F, ScriptGurmukhi},   // Gurmukhi
	{0x0A80, 0x0AFF, ScriptGujarati},   // Gujarati
	{0x0B00, 0x0B7F, ScriptOriya},      // Oriya
	{0x0B80, 0x0BFF, ScriptTamil},      // Tamil
	{0x0C00, 0x0C7F, ScriptTelugu},     // Telugu
	{0x0C80, 0x0CFF, ScriptKannada},    // Kannada
	{0x0D00, 0x0D7F, ScriptMalayalam},  // Malayalam
	{0x0D80, 0x0DFF, ScriptSinhala},    // Sinhala
	{0x0E00, 0x0E7F, ScriptThai},       // Thai
	{0x0E80, 0x0EFF, ScriptLao},        // Lao
	{0x0F00, 0x0FFF, ScriptTibetan},    // Tibetan
	{0x1000, 0x109F, ScriptMyanmar},    // Myanmar
	{0x10A0, 0x10FF, ScriptGeorgian},   // Georgian
	{0x1100, 0x11FF, ScriptHangul},     // Hangul Jamo
	{0x3040, 0x309F, ScriptHiragana},   // Hiragana
	{0x30A0, 0x30FF, ScriptKatakana},   // Katakana
	{0x3130, 0x318F, ScriptHangul},     // Hangul Compatibility Jamo
	{0x3400, 0x4DBF, ScriptHan},        // CJK Unified Ideographs Extension A
	{0x4E00, 0x9FFF, ScriptHan},        // CJK Unified Ideographs
	{0xA000, 0xA4CF, ScriptYi},         // Yi
	{0xAC00, 0xD7AF, ScriptHangul},     // Hangul Syllables
	{0xF900, 0xFAFF, ScriptHan},        // CJK Compatibility Ideographs
	{0x11000, 0x11FF, ScriptHan},       // Hangul Jamo Extended-A
	{0x20000, 0x2A6DF, ScriptHan},      // CJK Ext B
	{0x2A700, 0x2EBEF, ScriptHan},      // CJK Ext C-F
	{0x2F800, 0x2FA1F, ScriptHan},      // CJK Compatibility Supplement
	{0x30000, 0x3134F, ScriptHan},      // CJK Ext G
	// The CJK punctuation and the fullwidth forms are translatable: a
	// Chinese comma that slipped into an Indonesian sentence has to become
	// a comma, or the client is left with a character it cannot read.
	{0x3001, 0x303F, ScriptHan}, // CJK symbols and punctuation
	{0xFF01, 0xFF60, ScriptHan}, // fullwidth forms
}

// ignorableRanges hold characters that LOOK foreign but carry no letters:
// punctuation, spacing, digits and the fullwidth forms. They are excluded so
// a segment of Latin prose plus a fullwidth comma stays untouched.
//
// The fullwidth Latin letters (U+FF21-FF3A, U+FF41-FF5A) are Latin LETTERS,
// so they are not ignorable: they are Latin, and Latin is not translatable.
// Only the fullwidth punctuation and digits are.
func isIgnorable(r rune) bool {
	switch {
	// The CJK punctuation and the fullwidth forms are translatable: a
	// Chinese comma that slipped into an Indonesian sentence has to become
	// a comma, or the client is left with a character it cannot read. The
	// generic punctuation rule below would have swallowed them.
	case r >= 0x3001 && r <= 0x303F:
		return false
	case r >= 0xFF01 && r <= 0xFF60:
		return false
	case r >= 0xFE10 && r <= 0xFE19: // vertical forms
		return true
	case r >= 0xFE30 && r <= 0xFE6F: // CJK compatibility forms
		return true
	case r >= 0xE000 && r <= 0xF8FF: // private use
		return true
	case r >= 0x20000 && r <= 0x2FFFD: // ideographic description
		return true
	case r >= 0xF0000 && r <= 0xFFFFD: // supplementary private use A
		return true
	case r >= 0x100000 && r <= 0x10FFFD: // supplementary private use B
		return true
	case unicode.Is(unicode.Mn, r): // combining marks
		return true
	case unicode.Is(unicode.Me, r): // enclosing marks
		return true
	case unicode.Is(unicode.Cf, r): // format characters
		return true
	case unicode.Is(unicode.Co, r): // private use
		return true
	case unicode.Is(unicode.Cc, r): // control
		return true
	case unicode.Is(unicode.Cs, r): // surrogate
		return true
	case unicode.Is(unicode.Zs, r) && r != ' ': // spaces other than ASCII space
		return true
	case unicode.Is(unicode.Pc, r): // connector punctuation (underscore)
		return true
	case unicode.Is(unicode.Pd, r): // dash punctuation
		return true
	case unicode.Is(unicode.Po, r): // other punctuation
		return true
	case unicode.Is(unicode.Sm, r): // math symbols
		return true
	case unicode.Is(unicode.Sc, r): // currency symbols
		return true
	case unicode.Is(unicode.Sk, r): // modifier symbols
		return true
	case unicode.Is(unicode.No, r): // other numbers
		return true
	case unicode.Is(unicode.Nl, r): // letter numbers
		return true
	case unicode.Is(unicode.Nd, r): // decimal digits
		return true
	case unicode.Is(unicode.So, r): // other symbols (emoji)
		return true
	case unicode.Is(unicode.S, r): // remaining symbol categories
		return true
	}
	return false
}

// scriptOf returns the script a rune belongs to, or ScriptUnknown.
//
// The range table is scanned linearly. It is short and the scan is a handful of
// comparisons per rune, which is cheaper than a binary search over a table
// this size and keeps the table readable as the single source of truth.
func scriptOf(r rune) Script {
	if isIgnorable(r) {
		return ScriptUnknown
	}
	for _, sr := range translatableRanges {
		if r >= sr.lo && r <= sr.hi {
			return sr.script
		}
	}
	return ScriptUnknown
}

// Detect reports whether text carries letters from a script that English and
// Indonesian cannot be written in, and which script those letters are.
//
// The rule is one rule for every script: "does this text contain a LETTER
// from a non-Latin script?". A segment mixing an Arabic sentence with a Latin
// product name is still translatable — the translator fixes the offending part
// and leaves the rest.
//
// The check is a rune scan, so it costs no tokens and no model call. It runs on
// the response the upstream sent, which is why the common case (an answer that
// is already in English or Indonesian) pays only this scan.
func Detect(text string) (Script, bool) {
	for _, r := range text {
		if s := scriptOf(r); s != ScriptUnknown {
			return s, true
		}
	}
	return ScriptUnknown, false
}

// ContainsTranslatable reports whether text holds any letter from a
// translatable script. It is the same rule Detect applies, reduced to a
// boolean: callers that only need to know "is there anything to do" use this.
func ContainsTranslatable(text string) bool {
	for _, r := range text {
		if scriptOf(r) != ScriptUnknown {
			return true
		}
	}
	return false
}

// ScriptsIn reports every script present in the text, in the order the scripts
// were first seen.
//
// A segment can carry more than one script — an Arabic sentence quoting an
// English term, a Chinese paragraph with a Latin product name — and the
// romanizer has to know all of them to convert every foreign letter it finds.
func ScriptsIn(text string) []Script {
	seen := make(map[Script]bool)
	var order []Script
	for _, r := range text {
		if s := scriptOf(r); s != ScriptUnknown && !seen[s] {
			seen[s] = true
			order = append(order, s)
		}
	}
	return order
}

// HasNonLatinLetters is the cheap pre-check a caller runs before anything
// else: it answers "is it worth looking at this text at all".
//
// It is a byte-level scan for runes above the Latin range, which is the
// fastest form of the question. A text with no byte above 0x24F cannot hold a
// letter from any script this package romanizes.
func HasNonLatinLetters(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0xC0 {
			return true
		}
	}
	return false
}
