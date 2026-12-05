package translit

import (
	"strings"
	"unicode"
)

// NonLatinRatio reports how much of a text is written outside Latin script.
//
// A segment that carries a single stray Chinese character inside an
// Indonesian sentence has a low ratio: almost all of it is already in a
// script English and Indonesian use, and only a character or two needs a
// rendering.
//
// That distinction matters because the model is asked to reproduce the whole
// segment, and a model handed a mostly-Latin segment will sometimes rewrite
// the Latin part as well - the draft's syllables end up spliced into the
// sentence around them. A segment like that does not need a model at all:
// the mechanical pass renders the stray characters and leaves everything
// else byte for byte.
func NonLatinRatio(text string) float64 {
	if text == "" {
		return 0
	}
	var total, nonLatin int
	for _, r := range text {
		total++
		if !isLatinRune(r) && !unicode.IsSpace(r) {
			nonLatin++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(nonLatin) / float64(total)
}

// isLatinRune reports whether a rune belongs to a script that English and
// Indonesian are written in.
//
// Latin script and the digits and punctuation that ride along with it count
// as Latin, because a run of them needs no rendering. A space is Latin too:
// it separates the runs and carries no meaning on its own.
func isLatinRune(r rune) bool {
	switch {
	case r >= 'A' && r <= 'Z':
		return true
	case r >= 'a' && r <= 'z':
		return true
	case r >= 0x00C0 && r <= 0x024F: // Latin-1 Supplement through Latin Extended-B
		return true
	case r >= 0x1E00 && r <= 0x1EFF: // Latin Extended Additional
		return true
	case r >= '0' && r <= '9':
		return true
	case unicode.IsSpace(r):
		return true
	case unicode.IsPunct(r):
		// The CJK punctuation is not Latin: it is a comma or a full stop
		// written in a script that reads from the right, and it has to be
		// rendered into the Latin one. A fullwidth bracket is the same.
		if r >= 0x3000 && r <= 0x303F {
			return false
		}
		if r >= 0xFF01 && r <= 0xFF65 {
			return false
		}
		return true
	case unicode.IsSymbol(r) && r < 0x0370:
		// Currency and the other pre-Greek symbols. A CJK ideograph is
		// above 0x4E00, so it does not land here.
		return true
	}
	return false
}

// RendersCleanly reports whether the mechanical pass can render a segment on
// its own.
//
// The mechanical pass is the normal path: it costs nothing, it never
// rewrites the text around the foreign characters, and for most scripts its
// output is exactly what a reader needs.
//
// The scripts that space their words - Cyrillic, Arabic, Hebrew, Greek -
// come out of it perfectly. The scripts that do not - Chinese, Japanese,
// Korean - come out as one syllable per word, which is readable but not
// natural: "guan li" is one word written as two. A segment in one of those
// scripts is the case the model is for, because putting the words back
// together needs judgment the tables do not have.
//
// The model is therefore the fallback, not the main path.
func RendersCleanly(text string, convention string) bool {
	// A segment with no foreign letters needs nothing.
	if !HasNonLatinLetters(text) {
		return true
	}
	// A segment where the foreign characters are a stray few inside Latin
	// prose is rendered mechanically: the run split keeps the Latin exact.
	if NonLatinRatio(text) < MechanicalRatioThreshold {
		return true
	}
	// A whole sentence in another language goes to the model, even when that
	// language spaces its words. The mechanical rendering of a Russian
	// sentence is a run of syllables with no words in them, and only the
	// model can put the words back together.
	return false
}

// MechanicalRatioThreshold is the share of non-Latin characters below which
// a segment is rendered mechanically even in a script that does not space
// its words.
//
// The case is a foreign character that slipped into a Latin sentence: there
// the mechanical pass is the better one, because a model asked to reproduce
// the segment would sometimes rewrite the Latin part around it too.
const MechanicalRatioThreshold = 0.15

// RenderMechanical renders a segment without asking the model.
//
// It is the zero-token path: a segment that is mostly Latin with a stray
// foreign character in it needs the character rendered and nothing else
// touched, and the mechanical pass does exactly that.
//
// A script that does not space its words gets no space between its
// syllables here. The mechanical pass separates them because the model can
// put them back together, but without a model there is nobody to do it - and
// a Chinese character that slipped into an Indonesian sentence would come
// back as a stray syllable with a space on either side, which reads as a
// typo rather than as a rendering.
func RenderMechanical(text string, convention string) string {
	if !HasNonLatinLetters(text) {
		return text
	}
	// The text is split into runs of Latin and non-Latin, and only the
	// non-Latin runs are rendered. The Latin runs are copied through byte
	// for byte, so a Chinese sentence that slipped into an Indonesian one
	// leaves the Indonesian exactly as it was - only the Chinese characters
	// become Latin.
	//
	// Rendering the whole text at once is what made the mechanical path
	// useless for that case: a Chinese draft next to an Indonesian sentence
	// replaces the Indonesian too, because the draft covers all of it.
	var b strings.Builder
	b.Grow(len(text) + len(text)/4)
	for _, run := range splitRuns(text) {
		if run.latin {
			b.WriteString(run.text)
			continue
		}
		if scriptSpacesWords(run.text) {
			b.WriteString(romanizeWith(run.text, convention))
			continue
		}
		b.WriteString(romanizeJoined(run.text))
	}
	return b.String()
}

// run is one stretch of text that is either wholly Latin or wholly
// non-Latin.
type run struct {
	text  string
	latin bool
}

// splitRuns splits a text into alternating Latin and non-Latin runs.
//
// The split is per rune, and a run that holds no letters - punctuation,
// digits, a space - counts as Latin, because it needs no rendering.
func splitRuns(text string) []run {
	if text == "" {
		return nil
	}
	var runs []run
	start := 0
	currentLatin := isLatinRune(firstRune(text))
	for i, size := 0, 0; i < len(text); i += size {
		r, n := runeAt(text[i:])
		size = n
		if size == 0 {
			size = 1
			continue
		}
		latin := isLatinRune(r)
		if latin != currentLatin {
			runs = append(runs, run{text: text[start:i], latin: currentLatin})
			start = i
			currentLatin = latin
		}
	}
	runs = append(runs, run{text: text[start:], latin: currentLatin})
	return runs
}

// firstRune returns the first rune of a text.
func firstRune(text string) rune {
	r, _ := runeAt(text)
	return r
}

// runeAt decodes the first rune of a string and reports its size.
func runeAt(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

// scriptSpacesWords reports whether the text is written in a script that
// separates its words with spaces.
//
// Cyrillic and Arabic do; Chinese, Japanese and Korean do not.
func scriptSpacesWords(text string) bool {
	for _, r := range text {
		switch scriptOf(r) {
		case ScriptHan, ScriptHiragana, ScriptKatakana, ScriptHangul:
			return false
		case ScriptCyrillic, ScriptArabic, ScriptHebrew:
			return true
		}
	}
	return true
}
