package db

// TransliterationAdapter is the operator's configuration for the
// transliteration adapter.
//
// It mirrors the capacity adapter's shape: a pool of models the adapter may
// use, a toggle, and per-model opt-in. The difference is that the adapter's
// models are TRANSLITERATION models, and the adapter is scoped to the models
// whose answers it may touch.
//
// The field names follow the capacity adapter's, so the dashboard section
// beside it reads the same way.
type TransliterationAdapter struct {
	// Enabled arms the adapter. Off means no response is ever transliterated,
	// whatever the per-model map says.
	Enabled bool `json:"enabled"`
	// Models is the pool of models that may perform the transliteration. An
	// empty pool means the feature is off: there is no model to transliterate
	// with, and the gateway never picks one by itself.
	Models []string `json:"models,omitempty"`
	// RoundRobin rotates through the pool instead of always using the first
	// model, so one busy model does not become the bottleneck.
	RoundRobin bool `json:"roundRobin,omitempty"`
	// TargetModels names the models whose answers may be transliterated. A
	// model that is not named is never touched.
	TargetModels []string `json:"targetModels,omitempty"`
	// TargetCombos names the combos whose answers may be transliterated.
	TargetCombos []string `json:"targetCombos,omitempty"`
	// Convention is the romanization convention: "auto", "pinyin", "bgn" or
	// "ala-lc". Empty means "auto".
	Convention string `json:"convention,omitempty"`
	// Instruction is the operator's own instruction for the transliteration
	// model. Empty means the built-in default. It is part of the cache key:
	// an edited instruction must not be served renderings produced under the
	// previous one.
	Instruction string `json:"instruction,omitempty"`
	// Glossary maps a source phrase to the Latin rendering the operator
	// prefers for it. The pre-pass applies these with no model call.
	Glossary map[string]string `json:"glossary,omitempty"`
	// MaxAttempts bounds the retries of one segment whose rendering still
	// carries the original script. Zero means the default.
	MaxAttempts int `json:"maxAttempts,omitempty"`
}
