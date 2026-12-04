package translit

import "strings"

// DegenerateOutput reports whether a rendering fell apart.
//
// A model asked to rewrite a short string occasionally enters a repetition
// loop and emits the same fragment over and over: "IFEFEIFEIFE". The text
// is valid Latin script and carries no original characters, so the script
// check passes it through - and the client receives garbage that looks like
// a rendering.
//
// The check looks for a period: a string that is the same short block
// repeated is degenerate. Natural prose repeats words, but it repeats them
// in different surroundings, so no short block explains the whole of it.
func DegenerateOutput(answer string) bool {
	trimmed := strings.TrimSpace(answer)
	if trimmed == "" {
		return true
	}
	// The loop starts early and fills the rest, so the first stretch is
	// enough to judge - and a long rendering is judged on it rather than on
	// the whole, where a single repeated word is normal.
	const window = 400
	sample := trimmed
	if len(sample) > window {
		sample = sample[:window]
	}
	fields := strings.Fields(sample)
	if len(fields) == 0 {
		return true
	}
	// A single word repeated is degenerate on its own.
	if len(fields) >= 4 {
		same := true
		for _, f := range fields {
			if f != fields[0] {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	if hasRepeatingPeriod(fields) {
		return true
	}
	return hasRepeatingCharacterPeriod(sample)
}

// hasRepeatingCharacterPeriod reports whether the text is one short run of
// characters repeated.
//
// A model in a repetition loop often emits the fragment without any space
// at all: "IFEFEIFEIFE" is one word. The word-level check cannot see that,
// because there is only one word to look at.
func hasRepeatingCharacterPeriod(text string) bool {
	// The fragment has to be long enough to be a fragment and short enough
	// to be a loop: a repeated word of a real length is prose.
	const minPeriod = 3
	const maxPeriod = 24
	for period := minPeriod; period <= maxPeriod; period++ {
		if len(text) < period*3 {
			continue
		}
		// The fragment is looked for anywhere in the text, not only at the
		// start: the loop can start after a few ordinary words.
		for start := 0; start+period*3 <= len(text); start++ {
			block := text[start : start+period]
			if isUniformBlock(block) && strings.Count(text, block) >= 3 {
				return true
			}
		}
	}
	return false
}

// isUniformBlock reports whether the fragment looks like a repeated pattern
// rather than an ordinary word: a block that repeats has few distinct
// characters in it, or is a whole word repeated with a separator.
func isUniformBlock(block string) bool {
	distinct := 0
	seen := map[rune]bool{}
	for _, r := range block {
		if !seen[r] {
			seen[r] = true
			distinct++
		}
	}
	// A fragment that repeats is built from few characters: "IFEFE" has two
	// distinct ones, "EFEF" has two. An ordinary word of the same length has
	// nearly as many distinct characters as it has letters.
	return distinct*3 <= len([]rune(block))*2
}

// hasRepeatingPeriod reports whether the words are a short block repeated.
//
// The period is the shortest run of words that explains the rest: for
// "kontrol akses kontrol akses kontrol akses" the period is the two words
// "kontrol akses", and for "IFEFEIFE" it is the one word "IFE".
func hasRepeatingPeriod(words []string) bool {
	n := len(words)
	if n < 6 {
		return false
	}
	// The period has to be short enough to be a repetition rather than
	// ordinary prose, and long enough to be worth looking for.
	maxPeriod := n / 3
	if maxPeriod > 8 {
		maxPeriod = 8
	}
	for period := 1; period <= maxPeriod; period++ {
		if explainsByPeriod(words, period) {
			return true
		}
	}
	return false
}

// explainsByPeriod reports whether the words are the first `period` words
// repeated.
//
// A few words are allowed to break the pattern: a rendering that ends on a
// different word is still a repetition, and the model may carry a trailing
// fragment into the block.
func explainsByPeriod(words []string, period int) bool {
	n := len(words)
	if period <= 0 || n < period*2 {
		return false
	}
	breaks := 0
	for i := period; i < n; i++ {
		if words[i] != words[i%period] {
			breaks++
			// One stray word is a trailing fragment; two is a pattern
			// that does not hold.
			if breaks > 1 {
				return false
			}
		}
	}
	return true
}
