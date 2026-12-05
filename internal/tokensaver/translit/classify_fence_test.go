package translit

import (
	"fmt"
	"strings"
	"testing"
)

// This file audits the fence-classification fix: which fences are code, which
// are prose the reader must be able to read, and where the two get confused.
//
// The tests are grouped by the failure they are written to catch. A test that
// fails here is a defect report, not a broken test.

// unlabeledFenceAtRatio builds an UNLABELED fence whose non-Latin share lands
// on the requested ratio.
//
// The ratio is computed over the whole block, fence markers included, so the
// padding is sized to land exactly on the target rather than near it.
func unlabeledFenceAtRatio(target float64) string {
	const han = 60
	overhead := len("```\n") + len("\n```")
	// han / (han + latin + overhead) == target
	latin := int(float64(han)/target) - han - overhead
	if latin < 0 {
		latin = 0
	}
	body := strings.Repeat("字", han) + strings.Repeat("a", latin)
	return "```\n" + body + "\n```"
}

// A label the gateway does not know is prose.
//
// The safe direction is the one that renders a block nobody can read: an
// unknown label is far more often a writer's own word than a language.
func TestFenceUnknownLabelIsProse(t *testing.T) {
	for _, label := range []string{
		"foobar", "mystery", "xyz", "ini-adalah-blok", "pycon", "bzl",
		"notalanguage", "版权所有",
	} {
		in := "```" + label + "\n这是中文内容,应该被渲染。\n```"
		if got := Classify(in); got != KindProse {
			t.Errorf("fence %q = %v, want prose", label, got)
		}
	}
}

// A fence whose label names a programming language is code, whatever it
// holds: the string literals in a program are part of the program.
func TestFenceProgrammingLabelIsCode(t *testing.T) {
	for _, label := range []string{"go", "python", "js", "r", "R", "sh", "bash", "c", "java"} {
		in := "```" + label + "\n// 这是中文注释\nfmt.Println(\"你好\")\n```"
		if got := Classify(in); got != KindCode {
			t.Errorf("fence %q = %v, want code", label, got)
		}
	}
}

// A label with a space is still a label.
//
// "shell script" and "visual basic" are names people write, and a fence that
// carries one must not fall through to "unknown label", which is prose.
func TestFenceLabelWithSpaceIsStillProgramming(t *testing.T) {
	for _, label := range []string{"shell script", "bash script", "visual basic"} {
		in := "```" + label + "\n# 这是中文注释\necho \"你好\"\n```"
		if got := Classify(in); got != KindCode {
			t.Errorf("fence %q = %v, want code", label, got)
		}
	}
}

// Objective-C is written in .m and .mm files, and the fences people write for
// it say "m" and "mm".
func TestFenceObjectiveCLabelsAreCode(t *testing.T) {
	for _, label := range []string{"m", "mm", "objective-c", "objc"} {
		in := "```" + label + "\n// 这是中文注释\nNSLog(@\"你好\");\n```"
		if got := Classify(in); got != KindCode {
			t.Errorf("fence %q = %v, want code", label, got)
		}
	}
}

// A fence that follows an inline code span is still code.
//
// The block carries an opening fence AND an inline `span` before it. The
// classifier must find the FENCE, not the first backtick, or the whole Go
// program behind the span is classified as prose and rendered.
func TestFenceAfterAnInlineCodeSpanIsCode(t *testing.T) {
	in := "Use `go build` to compile:\n```go\n// 这是中文注释\nfunc main() {\n\tfmt.Println(\"你好\")\n}\n```"
	if got := Classify(in); got != KindCode {
		t.Errorf("a go fence after an inline span = %v, want code", got)
	}
}

// Real code that happens to carry a lot of Chinese is still code.
//
// The ratio alone cannot tell the two apart: a program whose strings are all
// Chinese crosses any threshold that a Chinese answer crosses. A program
// carries code punctuation; an answer does not.
func TestFenceRealCodeWithHeavyChineseStaysCode(t *testing.T) {
	in := "```\ndef greetings():\n    return {\n        'greeting': '你好世界,欢迎来到这个世界',\n        'message': '这是第二条中文消息,用来测试比例',\n        'note': '第三条也是中文,让比例更高一点',\n    }\n```"
	if got := Classify(in); got != KindCode {
		t.Errorf("a python dict of Chinese strings = %v, want code", got)
	}
}

// The unlabeled fence threshold must not flip on a hair.
//
// The two sides of the threshold are decided by the same rule, so a fence at
// 0.39 is code and one at 0.41 is prose. What must not happen is the same
// content landing on different sides because the ratio was computed on a
// slightly different text.
func TestFenceThresholdBoundary(t *testing.T) {
	low := unlabeledFenceAtRatio(0.39)
	high := unlabeledFenceAtRatio(0.41)
	if got := Classify(low); got != KindCode {
		t.Errorf("an unlabeled fence at 0.39 = %v, want code", got)
	}
	if got := Classify(high); got != KindProse {
		t.Errorf("an unlabeled fence at 0.41 = %v, want prose", got)
	}
	// The same body must classify the same way every time.
	for i := 0; i < 5; i++ {
		if Classify(high) != Classify(high) {
			t.Fatal("the same fence classified differently on two calls")
		}
	}
}

// A SQL fence is code.
//
// The query is run, and a Chinese string literal in it is part of the
// statement. Rendering it changes what the statement inserts.
func TestFenceSQLIsCode(t *testing.T) {
	in := "```sql\nINSERT INTO greetings (message) VALUES ('你好世界');\n```"
	if got := Classify(in); got != KindCode {
		t.Errorf("a sql fence = %v, want code", got)
	}
}

// Chinese prose outside any fence is prose. The regression guard for the
// whole fix.
func TestChineseOutsideFenceIsProse(t *testing.T) {
	in := "前面的调用链断了,所以请求失败了。请检查日志。"
	if got := Classify(in); got != KindProse {
		t.Errorf("Chinese prose = %v, want prose", got)
	}
}

// A data fence keeps its structure: the keys stay Latin and the structure
// stays parseable. The value is rendered, which is the accepted cost of
// showing a reader a value they cannot read.
func TestFenceYAMLAndJSONKeepTheirStructure(t *testing.T) {
	yamlFence := "```yaml\ngreeting: 你好世界\ncount: 3\n```"
	if got := Classify(yamlFence); got == KindCode {
		t.Errorf("a yaml fence = %v, want a readable kind", got)
	}
	jsonFence := "```json\n{\"greeting\": \"你好世界\", \"count\": 3}\n```"
	if got := Classify(jsonFence); got == KindCode {
		t.Errorf("a json fence = %v, want a readable kind", got)
	}
}

// The ratio of an unlabeled fence is measured over the whole block, so the
// fence markers themselves are part of the denominator. A block that is
// almost all Chinese is still prose.
func TestFenceAlmostAllChineseIsProse(t *testing.T) {
	in := "```\n网络地址转换协议定义位于私有网络与公网的边界通常在路由器或网关上\n```"
	if got := Classify(in); got != KindProse {
		t.Errorf("an all-Chinese unlabeled fence = %v, want prose", got)
	}
}

// A prose fence reaches the client without a character the reader cannot
// read.
func TestProseFenceLeaksNoForeignCharacter(t *testing.T) {
	fence := "```text\n网络地址转换(NAT)协议\n\n定义:\nNAT 位于私有网络与公网的边界(通常在路由器或网关上)。\n```"
	out := RomanizeSegments(Split(fence))
	for _, r := range out {
		if scriptOf(r) != ScriptUnknown {
			t.Fatalf("a foreign character survived the render: %q in %q", r, out)
		}
	}
}

// A code fence keeps its bytes, foreign characters included.
//
// The block carries the newline that ended it, because the segments have to
// cover the whole text - a gap between the segments would be a byte the
// response lost. The code itself is untouched.
func TestCodeFenceKeepsItsBytes(t *testing.T) {
	fence := "```go\n// 这是中文注释\nfunc main() {\n\tfmt.Println(\"你好\")\n}\n```"
	out := RomanizeSegments(Split(fence))
	if !strings.HasPrefix(out, fence) {
		t.Fatalf("the code fence was changed:\n got %q\nwant it to start with %q", out, fence)
	}
	if strings.Contains(out, "ni hao") || strings.Contains(out, "zhe shi") {
		t.Errorf("the code fence was rendered: %q", out)
	}
}

// The helper is checked against the ratio it claims to build: a test that
// silently measures the wrong number proves nothing.
func TestUnlabeledFenceAtRatioHitsItsTarget(t *testing.T) {
	for _, target := range []float64{0.39, 0.40, 0.41} {
		got := NonLatinRatio(unlabeledFenceAtRatio(target))
		if fmt.Sprintf("%.2f", got) != fmt.Sprintf("%.2f", target) {
			t.Errorf("built a fence at %.3f, wanted %.2f", got, target)
		}
	}
}