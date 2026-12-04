package translit

// The romanization tables.
//
// One table per script, each holding the conventional Latin rendering of that
// script's letters. They live apart from the romanizer so the romanizer reads
// as the algorithm it is, and so a script's table can be corrected without
// touching the logic that uses it.
//
// Every table is DATA, not logic: adding a script is a table here, never a
// branch in the romanizer.

// kanaRomanization maps the katakana and hiragana that have a conventional
// Latin rendering. The table covers the syllabary used in loanwords and
// technical terms; a kana outside it keeps a per-syllable fallback below.
var kanaRomanization = map[rune]string{
	'ア': "a", 'イ': "i", 'ウ': "u", 'エ': "e", 'オ': "o",
	'カ': "ka", 'キ': "ki", 'ク': "ku", 'ケ': "ke", 'コ': "ko",
	'ガ': "ga", 'ギ': "gi", 'グ': "gu", 'ゲ': "ge", 'ゴ': "go",
	'サ': "sa", 'シ': "shi", 'ス': "su", 'セ': "se", 'ソ': "so",
	'ザ': "za", 'ジ': "ji", 'ズ': "zu", 'ゼ': "ze", 'ゾ': "zo",
	'タ': "ta", 'チ': "chi", 'ツ': "tsu", 'テ': "te", 'ト': "to",
	'ダ': "da", 'ヂ': "ji", 'ヅ': "zu", 'デ': "de", 'ド': "do",
	'ナ': "na", 'ニ': "ni", 'ヌ': "nu", 'ネ': "ne", 'ノ': "no",
	'ハ': "ha", 'ヒ': "hi", 'フ': "fu", 'ヘ': "he", 'ホ': "ho",
	'バ': "ba", 'ビ': "bi", 'ブ': "bu", 'ベ': "be", 'ボ': "bo",
	'パ': "pa", 'ピ': "pi", 'プ': "pu", 'ペ': "pe", 'ポ': "po",
	'マ': "ma", 'ミ': "mi", 'ム': "mu", 'メ': "me", 'モ': "mo",
	'ヤ': "ya", 'ユ': "yu", 'ヨ': "yo",
	'ラ': "ra", 'リ': "ri", 'ル': "ru", 'レ': "re", 'ロ': "ro",
	'ワ': "wa", 'ヰ': "i", 'ヱ': "e", 'ヲ': "o", 'ン': "n",
	'あ': "a", 'い': "i", 'う': "u", 'え': "e", 'お': "o",
	'か': "ka", 'き': "ki", 'く': "ku", 'け': "ke", 'こ': "ko",
	'が': "ga", 'ぎ': "gi", 'ぐ': "gu", 'げ': "ge", 'ご': "go",
	'さ': "sa", 'し': "shi", 'す': "su", 'せ': "se", 'そ': "so",
	'ざ': "za", 'じ': "ji", 'ず': "zu", 'ぜ': "ze", 'ぞ': "zo",
	'た': "ta", 'ち': "chi", 'つ': "tsu", 'て': "te", 'と': "to",
	'だ': "da", 'ぢ': "ji", 'づ': "zu", 'で': "de", 'ど': "do",
	'な': "na", 'に': "ni", 'ぬ': "nu", 'ね': "ne", 'の': "no",
	'は': "ha", 'ひ': "hi", 'ふ': "fu", 'へ': "he", 'ほ': "ho",
	'ば': "ba", 'び': "bi", 'ぶ': "bu", 'べ': "be", 'ぼ': "bo",
	'ぱ': "pa", 'ぴ': "pi", 'ぷ': "pu", 'ぺ': "pe", 'ぽ': "po",
	'ま': "ma", 'み': "mi", 'む': "mu", 'め': "me", 'も': "mo",
	'や': "ya", 'ゆ': "yu", 'よ': "yo",
	'ら': "ra", 'り': "ri", 'る': "ru", 'れ': "re", 'ろ': "ro",
	'わ': "wa", 'を': "wo", 'ん': "n",
	// The small kana are their own code points, not small versions of the
	// full-size ones, so the table carries them separately. The small tsu
	// doubles the next consonant instead of carrying a sound of its own.
	'っ': "", 'ゃ': "ya", 'ゅ': "yu", 'ょ': "yo",
	'ぁ': "a", 'ぃ': "i", 'ぅ': "u", 'ぇ': "e", 'ぉ': "o",
	'ゔ': "vu", 'ヴ': "vu",
	'ァ': "a", 'ィ': "i", 'ゥ': "u", 'ェ': "e", 'ォ': "o",
	'ャ': "ya", 'ュ': "yu", 'ョ': "yo", 'ッ': "",
	'ヮ': "wa",
}

// hangulRomanization converts a Hangul syllable to its Revised Romanization.
//
// Hangul syllables are algorithmic: the jamo are packed into one code point, so
// the reading is computed rather than looked up. The initial consonant and the
// final consonant follow the standard RR table; the vowel is the middle jamo
// minus an offset.
func hangulRomanization(r rune) (string, bool) {
	if r < 0xAC00 || r > 0xD7A3 {
		return "", false
	}
	idx := int(r - 0xAC00)
	initial := hangulInitials[idx/588]
	medial := hangulMedials[(idx%588)/28]
	final := hangulFinals[idx%28]
	if initial == "" && medial == "" {
		return "", false
	}
	return initial + medial + final, true
}

var (
	hangulInitials = []string{"g", "kk", "n", "d", "tt", "r", "m", "b", "pp", "s", "ss", "", "j", "jj", "ch", "k", "t", "p", "h"}
	hangulMedials  = []string{"a", "ae", "ya", "yae", "eo", "e", "yeo", "ye", "o", "wa", "wae", "oe", "yo", "u", "wo", "we", "wi", "yu", "eu", "yi", "i"}
	hangulFinals   = []string{"", "g", "gg", "gs", "n", "nj", "nh", "d", "l", "lg", "lm", "lb", "ls", "lt", "lp", "lh", "m", "b", "bs", "s", "ss", "ng", "j", "c", "k", "t", "p", "h"}
)

// cyrillicRomanization is the BGN/PCGN-style Russian romanization.
//
// The digraphs (ж, ч, ш, щ) get their conventional two-letter forms because a
// reader recognises "sh" and not "s"; ё keeps its own letter because the
// distinction from е is real in Russian.
var cyrillicTable = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo",
	'ж': "zh", 'з': "z", 'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m",
	'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u",
	'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch",
	'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
	// Ukrainian and Belarusian letters that have no Russian counterpart.
	'і': "i", 'ї': "yi", 'є': "ye", 'ґ': "g", 'ў': "w",
	// The capital letters. A sentence starts with one, so a table without
	// them left the first word of every Russian sentence in Cyrillic.
	'А': "A", 'Б': "B", 'В': "V", 'Г': "G", 'Д': "D", 'Е': "E", 'Ё': "Yo",
	'Ж': "Zh", 'З': "Z", 'И': "I", 'Й': "Y", 'К': "K", 'Л': "L", 'М': "M",
	'Н': "N", 'О': "O", 'П': "P", 'Р': "R", 'С': "S", 'Т': "T", 'У': "U",
	'Ф': "F", 'Х': "Kh", 'Ц': "Ts", 'Ч': "Ch", 'Ш': "Sh", 'Щ': "Shch",
	'Ъ': "", 'Ы': "Y", 'Ь': "", 'Э': "E", 'Ю': "Yu", 'Я': "Ya",
	'І': "I", 'Ї': "Yi", 'Є': "Ye", 'Ґ': "G", 'Ў': "W",
}

// arabicRomanization is the ALA-LC rendering of the Arabic letters.
//
// The letters that carry no sound in isolation (alef, waw, yeh) are rendered
// so a reader can see the word's shape; the long vowels are written as the
// long vowel they represent, which is what the ALA-LC table prescribes.
var arabicTable = map[rune]string{
	'ا': "a", 'ب': "b", 'ت': "t", 'ث': "th", 'ج': "j", 'ح': "h", 'خ': "kh",
	'د': "d", 'ذ': "dh", 'ر': "r", 'ز': "z", 'س': "s", 'ش': "sh", 'ص': "s",
	'ض': "d", 'ط': "t", 'ظ': "z", 'ع': "'", 'غ': "gh", 'ف': "f", 'ق': "q",
	'ك': "k", 'ل': "l", 'م': "m", 'ن': "n", 'ه': "h", 'و': "w", 'ي': "y",
	'ى': "a", 'ة': "h", 'ء': "'", 'أ': "a", 'إ': "i", 'آ': "a", 'ؤ': "'",
	'ئ': "'", 'ٱ': "a",
}

// arabicCarrier is the vowel Arabic leaves unwritten.
//
// Arabic spells only the consonants and the long vowels: "مرحبا" is written
// m-r-h-b-a, and the short vowels between them are not in the text at all.
// A per-letter romanization yields "mrhba", which is not how the word is
// pronounced.
//
// The carrier is inserted after a consonant that is followed by another
// consonant, because that is where Arabic leaves a short vowel. Which short
// vowel it is cannot be recovered from the spelling, so the conventional one
// is used. This is a documented approximation, not an exact romanization:
// Arabic short vowels are simply not present in the text.
//
// The letters that never take a carrier are the ones Arabic writes a vowel
// AFTER: the alef, the waw and the yeh carry their own long vowel, and the
// ra and the teh marbuta do not take one.
const arabicCarrier = "a"

// arabicVowelCarriers are the letters that stand for a long vowel and need
// no carrier of their own.
var arabicVowelCarriers = map[rune]bool{
	'ا': true, 'أ': true, 'إ': true, 'آ': true, 'ٱ': true, 'و': true, 'ي': true, 'ى': true,
}

// arabicConsonants are the letters that take a carrier vowel after them.
//
// The ra and the teh marbuta are excluded: Arabic writes a vowel after the ra
// and after the teh marbuta rather than before them, so a carrier there would
// double the vowel.
var arabicConsonants = map[rune]bool{
	'ب': true, 'ت': true, 'ث': true, 'ج': true, 'ح': true, 'خ': true, 'د': true,
	'ذ': true, 'ز': true, 'س': true, 'ش': true, 'ص': true, 'ض': true,
	'ط': true, 'ظ': true, 'ع': true, 'غ': true, 'ف': true, 'ق': true, 'ك': true,
	'ل': true, 'م': true, 'ن': true, 'ه': true,
}

// greekDiacriticBase maps an accented Greek vowel onto the plain vowel it
// is written on.
//
// Greek puts its stress mark on the vowel, which makes the accented form a
// separate code point. A table of only the plain letters leaves the accented
// ones unromanized, and "Ελλάδα" comes out as "Ellάda" with the Greek still
// in it - the one thing the transliteration is supposed to remove.
//
// The stress itself is dropped: the romanization carries the sound, and the
// accent mark is a pronunciation hint a reader does not need to recognise
// the word.
var greekDiacriticBase = map[rune]rune{
	'ά': 'α', 'έ': 'ε', 'ή': 'η', 'ί': 'ι', 'ό': 'ο', 'ύ': 'υ', 'ώ': 'ω',
	'Ά': 'Α', 'Έ': 'Ε', 'Ή': 'Η', 'Ί': 'Ι', 'Ό': 'Ο', 'Ύ': 'Υ', 'Ώ': 'Ω',
	'ΐ': 'ι', 'ΰ': 'υ', // the two diaereses fold onto the plain vowel
	'ᾶ': 'α', 'ῆ': 'η', 'ῖ': 'ι', 'ῦ': 'υ', 'ῶ': 'ω', // the polytonic long vowels
}
