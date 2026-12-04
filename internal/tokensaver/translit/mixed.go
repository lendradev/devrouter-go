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
		return true
	case unicode.IsSymbol(r) && r < 0x0370:
		// Currency and the other pre-Greek symbols. A CJK ideograph is
		// above 0x4E00, so it does not land here.
		return true
	}
	return false
}

// MechanicalRatioThreshold is the share of non-Latin characters a segment
// has to reach before the model is asked to render it.
//
// Below the threshold the segment is rendered mechanically. That is the case
// where the foreign script is only a stray character or two inside a Latin
// sentence, and the mechanical pass is the right one: it renders the stray
// characters and leaves the Latin words around them byte for byte.
//
// The threshold is low on purpose. A mechanical rendering of Chinese puts a
// space between every syllable, which is right for a whole Chinese sentence
// and noise for one character in an Indonesian one - so the model, which can
// see the sentence around it, is asked whenever the segment carries more than
// a couple of foreign characters.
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
func RenderMechanical(text string) string {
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
			b.WriteString(Romanize(run.text))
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
