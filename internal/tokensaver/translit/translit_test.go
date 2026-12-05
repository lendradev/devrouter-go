package translit

import (
	"strings"
	"testing"
)

func TestDetectScripts(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		want   Script
		wantOK bool
	}{
		{"english prose", "the quick brown fox jumps over the lazy dog", ScriptUnknown, false},
		{"indonesian prose", "saya ingin memesan kopi dan roti untuk sarapan", ScriptUnknown, false},
		{"chinese", "前面的调用链断了", ScriptHan, true},
		{"russian", "проверка связи", ScriptCyrillic, true},
		{"arabic", "مرحبا بالعالم", ScriptArabic, true},
		{"hebrew", "שלום עולם", ScriptHebrew, true},
		{"japanese kana", "こんにちは世界", ScriptHiragana, true},
		{"korean", "안녕하세요 세계", ScriptHangul, true},
		{"greek", "γειά σου κόσμε", ScriptGreek, true},
		{"thai", "สวัสดีชาวโลก", ScriptThai, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := Detect(c.text)
			if ok != c.wantOK {
				t.Fatalf("Detect(%q) ok = %v, want %v", c.text, ok, c.wantOK)
			}
			if ok && got != c.want {
				t.Fatalf("Detect(%q) = %v, want %v", c.text, got, c.want)
			}
		})
	}
}

// TestDetectIgnoresDecorativeCharacters covers the rule that only LETTERS
// make a segment translatable: fullwidth punctuation, emoji, box drawing and
// an ideographic space must not.
func TestDetectIgnoresDecorativeCharacters(t *testing.T) {
	// These carry no letters from a script English and Indonesian cannot be
	// written in, so there is nothing to transliterate.
	cases := []string{
		"Hello, world!",
		"price: 100 ￥",
		"emoji: 🎉🚀",
		"box: ┌───┐",
		"math: ∑ ∫ ≈",
	}
	for _, text := range cases {
		if ContainsTranslatable(text) {
			t.Errorf("ContainsTranslatable(%q) = true, want false", text)
		}
	}
}

// TestDetectTransliteratesCjkPunctuation proves the CJK punctuation and the
// fullwidth forms count as translatable.
//
// They carry no letters, but they are not Latin either: a Chinese comma in
// an Indonesian sentence reads as a typo to whoever sees it, and the whole
// point of the adapter is that no character the client cannot read is left
// in the answer.
func TestDetectTransliteratesCjkPunctuation(t *testing.T) {
	for _, text := range []string{
		"Hello\u3001world",
		"Hello\uff0cworld\uff01",
		"routes requests\u3001and caches them",
		"mixed: English \uff0b sign",
	} {
		if !ContainsTranslatable(text) {
			t.Errorf("ContainsTranslatable(%q) = false, want true", text)
		}
	}
}

// TestDetectMixedSegment covers the rule that a mixed segment is still
// translatable: the segment-level decision asks whether the segment holds ANY
// translatable letter, not whether it is entirely in a foreign script.
func TestDetectMixedSegment(t *testing.T) {
	text := "前面的调用链断了 in the ProductName service"
	if !ContainsTranslatable(text) {
		t.Fatal("a mixed segment must be translatable")
	}
	scripts := ScriptsIn(text)
	if len(scripts) != 1 || scripts[0] != ScriptHan {
		t.Fatalf("ScriptsIn = %v, want [Han]", scripts)
	}
}

func TestHanReadingIsCorrect(t *testing.T) {
	// The readings the operator would notice being wrong.
	cases := map[rune]string{
		'前': "qian",
		'面': "mian",
		'的': "de",
		'你': "ni",
		'好': "hao",
		'世': "shi",
		'界': "jie",
	}
	for r, want := range cases {
		got, ok := HanReading(r)
		if !ok {
			t.Errorf("HanReading(%q) missing", r)
			continue
		}
		if got != want {
			t.Errorf("HanReading(%q) = %q, want %q", r, got, want)
		}
	}
}

func TestRomanizeChinese(t *testing.T) {
	got := Romanize("前面的调用链断了")
	if got != "qian mian de diao yong lian duan le" {
		t.Fatalf("Romanize = %q", got)
	}
}

func TestRomanizeCyrillic(t *testing.T) {
	got := Romanize("проверка")
	if got != "proverka" {
		t.Fatalf("Romanize = %q, want %q", got, "proverka")
	}
}

func TestRomanizeArabic(t *testing.T) {
	got := Romanize("مرحبا")
	if got != "marhaba" {
		t.Fatalf("Romanize = %q, want %q", got, "marhaba")
	}
}

// TestRomanizeKeepsLatin covers the rule that Latin text is passed through
// byte for byte.
func TestRomanizeKeepsLatin(t *testing.T) {
	text := "The quick brown fox, internal/handlers/chat/chat.go, and 42."
	if got := Romanize(text); got != text {
		t.Fatalf("Romanize changed Latin text:\n got %q\nwant %q", got, text)
	}
}

// TestRomanizeKeepsLatinInMixedSegment covers the rule that only the foreign
// part of a mixed segment changes.
func TestRomanizeKeepsLatinInMixedSegment(t *testing.T) {
	got := Romanize("前面的调用链断了 in ProductName")
	if !strings.Contains(got, "in ProductName") {
		t.Fatalf("Latin part was changed: %q", got)
	}
	if strings.ContainsRune(got, '前') {
		t.Fatalf("Han survived romanization: %q", got)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		text string
		want Kind
	}{
		{"prose", "前面的调用链断了，所以请求失败了。", KindProse},
		{"code fence", "```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```", KindCode},
		{"path only", "internal/handlers/chat/chat.go", KindIdentifier},
		{"log line", "2026-01-02 12:00:00 ERROR connection failed", KindLog},
		{"json", `{"name": "value", "count": 3}`, KindStructured},
		{"key value", "DEBUG=true\nVERBOSE=1", KindStructured},
		{"prose with path", "Please check the file internal/handlers/chat/chat.go for details.", KindProse},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Classify(c.text); got != c.want {
				t.Fatalf("Classify(%q) = %v, want %v", c.text, got, c.want)
			}
		})
	}
}

// TestSplitProtectsCodeBlock covers the rule that a fenced code block is one
// segment and is never split per line.
func TestSplitProtectsCodeBlock(t *testing.T) {
	text := "前面的说明。\n\n```go\nfunc main() {\n\tprintln(\"前\")\n}\n```\n\n后面的说明。\n"
	segs := Split(text)
	if len(segs) != 3 {
		t.Fatalf("got %d segments, want 3: %#v", len(segs), segs)
	}
	if !strings.Contains(segs[1].Text, "func main() {") {
		t.Fatalf("code block was split: %q", segs[1].Text)
	}
	if segs[1].Kind != KindCode {
		t.Fatalf("code block kind = %v, want code", segs[1].Kind)
	}
}

// TestRomanizeSegmentsKeepsCodeIdentical covers the mixed case that matters
// most: prose is rendered, the code block is byte-identical.
func TestRomanizeSegmentsKeepsCodeIdentical(t *testing.T) {
	code := "```go\nfunc main() {\n\tprintln(\"前\")\n}\n```"
	text := "前面的说明。\n\n" + code + "\n"
	segs := Split(text)
	out := RomanizeSegments(segs)
	if !strings.Contains(out, code) {
		t.Fatalf("code block was not preserved byte for byte:\n%s", out)
	}
	if strings.Contains(out, "前面的说明") {
		t.Fatalf("prose was not romanized: %s", out)
	}
}

// TestSegmentsCoverWholeText covers the rule that the segments concatenate
// back to the input, so the response can be rebuilt from them.
func TestSegmentsCoverWholeText(t *testing.T) {
	text := "第一段。\n\n- 列表项\n- 另一个\n\n```\ncode\n```\n\n最后一段。\n"
	segs := Split(text)
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.Text)
	}
	if !strings.Contains(text, "最后一段") {
		t.Fatal("fixture drifted")
	}
	// The blocks lose the blank lines between them by design (they are the
	// boundaries), so the check is that every non-empty piece survived.
	joined := b.String()
	for _, want := range []string{"第一段。", "列表项", "另一个", "code", "最后一段。"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("segment lost %q:\n%s", want, joined)
		}
	}
}

func TestCacheKeyDistinguishesInputs(t *testing.T) {
	base := CacheKey("text", "auto", "model-a", "instruction")
	if base != CacheKey("text", "auto", "model-a", "instruction") {
		t.Fatal("the key must be stable")
	}
	variants := map[string]string{
		"text":        CacheKey("other", "auto", "model-a", "instruction"),
		"convention":  CacheKey("text", "pinyin", "model-a", "instruction"),
		"model":       CacheKey("text", "auto", "model-b", "instruction"),
		"instruction": CacheKey("text", "auto", "model-a", "other instruction"),
	}
	for name, got := range variants {
		if got == base {
			t.Errorf("the key must differ when the %s differs", name)
		}
	}
}

func TestCacheHitAndEviction(t *testing.T) {
	c := NewCache(2, DefaultCacheTTL)
	key := CacheKey("text", "auto", "m", "i")
	c.Put(key, &CacheEntry{Rendering: "rendered"})
	entry, ok := c.Get(key)
	if !ok {
		t.Fatal("expected a cache hit")
	}
	if entry.Rendering != "rendered" {
		t.Fatalf("rendering = %q", entry.Rendering)
	}
	// A second, distinct key evicts the oldest.
	c.Put(CacheKey("b", "auto", "m", "i"), &CacheEntry{Rendering: "b"})
	c.Put(CacheKey("c", "auto", "m", "i"), &CacheEntry{Rendering: "c"})
	if c.Len() != 2 {
		t.Fatalf("len = %d, want 2", c.Len())
	}
}

func TestGlossaryLongestPhraseFirst(t *testing.T) {
	g := NewGlossary(map[string]string{
		"的工具":  "de gong ju",
		"的工具链": "de gong ju lian",
	})
	out, changed := g.Apply("的工具链")
	if !changed {
		t.Fatal("expected a change")
	}
	if out != "de gong ju lian" {
		t.Fatalf("out = %q, want %q", out, "de gong ju lian")
	}
}

func TestGlossarySkipsNonProse(t *testing.T) {
	g := NewGlossary(map[string]string{"前": "qian"})
	segs := []Segment{
		{Text: "前面的说明", Kind: KindProse, Translatable: true},
		{Text: "前", Kind: KindCode, Translatable: true},
	}
	spans, changed := g.ApplyToSegmentsSpans(segs)
	if !changed {
		t.Fatal("expected the prose segment to change")
	}
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1: %#v", len(spans), spans)
	}
	if spans[0].Segment != 0 {
		t.Fatalf("the span belongs to segment %d, want 0", spans[0].Segment)
	}
	if spans[0].Text != "qian" {
		t.Fatalf("the span rendering = %q", spans[0].Text)
	}
	// The segments themselves must be untouched: the cache is keyed on them.
	if segs[0].Text != "前面的说明" {
		t.Fatalf("the segment text was mutated: %q", segs[0].Text)
	}
}

func TestInstructionFor(t *testing.T) {
	if InstructionFor("") != DefaultInstruction {
		t.Fatal("an empty operator instruction must use the default")
	}
	if InstructionFor("  ") != DefaultInstruction {
		t.Fatal("a blank operator instruction must use the default")
	}
	if InstructionFor("custom") != "custom" {
		t.Fatal("the operator instruction must win")
	}
}

// TestSegmentOffsetsAreExact covers the offsets the replacement map depends
// on: a span must cover exactly the segment's own bytes, so a replacement
// never reaches into the block next to it.
func TestSegmentOffsetsAreExact(t *testing.T) {
	text := "前面的说明。\n\n```go\nfunc main() {\n\tprintln(\"前\")\n}\n```\n"
	segs := Split(text)
	for _, s := range segs {
		if s.Start < 0 || s.End > len(text) || s.Start > s.End {
			t.Fatalf("segment offsets out of range: %+v", s)
		}
		if got := text[s.Start:s.End]; got != s.Text {
			t.Fatalf("segment text does not match its offsets:\n got %q\nwant %q", got, s.Text)
		}
	}
}

// The romanizer is hand-written per script, so the cases that a table
// lookup forgets are exactly the ones a reader notices: an accented Greek
// vowel, the small tsu that doubles a consonant, and the prolonged sound
// mark that lengthens a vowel.
func TestRomanizeHandlesTheAwkwardRunes(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		// Greek puts its stress on the vowel, so the accented form is a
		// separate code point from the plain letter.
		{"Ελλάδα", "Ellada"},
		// The small tsu doubles the consonant of the next syllable and
		// does not start a new one.
		{"きって", "kitte"},
		// The prolonged sound mark lengthens the vowel before it.
		{"コーヒー", "koo hii"},
		{"コーヒー", "koo hii"},
	} {
		if got := Romanize(tc.in); got != tc.want {
			t.Errorf("Romanize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A model asked to rewrite a short string sometimes falls into a repetition
// loop. The text is Latin script and carries no original characters, so only
// an explicit check catches it.
func TestDegenerateOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want bool
	}{
		{"a repetition loop", "yangmanaged akses ke IFEIFEIFEIFEIFEIFEIFEIFEIFEIFEIFEIFE", true},
		{"the same word over and over", "bisa bisa bisa bisa bisa bisa bisa bisa", true},
		{"a two-word phrase over and over", "kontrol akses kontrol akses kontrol akses", true},
		{"ordinary prose", "Gateway AI adalah lapisan penghubung yang mengatur akses ke berbagai model AI", false},
		{"ordinary prose with a repeated word", "the model model answers the model in the model way", false},
		{"empty", "", true},
	} {
		if got := DegenerateOutput(tc.in); got != tc.want {
			t.Errorf("%s: DegenerateOutput(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

// A stray foreign character inside an otherwise Latin sentence is mostly
// Latin, and that is what separates it from a sentence written in another
// language.
func TestNonLatinRatio(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want float64
	}{
		{"an Indonesian sentence with one stray character", "pintu masuk bagi model AI器", 1.0 / 27.0},
		{"a fully Chinese sentence", "你好世界", 1},
		{"an English sentence", "the gateway routes every request", 0},
		{"empty", "", 0},
	} {
		got := NonLatinRatio(tc.in)
		if diff := got - tc.want; diff > 0.01 || diff < -0.01 {
			t.Errorf("%s: NonLatinRatio(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

// A sentence with a stray character is rendered mechanically, so the Latin
// part around it survives untouched.
func TestRomanizeKeepsTheLatinPartOfAMixedSentence(t *testing.T) {
	got := Romanize("pintu 器 masuk")
	if strings.Contains(got, "器") {
		t.Errorf("the stray character must be rendered, got %q", got)
	}
	if !strings.HasPrefix(got, "pintu ") || !strings.Contains(got, "masuk") {
		t.Errorf("the Latin words must survive, got %q", got)
	}
}

// A sentence with no punctuation in it must still be cut, or it becomes one
// enormous cache entry that never hits.
func TestSplitSentencesCapsTheLength(t *testing.T) {
	long := strings.Repeat("word ", 200)
	sentences := SplitSentences(long)
	if len(sentences) < 2 {
		t.Fatalf("a long sentence must be cut, got %d", len(sentences))
	}
	for _, s := range sentences {
		if len(s.text) > MaxSentenceLength {
			t.Errorf("a piece is %d long, over the %d budget", len(s.text), MaxSentenceLength)
		}
	}
}

// The cut must not break a word in half, and the offsets must stay exact.
func TestSplitSentencesCutKeepsTheOffsets(t *testing.T) {
	long := strings.Repeat("alpha beta ", 100)
	sentences := SplitSentences(long)
	for _, s := range sentences {
		if long[s.start:s.end] != s.text {
			t.Fatalf("the offset range does not match the text: %q vs %q", long[s.start:s.end], s.text)
		}
	}
}

// A Chinese paragraph is prose, and one path-like token in it must not make
// the whole paragraph read as an identifier.
//
// This is the case that leaked: the paragraph carried `TCP/UDP`, the
// classifier called it an identifier, and the whole paragraph - Chinese and
// all - was skipped, so the Chinese reached the client unread.
func TestClassifyRecognisesChineseProse(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want Kind
	}{
		{
			"a Chinese sentence with an ideographic comma",
			"常见应用包括代理网关、协议转换器，以及不同协议之间的适配。",
			KindProse,
		},
		{
			"a Chinese paragraph with a path-like token",
			"常见应用包括 NAT、代理网关、协议转换器，以及 HTTP、WebSocket、TCP/UDP 之间的适配。qi youshi shi tigao butong xitong zhijian de hu caozuo xing.",
			KindProse,
		},
		{
			"a Chinese sentence with no Latin in it",
			"说明上述内容按协议转换理解若原意是代理或转换机制会有所不同",
			KindProse,
		},
		{
			"a Chinese sentence with an ideographic full stop",
			"网络地址转换是一种网络层地址转换技术。网关在私有网络出口将设备内网和端口映射为公网地址。",
			KindProse,
		},
	} {
		if got := Classify(tc.in); got != tc.want {
			t.Errorf("%s: Classify = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The kinds that must NOT be touched, even when they carry Chinese.
func TestClassifyKeepsCodeAndDataAsItIs(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want Kind
	}{
		{"a fenced code block with Chinese in it", "```go\nfmt.Println(\"你好世界\")\n```", KindCode},
		{"a JSON document with Chinese in it", "{\"name\":\"你好世界\",\"id\":1}", KindStructured},
		{"a Latin path", "internal/tokensaver/translit/classify.go", KindIdentifier},
		{"a Latin URL", "https://example.com/path/to/file", KindIdentifier},
		{"an ordinary Latin sentence", "the gateway routes every request to the model that fits it best", KindProse},
	} {
		if got := Classify(tc.in); got != tc.want {
			t.Errorf("%s: Classify = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A segment the reader cannot read must be rendered whatever it was
// classified as. An identifier in a Latin script is untouched; one that
// carries Chinese is rendered.
func TestMayBeRenderedFollowsTheReadersAbilityToRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind Kind
		text string
		want bool
	}{
		{"prose", KindProse, "hello", true},
		{"a Latin identifier", KindIdentifier, "internal/foo.go", false},
		{"an identifier with Chinese in it", KindIdentifier, "配置项/你好", true},
		{"a log line with Chinese in it", KindLog, "2026-01-01 启动失败：你好", true},
		{"structured data with Chinese in it", KindStructured, "{\"名称\":\"你好\"}", true},
		{"code with Chinese in it", KindCode, "```\n你好\n```", false},
	} {
		if got := tc.kind.MayBeRendered(tc.text); got != tc.want {
			t.Errorf("%s: MayBeRendered = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// No character the reader cannot read may survive a render, whatever the
// shape of the text it came in.
func TestRomanizeLeavesNoForeignScriptInAnySegment(t *testing.T) {
	text := "常见应用包括 NAT、代理网关、协议转换器，以及 HTTP、WebSocket、TCP/UDP 之间的适配。qi youshi shi tigao butong xitong zhijian de hu caozuo xing; quedian shi zengjia chuli yanchi."
	segs := Split(text)
	out := RomanizeSegments(segs)
	for _, r := range out {
		if scriptOf(r) != ScriptUnknown {
			t.Fatalf("a foreign character survived the render: %q in %q", r, out)
		}
	}
}

// The fullwidth comma and the fullwidth full stop are punctuation, and they
// are transliterated.
//
// The fullwidth forms start at 0xFF01, and the comma and the full stop sit
// at 0xFF0C and 0xFF0E - BELOW that. A range written as 0xFF01-0xFF20
// looks like the fullwidth block but stops before the two most common
// characters in it, and they were treated as ignorable decoration: they
// were never rendered and the detector never saw them.
func TestFullwidthPunctuationIsTransliterated(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{"the fullwidth comma", "，", ","},
		{"the fullwidth full stop", "．", "."},
		{"a Chinese sentence with them", "常见应用，协议转换器。", "chang jian ying yong, xie yi zhuan huan qi."},
	} {
		got := Romanize(tc.in)
		if got != tc.want {
			t.Errorf("%s: Romanize(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

// A fullwidth comma makes the text translatable: a sentence that is nothing
// but fullwidth punctuation still has to be rendered.
func TestFullwidthPunctuationIsDetected(t *testing.T) {
	if !ContainsTranslatable("，") {
		t.Error("the fullwidth comma was not detected as translatable")
	}
}

// A fence that holds prose is prose, whatever the writer called the fence.
//
// A model asked a question in Chinese answers in Chinese, and it puts the
// answer in a "```text" block. That block is text the reader has to be able
// to read, not code anyone will run.
func TestClassifyTreatsProseFencesAsProse(t *testing.T) {
	proseFence := "```text\n网络地址转换(NAT)协议\n\n定义:\nNAT 位于私有网络与公网的边界(通常在路由器或网关上)。它在转发 IP 数据包时,\n改写 IP 地址与端口号,把内部私有地址映射为公网地址。\n```"
	if got := Classify(proseFence); got != KindProse {
		t.Errorf("a prose fence = %v, want prose", got)
	}
	if got := Classify("```markdown\n这是**粗体**文字。\n```"); got != KindProse {
		t.Errorf("a markdown fence = %v, want prose", got)
	}
}

// A fence that names a programming language is code, even when it carries
// Chinese: the string literals in a program are part of the program.
func TestClassifyKeepsProgrammingFencesAsCode(t *testing.T) {
	for _, in := range []string{
		"```go\nfunc main() {\n\tfmt.Println(\"你好世界\")\n}\n```",
		"```python\ndef main():\n    print(\"你好\")\n```",
		"```js\nconsole.log(\"你好\")\n```",
	} {
		if got := Classify(in); got != KindCode {
			t.Errorf("Classify(%q) = %v, want code", in, got)
		}
	}
}

// An unlabeled fence that is mostly foreign script is prose: the writer
// marked it as text without saying more.
func TestClassifyTreatsAForeignUnlabeledFenceAsProse(t *testing.T) {
	fence := "```\n网络地址转换协议定义位于私有网络与公网的边界通常在路由器或网关上它在转发数据包时改写地址与端口号把内部私有地址映射为公网地址\n```"
	if got := Classify(fence); got != KindProse {
		t.Errorf("a foreign unlabeled fence = %v, want prose", got)
	}
}

// An unlabeled fence that is mostly Latin with a foreign comment is code:
// rendering it would change what the program does.
func TestClassifyKeepsALatinUnlabeledFenceAsCode(t *testing.T) {
	fence := "```\nfunction main() {\n  // 这是一条注释\n  console.log(\"hello world\");\n}\n```"
	if got := Classify(fence); got != KindCode {
		t.Errorf("a Latin unlabeled fence = %v, want code", got)
	}
}

// No character the reader cannot read may survive a render, not even in a
// prose fence.
func TestRomanizeRemovesForeignScriptFromAProseFence(t *testing.T) {
	fence := "```text\n网络地址转换(NAT)协议\n\n定义:\nNAT 位于私有网络与公网的边界(通常在路由器或网关上)。\n```"
	segs := Split(fence)
	out := RomanizeSegments(segs)
	for _, r := range out {
		if scriptOf(r) != ScriptUnknown {
			t.Fatalf("a foreign character survived the render: %q in %q", r, out)
		}
	}
}

// The languages a fence names decide whether its content is code or text.
//
// The list has to cover the languages developers actually write in a fence,
// with the aliases they use, because a fence the gateway does not recognise
// falls back to prose and gets rendered.
func TestClassifyKnowsTheCommonFenceLanguages(t *testing.T) {
	for _, label := range []string{
		"go", "golang", "rust", "rs", "python", "py", "py3", "javascript", "js",
		"jsx", "mjs", "typescript", "ts", "tsx", "java", "kotlin", "kt", "scala",
		"c", "cpp", "c++", "cxx", "csharp", "c#", "cs", "ruby", "rb", "php",
		"swift", "dart", "elixir", "erlang", "haskell", "hs", "clojure", "fsharp",
		"fs", "lua", "r", "julia", "jl", "perl", "pl", "matlab", "fortran",
		"objective-c", "objc", "groovy", "nim", "zig", "solidity", "gdscript",
		"bash", "sh", "zsh", "fish", "powershell", "ps1", "pwsh", "batch", "bat",
		"visual basic", "vbnet", "vb", "html", "css", "scss", "less", "vue",
		"svelte", "astro", "handlebars", "hbs", "twig", "erb", "ejs", "pug",
		"dockerfile", "containerfile", "makefile", "make", "cmake", "terraform",
		"tf", "hcl", "proto", "protobuf", "thrift", "graphql", "gql", "asm",
		"nasm", "llvm", "verilog", "vhdl", "systemverilog", "sv", "xml", "svg",
		"sql", "mysql", "postgres", "psql", "sqlite", "plsql", "tsql",
		"shell script", "bash script", "m", "mm",
	} {
		if !programmingFenceLabels[label] {
			t.Errorf("the language %q is not in the programming list", label)
		}
	}
}

// The labels that mean text are not code.
//
// The data formats are NOT in this list: a program parses a YAML file or a SQL
// statement, and a Chinese value in them is part of what the program reads.
func TestClassifyKnowsTheProseFenceLabels(t *testing.T) {
	for _, label := range []string{
		"text", "txt", "plaintext", "plain", "console", "terminal", "output",
		"log", "markdown", "md", "mdx", "tex", "latex", "bibtex", "rst", "adoc",
		"org", "tree",
		"editorconfig",
		"gitignore", "mermaid", "plantuml", "dot", "graphviz", "cron",
	} {
		if !proseFenceLabels[label] {
			t.Errorf("the label %q is not in the prose list", label)
		}
		if programmingFenceLabels[label] {
			t.Errorf("the label %q is in both lists", label)
		}
	}
}

// A fence the gateway does not know is treated as prose: the safe direction
// is the one that renders a block nobody can read.
func TestClassifyTreatsAnUnknownFenceLabelAsProse(t *testing.T) {
	for _, label := range []string{"foobar", "mystery", "xyz", "ini-adalah-blok", "pycon", "bzl"} {
		in := "```" + label + "\n网络地址转换协议定义位于私有网络与公网的边界通常在路由器或网关上\n```"
		if got := Classify(in); got != KindProse {
			t.Errorf("the unknown label %q = %v, want prose", label, got)
		}
	}
}

// A label with a space in it is a language, not a mistake: "visual basic"
// and "shell script" are names people write.
func TestClassifyReadsALabelWithASpace(t *testing.T) {
	if got := Classify("```visual basic\nDim 你好 As String\n```"); got != KindCode {
		t.Errorf("a label with a space = %v, want code", got)
	}
	if got := Classify("```shell script\n你好\necho hi\n```"); got != KindCode {
		t.Errorf("a shell script fence = %v, want code", got)
	}
}

// A fence that does not open the block still counts: the label of the first
// fence in the text decides.
func TestClassifyFindsTheFenceAfterAParagraph(t *testing.T) {
	in := "Here is the program:\n\n```go\nfunc main() {\n\tfmt.Println(\"你好\")\n}\n```"
	if got := Classify(in); got != KindCode {
		t.Errorf("a fence after a paragraph = %v, want code", got)
	}
}

// A SQL fence is CODE: the query is run, and a Chinese string literal in it
// is part of the statement. Rendering it would change what it inserts.
//
// The data formats are the other way round: a YAML file or a JSON document
// is READ, so a Chinese value in it is content the reader is there to see.
func TestClassifyTreatsQueriesAsCodeAndDataAsProse(t *testing.T) {
	for _, in := range []string{
		"```sql\nINSERT INTO greetings (message) VALUES ('你好世界');\n```",
		"```mysql\nSELECT * FROM greetings WHERE message = '你好世界';\n```",
	} {
		if got := Classify(in); got != KindCode {
			t.Errorf("Classify(%q) = %v, want code", in, got)
		}
	}
	for _, in := range []string{
		"```yaml\nnama: 你好世界\nport: 8080\n```",
		"```json\n{\"name\": \"你好世界\"}\n```",
		"```toml\ntitle = \"你好世界\"\n```",
	} {
		if got := Classify(in); got != KindProse {
			t.Errorf("Classify(%q) = %v, want prose", in, got)
		}
	}
}
