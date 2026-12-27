package bus

import (
	"slices"
	"testing"
)

// What a presence lists as unanswered is held to what Murmur writes: a state this version doesn't
// know is passed over, not told as something else.
func TestUnansweredIsCleaned(t *testing.T) {
	good := Unanswered{ID: "0123456789abcdef", State: UnansweredDropped}
	p := Presence{Unanswered: []Unanswered{good, good, {ID: "not an id", State: UnansweredRead},
		{ID: "fedcba9876543210", State: "from a later version"}}}
	p.Clean()
	if !slices.Equal(p.Unanswered, []Unanswered{good}) {
		t.Errorf("cleaned: %+v", p.Unanswered)
	}
	p.Unanswered = nil
	for range MaxUnanswered + 5 {
		p.Unanswered = append(p.Unanswered, Unanswered{ID: NewID(), State: UnansweredRead})
	}
	if p.Clean(); len(p.Unanswered) != MaxUnanswered {
		t.Errorf("%d listed, want %d", len(p.Unanswered), MaxUnanswered)
	}
}
