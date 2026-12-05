package translit

import (
	"regexp"
	"strings"
	"unicode"
)

// Kind is what a block of text IS, which decides whether it may be
// romanized at all.
//
// Translating (or romanizing) a code identifier, a file path, a log line or a
// JSON blob destroys it: `internal/handlers/chat/chat.go` becomes words, and a
// stack trace becomes prose. Only prose is eligible, so the classifier has to
// tell prose from everything else BEFORE any model is consulted.
type Kind uint8

const (
	// KindProse is natural language. The default, and the only kind that is
	// romanized.
	KindProse Kind = iota
	// KindCode is source code or a fenced code block.
	KindCode
	// KindIdentifier is an identifier, path, URL or file name.
	KindIdentifier
	// KindLog is a log line or a stack trace.
	KindLog
	// KindStructured is structured data: JSON, YAML, XML, key=value.
	KindStructured
)

// String names the kind for logs and for the model instruction.
func (k Kind) String() string {
	switch k {
	case KindCode:
		return "code"
	case KindIdentifier:
		return "identifier"
	case KindLog:
		return "log"
	case KindStructured:
		return "structured data"
	default:
		return "prose"
	}
}

// Translatable reports whether a kind of text may be romanized.
func (k Kind) Translatable() bool { return k == KindProse }

// MayBeRendered reports whether a segment of this kind may be romanized when
// it carries letters from a script the reader cannot read.
//
// The rule is the same for every kind: a code block, an identifier, a log
// line and structured data are left untouched, because their bytes are
// meaningful and a rendering would break them. But when such a segment
// carries a letter from a script the reader cannot read at all, leaving it
// alone means handing the reader a character they cannot read - and the
// whole point of the adapter is that no such character reaches the client.
//
// So the answer is yes, with one exception: code stays byte for byte. Code
// is the one thing a reader may be expected to read as it is, and a
// rendering would break it.
//
// An identifier in a Latin script is untouched: the reader can read it, and
// changing it would break whatever refers to it. The rendering of a
// segment that does carry foreign letters only touches the foreign runs;
// the Latin bytes around them are copied through unchanged, so an
// identifier like `HTTP/WebSocket` keeps its shape.
func (k Kind) MayBeRendered(text string) bool {
	if k == KindProse {
		return true
	}
	if k == KindCode {
		return false
	}
	return ContainsTranslatable(text)
}

// The classifier's signals. They are all local heuristics: no model call, so
// detection and classification cost zero tokens.

// logLevelPattern matches a log level at the start of a line.
//
// The level is written in capitals by every log format worth the name, and
// the capitals are what keeps the pattern from firing on prose that happens
// to say "error".
var logLevelPattern = regexp.MustCompile(
	`(?m)^\s*[\[\(]?\s*(?:TRACE|DEBUG|INFO|INFORMATION|WARN|WARNING|ERROR|ERR|FATAL|PANIC|EXCEPTION|CRITICAL|NOTICE)\b`)

// logTimestampPattern matches the timestamp a log line starts with.
var logTimestampPattern = regexp.MustCompile(
	`(?m)^\s*[\[\(]?\d{4}[-/]\d{2}[-/]\d{2}(?:[ T]\d{2}:\d{2}(?::\d{2})?(?:[.,]\d+)?)?`)

// stackTracePattern matches a stack frame line.
var stackTracePattern = regexp.MustCompile(
	`(?m)^\s*(?:at\s+[\w$.<>]+\(|[A-Za-z_][\w$]*(?:\.[A-Za-z_][\w$]*)+(?::\d+)?(?:\s|$))|[\w$.]+\.[A-Za-z_]\w*\(.*\)|^\s*File\s+"[^"]+",\s*line\s+\d+`)

// jsonLikePattern matches a JSON document or a JSON fragment.
var jsonLikePattern = regexp.MustCompile(`^\s*[[{]`)

// yamlKeyPattern matches a YAML mapping line.
var yamlKeyPattern = regexp.MustCompile(`(?m)^\s*[\w.-]+\s*:\s`)

// xmlTagPattern matches an XML element.
var xmlTagPattern = regexp.MustCompile(`<\/?[A-Za-z][\w:.-]*(?:\s[^>]*)?\/?>`)

// keyValuePattern matches a key=value pair, the shape of an env line, a flag,
// or a log field.
var keyValuePattern = regexp.MustCompile(`(?m)^\s*[\w.-]+\s*=\s*\S`)

// pathLikePattern matches a path, a URL, or a dotted file name.
var pathLikePattern = regexp.MustCompile(
	`(?i)(?:[a-z][a-z0-9+.-]*://\S+)|(?:(?:\.{0,2}/)?(?:[\w.-]+/)+[\w.-]+)|(?:\b[\w-]+\.(?:go|py|js|ts|tsx|jsx|json|yaml|yml|toml|md|txt|sh|rs|java|c|h|cpp|rb|php|html|css|sql|log)\b)`)

// camelCasePattern matches a camelCase or PascalCase token.
var camelCasePattern = regexp.MustCompile(`\b[a-z]+[A-Z][A-Za-z0-9]*\b|\b[A-Z][a-z]+[A-Z][A-Za-z0-9]*\b`)

// snakeCasePattern matches a snake_case or kebab-case token.
var snakeCasePattern = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b|\b[a-z][a-z0-9]*(?:-[a-z0-9]+)+\b`)

// codeSyntaxPattern matches punctuation that only appears in code: braces,
// semicolons, arrows, angle-bracket generics, and the keywords that sit in
// source rather than in prose.
var codeSyntaxPattern = regexp.MustCompile(
	`[{};]|=>|::|->|\b(?:func|var|const|return|import|package|struct|interface|def|class|public|private|protected|static|void|elif|async|await|function|typedef|impl|fn|let|mut|pub|fn)\b`)

// fencePattern matches a markdown code fence.
var fencePattern = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")

// proseWordPattern matches a word that looks like natural language: a run of
// Latin letters with ordinary word lengths and no code punctuation inside.
var proseWordPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z'’-]*$`)

// proseTextPattern matches a run of letters in ANY script.
//
// The classifier has to recognise prose in the script it is about to
// transliterate: a Chinese sentence has no spaces and no Latin letters, so a
// Latin-only word pattern would call it not-prose and the segment would be
// skipped — which is exactly the case the feature exists for.
var proseTextPattern = regexp.MustCompile(`^[^\s\p{P}\p{S}\p{N}]+$`)

// Classify decides what a block of text is.
//
// The order matters: the most specific structural signals are checked first,
// because a JSON document that happens to contain a path-like string is still
// structured data. Prose is the fallback — a block that trips no structural
// signal is prose, which is the right default because prose is the only kind
// that may be romanized and a false "code" verdict would silently skip text
// the user wanted converted.
//
// The classifier is intentionally conservative about CODE and generous about
// PROSE. A missed code block would be romanized and mangled; a mislabelled
// prose paragraph would be skipped and left in its original script, which the
// user sees as "the feature did not fire here" rather than "the feature
// destroyed my code".
func Classify(text string) Kind {
	if strings.TrimSpace(text) == "" {
		return KindProse
	}

	// A fenced code block is code whatever else it contains.
	if fencePattern.MatchString(text) {
		return KindCode
	}

	// Structured data. A document that OPENS with a bracket is JSON; a YAML
	// or XML document shows its shape in its own lines.
	if jsonLikePattern.MatchString(text) {
		return KindStructured
	}
	if xmlTagPattern.MatchString(text) {
		return KindStructured
	}
	if yamlKeyPattern.MatchString(text) && !looksLikeProse(text) {
		return KindStructured
	}
	// A block that is nothing but key=value lines is structured data.
	if keyValuePattern.MatchString(text) && !looksLikeProse(text) {
		return KindStructured
	}

	// A log line or a stack trace.
	//
	// The level and the timestamp are the signals, and both are structural:
	// a log line starts with a capitalised level or a date, and prose does
	// not. That is what keeps "the error was fixed" prose from reading as a
	// log line.
	if logLevelPattern.MatchString(text) || logTimestampPattern.MatchString(text) {
		return KindLog
	}
	if stackTracePattern.MatchString(text) && !looksLikeProse(text) {
		return KindLog
	}

	// A block that is mostly paths, URLs or dotted identifiers is an
	// identifier block, not prose. Prose mentioning one file name is still
	// prose, so the ratio decides.
	if pathLikePattern.MatchString(text) && !looksLikeProse(text) {
		return KindIdentifier
	}

	// Code. The syntax punctuation is the signal, and prose rarely carries
	// braces or semicolons while code almost always does.
	if codeSyntaxPattern.MatchString(text) && !looksLikeProse(text) {
		return KindCode
	}
	if camelCasePattern.MatchString(text) && snakeCasePattern.MatchString(text) && !looksLikeProse(text) {
		return KindIdentifier
	}

	return KindProse
}

// looksLikeProse reports whether a block reads like natural language.
//
// The signal is word shape: a prose block is mostly runs of ordinary letters
// separated by spaces, and its lines end with punctuation rather than code
// punctuation. The ratio is what keeps "the file `internal/a.go` failed" prose
// while "internal/a.go:42: error" is a log line.
func looksLikeProse(text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	words := 0
	for _, f := range fields {
		f = strings.Trim(f, ".,!?;:()[]\"'`*-_")
		if f == "" {
			continue
		}
		if proseWordPattern.MatchString(f) || proseTextPattern.MatchString(f) {
			words++
			continue
		}
		// A word written in a script that is not Latin. The word may mix
		// scripts and it may end in its own script's punctuation: the Chinese
		// ideographic comma and full stop are Unicode punctuation, and the
		// trim above only removes the ASCII ones.
		//
		// The test is whether the field carries a foreign LETTER anywhere in
		// it, not whether it starts with one. A Chinese field often starts
		// with a Latin acronym - "NAT、代理网关、协议转换器" - and a rule that
		// only looked at the first character would miss it, and the field
		// would not count towards the ratio.
		//
		// Without this, a Chinese paragraph was counted as having no words at
		// all, the ratio fell below the threshold, and the paragraph read as
		// an identifier: one path-like token in it was enough to have the
		// whole paragraph skipped, and the Chinese in it reached the client.
		if hasForeignLetters(f) {
			words++
		}
	}
	// Short fragments (a command line, a single path) are never prose.
	if len(fields) < 4 {
		// A script that does not space its words has one field for a whole
		// sentence, so the field count cannot decide it. A run of letters that
		// carries no code punctuation is prose whatever its length.
		return proseTextPattern.MatchString(strings.TrimSpace(text)) &&
			!codeSyntaxPattern.MatchString(text) && !pathLikePattern.MatchString(text)
	}
	return float64(words)/float64(len(fields)) >= 0.6
}

// hasForeignLetters reports whether a text carries a LETTER from a script
// that is not Latin.
//
// A field that merely carries foreign PUNCTUATION is not a word in that
// script. The CJK punctuation is translatable - a Chinese comma that
// slipped into an Indonesian sentence has to become a comma - but it is
// still punctuation, and a field that holds nothing but punctuation is not
// a word.
func hasForeignLetters(text string) bool {
	for _, r := range text {
		if r < 0x80 {
			continue
		}
		if scriptOf(r) == ScriptUnknown {
			continue
		}
		if unicode.Is(unicode.Punct, r) || unicode.Is(unicode.Space, r) {
			continue
		}
		return true
	}
	return false
}
