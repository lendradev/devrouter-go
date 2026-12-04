package translit

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"sync"
	"time"
)

// The romanization cache.
//
// The cost the operator cares about is the model call: every time a sentence
// in a foreign script is rendered, a request goes out and tokens are spent.
// The same sentence in a later response costs exactly the same to render, and
// the rendering is the same.
//
// So the cache is checked BEFORE any model call, every single time. A hit
// serves the stored rendering with no request and no tokens; only a miss
// consults the model. That is what makes the feature affordable: the operator
// pays once per unique sentence.
//
// The key covers everything that shapes the result: the sentence itself, the
// romanization convention, the model that produced it, and the instruction it
// was produced under. A translation produced by model A is never served for a
// request that would have used model B, and a rendering produced under an
// older instruction is never served under an edited one.

// CacheEntry is one cached rendering.
type CacheEntry struct {
	// Rendering is the Latin-script rendering of the segment.
	Rendering string
	// StoredAt is when the entry was written, used for the age bound.
	StoredAt time.Time
	// Model names the model that produced the rendering. It is part of the
	// key, so it is only kept for the dashboard.
	Model string
}

// Cache bounds the memory a run of distinct sentences can hold.
//
// The bound is in entries rather than bytes because a rendering is a sentence
// or a short paragraph, and the sentence count is what bounds the footprint
// predictably.
type Cache struct {
	mu      sync.Mutex
	entries map[string]*CacheEntry
	order   []string
	// maxEntries bounds the entry count. The oldest entry is evicted first.
	maxEntries int
	// ttl bounds the age of an entry.
	ttl time.Duration
	// now is the clock, replaced in tests.
	now func() time.Time
}

// DefaultCacheEntries is how many renderings the cache holds.
const DefaultCacheEntries = 2000

// DefaultCacheTTL is how long a cached rendering stays usable.
//
// A rendering of a sentence does not go stale — the words do not change — so
// the bound exists only to stop the cache growing without limit on a gateway
// that sees many distinct sentences.
const DefaultCacheTTL = 30 * 24 * time.Hour

// NewCache returns a cache with the given bounds. A maxEntries of zero or
// less uses the default; a ttl of zero or less uses the default.
func NewCache(maxEntries int, ttl time.Duration) *Cache {
	if maxEntries <= 0 {
		maxEntries = DefaultCacheEntries
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return &Cache{
		entries:    make(map[string]*CacheEntry),
		maxEntries: maxEntries,
		ttl:        ttl,
		now:        time.Now,
	}
}

// CacheKey builds the key for one rendering.
//
// Everything that changes the output is in the key: the text, the
// romanization convention, the model, and the instruction. Two renderings
// under different instructions are different renderings, and serving one for
// the other would answer the client with text produced under rules it never
// asked for.
func CacheKey(text, convention, model, instruction string) string {
	h := sha256.New()
	h.Write([]byte(text))
	h.Write([]byte{0})
	h.Write([]byte(convention))
	h.Write([]byte{0})
	h.Write([]byte(model))
	h.Write([]byte{0})
	h.Write([]byte(instruction))
	return hex.EncodeToString(h.Sum(nil))
}

// Get returns a cached rendering, if one is held and still fresh.
func (c *Cache) Get(key string) (*CacheEntry, bool) {
	if c == nil || key == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if c.now().Sub(entry.StoredAt) > c.ttl {
		c.deleteLocked(key)
		return nil, false
	}
	return entry, true
}

// Put stores a rendering.
func (c *Cache) Put(key string, entry *CacheEntry) {
	if c == nil || key == "" || entry == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
	}
	entry.StoredAt = c.now()
	c.entries[key] = entry
	for len(c.order) > c.maxEntries {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

// deleteLocked drops one entry. The caller holds the lock.
func (c *Cache) deleteLocked(key string) {
	delete(c.entries, key)
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
}

// Len returns how many entries the cache holds.
func (c *Cache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Reset drops every entry. It exists for the settings change that alters the
// convention or the instruction: the entries stored under the old key are
// already unreachable, so this only reclaims their memory.
func (c *Cache) Reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*CacheEntry)
	c.order = nil
}

// Convention names a romanization convention.
//
// It is not a spoken language: the output is always Latin script, and the
// convention decides HOW the source words are written in it. The operator
// picks it, and it is part of the cache key because two conventions produce
// two different renderings of the same sentence.
type Convention string

const (
	// ConventionPinyin renders Chinese in Hanyu Pinyin without tones.
	ConventionPinyin Convention = "pinyin"
	// ConventionBGN renders Cyrillic in the BGN/PCGN romanization.
	ConventionBGN Convention = "bgn"
	// ConventionALALC renders Arabic in the ALA-LC table.
	ConventionALALC Convention = "ala-lc"
	// ConventionAuto picks the conventional romanization of each script,
	// which is what every script but Chinese uses anyway.
	ConventionAuto Convention = "auto"
)

// NormalizeConvention coerces an operator-supplied convention to a known one.
// An unknown value falls back to auto, which is the convention every script
// except Chinese resolves to anyway.
func NormalizeConvention(v string) Convention {
	switch Convention(v) {
	case ConventionPinyin:
		return ConventionPinyin
	case ConventionBGN:
		return ConventionBGN
	case ConventionALALC:
		return ConventionALALC
	default:
		return ConventionAuto
	}
}

// DefaultInstruction is the instruction the translator model receives when the
// operator writes none.
//
// It asks for a rendering, not a translation: the model may fix the spacing
// and word boundaries a per-character romanization gets wrong, and it may
// attach the original in parentheses, but it must not convert the meaning
// into another language. A model that "helpfully" translated a Russian
// sentence into English would destroy the content, which is a different
// feature.
//
// The instruction works for any model, from a small one that needs the
// rules spelled out to a large one that would do the right thing anyway: it
// states what the job is, what the draft is for, and what must not change.
// The rules are numbered because a small model follows a list better than a
// paragraph, and the per-script conventions are named because "the
// conventional romanization" is not something every model agrees on.
//
// Two rules exist because the draft misleads in specific ways. The
// mechanical pass puts a space between every syllable, which is right for a
// language that spaces its words and wrong for Chinese, Japanese and Thai,
// where the space ends up in the middle of a word. And a Chinese draft can
// carry a Cantonese reading where the surrounding text is Mandarin, which
// reads as a foreign word in the middle of a sentence.
const DefaultInstruction = "You are a transliteration engine. You rewrite text written in a " +
	"non-Latin script into Latin script, and you do nothing else.\n\n" +
	"Each block you receive has a SOURCE (the original text) and a DRAFT (a mechanical " +
	"rendering of that source into Latin script). The draft is right about the letters and " +
	"often wrong about where the words are. Your job is to turn the draft into text a human " +
	"would read naturally.\n\n" +
	"Rules:\n" +
	"1. Keep the original language. Do not translate it into another language. The output " +
	"is the SAME language written in Latin letters. A Russian sentence comes back as " +
	"Russian in Latin letters, not as English.\n" +
	"2. Preserve the meaning exactly. Do not summarise, do not expand, do not add " +
	"information that was not in the block, and do not drop information that was.\n" +
	"3. The result must read as natural prose in that language, not as a spelling-out. " +
	"Where the draft separates every syllable, put the syllables back together into the " +
	"words they form. Chinese, Japanese and Thai do not separate their words with " +
	"spaces, so a Chinese draft reads as one run of syllables per word: \"guan li\" is " +
	"one word, \"guan li de\" is two, and \"yang guan li de\" is three. Russian, and " +
	"languages that space their words, keep their spaces.\n" +
	"4. Use the conventional romanization for the script: Hanyu Pinyin without tones for " +
	"Mandarin Chinese, Modified Hepburn for Japanese, Revised Romanization for Korean, " +
	"BGN/PCGN for Cyrillic, ALA-LC for Arabic, and the standard scholarly romanization " +
	"for anything else. Mandarin Chinese uses the Beijing pronunciation; a Cantonese " +
	"reading is not a substitute.\n" +
	"5. When the source mixes scripts, render only the parts that are not already in " +
	"Latin script, and leave the Latin parts exactly as they are. A stray Chinese " +
	"character inside an otherwise Indonesian or English sentence is rendered in place, " +
	"and the sentence around it is not touched.\n" +
	"6. Leave untouched anything that is not prose: file paths, identifiers, code, " +
	"commands, log lines, URLs, and structured data keep their exact bytes.\n" +
	"7. Keep proper nouns recognisable - a place or a person's name should read as a " +
	"reader of that language would recognise it.\n" +
	"8. If a block is already entirely in Latin script, output it unchanged.\n" +
	"9. Output only the transliterated text: no preamble, no explanation, no quotes, " +
	"no code fences, and no mention of the draft. Never repeat a syllable or a word: " +
	"the output is as long as the source, not longer."

// InstructionFor returns the instruction to use: the operator's when they
// wrote one, the default otherwise.
//
// The operator's instruction wins because it is more specific than the
// default, and the default is written for the general case.
func InstructionFor(operator string) string {
	if trimmed := trimSpace(operator); trimmed != "" {
		return trimmed
	}
	return DefaultInstruction
}

// trimSpace is strings.TrimSpace, kept local so this file does not need the
// strings import for one call.
func trimSpace(s string) string {
	start := 0
	end := len(s)
	for start < end && isSpaceByte(s[start]) {
		start++
	}
	for end > start && isSpaceByte(s[end-1]) {
		end--
	}
	return s[start:end]
}

// isSpaceByte reports whether a byte is ASCII whitespace. The instruction is
// operator-authored text, and the ASCII set covers what a text field holds.
func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

// keyFragment renders a value for a log line.
func keyFragment(s string) string {
	if len(s) <= 16 {
		return s
	}
	return strconv.Itoa(len(s)) + " chars"
}
