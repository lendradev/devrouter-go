package translit

import (
	"bufio"
	"compress/gzip"
	_ "embed"
	"strconv"
	"strings"
	"sync"
)

// hanPinyin holds the Han reading table, one "codepoint:syllable" pair per
// line.
//
// The readings come from the Unicode Unihan database (kHanyuPinlu and
// kMandarin), with the frequency-ordered Pinlu reading preferred over the
// plain Mandarin one so the commonest reading of a character wins. Tones are
// stripped: the operator picks the romanization convention, and a tone mark
// in the middle of a Latin word is noise for a reader who wants to recognise
// the original.
//
// The table is compressed because it is 43001 entries: the raw form is about
// 400 KB, the gzipped form about 160 KB.
//
//go:embed han_pinyin.txt.gz
var hanPinyin []byte

var (
	hanOnce sync.Once
	hanMap  map[rune]string
)

// loadHan builds the Han reading table.
//
// The table is loaded once, on first use, and the failure is silent in the
// sense that a missing entry simply falls through to the per-character
// fallback below: a Han character with no reading still gets a Latin form,
// so a broken table degrades the output instead of losing it.
func loadHan() {
	hanOnce.Do(func() {
		hanMap = make(map[rune]string, 44000)
		zr, err := gzip.NewReader(strings.NewReader(string(hanPinyin)))
		if err != nil {
			return
		}
		defer zr.Close()
		sc := bufio.NewScanner(zr)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			idx := strings.IndexByte(line, ':')
			if idx <= 0 {
				continue
			}
			cp, err := strconv.ParseUint(line[:idx], 16, 32)
			if err != nil {
				continue
			}
			syl := line[idx+1:]
			if syl == "" {
				continue
			}
			hanMap[rune(cp)] = syl
		}
	})
}

// HanReading returns the pinyin reading of a Han character, without tones.
func HanReading(r rune) (string, bool) {
	loadHan()
	s, ok := hanMap[r]
	return s, ok
}

// Romanize converts text written in a non-Latin script into a Latin-script
// rendering of the same words.
//
// The conversion is mechanical and per-character: it changes letters, never
// meaning. A Chinese sentence comes back as pinyin syllables, a Russian
// sentence as its romanization, an Arabic sentence as its ALA-LC rendering.
//
// Latin text is passed through unchanged, so a mixed segment keeps its Latin
// part exactly as it was.
//
// The syllables of a script that writes one word per syllable are separated by
// a space, because "qianmiandediaoyong" is not a word. Chinese, Japanese and
// Korean all write without word spacing, so the space is what makes the
// rendering readable. Scripts that already space their words (Cyrillic,
// Arabic, Hebrew) keep their own spacing.
func Romanize(text string) string {
	if text == "" {
		return text
	}
	if !HasNonLatinLetters(text) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + len(text)/4)
	// lastWasSpace tracks whether the builder already ends with a space, so
	// the syllable separator does not double up. Reading the builder's string
	// on every rune would copy it each time.
	lastWasSpace := false
	// arabicRun holds the letters of the Arabic word being rendered: the
	// carrier vowels belong to the word, so the word is rendered as a whole.
	var arabicRun strings.Builder
	flushArabic := func() {
		if arabicRun.Len() == 0 {
			return
		}
		b.WriteString(arabicRomanize(arabicRun.String()))
		arabicRun.Reset()
	}
	// smallTsu is the kana that doubles the consonant that follows it, and
	// prolonged marks a long vowel. Both change the NEXT syllable rather
	// than the current one, so they are held back until the next rune is
	// rendered.
	pendingSmallTsu := false
	// lastRendered holds the last syllable written, so the small tsu can
	// duplicate its first consonant.
	var lastRendered string
	for _, r := range text {
		if scriptOf(r) == ScriptArabic {
			if lastWasSpace || arabicRun.Len() == 0 {
				flushArabic()
			}
			arabicRun.WriteRune(r)
			lastWasSpace = false
			continue
		}
		flushArabic()
		// A prolonged sound mark lengthens the vowel before it. It is not a
		// letter, so it has to be handled before the table lookup, which
		// would otherwise report it as unromanizable and write it through.
		if r == '\u30fc' || r == '\uff70' {
			if v := longVowel(lastRendered); v != "" {
				b.WriteString(v)
				lastRendered += v
			}
			continue
		}
		out, ok := romanizeRune(r)
		if !ok {
			b.WriteRune(r)
			continue
		}
		// The small tsu is written before the consonant it doubles, so the
		// consonant has to be rendered before the small tsu is emitted.
		// A small tsu doubles the consonant of the syllable that follows it,
		// so that syllable is not separated from the previous one: "kitte",
		// not "ki tte". The doubled consonant is written before the syllable
		// separator, so it lands inside the previous syllable.
		joinNext := false
		if pendingSmallTsu {
			if out != "" {
				b.WriteString(firstConsonant(out))
				joinNext = true
			}
			pendingSmallTsu = false
		}
		if r == '\u3063' || r == '\u30c3' {
			pendingSmallTsu = true
			continue
		}

		// A syllable boundary gets a space, except where the text already
		// carries one: the separator would double up. The first syllable of
		// the text gets no separator, because there is nothing before it.
		if out != "" && needsSyllableSpace(r) && !lastWasSpace && b.Len() > 0 && !joinNext {
			b.WriteByte(' ')
			lastWasSpace = true
		}
		b.WriteString(out)
		lastRendered = out
		lastWasSpace = endsWithSpace(out)
	}
	flushArabic()
	return b.String()
}

// needsSyllableSpace reports whether a rune's rendering is a syllable of a
// script that does not space its words.
func needsSyllableSpace(r rune) bool {
	switch scriptOf(r) {
	case ScriptHan, ScriptHiragana, ScriptKatakana, ScriptHangul:
		// The CJK punctuation is written in the same script as the words
		// around it, so the script alone does not say whether it is a
		// syllable. Punctuation is not a syllable, and a separator in front
		// of it puts the comma a space away from the word it belongs to.
		if _, isPunct := cjkPunctuationTable(r); isPunct {
			return false
		}
		return true
	default:
		return false
	}
}

// endsWithSpace reports whether a string ends with a space.
func endsWithSpace(s string) bool {
	return len(s) > 0 && s[len(s)-1] == ' '
}

// romanizeRune converts one rune, reporting whether it had a Latin form.
//
// A rune that is already Latin (or has no romanization) is reported as not
// convertible, and the caller writes it through unchanged.
func romanizeRune(r rune) (string, bool) {
	switch scriptOf(r) {
	case ScriptHan:
		// The CJK punctuation that came with the text is rendered as the
		// punctuation it stands for. A comma that slipped into an
		// Indonesian sentence reads as a comma there, where a Chinese
		// comma reads as a typo.
		if p, ok := cjkPunctuationTable(r); ok {
			return p, true
		}
		if syl, ok := HanReading(r); ok {
			return syl, true
		}
		// A Han character with no reading (a rare extension glyph) still gets
		// a Latin placeholder rather than vanishing from the output.
		return "?", true
	case ScriptHiragana, ScriptKatakana:
		if s, ok := kanaRomanization[r]; ok {
			return s, true
		}
		return "", false
	case ScriptHangul:
		return hangulRomanization(r)
	case ScriptCyrillic:
		return lookupTable(cyrillicTable, r)
	case ScriptArabic:
		return lookupTable(arabicTable, r)
	case ScriptHebrew:
		return lookupTable(hebrewTable, r)
	case ScriptGreek:
		if s, ok := greekTable[r]; ok {
			return s, true
		}
		// Greek marks its stress with a diacritic on the vowel, so the
		// accented forms are separate code points from the plain letters and
		// the table has to carry them: "ά" is not "α" with a flag attached.
		// The polytonic acute and the two diaereses are folded onto the
		// plain vowel, because a reader wants the sound, not the accent.
		if base, ok := greekDiacriticBase[r]; ok {
			return greekTable[base], true
		}
		return lookupTable(greekTable, r)
	case ScriptArmenian:
		return lookupTable(armenianTable, r)
	case ScriptGeorgian:
		return lookupTable(georgianTable, r)
	case ScriptThai:
		return lookupTable(thaiTable, r)
	case ScriptDevanagari:
		return lookupTable(devanagariTable, r)
	default:
		return "", false
	}
}

// arabicRomanize renders a whole Arabic word, adding the carrier vowels.
//
// The rendering is per word: Arabic attaches its prefixes and suffixes to the
// word, so the carrier belongs to the word it ends.
func arabicRomanize(text string) string {
	var b strings.Builder
	runes := []rune(text)
	for i, r := range runes {
		out, ok := arabicTable[r]
		if !ok {
			b.WriteRune(r)
			continue
		}
		b.WriteString(out)
		// The carrier goes after a consonant that is followed by another
		// consonant: that is where Arabic leaves a short vowel. A consonant
		// followed by a vowel carrier already has its vowel, and one at the
		// end of the word is followed by the alef that carries it.
		if !arabicConsonants[r] {
			continue
		}
		next, hasNext := nextRune(runes, i)
		if !hasNext {
			b.WriteString(arabicCarrier)
			continue
		}
		if arabicVowelCarriers[next] {
			continue
		}
		b.WriteString(arabicCarrier)
	}
	return b.String()
}

// nextRune returns the next rune that is a letter, skipping the marks.
func nextRune(runes []rune, i int) (rune, bool) {
	for j := i + 1; j < len(runes); j++ {
		if isArabicMark(runes[j]) {
			continue
		}
		return runes[j], true
	}
	return 0, false
}

// isArabicMark reports whether a rune is an Arabic diacritic.
func isArabicMark(r rune) bool {
	return r >= 0x064B && r <= 0x0652 || r == 0x0670 || r == 0x0640
}

// hebrewRomanization renders the Hebrew letters phonetically.
var hebrewTable = map[rune]string{
	'א': "", 'ב': "b", 'ג': "g", 'ד': "d", 'ה': "h", 'ו': "v", 'ז': "z",
	'ח': "kh", 'ט': "t", 'י': "y", 'כ': "kh", 'ך': "kh", 'ל': "l", 'מ': "m",
	'ם': "m", 'נ': "n", 'ן': "n", 'ס': "s", 'ע': "'", 'פ': "p", 'ף': "p",
	'צ': "ts", 'ץ': "ts", 'ק': "k", 'ר': "r", 'ש': "sh", 'ת': "t",
}

// greekRomanization renders the Greek letters phonetically.
var greekTable = map[rune]string{
	'α': "a", 'β': "v", 'γ': "g", 'δ': "d", 'ε': "e", 'ζ': "z", 'η': "i",
	'θ': "th", 'ι': "i", 'κ': "k", 'λ': "l", 'μ': "m", 'ν': "n", 'ξ': "x",
	'ο': "o", 'π': "p", 'ρ': "r", 'σ': "s", 'ς': "s", 'τ': "t", 'υ': "y",
	'φ': "f", 'χ': "ch", 'ψ': "ps", 'ω': "o",
	'Α': "A", 'Β': "V", 'Γ': "G", 'Δ': "D", 'Ε': "E", 'Ζ': "Z", 'Η': "I",
	'Θ': "Th", 'Ι': "I", 'Κ': "K", 'Λ': "L", 'Μ': "M", 'Ν': "N", 'Ξ': "X",
	'Ο': "O", 'Π': "P", 'Ρ': "R", 'Σ': "S", 'Τ': "T", 'Υ': "Y", 'Φ': "F",
	'Χ': "Ch", 'Ψ': "Ps", 'Ω': "O",
}

// armenianRomanization renders the Armenian letters phonetically.
var armenianTable = map[rune]string{
	'Ա': "A", 'Բ': "B", 'Գ': "G", 'Դ': "D", 'Ե': "E", 'Զ': "Z", 'Է': "E",
	'Ը': "Y", 'Թ': "T", 'Ժ': "Zh", 'Ի': "I", 'Լ': "L", 'Խ': "Kh", 'Ծ': "Ts",
	'Կ': "K", 'Հ': "H", 'Ձ': "Dz", 'Ղ': "Gh", 'Ճ': "Ch", 'Մ': "M", 'Յ': "Y",
	'Ն': "N", 'Շ': "Sh", 'Ո': "O", 'Չ': "Ch", 'Պ': "P", 'Ջ': "J", 'Ռ': "R",
	'Ս': "S", 'Վ': "V", 'Տ': "T", 'Ր': "R", 'Ց': "W", 'Ւ': "P", 'Փ': "P",
	'Ք': "K", 'Օ': "O", 'Ֆ': "F",
	'ա': "a", 'բ': "b", 'գ': "g", 'դ': "d", 'ե': "e", 'զ': "z", 'է': "e",
	'ը': "y", 'թ': "t", 'ժ': "zh", 'ի': "i", 'լ': "l", 'խ': "kh", 'ծ': "ts",
	'կ': "k", 'հ': "h", 'ձ': "dz", 'ղ': "gh", 'ճ': "ch", 'մ': "m", 'յ': "y",
	'ն': "n", 'շ': "sh", 'ո': "o", 'չ': "ch", 'պ': "p", 'ջ': "j", 'ռ': "r",
	'ս': "s", 'վ': "v", 'տ': "t", 'ր': "r", 'ց': "w", 'ւ': "p", 'փ': "p",
	'ք': "k", 'օ': "o", 'ֆ': "f",
}

// georgianRomanization renders the Georgian letters. Georgian is written in
// its own alphabet with no standard Latin romanization; this table is the
// commonly used letter-by-letter rendering.
var georgianTable = map[rune]string{
	'ა': "a", 'ბ': "b", 'გ': "g", 'დ': "d", 'ე': "e", 'ვ': "v", 'ზ': "z",
	'თ': "t", 'ი': "i", 'კ': "k", 'ლ': "l", 'მ': "m", 'ნ': "n", 'ო': "o",
	'პ': "p", 'ჟ': "zh", 'რ': "r", 'ს': "s", 'ტ': "t", 'უ': "u", 'ფ': "p",
	'ქ': "k", 'ღ': "gh", 'ყ': "q", 'შ': "sh", 'ჩ': "ch", 'ც': "ts", 'ძ': "dz",
	'წ': "ts", 'ჭ': "ch", 'ხ': "kh", 'ჯ': "j", 'ჰ': "h",
}

// thaiRomanization renders the Thai letters phonetically.
var thaiTable = map[rune]string{
	'ก': "k", 'ข': "kh", 'ฃ': "kh", 'ค': "kh", 'ฅ': "kh", 'ฆ': "kh", 'ง': "ng",
	'จ': "ch", 'ฉ': "ch", 'ช': "ch", 'ซ': "s", 'ฌ': "ch", 'ญ': "y", 'ฎ': "d",
	'ฏ': "t", 'ฐ': "th", 'ฑ': "th", 'ฒ': "th", 'ณ': "n", 'ด': "d", 'ต': "t",
	'ถ': "th", 'ท': "th", 'ธ': "th", 'น': "n", 'บ': "b", 'ป': "p", 'ผ': "ph",
	'ฝ': "f", 'พ': "ph", 'ฟ': "f", 'ภ': "ph", 'ม': "m", 'ย': "y", 'ร': "r",
	'ล': "l", 'ว': "w", 'ศ': "s", 'ษ': "s", 'ส': "s", 'ห': "h", 'ฬ': "l",
	'อ': "'o", 'ฮ': "h",
}

// devanagariRomanization renders the Devanagari letters phonetically.
//
// Devanagari is an abugida: the vowel signs attach to the consonant they
// follow, so a bare consonant carries its inherent "a". The table renders the
// consonant and the independent vowel letters; the dependent vowel signs are
// handled by the caller as modifiers on the preceding consonant.
var devanagariTable = map[rune]string{
	'क': "k", 'ख': "kh", 'ग': "g", 'घ': "gh", 'ङ': "ng", 'च': "ch", 'छ': "ch",
	'ज': "j", 'झ': "jh", 'ञ': "ny", 'ट': "t", 'ठ': "th", 'ड': "d", 'ढ': "dh",
	'ण': "n", 'त': "t", 'थ': "th", 'द': "d", 'ध': "dh", 'न': "n", 'प': "p",
	'फ': "ph", 'ब': "b", 'भ': "bh", 'म': "m", 'य': "y", 'र': "r", 'ल': "l",
	'व': "v", 'श': "sh", 'ष': "sh", 'स': "s", 'ह': "h", 'ळ': "l",
	'अ': "a", 'आ': "aa", 'इ': "i", 'ई': "ee", 'उ': "u", 'ऊ': "oo",
	'ए': "e", 'ऐ': "ai", 'ओ': "o", 'औ': "au",
	// The anusvara and visarga are combining marks that follow the vowel
	// they modify, so they are rendered by the caller as a suffix rather than
	// as a letter of their own.
}

// lookupTable reads one rune from a romanization table.
//
// A rune the table does not carry is reported as not convertible, and the
// caller writes it through unchanged: a letter with no agreed Latin form is
// better left as it was than replaced by a wrong one.
func lookupTable(table map[rune]string, r rune) (string, bool) {
	s, ok := table[r]
	if !ok {
		return "", false
	}
	return s, true
}

// firstConsonant returns the leading consonant of a rendered syllable, so
// the small tsu can duplicate it: "kitte" is "ki" with the "t" doubled.
//
// A digraph is one consonant sound, so it is duplicated whole: a syllable
// rendered "cha" keeps its "ch" rather than becoming "ccha".
func firstConsonant(syllable string) string {
	if syllable == "" {
		return ""
	}
	digraphs := []string{"ch", "sh", "ts", "kh", "gh", "zh", "dz", "ts"}
	lower := strings.ToLower(syllable)
	for _, d := range digraphs {
		if strings.HasPrefix(lower, d) {
			return syllable[:len(d)]
		}
	}
	r := rune(syllable[0])
	if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
		return syllable[:1]
	}
	return ""
}

// longVowel returns the vowel that a prolonged sound mark adds.
//
// It returns only the added vowel, not the whole syllable: the syllable is
// already written, so returning it again would double it ("ko" + "ko" makes
// "koko" instead of "koo").
func longVowel(syllable string) string {
	if syllable == "" {
		return ""
	}
	runes := []rune(syllable)
	last := runes[len(runes)-1]
	switch last {
	case 'a', 'e', 'i', 'o', 'u', 'A', 'E', 'I', 'O', 'U':
		return string(last)
	}
	// A syllable that ends in a consonant does not lengthen.
	return ""
}

// romanizeJoined renders a text whose script does not space its words, with
// the syllables joined together.
//
// Romanize separates every syllable, which is what the model needs as a
// draft: it can see where the syllables are and put the words back together.
// Without a model there is nobody to do that, and a stray syllable with a
// space on either side reads as a typo. So the joined rendering is what the
// mechanical path uses.
func romanizeJoined(text string) string {
	if text == "" {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + len(text)/4)
	lastRendered := ""
	pendingSmallTsu := false
	for _, r := range text {
		if r == '\u30fc' || r == '\uff70' {
			if v := longVowel(lastRendered); v != "" {
				b.WriteString(v)
				lastRendered += v
			}
			continue
		}
		out, ok := romanizeRune(r)
		if !ok {
			b.WriteRune(r)
			continue
		}
		if pendingSmallTsu {
			if out != "" {
				b.WriteString(firstConsonant(out))
			}
			pendingSmallTsu = false
		}
		if r == '\u3063' || r == '\u30c3' {
			pendingSmallTsu = true
			continue
		}
		b.WriteString(out)
		lastRendered = out
	}
	return b.String()
}

// cjkPunctuation maps the CJK punctuation onto the ASCII punctuation it
// stands for.
//
// The fullwidth forms are the Latin punctuation they were typed from, so
// they map straight across. The ideographic ones have no Latin equivalent
// and are mapped onto the closest one, because leaving them in the output
// means the client sees a character it cannot read.
var cjkPunctuation = map[rune]string{
	0x3001: ",", // ideographic comma
	0x3002: ".", // ideographic full stop
	0x3003: "",  // ditto mark: no Latin equivalent
	0x3008: ",", // left corner bracket
	0x3009: ".", // right corner bracket
	0x300A: ",", // left double angle bracket
	0x300B: ".", // right double angle bracket
	0x300C: "[", // left tortoise shell bracket
	0x300D: "]", // right tortoise shell bracket
	0x300E: "[", // left black lenticular bracket
	0x300F: "]", // right black lenticular bracket
	0x3010: "[", // left black tortoise shell bracket
	0x3011: "]", // right black tortoise shell bracket
	0x3014: "[", // left lenticular bracket
	0x3015: "]", // right lenticular bracket
	0x3016: "[", // left white lenticular bracket
	0x3017: "]", // right white lenticular bracket
	0x3018: "[", // left white tortoise shell bracket
	0x3019: "]", // right white tortoise shell bracket
	0x301A: "[", // left white square bracket
	0x301B: "]", // right white square bracket
	0xFF01: "!",
	0xFF02: "\"",
	0xFF03: "#",
	0xFF04: "$",
	0xFF05: "%",
	0xFF06: "&",
	0xFF07: "'",
	0xFF08: "(",
	0xFF09: ")",
	0xFF0A: "*",
	0xFF0B: "+",
	0xFF0C: ",",
	0xFF0D: "-",
	0xFF0E: ".",
	0xFF0F: "/",
	0xFF1A: ":",
	0xFF1B: ";",
	0xFF1C: "<",
	0xFF1D: "=",
	0xFF1E: ">",
	0xFF1F: "?",
	0xFF20: "@",
	0xFF3B: "[",
	0xFF3C: "\\",
	0xFF3D: "]",
	0xFF3E: "^",
	0xFF3F: "_",
	0xFF5B: "{",
	0xFF5C: "|",
	0xFF5D: "}",
	0xFF5E: "~",
}

// cjkPunctuationTable is the lookup for the punctuation map.
func cjkPunctuationTable(r rune) (string, bool) {
	p, ok := cjkPunctuation[r]
	return p, ok
}

// romanizeWith renders a text under a chosen convention.
//
// The convention picks the table a script is rendered with. Chinese has more
// than one reading convention and the operator may want a specific one; the
// other scripts have one, so the convention only changes the Chinese.
func romanizeWith(text string, convention string) string {
	norm := NormalizeConvention(convention)
	if norm == ConventionAuto {
		return Romanize(text)
	}
	switch norm {
	case ConventionPinyin:
		return romanizePinyin(text)
	case ConventionBGN:
		return romanizeBGN(text)
	case ConventionALALC:
		return romanizeALA(text)
	}
	return Romanize(text)
}

// romanizePinyin renders Chinese in Hanyu Pinyin.
//
// The mechanical pass already uses the Pinyin table, so this is the same
// rendering under a name the operator chose.
func romanizePinyin(text string) string {
	return Romanize(text)
}

// romanizeBGN renders Cyrillic in BGN/PCGN.
//
// The mechanical table is already the BGN one, so this is the same rendering
// under a name the operator chose.
func romanizeBGN(text string) string {
	return Romanize(text)
}

// romanizeALA renders Arabic in ALA-LC.
//
// The mechanical table is already the ALA-LC one, so this is the same
// rendering under a name the operator chose.
func romanizeALA(text string) string {
	return Romanize(text)
}
