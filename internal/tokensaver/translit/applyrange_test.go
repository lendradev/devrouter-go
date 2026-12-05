package translit

import (
	"strings"
	"testing"
)

// A sentence that straddles two frames must be rendered once, and the part
// of the original that the rendering already replaced must NOT be copied
// into the second frame.
//
// The second frame carries the tail of the sentence. The rendering was
// already written whole into the first frame, so the second frame must carry
// nothing of the original sentence - not even the part that was inside the
// replaced span.
func TestApplyRangeDoesNotLeakTheReplacedSpan(t *testing.T) {
	original := "hello 前面的调用链断了 world"
	reps := []Replacement{{Start: 6, End: 14, Text: "qian mian de"}}
	first := ApplyRange(original, reps, 0, 9)
	second := ApplyRange(original, reps, 9, len(original))
	if strings.Contains(first, "前面的调用链断了") {
		t.Errorf("the original leaked into the first frame: %q", first)
	}
	if strings.Contains(second, "前面的调用链断了") {
		t.Errorf("the replaced span leaked into the second frame: %q", second)
	}
	// The tail after the replaced span must still be there.
	if !strings.Contains(second, "world") {
		t.Errorf("the tail after the replaced span was lost: %q", second)
	}
}

// The same rule for a span that starts before the range and ends inside it.
func TestApplyRangeDoesNotLeakAPartialSpan(t *testing.T) {
	original := "abcdefghij"
	reps := []Replacement{{Start: 2, End: 8, Text: "XY"}}
	second := ApplyRange(original, reps, 5, len(original))
	if strings.Contains(second, "fgh") {
		t.Errorf("the replaced span leaked into the second frame: %q", second)
	}
	if !strings.Contains(second, "ij") {
		t.Errorf("the tail was lost: %q", second)
	}
}
