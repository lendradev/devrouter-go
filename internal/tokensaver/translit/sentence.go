package translit

import "strings"

// MinSentenceLength is the length below which a sentence is merged with the
// one after it.
//
// A short fragment carries no context: the model cannot tell whether a word
// ends at the punctuation or whether the sentence continues, and a rendering
// of "ya." tells it nothing. Merging keeps the unit long enough to be
// rendered well, and it keeps the cache from filling with one-word entries.
const MinSentenceLength = 40

// MaxSentenceLength is the length above which a sentence is cut anyway.
//
// A sentence with no punctuation in it - a table row, a long log line that
// the classifier mistook for prose - would otherwise be one enormous cache
// entry that never hits.
const MaxSentenceLength = 600

// SplitSentences cuts a prose block into sentences.
//
// The boundaries are the punctuation a reader would stop at: a Latin full
// stop, an exclamation or a question mark, and the CJK equivalents. A CJK
// mark counts even though it is rendered, because the reader stops there
// too.
//
// The cuts are EXACT: a sentence's byte range is the range its own text
// occupies in the original, so a replacement covers the sentence and nothing
// else. The trailing space after a mark stays with the gap, not with the
// sentence.
func SplitSentences(text string) []block {
	if text == "" {
		return nil
	}
	var out []block
	start := 0
	runes := []rune(text)
	// byteOffset tracks where the rune at index i starts in the original.
	byteOffset := 0
	offsets := make([]int, len(runes)+1)
	for i, r := range runes {
		offsets[i] = byteOffset
		byteOffset += len(string(r))
	}
	offsets[len(runes)] = byteOffset

	for i := 0; i < len(runes); i++ {
		if !isSentenceEnd(runes[i]) {
			continue
		}
		// A mark that closes an abbreviation or a number is not a sentence
		// end: "e.g." and "1.2" end in a dot and continue.
		if runes[i] == '.' && !endsSentence(runes, i) {
			continue
		}
		// The sentence runs up to the mark itself. The space after it is a
		// gap between two sentences, and it belongs to neither.
		end := offsets[i] + len(string(runes[i]))
		body := text[start:end]
		if strings.TrimSpace(body) != "" {
			out = append(out, block{text: body, start: start, end: end})
		}
		start = end
		// The space that follows the mark belongs to the gap.
		for start < len(text) && (text[start] == ' ' || text[start] == '\t') {
			start++
		}
	}
	if start < len(text) {
		body := text[start:]
		if strings.TrimSpace(body) != "" {
			out = append(out, block{text: body, start: start, end: len(text)})
		}
	}
	return capLongSentences(out)
}

// capLongSentences cuts a sentence that is longer than the budget.
//
// A sentence with no punctuation in it - a table row, a long log line that
// the classifier mistook for prose - would otherwise be one enormous cache
// entry that never hits. The cut is at a space, so the pieces are still
// readable, and the offsets stay exact.
//
// The block's text is relative to the block and its offsets are absolute in
// the original text, so the two are tracked separately here.
func capLongSentences(sentences []block) []block {
	var out []block
	for _, s := range sentences {
		if len(s.text) <= MaxSentenceLength {
			out = append(out, s)
			continue
		}
		// rel is the position inside the block's own text, abs is the
		// matching position in the original.
		rel, abs := 0, s.start
		for rel < len(s.text) {
			limit := rel + MaxSentenceLength
			if limit >= len(s.text) {
				out = append(out, block{text: s.text[rel:], start: abs, end: s.end})
				break
			}
			// The cut lands on the last space before the limit, so the
			// piece is not cut in the middle of a word.
			cut := limit
			for cut > rel && s.text[cut] != ' ' {
				cut--
			}
			if cut == rel {
				cut = limit
			}
			out = append(out, block{text: s.text[rel:cut], start: abs, end: abs + (cut - rel)})
			abs += cut - rel
			rel = cut
			for rel < len(s.text) && s.text[rel] == ' ' {
				rel++
				abs++
			}
		}
	}
	return out
}

// isSentenceEnd reports whether a rune ends a sentence.
func isSentenceEnd(r rune) bool {
	switch r {
	case '.', '!', '?', '。', '！', '？', '…':
		return true
	}
	return false
}

// endsSentence reports whether the dot at index i really ends a sentence.
//
// A dot followed by a letter or a digit is part of a word: an abbreviation, a
// version number, a file name. A dot followed by a space or the end of the
// text closes a sentence.
func endsSentence(runes []rune, i int) bool {
	if i+1 >= len(runes) {
		return true
	}
	next := runes[i+1]
	// A digit means a number: "1.2" is not two sentences.
	if next >= '0' && next <= '9' {
		return false
	}
	// The word that ends at the dot. The dots inside an abbreviation belong
	// to the word, so the second dot of "e.g." sees the word "e.g" and not
	// the word "g".
	word := wordBefore(runes, i)
	dotted := strings.Contains(word, ".")
	if next == ' ' || next == '\t' || next == '\n' {
		// A DOTTED abbreviation keeps the sentence open: the dot in "e.g." is
		// part of the word, so the sentence continues after it. A plain
		// abbreviation like "Mr." ends the sentence right there.
		if dotted && len(word) <= 4 && isAbbreviation(word) {
			return false
		}
		return true
	}
	// A letter right after the dot means the dot was part of the word, but
	// only when the word before it was short: "Mr." and "e.g." are short,
	// while "something.Next" is not an abbreviation.
	if len(word) <= 4 && isAbbreviation(word) {
		return false
	}
	// The dot that closed the previous abbreviation: the word before it ends
	// in a dot, which means this word is the tail of an abbreviation like
	// "e.g.".
	if dotted {
		if trimmed := strings.TrimSuffix(word, "."); trimmed != word && trimmed != "" {
			if len(trimmed) <= 4 && isAbbreviation(trimmed) {
				return false
			}
		}
	}
	// The FIRST dot of a dotted abbreviation. The word before it is a single
	// letter - the "e" of "e.g." or the "i" of "i.e." - and a letter right
	// after the dot says the abbreviation continues.
	if len(word) == 1 && isAbbreviationStarter(word) {
		return false
	}
	return true
}

// isAbbreviationStarter reports whether a single letter opens a dotted
// abbreviation.
//
// "e.g." and "i.e." are the only ones a reader writes that way, and both
// are frequent enough in prose to be worth naming.
func isAbbreviationStarter(word string) bool {
	switch strings.ToLower(word) {
	case "e", "i":
		return true
	}
	return false
}

// wordBefore returns the word that ends at index i.
//
// The dots inside an abbreviation belong to the word: "e.g" ends at the
// second dot, not at the first.
func wordBefore(runes []rune, i int) string {
	start := i
	for start > 0 && isWordRune(runes[start-1]) {
		start--
	}
	return string(runes[start:i])
}

// isWordRune reports whether a rune can be part of a word.
func isWordRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z':
		return true
	case r >= 'A' && r <= 'Z':
		return true
	case r >= '0' && r <= '9':
		return true
	case r == '.':
		return true
	}
	return false
}

// isAbbreviation reports whether a word is an abbreviation that ends in a
// dot.
//
// The list is the common ones. An unknown short word is treated as an
// abbreviation too, because a sentence broken in the middle of "etc." is
// worse than a sentence that stayed whole.
func isAbbreviation(word string) bool {
	switch strings.ToLower(word) {
	case "e.g", "i.e", "etc", "vs", "mr", "mrs", "ms", "dr", "prof", "st",
		"jr", "sr", "inc", "ltd", "co", "corp", "fig", "no", "vol", "al",
		"approx", "cf", "ca", "pp", "ch":
		return true
	}
	return false
}

// mergeShortSentences joins a sentence that is too short with the one after
// it.
//
// The merge keeps the byte range of the first sentence through the last one,
// and the text in between, so the replacement still covers exactly the bytes
// the two sentences occupied.
func mergeShortSentences(sentences []block) []block {
	out := make([]block, 0, len(sentences))
	for _, s := range sentences {
		if len(out) == 0 {
			out = append(out, s)
			continue
		}
		prev := out[len(out)-1]
		// A sentence that is long enough stands on its own: it is the unit
		// the cache is keyed on.
		if len(prev.text) >= MinSentenceLength {
			out = append(out, s)
			continue
		}
		// A short sentence that ends with a sentence mark is still a
		// sentence. It stands on its own: merging it would put two
		// sentences back into one segment, which is what the sentence
		// split was for.
		if endsWithSentenceMark(prev.text) {
			out = append(out, s)
			continue
		}
		// A short one is merged with the sentence after it, so the model
		// gets a unit long enough to place the words in.
		out[len(out)-1] = block{
			text:  prev.text + " " + s.text,
			start: prev.start,
			end:   s.end,
		}
	}
	return out
}

// endsWithSentenceMark reports whether a text ends with a sentence mark.
//
// A sentence stands alone in the segment list: the cache is keyed on it, so
// merging it with the next one would make the key a paragraph again.
func endsWithSentenceMark(text string) bool {
	trimmed := strings.TrimRight(text, " \t\r\n")
	if trimmed == "" {
		return false
	}
	runes := []rune(trimmed)
	return isSentenceEnd(runes[len(runes)-1])
}
