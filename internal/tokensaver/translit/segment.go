package translit

import (
	"strings"
)

// Segment is one block of the response, with the verdict on what it is.
//
// A segment carries its own kind so the caller never has to classify twice,
// and so a code block keeps its bytes: the code segment's text is written back
// verbatim, never romanized.
type Segment struct {
	// Text is the block's exact text.
	Text string
	// Kind is what the block is.
	Kind Kind
	// Translatable reports whether the block holds letters from a script that
	// English and Indonesian cannot be written in.
	Translatable bool
	// Scripts names the scripts the block carries.
	Scripts []Script
	// Start and End are the block's byte offsets in the text it was split
	// from. They are what lets a caller map a rendering back onto the frames
	// the original was spread across.
	Start int
	End   int
}

// MergeSize is the character budget a prose block is merged up to.
//
// A short sentence must not cause its own model call: the prompt overhead
// would exceed the content, and the round-trip would multiply. Neighbouring
// prose blocks are merged until the budget is reached, so a paragraph stays
// one unit and the model sees enough context to render it naturally.
const MergeSize = 1200

// block is one raw piece of the split text, with its place in the original.
type block struct {
	text  string
	start int
	end   int
}

// Split splits a response into blocks.
//
// The split happens at the boundaries a reader would use: a fenced code block
// (which stays whole and is never split per line), a blank line, a list item,
// and a heading. Prose blocks are then merged with their neighbours up to the
// merge budget, so a paragraph of three short sentences is one segment.
//
// The segments carry their byte offsets in the input, so a caller that spread
// the text over several frames can map a rendering back onto them.
func Split(text string) []Segment {
	blocks := splitBlocks(text)
	if len(blocks) == 0 {
		return nil
	}
	// A prose block is cut into sentences before anything else looks at it.
	//
	// The cache is keyed on the segment, so a segment that is a whole
	// paragraph misses whenever the same sentence appears in a slightly
	// different paragraph. A sentence is the unit that repeats.
	// The sentences are cut first. The merge afterwards only joins the
	// pieces that are not sentences - a list item or a heading that has no
	// sentence punctuation of its own - so two sentences never end up in one
	// segment again.
	merged := splitProseIntoSentences(blocks)
	merged = mergeProse(merged)
	out := make([]Segment, 0, len(merged))
	for _, b := range merged {
		scripts := ScriptsIn(b.text)
		out = append(out, Segment{
			Text:         b.text,
			Kind:         Classify(b.text),
			Translatable: len(scripts) > 0,
			Scripts:      scripts,
			Start:        b.start,
			End:          b.end,
		})
	}
	return out
}

// splitBlocks cuts the text at its natural boundaries.
//
// A fenced code block is emitted as ONE block, fences included, and the text
// inside it is never split per line: a code block translated line by line
// loses its structure, and a code block whose lines were split apart can no
// longer be reassembled byte for byte.
//
// The blocks do not cover the whole text: the blank lines between them are
// the boundaries, and they are not part of any block. The offsets say where
// each block sits in the original, so a caller can rebuild the text with the
// gaps intact.
//
// The offsets are EXACT: a block's range is the byte range its own text
// occupies in the original. A range that reached one byte past the block
// would put a character that belongs to the next block into this one's
// replacement, which is how a code block once lost its first line.
func splitBlocks(text string) []block {
	if text == "" {
		return nil
	}
	var blocks []block
	// buf holds the block being built; blockStart is where it began.
	var buf strings.Builder
	blockStart := 0
	// pos is the offset of the current line's start in the original.
	pos := 0
	inFence := false
	var fenceMarker string

	// flush ends the current block. The block's range is exactly the bytes
	// its own text occupies: the buffer joins the lines with the same
	// newlines the original had, so its length IS the range's length. A range
	// that reached one byte further would put the newline that ends the block
	// into the block's own text, and a replacement would then swallow the
	// first character of the block after it.
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		text := buf.String()
		blocks = append(blocks, block{text: text, start: blockStart, end: blockStart + len(text)})
		buf.Reset()
	}

	for pos < len(text) {
		lineEnd := strings.IndexByte(text[pos:], '\n')
		var line string
		var next int
		if lineEnd < 0 {
			line = text[pos:]
			next = len(text)
		} else {
			line = text[pos : pos+lineEnd]
			next = pos + lineEnd + 1
		}
		trimmed := strings.TrimSpace(line)

		if !inFence && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			// A fence opens a code block. Whatever was buffered before it is
			// prose and is flushed on its own.
			flush()
			blockStart = pos
			inFence = true
			fenceMarker = trimmed[:3]
			buf.WriteString(line)
			buf.WriteByte('\n')
			pos = next
			continue
		}
		if inFence {
			buf.WriteString(line)
			buf.WriteByte('\n')
			pos = next
			if strings.HasPrefix(trimmed, fenceMarker) {
				inFence = false
				flush()
			}
			continue
		}
		// Outside a fence: a blank line, a list item, or a heading ends the
		// current block.
		if trimmed == "" || isListItem(trimmed) || isHeading(trimmed) {
			flush()
			if trimmed != "" {
				blocks = append(blocks, block{text: line, start: pos, end: pos + len(line)})
			}
			blockStart = next
			buf.Reset()
			pos = next
			continue
		}
		if buf.Len() == 0 {
			blockStart = pos
		} else {
			buf.WriteByte('\n')
		}
		buf.WriteString(line)
		pos = next
	}
	flush()
	return blocks
}

// isListItem reports whether a line starts a list item.
func isListItem(trimmed string) bool {
	if len(trimmed) < 2 {
		return false
	}
	switch trimmed[0] {
	case '-', '*', '+':
		return trimmed[1] == ' ' || trimmed[1] == '\t'
	}
	// An ordered item: digits followed by a dot and a space.
	i := 0
	for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
		i++
	}
	return i > 0 && i+1 < len(trimmed) && trimmed[i] == '.' && trimmed[i+1] == ' '
}

// isHeading reports whether a line is a markdown heading.
func isHeading(trimmed string) bool {
	if len(trimmed) < 2 || trimmed[0] != '#' {
		return false
	}
	i := 0
	for i < len(trimmed) && trimmed[i] == '#' {
		i++
	}
	return i <= 6 && i < len(trimmed) && trimmed[i] == ' '
}

// mergeProse joins neighbouring prose blocks up to the merge budget.
//
// Only prose blocks merge. A code block, a log line and a structured block
// stay their own segment, because merging them with prose would put code
// inside a unit the model is asked to rewrite.
//
// Two blocks merge only when they are directly adjacent in the original — the
// separator between them is a single newline, not a blank line. Merging across
// a blank line would lose the paragraph break in the rendering.
//
// Two prose blocks merge when the first is short — a block that already fills
// the budget stands alone. A translatable block is never merged with a
// non-translatable one: the merged unit would then carry text the model was
// never asked to render.
func mergeProse(blocks []block) []block {
	out := make([]block, 0, len(blocks))
	for _, b := range blocks {
		if len(out) == 0 {
			out = append(out, b)
			continue
		}
		prev := out[len(out)-1]
		mergeable := Classify(prev.text) == KindProse && Classify(b.text) == KindProse &&
			// A sentence stands alone. Only a piece that carries no sentence
			// punctuation of its own - a heading, a list item - is joined with
			// its neighbour, because on its own it is too short to be
			// rendered.
			!endsWithSentenceMark(prev.text) &&
			len(prev.text)+len(b.text)+1 <= MergeSize &&
			// The blocks must be adjacent: the gap between them is part of the
			// original and is not part of either block.
			b.start == prev.end+1 &&
			// Two blocks that both need romanizing, or two that do not, may
			// merge. One that does and one that does not may not.
			ContainsTranslatable(prev.text) == ContainsTranslatable(b.text)
		if !mergeable {
			out = append(out, b)
			continue
		}
		out[len(out)-1] = block{
			text:  prev.text + "\n" + b.text,
			start: prev.start,
			end:   b.end,
		}
	}
	return out
}

// RomanizeSegments returns the response with every translatable prose segment
// replaced by its Latin rendering.
//
// The mechanical pass only. It is the zero-token layer: the result is already
// readable Latin text, and the optional model pass may improve it further.
//
// A segment that is not prose, or that carries no translatable script, is
// copied through byte for byte. That is what keeps a code block identical.
func RomanizeSegments(segs []Segment) string {
	if len(segs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range segs {
		if !s.Translatable || !s.Kind.MayBeRendered(s.Text) {
			b.WriteString(s.Text)
			continue
		}
		b.WriteString(Romanize(s.Text))
	}
	return b.String()
}

// Replacement is one span of a text that was rewritten.
//
// The span is expressed in the coordinates of the text it was taken from, so a
// caller that spread the text over several frames can map the replacement back
// onto them.
type Replacement struct {
	// Start and End are the byte offsets of the rewritten span.
	Start int
	End   int
	// Text is the text that replaces the span.
	Text string
}

// ApplyRange returns the part of the text between start and end with the
// replacements applied.
//
// The text is the ORIGINAL, because the replacements' offsets are the
// original's: a rendering is a different length than the text it replaces,
// so the offsets of an already-rewritten text are not the offsets the
// replacements name.
//
// A replacement that overlaps the range is applied whole to the range that
// contains its start, and skipped by the ranges that follow it: a sentence
// that straddles two frames is rendered once, in the frame it starts in.
//
// The part of a replacement's span that falls in a LATER range is not
// copied there either. The rendering was already written whole into the
// earlier range, so writing the original bytes again would put the text
// that was replaced back into the response - which is exactly how a foreign
// script reached the client through the streaming path.
func ApplyRange(text string, reps []Replacement, start, end int) string {
	var b strings.Builder
	pos := start
	for _, r := range reps {
		if r.End <= start || r.Start >= end {
			continue
		}
		if r.Start < pos {
			// The replacement began in an earlier range, so it is not applied
			// again here - and the part of its span that falls in this range
			// is not written either. The rendering already carries it.
			//
			// The span that is skipped starts where the earlier range's
			// rendering ended, so the text after it is still copied.
			if r.End > pos {
				pos = r.End
				if pos > end {
					pos = end
				}
			}
			continue
		}
		if r.Start > end {
			break
		}
		b.WriteString(text[pos:r.Start])
		b.WriteString(r.Text)
		pos = r.End
		if pos > end {
			pos = end
		}
	}
	if pos < end {
		b.WriteString(text[pos:end])
	}
	return b.String()
}

// splitProseIntoSentences cuts the prose blocks into sentences.
//
// A block that is not prose is left whole: a code block, an identifier, a
// log line and structured data each have their own boundaries, and cutting
// them apart would break them.
//
// The sentences are merged back where a sentence is too short to be rendered
// on its own.
func splitProseIntoSentences(blocks []block) []block {
	out := make([]block, 0, len(blocks))
	for _, b := range blocks {
		if Classify(b.text) != KindProse {
			out = append(out, b)
			continue
		}
		sentences := SplitSentences(b.text)
		if len(sentences) == 0 {
			out = append(out, b)
			continue
		}
		// The sentence offsets are relative to the block, so they are
		// shifted onto the original.
		shifted := make([]block, 0, len(sentences))
		for _, sent := range sentences {
			shifted = append(shifted, block{
				text:  sent.text,
				start: b.start + sent.start,
				end:   b.start + sent.end,
			})
		}
		out = append(out, mergeShortSentences(shifted)...)
	}
	return out
}
