package translit

import (
	"fmt"
	"strings"
	"testing"
)

// The benchmarks below measure the zero-token path: what the gateway pays
// on EVERY response, whether or not the response needs transliterating.
//
// The number that matters for an operator is the "no foreign script" case:
// that is the overwhelming majority of responses, and it must stay cheap.
//
//	go test -bench=. -benchmem -run=^$ ./internal/tokensaver/translit/

// benchTexts are the shapes an operator actually receives.
var benchTexts = map[string]string{
	"latin short":  "The gateway routes every request to the model that fits it best.",
	"latin long":   strings.Repeat("The gateway routes every request to the model that fits it best. ", 20),
	"indonesian":   strings.Repeat("Gateway AI adalah lapisan penghubung antara aplikasi dan model AI. ", 20),
	"code":         "func main() {\n\tfmt.Println(\"hello world\")\n}\n",
	"stray leak":   "AI gateway adalah lapisan penghubung antara aplikasi dan model AI器, yang mengatur akses ke API",
	"chinese full": "前面的调用链断了，请查看日志。",
	"russian full": "Проверка не пройдена, потому что сервер не отвечает.",
}

// BenchmarkDetect measures the scan that EVERY response pays.
//
// This is the gate: a response with no letter from a non-Latin script is
// served untouched, and this scan is the only cost it pays.
func BenchmarkDetect(b *testing.B) {
	for name, text := range benchTexts {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = HasNonLatinLetters(text)
			}
		})
	}
}

// BenchmarkContainsTranslatable measures the second gate.
func BenchmarkContainsTranslatable(b *testing.B) {
	for name, text := range benchTexts {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = ContainsTranslatable(text)
			}
		})
	}
}

// BenchmarkSplit measures the segmentation: the blocks, then the sentences.
func BenchmarkSplit(b *testing.B) {
	for name, text := range benchTexts {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = Split(text)
			}
		})
	}
}

// BenchmarkClassify measures the per-segment classification.
func BenchmarkClassify(b *testing.B) {
	for name, text := range benchTexts {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = Classify(text)
			}
		})
	}
}

// BenchmarkRenderMechanical measures the table rendering. It costs no tokens,
// so what matters here is the wall clock and the allocations.
func BenchmarkRenderMechanical(b *testing.B) {
	for name, text := range benchTexts {
		if !RendersCleanly(text, "auto") {
			continue
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = RenderMechanical(text, "auto")
			}
		})
	}
}

// BenchmarkCacheKey measures the cache key: what a cache hit costs.
func BenchmarkCacheKey(b *testing.B) {
	text := "前面的调用链断了"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = CacheKey(text, "auto", "deepseek/deepseek-chat", DefaultInstruction)
	}
}

// BenchmarkCacheGet measures the lookup a cache hit pays.
func BenchmarkCacheGet(b *testing.B) {
	c := NewCache(DefaultCacheEntries, DefaultCacheTTL)
	text := "前面的调甤链断了"
	key := CacheKey(text, "auto", "deepseek/deepseek-chat", DefaultInstruction)
	c.Put(key, &CacheEntry{Rendering: "qian mian de diao yong lian duan le", Model: "deepseek/deepseek-chat"})
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = c.Get(key)
	}
}

// BenchmarkFullZeroTokenPath measures the whole zero-token path on one
// response: detect, segment, classify, render.
//
// This is the number an operator pays for a response that carries a stray
// foreign character and nothing else.
func BenchmarkFullZeroTokenPath(b *testing.B) {
	for name, text := range benchTexts {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if !HasNonLatinLetters(text) {
					continue
				}
				segs := Split(text)
				for _, s := range segs {
					if s.Translatable && s.Kind.Translatable() && RendersCleanly(s.Text, "auto") {
						_ = RenderMechanical(s.Text, "auto")
					}
				}
			}
		})
	}
}

// BenchmarkLongResponse measures the cost on a response big enough to matter.
//
// A long answer is the case where the per-response overhead is visible: the
// scan walks every character and the segmentation walks every block.
func BenchmarkLongResponse(b *testing.B) {
	for _, n := range []int{10, 100, 1000} {
		text := strings.Repeat("Gateway AI adalah lapisan penghubung antara aplikasi dan model AI. ", n)
		b.Run(fmt.Sprintf("sentences=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if HasNonLatinLetters(text) {
					continue
				}
			}
		})
	}
}
