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

// UnlabeledFenceProseRatio is the share of foreign script above which an
// unlabeled fence is prose rather than code.
//
// A fence the writer marked as code but did not name is rare, and the ones
// that carry a lot of foreign script are the model answering in that script.
// The measured shapes: a Chinese answer in a fence sits at 0.58, a Go
// program with a Chinese comment at 0.18, a Python one at 0.19. Halfway is
// far from both.
const UnlabeledFenceProseRatio = 0.40

// fencePattern matches a markdown code fence.
var fencePattern = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~")

// fenceLabelPattern matches the language a code fence names.
//
// The fence has to open a line of its own. A backtick in the middle of a
// sentence is an inline code span, and taking the first backtick in the
// text found the span instead of the fence - so a Go program that followed
// an inline `go build` was classified as prose and rendered.
//
// The label may carry a space: "visual basic" and "shell script" are names
// people write, and a pattern that stopped at the space would never reach
// them. The label ends at the newline and cannot contain a fence marker.
var fenceLabelPattern = regexp.MustCompile("(?m)^[ \t]*(?:```|~~~)[ \t]*([^\r\n`~]*)[ \t]*\r?$")

// programmingFenceLabels are the languages whose fenced blocks are code.
//
// A fence that names one of these is code: its content is meant to be run
// or copied, and a Chinese string literal in it is part of the program.
//
// The list is drawn from the languages the common syntax highlighters know -
// highlight.js, Linguist, Pygments - with the aliases people actually write
// in a fence. The ones the surveys put at the top are first: JavaScript,
// Python, TypeScript, Go, Java, C#, C, C++, Rust, Kotlin, Ruby, PHP, Shell.
//
// The order is not a ranking but it is not random either: the languages that
// appear in every survey come first, so the list reads as the set of
// languages a developer meets every day.
var programmingFenceLabels = map[string]bool{
	// The core of what every survey lists.
	"javascript": true, "js": true, "jsx": true, "mjs": true, "cjs": true, "node": true,
	"typescript": true, "ts": true, "tsx": true,
	"python": true, "py": true, "py3": true, "python3": true,
	"java": true, "kotlin": true, "kt": true, "kts": true, "scala": true,
	"c": true, "cpp": true, "c++": true, "cxx": true, "cc": true, "hpp": true, "h": true,
	"csharp": true, "c#": true, "cs": true,
	"go": true, "golang": true, "rust": true, "rs": true, "ruby": true, "rb": true,
	"php": true, "shell": true, "shell script": true, "bash": true, "bash script": true,
	"sh": true, "zsh": true, "fish": true,
	"powershell": true, "ps1": true, "pwsh": true, "posh": true,

	// The rest of the languages developers meet often.
	"swift": true, "dart": true, "elixir": true, "ex": true, "erlang": true,
	"objective c": true, "objective c++": true, "shell scripting": true,
	"assembly language": true, "go lang": true,
	"haskell": true, "hs": true, "clojure": true, "cljs": true, "fsharp": true, "fs": true,
	"visual basic": true, "vbnet": true, "vb": true, "vb.net": true, "vbs": true,
	"perl": true, "pl": true, "lua": true, "r": true, "julia": true, "jl": true,
	"matlab": true, "fortran": true, "f90": true, "cobol": true, "pascal": true,
	"delphi": true, "objectivec": true, "objective-c": true, "objc": true, "obj-c": true,
	"objc++": true, "m": true, "mm": true, "groovy": true, "gradle": true,
	"nim": true, "zig": true,
	"solidity": true, "gdscript": true, "gd": true, "ocaml": true, "racket": true,
	"rkt": true, "scheme": true, "scm": true, "elisp": true, "vim": true, "viml": true,
	"smalltalk": true, "prolog": true, "ada": true, "d": true, "batch": true, "bat": true,
	"cmd": true, "dosbatch": true,

	// Markup people write as code.
	"html": true, "htm": true, "xhtml": true, "svg": true, "xml": true,
	"css": true, "scss": true, "sass": true, "less": true, "stylus": true, "styl": true,
	"vue": true, "svelte": true, "astro": true, "handlebars": true, "hbs": true,
	"twig": true, "erb": true, "ejs": true, "pug": true, "jade": true,

	// Build, infrastructure and interface definitions.
	"dockerfile": true, "containerfile": true,
	"makefile": true, "make": true, "mk": true, "cmake": true,
	"terraform": true, "tf": true, "tfvars": true, "hcl": true,
	"proto": true, "protobuf": true, "thrift": true, "graphql": true, "gql": true,
	"avro": true, "capnp": true, "smithy": true,
	"assembly": true, "asm": true, "nasm": true, "masm": true, "x86asm": true,
	"armasm": true, "gas": true, "llvm": true,
	"verilog": true, "vhdl": true, "systemverilog": true, "sv": true,

	// Data and configuration. A program parses these, and a value in them is
	// part of what the program reads: rendering a Chinese string in a SQL
	// statement changes what the statement inserts.
	"sql": true, "mysql": true, "postgresql": true, "postgres": true, "psql": true,
	"sqlite": true, "plsql": true, "plpgsql": true, "tsql": true,
	"http": true, "https": true, "xsd": true, "xsl": true,
}

// proseFenceLabels are the labels whose fenced blocks are text or data, not
// code.
//
// A fence that names one of these holds something the reader is there to
// read, and a model answering in Chinese puts its answer in one - usually
// "```text". Leaving that unread is the whole leak.
//
// The data formats are here too, and that is deliberate: a YAML file with a
// Chinese value in it is data the reader wants to read, and a query in a
// "```sql" fence is a query someone reads before they run it. The rendering
// only touches the foreign RUNS, so the structure of the document survives;
// what changes is the language of the words in it.
var proseFenceLabels = map[string]bool{
	// The labels a model uses when it marks its own answer as text.
	"text": true, "txt": true, "plaintext": true, "plain": true, "none": true,
	"console": true, "terminal": true, "output": true, "out": true,
	"stdout": true, "stderr": true, "log": true, "logs": true, "trace": true,
	"stacktrace": true,

	// Prose formats.
	"markdown": true, "md": true, "mdx": true, "mkd": true, "mdown": true,
	"tex": true, "latex": true, "bibtex": true, "bib": true, "typst": true,
	"rst": true, "restructuredtext": true, "adoc": true, "asciidoc": true,
	"org": true, "norg": true, "textile": true, "mediawiki": true, "creole": true,
	"pod": true, "wiki": true, "changelog": true, "license": true, "notice": true,

	// Data and configuration. These are READ, not run: a value in them is
	// content the reader is there to see, and the keys and the structure
	// stay as they are.
	"yaml": true, "yml": true, "json": true, "jsonl": true, "ndjson": true,
	"toml": true, "ini": true, "cfg": true, "conf": true, "config": true,
	"properties": true, "env": true, "dotenv": true,
	"csv": true, "tsv": true, "psv": true, "table": true,
	"diff": true, "patch": true, "udiff": true,

	// A tree of a directory is read, not run.
	"tree": true, "directory": true, "dirtree": true, "filetree": true,

	// Configuration files are read by a program, and a value in them is
	// part of what the program reads.
	"editorconfig": true,
	"gitignore": true, "dockerignore": true, "gitattributes": true,
	"gitmodules": true, "npmrc": true, "nvmrc": true, "prettierrc": true,
	"eslintrc": true, "babelrc": true,


	// Diagrams.
	"mermaid": true, "plantuml": true, "puml": true, "dot": true, "graphviz": true,
	"d2": true, "regexp": true, "regex": true, "cron": true,
}

// fenceNamesProgrammingLanguage reports whether the fence names a
// programming language.
//
// A fence that names one is code whatever it holds: its content is meant to
// be run or copied, and a Chinese string literal in it is part of the
// program.
//
// A fence that names text or a data format is not code. The data formats
// count as code: a program parses them, and a Chinese value in a SQL
// statement changes what the statement inserts.
//
// A fence that names nothing the gateway knows is decided by the shape of
// the content. A program carries code punctuation and an answer does not;
// that is what tells a program whose strings are all Chinese from a Chinese
// answer, because the ratio alone cannot - a program with Chinese strings
// crosses any threshold an answer crosses.
//
// A fence that is mostly foreign script and carries no code punctuation is
// prose the writer marked as text: a model answering in Chinese puts its
// answer in such a block, and the reader cannot read it until it is
// rendered.
func fenceNamesProgrammingLanguage(text string) bool {
	// The first fence that opens a line of its own. A fence the segmenter
	// split off from its opening is not found here, and that is handled
	// below.
	m := fenceLabelPattern.FindStringSubmatch(text)
	if m == nil {
		// The block was split by the segmenter and starts inside a fence.
		// Without a label there is nothing that says "run this".
		return false
	}
	label := strings.ToLower(strings.TrimSpace(m[1]))
	// A label that names a programming language is code. A label that names
	// text is prose.
	switch {
	case programmingFenceLabels[label]:
		return true
	case proseFenceLabels[label]:
		return false
	}
	// A label the gateway does not know. It is far more often a writer's own
	// word than a language, and an unknown label is prose: the safe
	// direction is the one that renders a block nobody can read.
	if label != "" {
		return false
	}
	// No label at all. A program carries code punctuation - a brace, a
	// semicolon, a keyword - and an answer does not. That is the signal
	// that tells a program with Chinese strings from a Chinese answer: the
	// ratio alone cannot, because a program whose strings are all Chinese
	// crosses any threshold an answer crosses.
	if codeSyntaxPattern.MatchString(text) {
		return true
	}
	// No code punctuation and no label. The share of foreign script
	// decides: a fence that is mostly foreign script is prose the writer
	// marked as text.
	return NonLatinRatio(text) < UnlabeledFenceProseRatio
}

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

	// A fenced code block is code whatever else it contains - unless the
	// fence names a language that is not a programming language.
	//
	// A model asked a question in Chinese answers in Chinese, and it puts the
	// answer in a "```text" block. That block is prose the reader has to be
	// able to read, not code anyone will run. Rendering it is the whole point
	// of the adapter; leaving it alone hands the reader a paragraph they
	// cannot read.
	//
	// A fence that names a programming language is code, even when it carries
	// Chinese: the string literals in a program are part of the program, and
	// changing one changes what the program does.
	if fencePattern.MatchString(text) {
		if !fenceNamesProgrammingLanguage(text) {
			return KindProse
		}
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
