package translator

import (
	"encoding/json"
	"testing"
)

// The tool-schema normalization strips pattern constraints the OpenAI wire
// rejects. An Anthropic-speaking upstream validates the schema against
// Anthropic's own rules, which accept the patterns Go's regexp rejects, so a
// pattern dropped there is a constraint the model never sees.
func toolWithPattern(t *testing.T, pattern string) []any {
	t.Helper()
	raw := `{"function":{"name":"Edit","parameters":{"type":"object","properties":{"path":{"type":"string","pattern":` +
		quoteJSON(pattern) + `}}}}}`
	var tool map[string]any
	if err := json.Unmarshal([]byte(raw), &tool); err != nil {
		t.Fatalf("tool is not JSON: %v", err)
	}
	return []any{tool}
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestNormalizeToolSchemasForProvider_KeepsPatternsForAnthropicWire(t *testing.T) {
	for _, provider := range []string{"anthropic", "claude", "anthropic-compatible-wildyai"} {
		tools := toolWithPattern(t, `^(?!foo).*$`)
		_, removed := NormalizeToolSchemasForProvider(provider, tools)
		if removed != 0 {
			t.Errorf("provider %q speaks the Anthropic wire, its patterns must survive, removed=%d", provider, removed)
		}
	}
}

func TestNormalizeToolSchemasForProvider_StripsPatternsForOpenAIWire(t *testing.T) {
	tools := toolWithPattern(t, `^(?!foo).*$`)
	_, removed := NormalizeToolSchemasForProvider("openai", tools)
	if removed != 1 {
		t.Fatalf("an OpenAI upstream rejects a lookaround, so it must be stripped, removed=%d", removed)
	}
}

func TestNormalizeToolSchemasForProvider_KeepsValidPatternForOpenAIWire(t *testing.T) {
	tools := toolWithPattern(t, `^[a-z]+$`)
	_, removed := NormalizeToolSchemasForProvider("openai", tools)
	if removed != 0 {
		t.Fatalf("a pattern Go accepts must survive, removed=%d", removed)
	}
}
