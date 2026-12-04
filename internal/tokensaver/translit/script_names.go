package translit

import "strings"

// The script names.
//
// A script is the unit the detector reports and the unit the romanizer
// dispatches on. The names are what the log line and the disclaimer show, so
// they say the writing system rather than the language: a Chinese sentence is
// in the Han script whatever language it is written in.

// Script names a writing system. It is the unit the detector reports, and the
// unit the romanizer dispatches on.
type Script uint8

const (
	// ScriptUnknown is text with no letters from any script this package
	// knows about — Latin prose, digits, punctuation, emoji.
	ScriptUnknown Script = iota
	// ScriptHan is Chinese (Han ideographs).
	ScriptHan
	// ScriptHiragana is Japanese kana.
	ScriptHiragana
	// ScriptKatakana is Japanese katakana.
	ScriptKatakana
	// ScriptHangul is Korean hangul.
	ScriptHangul
	// ScriptCyrillic is Russian and the other Cyrillic languages.
	ScriptCyrillic
	// ScriptArabic is Arabic, Persian, Urdu.
	ScriptArabic
	// ScriptHebrew is Hebrew.
	ScriptHebrew
	// ScriptGreek is Greek.
	ScriptGreek
	// ScriptDevanagari is Hindi, Marathi, Nepali, Sanskrit.
	ScriptDevanagari
	// ScriptThai is Thai.
	ScriptThai
	// ScriptGeorgian is Georgian.
	ScriptGeorgian
	// ScriptArmenian is Armenian.
	ScriptArmenian
	// ScriptThaana is Divehi.
	ScriptThaana
	// ScriptNKo is N'Ko.
	ScriptNKo
	// ScriptBengali is Bengali.
	ScriptBengali
	// ScriptGurmukhi is Punjabi.
	ScriptGurmukhi
	// ScriptGujarati is Gujarati.
	ScriptGujarati
	// ScriptOriya is Odia.
	ScriptOriya
	// ScriptTamil is Tamil.
	ScriptTamil
	// ScriptTelugu is Telugu.
	ScriptTelugu
	// ScriptKannada is Kannada.
	ScriptKannada
	// ScriptMalayalam is Malayalam.
	ScriptMalayalam
	// ScriptSinhala is Sinhala.
	ScriptSinhala
	// ScriptLao is Lao.
	ScriptLao
	// ScriptTibetan is Tibetan.
	ScriptTibetan
	// ScriptMyanmar is Burmese.
	ScriptMyanmar
	// ScriptYi is Yi.
	ScriptYi
)

// String names the script for logs and the disclaimer.
func (s Script) String() string {
	switch s {
	case ScriptHan:
		return "Han"
	case ScriptHiragana:
		return "Hiragana"
	case ScriptKatakana:
		return "Katakana"
	case ScriptHangul:
		return "Hangul"
	case ScriptCyrillic:
		return "Cyrillic"
	case ScriptArabic:
		return "Arabic"
	case ScriptHebrew:
		return "Hebrew"
	case ScriptGreek:
		return "Greek"
	case ScriptDevanagari:
		return "Devanagari"
	case ScriptThai:
		return "Thai"
	case ScriptGeorgian:
		return "Georgian"
	case ScriptArmenian:
		return "Armenian"
	case ScriptThaana:
		return "Thaana"
	case ScriptNKo:
		return "NKo"
	case ScriptBengali:
		return "Bengali"
	case ScriptGurmukhi:
		return "Gurmukhi"
	case ScriptGujarati:
		return "Gujarati"
	case ScriptOriya:
		return "Oriya"
	case ScriptTamil:
		return "Tamil"
	case ScriptTelugu:
		return "Telugu"
	case ScriptKannada:
		return "Kannada"
	case ScriptMalayalam:
		return "Malayalam"
	case ScriptSinhala:
		return "Sinhala"
	case ScriptLao:
		return "Lao"
	case ScriptTibetan:
		return "Tibetan"
	case ScriptMyanmar:
		return "Myanmar"
	case ScriptYi:
		return "Yi"
	default:
		return "unknown"
	}
}

// ScriptNames names the scripts in a slice, for a log line or a disclaimer.
func ScriptNames(scripts []Script) string {
	if len(scripts) == 0 {
		return ""
	}
	names := make([]string, 0, len(scripts))
	for _, s := range scripts {
		names = append(names, s.String())
	}
	return strings.Join(names, "/")
}
